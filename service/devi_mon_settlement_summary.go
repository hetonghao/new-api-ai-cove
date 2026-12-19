package service

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
)

var ErrDeviMonSettlementWindow = errors.New("invalid settlement time range")

type DeviMonSettlementWindow struct {
	Window string `form:"window"`
	Start  *int64 `form:"start_timestamp"`
	End    *int64 `form:"end_timestamp"`
}

func (w DeviMonSettlementWindow) Bounds(now time.Time) (model.DeviMonSettlementRange, error) {
	if w.Window == "custom" {
		if w.Start == nil || w.End == nil || *w.Start <= 0 || *w.End <= *w.Start {
			return model.DeviMonSettlementRange{}, ErrDeviMonSettlementWindow
		}
		return model.DeviMonSettlementRange{StartAt: *w.Start, EndAt: *w.End}, nil
	}
	if w.Start != nil || w.End != nil {
		return model.DeviMonSettlementRange{}, ErrDeviMonSettlementWindow
	}
	var period time.Duration
	switch w.Window {
	case "":
		return model.DeviMonSettlementRange{}, nil
	case "24h":
		period = 24 * time.Hour
	case "7d":
		period = 7 * 24 * time.Hour
	default:
		return model.DeviMonSettlementRange{}, ErrDeviMonSettlementWindow
	}
	return model.DeviMonSettlementRange{StartAt: now.Add(-period).Unix(), EndAt: now.Unix()}, nil
}

type DeviMonSettlementSummary struct {
	Trend                        []DeviMonPricePoint      `json:"trend"`
	Window                       string                   `json:"window"`
	WindowStartAt                int64                    `json:"window_start_at"`
	WindowEndAt                  int64                    `json:"window_end_at"`
	Latest                       *model.DeviMonSettlement `json:"latest"`
	IntervalCount                int                      `json:"interval_count"`
	ValuatableIntervalCount      int                      `json:"valuatable_interval_count"`
	RevenueUSD                   *float64                 `json:"revenue_usd"`
	RevenueIntervalCount         int                      `json:"revenue_interval_count"`
	RevenueCoverageStartAt       *int64                   `json:"revenue_coverage_start_at"`
	RevenueCoverageEndAt         *int64                   `json:"revenue_coverage_end_at"`
	RevenueCoveredSeconds        int64                    `json:"revenue_covered_seconds"`
	WeeklyUsedPoints             *float64                 `json:"weekly_used_points"`
	WeeklyBasis                  string                   `json:"weekly_basis"`
	WeeklyUsageIntervalCount     int                      `json:"weekly_usage_interval_count"`
	WeeklyUsageCoverageStartAt   *int64                   `json:"weekly_usage_coverage_start_at"`
	WeeklyUsageCoverageEndAt     *int64                   `json:"weekly_usage_coverage_end_at"`
	WeeklyUsageCoveredSeconds    int64                    `json:"weekly_usage_covered_seconds"`
	CreditUsed                   *float64                 `json:"credit_used"`
	CreditUsageIntervalCount     int                      `json:"credit_usage_interval_count"`
	CreditUsageCoverageStartAt   *int64                   `json:"credit_usage_coverage_start_at"`
	CreditUsageCoverageEndAt     *int64                   `json:"credit_usage_coverage_end_at"`
	CreditUsageCoveredSeconds    int64                    `json:"credit_usage_covered_seconds"`
	AttributableWeeklyRevenueUSD *float64                 `json:"attributable_weekly_revenue_usd"`
	USDPerWeeklyPoint            *float64                 `json:"usd_per_weekly_point"`
	WeeklyPriceSource            string                   `json:"weekly_price_source"`
	WeeklySampleCount            int                      `json:"weekly_sample_count"`
	WeeklySampleRevenueUSD       *float64                 `json:"weekly_sample_revenue_usd"`
	WeeklySampleUsedPoints       *float64                 `json:"weekly_sample_used_points"`
	WeeklyCoverageStartAt        *int64                   `json:"weekly_coverage_start_at"`
	WeeklyCoverageEndAt          *int64                   `json:"weekly_coverage_end_at"`
	WeeklyCoveredSeconds         int64                    `json:"weekly_covered_seconds"`
	CreditUSDPerUnit             *float64                 `json:"credit_usd_per_unit"`
	CreditPriceSource            string                   `json:"credit_price_source"`
	CreditSampleCount            int                      `json:"credit_sample_count"`
	CreditSampleRevenueUSD       *float64                 `json:"credit_sample_revenue_usd"`
	CreditSampleUsed             *float64                 `json:"credit_sample_used"`
	CreditCoverageStartAt        *int64                   `json:"credit_coverage_start_at"`
	CreditCoverageEndAt          *int64                   `json:"credit_coverage_end_at"`
	CreditCoveredSeconds         int64                    `json:"credit_covered_seconds"`
	BalanceObservedAt             *int64                   `json:"balance_observed_at"`
	WeeklyRemainingPoints         *float64                 `json:"weekly_remaining_points"`
	WeeklyBalanceObservedAccounts int                      `json:"weekly_balance_observed_accounts"`
	WeeklyBalanceMissingAccounts  int                      `json:"weekly_balance_missing_accounts"`
	WeeklyCapacityUSD             *float64                 `json:"weekly_capacity_usd"`
	WeeklyEnabledRemainingPoints  *float64                 `json:"weekly_enabled_remaining_points"`
	WeeklyEnabledCapacityUSD      *float64                 `json:"weekly_enabled_capacity_usd"`
	WeeklyDisabledRemainingPoints *float64                 `json:"weekly_disabled_remaining_points"`
	WeeklyDisabledCapacityUSD     *float64                 `json:"weekly_disabled_capacity_usd"`
	CreditRemaining               *float64                 `json:"credit_remaining"`
	CreditBalanceObservedAccounts int                      `json:"credit_balance_observed_accounts"`
	CreditBalanceMissingAccounts  int                      `json:"credit_balance_missing_accounts"`
	CreditCapacityUSD             *float64                 `json:"credit_capacity_usd"`
	Issues                       []string                 `json:"issues"`
}

