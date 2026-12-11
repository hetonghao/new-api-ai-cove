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

// estimateDeviMonInterval prices one interval over the accounts it could measure.
// An account this interval cannot measure is left out instead of voiding the
// interval, so one abnormal account no longer blocks every other account.
func estimateDeviMonInterval(ctx context.Context, row *model.DeviMonSettlement, oldReads, newReads []deviMonSettlementObservation) {
	if slices.Contains(row.Issues, model.DeviMonUnconfirmedGPTSettlement) {
		return
	}
	old, next := deviMonMeasuredReads(oldReads), deviMonMeasuredReads(newReads)
	if !row.PoolMatched || !deviMonSameObservedPool(old, next) {
		row.Issues = append(row.Issues, "attribution_pool_unverified", deviMonIncompleteAttribution)
		return
	}
	if row.WeeklyUsedPoints == nil || row.CreditUsed == nil {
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
	if issue := deviMonRevenueCoverageIssue(ctx, row, old, next); issue != "" {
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

// deviMonPairedReads keeps the accounts a collection can attribute: one unique
// identity, paired with a Devin credential, read from the full pool.
func deviMonPairedReads(reads []deviMonSettlementObservation) map[string]deviMonSettlementObservation {
	counts := make(map[string]int, len(reads))
	for _, read := range reads {
		counts[read.Key]++
	}
	paired := make(map[string]deviMonSettlementObservation, len(reads))
	for _, read := range reads {
		if read.Key == "" || counts[read.Key] != 1 || read.DevinCredential == "" || !read.FullPool {
			continue
		}
		paired[read.Key] = read
	}
	return paired
}

// deviMonMeasuredReads keeps the paired accounts an interval can also place in
// time, which the revenue coverage window needs.
func deviMonMeasuredReads(reads []deviMonSettlementObservation) map[string]deviMonSettlementObservation {
	measured := make(map[string]deviMonSettlementObservation, len(reads))
	for key, read := range deviMonPairedReads(reads) {
		if read.ObservedAtUS > 0 {
			measured[key] = read
		}
	}
	return measured
}

// deviMonSameObservedPool reports whether the accounts both collections could
// measure stayed on the same Devin credential over the same Devin-only pool.
func deviMonSameObservedPool(oldReads, newReads map[string]deviMonSettlementObservation) bool {
	credentials := make(map[string]bool, len(oldReads))
	paired := 0
	for key, read := range oldReads {
		closing, ok := newReads[key]
		if !ok {
			continue
		}
		if closing.DevinCredential != read.DevinCredential || closing.DevinOnlyPool != read.DevinOnlyPool || credentials[read.DevinCredential] {
			return false
		}
		credentials[read.DevinCredential] = true
		paired++
	}
	return paired > 0
}

func deviMonRevenueCoverageIssue(ctx context.Context, row *model.DeviMonSettlement, oldReads, newReads map[string]deviMonSettlementObservation) string {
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
	// Scan the same interval the revenue quota was written from: the writers
	// use GetDeviMonRevenueQuota(start_at, end_at), and the two observations
	// only bound that interval - they are not its edges. The old common-window
	// check dropped bills that landed after the last observation's start and
	// before the collection finished, so it could never reproduce the stored
	// quota and every interval stayed unverified.
	var quota int64
	issue := deviMonIncompleteAttribution
	logCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	covered, err := model.ScanDeviMonBilledEntries(logCtx, *row.StartAt, row.EndAt, func(entry model.DeviMonBilledEntry) bool {
		if ojson.Get(entry.Other, "admin_info.cpa_devin_settlement_unconfirmed").Bool() {
			return false
		}
		if entry.Quota == 0 {
			return true
		}
		switch entry.Type {
		case model.LogTypeConsume:
			if entry.Quota < 0 || quota > math.MaxInt64-entry.Quota {
				return false
			}
			quota += entry.Quota
		case model.LogTypeRefund:
			if entry.Quota < 0 || quota < math.MinInt64+entry.Quota {
				return false
			}
			quota -= entry.Quota
		default:
			return false
		}
		return true
	})
	if err != nil || !covered || row.RevenueQuota == nil || quota != *row.RevenueQuota {
		return issue
	}
	return ""
}
