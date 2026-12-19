package model

import (
	"context"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/MoeForge/moego/ojson"
)

func applyDeviMonCreditEstimates(ctx context.Context, rows []DeviMonSettlement) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for len(rows) > 0 {
		first := &rows[0]
		if first.StartAt == nil || (first.RevenueUSD == nil && first.legacyRevenue == nil) {
			rows = rows[1:]
			continue
		}
		start, end := *first.StartAt, first.EndAt
		count := 1
		for _, row := range rows[1:] {
			if row.StartAt != nil && (row.RevenueUSD != nil || row.legacyRevenue != nil) {
				from, to := min(start, *row.StartAt), max(end, row.EndAt)
				if to-from > int64(DeviMonMaxRevenueWindow/time.Second) {
					break
				}
				start, end = from, to
			}
			count++
		}
		applyDeviMonCreditEstimateBatch(ctx, rows[:count], start, end)
		rows = rows[count:]
	}
}

func applyDeviMonCreditEstimateBatch(ctx context.Context, settlements []DeviMonSettlement, start, end int64) {
	if slices.ContainsFunc(settlements, func(row DeviMonSettlement) bool { return row.legacyRevenue != nil }) {
		projectLegacyDeviMonGPTRevenue(ctx, settlements)
	}
	query, err := deviMonRevenueQuery(ctx, start, end)
	if err != nil {
		return
	}
	rows, err := query.Select("created_at", "other").Where("type = ? AND other LIKE ?", LogTypeConsume, `%"`+deviMonSettlementFailureLogField+`"%`).
		Order("created_at").Rows()
	if err != nil {
		return
	}
	defer rows.Close()
	var failed []int64
	for rows.Next() {
		var entry DeviMonBilledEntry
		if err := rows.Scan(&entry.CreatedAt, &entry.Other); err != nil {
			return
		}
		if ojson.Get(entry.Other, "admin_info."+deviMonSettlementFailureLogField).Bool() {
			failed = append(failed, entry.CreatedAt)
		}
	}
	if rows.Err() != nil {
		return
	}
	for i := range settlements {
		row := &settlements[i]
		if row.StartAt == nil || row.RevenueUSD == nil || row.unconfirmedSettlement {
			continue
		}
		if index, _ := slices.BinarySearch(failed, *row.StartAt); index < len(failed) && failed[index] < row.EndAt {
			if !slices.Contains(row.Issues, DeviMonIncompleteAttribution) {
				row.Issues = append(row.Issues, DeviMonIncompleteAttribution)
			}
			continue
		}
		if row.WeeklyUsedPoints != nil && *row.WeeklyUsedPoints == 0 && row.CreditUsed != nil && *row.CreditUsed > 0 {
			row.CreditRevenueUSD = row.RevenueUSD
			if price := *row.RevenueUSD / *row.CreditUsed; !math.IsInf(price, 0) && !math.IsNaN(price) {
				row.CreditUSDPerUnit, row.CreditPriceSource = &price, "channel_observed"
				row.CreditEstimate = &DeviMonEstimateSample{RevenueUSD: *row.RevenueUSD, Used: *row.CreditUsed}
			}
		}
	}
}

func projectLegacyDeviMonGPTRevenue(ctx context.Context, settlements []DeviMonSettlement) {
	start, end := int64(math.MaxInt64), int64(0)
	for _, row := range settlements {
		if row.StartAt != nil && row.legacyRevenue != nil {
			start, end = min(start, *row.StartAt), max(end, row.EndAt)
		}
	}
	query, err := deviMonChannelLedgerQuery(ctx, start, end)
	if err != nil {
		return
	}
	rows, err := query.Select("created_at, "+deviMonRevenueAggregation+
		", SUM(CASE WHEN "+deviMonGPTModelCondition+" THEN "+deviMonNetQuotaSQL+" ELSE 0 END) AS gpt_quota"+
		", SUM(CASE WHEN "+deviMonGPTModelCondition+" THEN "+deviMonChargeCountSQL+" ELSE 0 END) AS gpt_charges",
		LogTypeRefund, LogTypeConsume, deviMonGPTModelPattern, LogTypeRefund, deviMonGPTModelPattern, LogTypeConsume).
		Group("created_at").Order("created_at").Rows()
	if err != nil {
		return
	}
	defer rows.Close()
	type billBucket struct {
		createdAt int64
		all, gpt  deviMonRevenueTotals
	}
	var billed []billBucket
	for rows.Next() {
		var bucket billBucket
		if err := rows.Scan(&bucket.createdAt, &bucket.all.quota, &bucket.all.charges, &bucket.gpt.quota, &bucket.gpt.charges); err != nil {
			return
		}
		billed = append(billed, bucket)
	}
	if rows.Err() != nil {
		return
	}
	for i := range settlements {
		row := &settlements[i]
		if row.StartAt == nil || row.legacyRevenue == nil {
			continue
		}
		first := sort.Search(len(billed), func(i int) bool { return billed[i].createdAt >= *row.StartAt })
		var all, gpt deviMonRevenueTotals
		valid := true
		for _, bill := range billed[first:] {
			if bill.createdAt >= row.EndAt {
				break
			}
			if !all.add(bill.all) || !gpt.add(bill.gpt) {
				valid = false
				break
			}
		}
		if !valid || all != *row.legacyRevenue {
			row.Issues = append(row.Issues, "revenue_unavailable")
			continue
		}
		if usd := float64(gpt.quota) / *row.QuotaPerUSD; !math.IsInf(usd, 0) && !math.IsNaN(usd) {
			row.RevenueQuota, row.RevenueChargeEntries, row.RevenueUSD = &gpt.quota, &gpt.charges, &usd
		}
	}
}

func (total *deviMonRevenueTotals) add(bucket deviMonRevenueTotals) bool {
	if (bucket.quota > 0 && total.quota > math.MaxInt64-bucket.quota) ||
		(bucket.quota < 0 && total.quota < math.MinInt64-bucket.quota) ||
		bucket.charges < 0 || total.charges > math.MaxInt64-bucket.charges {
		return false
	}
	total.quota += bucket.quota
	total.charges += bucket.charges
	return true
}