type DeviMonPricePoint struct {
	EndAt                 int64    `json:"end_at"`
	RevenueUSD            *float64 `json:"revenue_usd"`
	USDPerWeeklyPoint     *float64 `json:"usd_per_weekly_point"`
	CreditUSDPerUnit      *float64 `json:"credit_usd_per_unit"`
	WeeklyMerged          bool     `json:"weekly_merged,omitempty"`
	WeeklyMergedStartAt   *int64   `json:"weekly_merged_start_at,omitempty"`
	WeeklyMergedEndAt     *int64   `json:"weekly_merged_end_at,omitempty"`
	WeeklyMergedIntervals int      `json:"weekly_merged_intervals,omitempty"`
	WeeklyMergedRevenue   *float64 `json:"weekly_merged_revenue_usd,omitempty"`
	WeeklyMergedPoints    *float64 `json:"weekly_merged_used_points,omitempty"`
}

type deviMonWindowCoverage struct {
	start, end *int64
	seconds    int64
	count      int
	sum        float64
}

func (coverage *deviMonWindowCoverage) add(start, end int64, value float64) {
	if coverage.start == nil {
		coverage.start = &start
	}
	coverage.end = &end
	coverage.seconds += end - start
	coverage.count++
	coverage.sum += value
}

func (coverage *deviMonWindowCoverage) total() *float64 {
	if coverage.count == 0 || math.IsInf(coverage.sum, 0) || math.IsNaN(coverage.sum) {
		return nil
	}
	return &coverage.sum
}

