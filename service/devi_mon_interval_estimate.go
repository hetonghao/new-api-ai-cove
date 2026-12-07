package service

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/model"
)

const deviMonIncompleteAttribution = model.DeviMonIncompleteAttribution

func estimateDeviMonInterval(ctx context.Context, row, previous *model.DeviMonSettlement, oldReads, newReads []deviMonSettlementObservation) {
	if slices.Contains(row.Issues, model.DeviMonUnconfirmedGPTSettlement) {
		return
	}
	if !row.PoolMatched || !previous.PoolMatched || !deviMonSameObservedPool(oldReads, newReads) {
		row.Issues = append(row.Issues, "attribution_pool_unverified", deviMonIncompleteAttribution)
		return
	}
	if row.WeeklyUsedPoints == nil || row.CreditUsed == nil || row.WeeklyComparableAccounts != row.EligibleAccounts ||
		row.CreditComparableAccounts != row.EligibleAccounts {
		return
	}
	weekly, credit := *row.WeeklyUsedPoints, *row.CreditUsed
	if weekly <= 0 || credit != 0 {
		return
	}
	if *row.RevenueUSD < 0 {
		row.Issues = append(row.Issues, "negative_net_revenue")
		return
	}
	if issue := deviMonRevenueCoverageIssue(ctx, row, oldReads, newReads); issue != "" {
		row.Issues = append(row.Issues, issue)
		return
	}
	if *row.RevenueUSD == 0 {
		row.Issues = append(row.Issues, "channel_activity_missing")
		return
	}
	row.PairedRevenueUSD = row.RevenueUSD
	if price := *row.RevenueUSD / weekly; !math.IsInf(price, 0) {
		row.USDPerWeeklyPoint, row.WeeklyPriceSource = &price, deviMonChannelObservedPrice
	}
}

func deviMonSameObservedPool(oldReads, newReads []deviMonSettlementObservation) bool {
	if len(oldReads) == 0 || len(oldReads) != len(newReads) {
		return false
	}
	accounts := make(map[string]deviMonSettlementObservation, len(oldReads))
	credentials := make(map[string]bool, len(oldReads))
	for _, read := range oldReads {
		if !read.FullPool || read.Key == "" || read.DevinCredential == "" || accounts[read.Key].Key != "" || credentials[read.DevinCredential] {
			return false
		}
		accounts[read.Key], credentials[read.DevinCredential] = read, true
	}
	for _, read := range newReads {
		old := accounts[read.Key]
		if !read.FullPool || read.DevinCredential == "" || old.DevinCredential != read.DevinCredential || old.DevinOnlyPool != read.DevinOnlyPool {
			return false
		}
		delete(accounts, read.Key)
	}
	return true
}

func deviMonRevenueCoverageIssue(ctx context.Context, row *model.DeviMonSettlement, oldReads, newReads []deviMonSettlementObservation) string {
	outerStart, outerEnd := *row.StartAt, row.EndAt
	commonStart, commonEnd := outerStart, outerEnd
	for _, read := range oldReads {
		outerStart = min(outerStart, read.ObservedAtUS/1e6)
		commonStart = max(commonStart, (read.ObservedAtUS+999999)/1e6)
	}
	for _, read := range newReads {
		outerEnd = max(outerEnd, (read.ObservedAtUS+999999)/1e6)
		commonEnd = min(commonEnd, read.ObservedAtUS/1e6)
	}
	if commonStart >= commonEnd || outerEnd-outerStart > int64(model.DeviMonMaxRevenueWindow/time.Second) {
		return deviMonUnverifiedRevenue
	}
	if delay := time.Until(time.Unix(outerEnd, 0)); delay > 0 {
		if delay > time.Second {
			return deviMonUnverifiedRevenue
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return deviMonUnverifiedRevenue
		}
	}
	var quota int64
	issue := deviMonIncompleteAttribution
	logCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	covered, err := model.ScanDeviMonBilledEntries(logCtx, outerStart, outerEnd, func(entry model.DeviMonBilledEntry) bool {
		if ojson.Get(entry.Other, "admin_info.cpa_devin_settlement_unconfirmed").Bool() {
			return false
		}
		if entry.Quota == 0 {
			return true
		}
		if entry.Type != model.LogTypeConsume || entry.Quota < 0 || quota > math.MaxInt64-entry.Quota {
			return false
		}
		if entry.CreatedAt < commonStart || entry.CreatedAt >= commonEnd {
			issue = deviMonUnverifiedRevenue
			return false
		}
		quota += entry.Quota
		return true
	})
	if err != nil || !covered || row.RevenueQuota == nil || quota != *row.RevenueQuota {
		return issue
	}
	return ""
}