func GetDeviMonSettlementSummary(ctx context.Context, filter DeviMonSettlementWindow, now time.Time) (DeviMonSettlementSummary, error) {
	if filter.Window == "" {
		filter.Window = "24h"
	}
	bounds, err := filter.Bounds(now)
	if err != nil {
		return DeviMonSettlementSummary{}, err
	}
	var balanceRange model.DeviMonSettlementRange
	if filter.Window == "custom" {
		balanceRange = bounds
		if bounds.EndAt < now.Unix() {
			now = time.Unix(bounds.EndAt, 0).In(now.Location())
		}
	}
	latest, err := balanceRange.Latest(ctx)
	if err != nil {
		return DeviMonSettlementSummary{}, err
	}
	var rows []model.DeviMonSettlement
	var latestReadings []deviMonSettlementObservation
	if latest != nil {
		unmarshalErr := common.Unmarshal(latest.Observations, &latestReadings)
		latest.PoolMatched = latest.PoolMatched && unmarshalErr == nil && deviMonSameObservedPool(deviMonPairedReads(latestReadings), deviMonPairedReads(latestReadings))
		intervals := bounds
		intervals.EndAt = min(bounds.EndAt, latest.EndAt)
		rows, err = intervals.IntervalsWithObservations(ctx)
		if err != nil {
			return DeviMonSettlementSummary{}, err
		}
	}
	summary := summarizeDeviMonSettlements(filter.Window, bounds.StartAt, bounds.EndAt, latest, rows)
	if latest != nil && latest.BalanceObservedAt > 0 && len(latestReadings) > 0 {
		applyDeviMonBalanceSummary(&summary, latest, latestReadings)
	}
	if latest != nil && latest.BalanceObservedAt == 0 {
		observed, err := model.GetLastObservedDeviMonBalance(ctx, latest.EndAt)
		if err != nil {
			return DeviMonSettlementSummary{}, err
		}
		if observed != nil && observed.BalanceObservedAt > balanceRange.StartAt {
			summary.BalanceObservedAt = &observed.BalanceObservedAt
			// A weekly balance measured on another basis is not this row's
			// remaining allowance; the credit balance does not depend on it.
			if observed.WeeklyBasis == latest.WeeklyBasis {
				summary.WeeklyRemainingPoints = observed.WeeklyRemainingPoints
			}
			summary.CreditRemaining = observed.CreditRemaining
			summary.Issues = append(summary.Issues, "balance_stale")
		}
	}
	if latest != nil && latest.BalanceObservedAt > 0 {
		stale, err := deviMonBalanceExpired(ctx, latest.EndAt, now)
		if err != nil {
			return DeviMonSettlementSummary{}, err
		}
		if stale {
			summary.WeeklyCapacityUSD, summary.CreditCapacityUSD = nil, nil
			summary.Issues = append(summary.Issues, "balance_stale")
		}
	}
	return summary, nil
}

func deviMonBalanceExpired(ctx context.Context, lastCollection int64, now time.Time) (bool, error) {
	deadline := nextDeviMonCollection(time.Unix(lastCollection, 0).In(now.Location()), (deviMonTask{}).Interval()).Add(systemTaskLockTTL)
	if !now.After(deadline) {
		return false, nil
	}
	task, err := model.GetLatestSystemTask(model.SystemTaskTypeDevinMonitor)
	if err != nil || task == nil || task.Status != model.SystemTaskStatusRunning || task.UpdatedAt <= lastCollection || task.UpdatedAt > deadline.Unix() {
		return true, err
	}
	var payload deviMonTaskPayload
	if task.DecodePayload(&payload) != nil || !payload.AutoReset {
		return true, nil
	}
	live, err := model.HasLiveSystemTaskLease(ctx, task, now.Unix())
	return !live, err
}

func summarizeDeviMonSettlements(window string, from, to int64, latest *model.DeviMonSettlement, rows []model.DeviMonSettlement) DeviMonSettlementSummary {
	summary := DeviMonSettlementSummary{Window: window, WindowStartAt: from, WindowEndAt: to, Latest: latest, Trend: []DeviMonPricePoint{},
		WeeklyPriceSource: deviMonUnavailablePrice, CreditPriceSource: deviMonUnavailablePrice, Issues: []string{}}
	if latest == nil {
		summary.Issues = append(summary.Issues, "no_history")
		return summary
	}
	summary.WeeklyRemainingPoints, summary.CreditRemaining = latest.WeeklyRemainingPoints, latest.CreditRemaining
	summary.WeeklyBasis = latest.WeeklyBasis
	if latest.BalanceObservedAt > 0 {
		summary.BalanceObservedAt = &latest.BalanceObservedAt
	}
	var revenue, weekly, credit, weeklySample, creditSample deviMonWindowCoverage
	weeklySampleRevenue, creditSampleRevenue := 0.0, 0.0
	clipped, missingReadings, weeklyPartial, creditPartial, unverifiedRevenue, incompleteAttribution := false, false, false, false, false, false
	basisChanged := false
	trendByRow := make([]int, len(rows))
	for i := range trendByRow {
		trendByRow[i] = -1
	}
	for idx, row := range rows {
		if row.EndAt <= from || row.EndAt > to {
			continue
		}
		// Weekly points of another basis are not comparable with the latest
		// row's, so they neither total nor price the window.
		sameBasis := row.WeeklyBasis == latest.WeeklyBasis
		basisChanged = basisChanged || !sameBasis
		point := DeviMonPricePoint{EndAt: row.EndAt}
		if row.Status != "baseline" && row.StartAt != nil && *row.StartAt >= from {
			point.RevenueUSD = row.RevenueUSD
			point.CreditUSDPerUnit = row.CreditUSDPerUnit
			if sameBasis {
				point.USDPerWeeklyPoint = row.USDPerWeeklyPoint
			}
		}
		trendByRow[idx] = len(summary.Trend)
		summary.Trend = append(summary.Trend, point)
		if row.Status == "baseline" {
			continue
		}
		summary.IntervalCount++
		missingReadings = missingReadings || slices.Contains(row.Issues, deviMonNoReadings)
		if row.StartAt == nil {
			weeklyPartial, creditPartial = true, true
			continue
		}
		start := *row.StartAt
		if start < from {
			clipped = true
			continue
		}
		if row.RevenueUSD != nil {
			revenue.add(start, row.EndAt, *row.RevenueUSD)
		}
		unverifiedRevenue = unverifiedRevenue || slices.Contains(row.Issues, deviMonUnverifiedRevenue)
		incompleteAttribution = incompleteAttribution || slices.Contains(row.Issues, deviMonIncompleteAttribution)
		if sameBasis && row.WeeklyUsedPoints != nil {
			weekly.add(start, row.EndAt, *row.WeeklyUsedPoints)
		}
		if row.CreditUsed != nil {
			credit.add(start, row.EndAt, *row.CreditUsed)
		}
		weeklyPartial = weeklyPartial || !sameBasis || row.WeeklyUsedPoints == nil || slices.Contains(row.Issues, "weekly_coverage_incomplete")
		creditPartial = creditPartial || row.CreditUsed == nil || slices.Contains(row.Issues, "credit_coverage_incomplete")
		weeklySampleAvailable := sameBasis && row.ReceiptScope == "" && row.WeeklyEstimate != nil
		if weeklySampleAvailable {
			weeklySample.add(start, row.EndAt, row.WeeklyEstimate.Used)
			weeklySampleRevenue += row.WeeklyEstimate.RevenueUSD
		} else if sameBasis && row.ReceiptScope == "" && row.RevenueUSD != nil && row.WeeklyUsedPoints == nil &&
			deviMonWeeklySkippedDueToChange(row.Issues) &&
			!slices.Contains(row.Issues, deviMonNoReadings) &&
			!slices.Contains(row.Issues, "collection_failed") &&
			!slices.Contains(row.Issues, deviMonIncompleteAttribution) &&
			!slices.Contains(row.Issues, deviMonUnverifiedRevenue) {
			// When every account in this interval was skipped due to reset, tier
			// change or inventory change, still record the interval's net revenue.
			weeklySampleRevenue += *row.RevenueUSD
		}
		creditSampleAvailable := row.CreditEstimate != nil && row.CreditRevenueUSD != nil
		if creditSampleAvailable {
			creditSample.add(start, row.EndAt, row.CreditEstimate.Used)
			creditSampleRevenue += *row.CreditRevenueUSD
		}
		if weeklySampleAvailable || creditSampleAvailable {
			summary.ValuatableIntervalCount++
		}
	}
	applyDeviMonMergedWeeklySpans(rows, from, latest, trendByRow, &summary, &weeklySample, &weeklySampleRevenue)
	summary.RevenueUSD, summary.WeeklyUsedPoints, summary.CreditUsed = revenue.total(), weekly.total(), credit.total()
	summary.RevenueIntervalCount, summary.RevenueCoveredSeconds = revenue.count, revenue.seconds
	summary.RevenueCoverageStartAt, summary.RevenueCoverageEndAt = revenue.start, revenue.end
	summary.WeeklyUsageIntervalCount, summary.WeeklyUsageCoveredSeconds = weekly.count, weekly.seconds
	summary.WeeklyUsageCoverageStartAt, summary.WeeklyUsageCoverageEndAt = weekly.start, weekly.end
	summary.CreditUsageIntervalCount, summary.CreditUsageCoveredSeconds = credit.count, credit.seconds
	summary.CreditUsageCoverageStartAt, summary.CreditUsageCoverageEndAt = credit.start, credit.end
	summary.WeeklySampleCount, summary.WeeklyCoveredSeconds = weeklySample.count, weeklySample.seconds
	summary.WeeklyCoverageStartAt, summary.WeeklyCoverageEndAt = weeklySample.start, weeklySample.end
	if weeklySample.sum > 0 {
		if price := weeklySampleRevenue / weeklySample.sum; !math.IsInf(price, 0) && !math.IsNaN(price) {
			summary.WeeklySampleRevenueUSD, summary.WeeklySampleUsedPoints = &weeklySampleRevenue, weeklySample.total()
			summary.USDPerWeeklyPoint, summary.WeeklyPriceSource = &price, deviMonChannelObservedPrice
			if latest.PoolMatched && latest.WeeklyRemainingPoints != nil {
				if capacity := *latest.WeeklyRemainingPoints * price; !math.IsInf(capacity, 0) {
					summary.WeeklyCapacityUSD = &capacity
				}
			}
		}
	}
	if creditSample.count > 0 && creditSample.sum > 0 {
		if price := creditSampleRevenue / creditSample.sum; !math.IsInf(price, 0) && !math.IsNaN(price) {
			summary.CreditSampleCount, summary.CreditCoveredSeconds = creditSample.count, creditSample.seconds
			summary.CreditCoverageStartAt, summary.CreditCoverageEndAt = creditSample.start, creditSample.end
			summary.CreditSampleRevenueUSD, summary.CreditSampleUsed = &creditSampleRevenue, creditSample.total()
			summary.CreditUSDPerUnit, summary.CreditPriceSource = &price, deviMonChannelObservedPrice
			if price >= 0 && latest.PoolMatched && latest.CreditRemaining != nil {
				if capacity := *latest.CreditRemaining * price; !math.IsInf(capacity, 0) {
					summary.CreditCapacityUSD = &capacity
				}
			}
		}
	}
	if summary.IntervalCount == 0 {
		issue := "no_intervals_in_window"
		if latest.Status == "baseline" && latest.EndAt > from && latest.EndAt <= to {
			issue = "baseline_only"
		}
		summary.Issues = append(summary.Issues, issue)
	}
	if clipped {
		summary.Issues = append(summary.Issues, "window_start_clipped")
	}
	if missingReadings {
		summary.Issues = append(summary.Issues, deviMonNoReadings)
	}
	if revenue.seconds < to-from {
		summary.Issues = append(summary.Issues, "revenue_window_partial")
	}
	if unverifiedRevenue {
		summary.Issues = append(summary.Issues, deviMonUnverifiedRevenue)
	}
	if incompleteAttribution {
		summary.Issues = append(summary.Issues, deviMonIncompleteAttribution)
	}
	if basisChanged {
		summary.Issues = append(summary.Issues, "weekly_basis_changed")
	}
	if weeklyPartial {
		summary.Issues = append(summary.Issues, "weekly_coverage_incomplete")
	}
	if creditPartial {
		summary.Issues = append(summary.Issues, "credit_coverage_incomplete")
	}
	if summary.CreditUsed != nil {
		summary.Issues = append(summary.Issues, "credit_balance_delta_estimate")
	}
	if !latest.PoolMatched {
		summary.Issues = append(summary.Issues, "attribution_pool_unverified")
	}
	if summary.USDPerWeeklyPoint == nil {
		summary.Issues = append(summary.Issues, "no_weekly_price_sample")
	}
	if summary.CreditUSDPerUnit == nil {
		summary.Issues = append(summary.Issues, "no_credit_price_sample")
	}
	return summary
}

func deviMonWeeklySkippedDueToChange(issues []string) bool {
	return slices.Contains(issues, "weekly_window_rolled_over") ||
		slices.Contains(issues, "weekly_card_reset") ||
		slices.Contains(issues, "weekly_tier_unverified") ||
		slices.Contains(issues, "account_inventory_changed_or_ambiguous")
}

// deviMonCanMergePoolGap reports whether a single interval was left unpriced
// solely by a transient change in the unpaired Devin account pool.
func deviMonCanMergePoolGap(row model.DeviMonSettlement, from int64, basis string) bool {
	if row.Status == "baseline" || row.StartAt == nil || *row.StartAt < from ||
		row.WeeklyBasis != basis || row.ReceiptScope != "" || row.WeeklyEstimate != nil ||
		row.WeeklyUsedPoints == nil || row.RevenueUSD == nil || *row.RevenueUSD < 0 ||
		!row.PoolMatched || !slices.Contains(row.Issues, "attribution_pool_unverified") {
		return false
	}
	for _, issue := range []string{
		deviMonNoReadings,
		"collection_failed",
		"weekly_card_reset",
		"weekly_window_rolled_over",
		"weekly_tier_unverified",
		deviMonUnverifiedRevenue,
		model.DeviMonUnconfirmedGPTSettlement,
		"negative_net_revenue",
	} {
		if slices.Contains(row.Issues, issue) {
			return false
		}
	}
	return true
}

// deviMonSpanWeeklyPoints computes exact tier-weighted weekly points across a
// contiguous span [spanStart, spanEnd], including newly paired accounts whose
// entire weekly window opened inside that span.
func deviMonSpanWeeklyPoints(startMeasured, endMeasured map[string]deviMonSettlementObservation, spanStart, spanEnd int64) (float64, bool) {
	total := 0.0
	for key, prior := range startMeasured {
		if prior.UsedPercent == nil {
			continue
		}
		closing, ok := endMeasured[key]
		if !ok {
			return 0, false
		}
		delta, comparable, rollover := deviMonWeeklyChange(prior, closing, false)
		if !comparable || rollover {
			return 0, false
		}
		weight, tierKnown := deviMonWeeklyWeight(prior.PlanType, closing.PlanType)
		if !tierKnown {
			return 0, false
		}
		total += delta * weight
	}
	for key, closing := range endMeasured {
		if prior, ok := startMeasured[key]; ok && prior.UsedPercent != nil {
			continue
		}
		if closing.UsedPercent == nil {
			continue
		}
		if !deviMonNewAccountStartedInInterval(closing, spanStart, spanEnd, false) {
			return 0, false
		}
		weight, tierKnown := deviMonWeeklyWeight(closing.PlanType, closing.PlanType)
		if !tierKnown {
			return 0, false
		}
		total += *closing.UsedPercent * weight
	}
	return total, total > 0 && !math.IsInf(total, 0) && !math.IsNaN(total)
}

// applyDeviMonMergedWeeklySpans recovers contiguous pool-change gaps (such as
// a Devin account added before its Codex session was paired) as one exact
// merged average point so the trend stays continuous without splitting usage
// across intervals arbitrarily.
func applyDeviMonMergedWeeklySpans(
	rows []model.DeviMonSettlement,
	from int64,
	latest *model.DeviMonSettlement,
	trendByRow []int,
	summary *DeviMonSettlementSummary,
	weeklySample *deviMonWindowCoverage,
	weeklySampleRevenue *float64,
) {
	for i := 0; i < len(rows); {
		if !deviMonCanMergePoolGap(rows[i], from, latest.WeeklyBasis) {
			i++
			continue
		}
		j := i
		for j+1 < len(rows) &&
			deviMonCanMergePoolGap(rows[j+1], from, latest.WeeklyBasis) &&
			*rows[j+1].StartAt == rows[j].EndAt {
			j++
		}
		if j > i && i > 0 && rows[i-1].EndAt == *rows[i].StartAt {
			var startObs, endObs []deviMonSettlementObservation
			if len(rows[i-1].Observations) > 0 && len(rows[j].Observations) > 0 &&
				common.Unmarshal(rows[i-1].Observations, &startObs) == nil &&
				common.Unmarshal(rows[j].Observations, &endObs) == nil {
				startMeasured := deviMonMeasuredReads(startObs)
				endMeasured := deviMonMeasuredReads(endObs)
				spanStart, spanEnd := *rows[i].StartAt, rows[j].EndAt
				if deviMonSameObservedPool(startMeasured, endMeasured) {
					if spanPoints, ok := deviMonSpanWeeklyPoints(startMeasured, endMeasured, spanStart, spanEnd); ok {
						spanRevenue := 0.0
						for k := i; k <= j; k++ {
							spanRevenue += *rows[k].RevenueUSD
						}
						if price := spanRevenue / spanPoints; !math.IsInf(price, 0) && !math.IsNaN(price) {
							weeklySample.add(spanStart, spanEnd, spanPoints)
							*weeklySampleRevenue += spanRevenue
							summary.ValuatableIntervalCount += j - i + 1
							for k := i; k <= j; k++ {
								idx := trendByRow[k]
								if idx < 0 || idx >= len(summary.Trend) {
									continue
								}
								p, s, e, rev, pts := price, spanStart, spanEnd, spanRevenue, spanPoints
								summary.Trend[idx].USDPerWeeklyPoint = &p
								summary.Trend[idx].WeeklyMerged = true
								summary.Trend[idx].WeeklyMergedStartAt = &s
								summary.Trend[idx].WeeklyMergedEndAt = &e
								summary.Trend[idx].WeeklyMergedIntervals = j - i + 1
								summary.Trend[idx].WeeklyMergedRevenue = &rev
								summary.Trend[idx].WeeklyMergedPoints = &pts
							}
						}
					}
				}
			}
		}
		i = j + 1
	}
}

// applyDeviMonBalanceSummary fills partial balance subtotals and missing
// account counts from the latest collection's stored observations, so older
// rows that saved nil balances on a single missing account still show subtotals.
func applyDeviMonBalanceSummary(summary *DeviMonSettlementSummary, latest *model.DeviMonSettlement, readings []deviMonSettlementObservation) {
	keys := make(map[string]int, len(readings))
	for _, reading := range readings {
		keys[reading.Key]++
	}
	eligible := len(keys)
	if keys[""] > 1 {
		eligible += keys[""] - 1
	}
	weeklyTotal, weeklyCount := 0.0, 0
	enabledTotal, enabledCount := 0.0, 0
	disabledTotal, disabledCount := 0.0, 0
	creditTotal, creditCount := decimal.Zero, 0
	for _, reading := range readings {
		if reading.Key == "" || keys[reading.Key] != 1 {
			continue
		}
		if reading.UsedPercent != nil {
			if tier, ok := deviMonPlanTier(reading.PlanType); ok {
				remaining := (100 - *reading.UsedPercent) * tier.Weight
				weeklyTotal += remaining
				weeklyCount++
				if reading.DevinDisabled != nil {
					if *reading.DevinDisabled {
						disabledTotal += remaining
						disabledCount++
					} else {
						enabledTotal += remaining
						enabledCount++
					}
				}
			}
		}
		if available, ok := deviMonCreditBalance(reading.CreditBalance); ok {
			creditTotal = creditTotal.Add(available)
			creditCount++
		}
	}
	summary.WeeklyBalanceObservedAccounts = weeklyCount
	summary.WeeklyBalanceMissingAccounts = max(0, eligible-weeklyCount)
	summary.CreditBalanceObservedAccounts = creditCount
	summary.CreditBalanceMissingAccounts = max(0, eligible-creditCount)
	if summary.WeeklyRemainingPoints == nil && weeklyCount > 0 {
		summary.WeeklyRemainingPoints = &weeklyTotal
		if latest.PoolMatched && summary.USDPerWeeklyPoint != nil {
			if capacity := weeklyTotal * *summary.USDPerWeeklyPoint; !math.IsInf(capacity, 0) && !math.IsNaN(capacity) {
				summary.WeeklyCapacityUSD = &capacity
			}
		}
	}
	if enabledCount > 0 || disabledCount > 0 {
		summary.WeeklyEnabledRemainingPoints = &enabledTotal
		summary.WeeklyDisabledRemainingPoints = &disabledTotal
		if latest.PoolMatched && summary.USDPerWeeklyPoint != nil {
			if capacity := enabledTotal * *summary.USDPerWeeklyPoint; !math.IsInf(capacity, 0) && !math.IsNaN(capacity) {
				summary.WeeklyEnabledCapacityUSD = &capacity
			}
			if capacity := disabledTotal * *summary.USDPerWeeklyPoint; !math.IsInf(capacity, 0) && !math.IsNaN(capacity) {
				summary.WeeklyDisabledCapacityUSD = &capacity
			}
		}
	}
	if summary.CreditRemaining == nil && creditCount > 0 {
		value := creditTotal.InexactFloat64()
		summary.CreditRemaining = &value
		if latest.PoolMatched && summary.CreditUSDPerUnit != nil && *summary.CreditUSDPerUnit >= 0 {
			if capacity := value * *summary.CreditUSDPerUnit; !math.IsInf(capacity, 0) && !math.IsNaN(capacity) {
				summary.CreditCapacityUSD = &capacity
			}
		}
	}
}
