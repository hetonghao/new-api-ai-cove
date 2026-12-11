package service

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var ErrDeviMonSettlementWindow = errors.New("settlement window must be 24h or 7d")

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
	BalanceObservedAt            *int64                   `json:"balance_observed_at"`
	WeeklyRemainingPoints        *float64                 `json:"weekly_remaining_points"`
	WeeklyCapacityUSD            *float64                 `json:"weekly_capacity_usd"`
	CreditRemaining              *float64                 `json:"credit_remaining"`
	CreditCapacityUSD            *float64                 `json:"credit_capacity_usd"`
	Issues                       []string                 `json:"issues"`
}

type DeviMonPricePoint struct {
	EndAt             int64    `json:"end_at"`
	RevenueUSD        *float64 `json:"revenue_usd"`
	USDPerWeeklyPoint *float64 `json:"usd_per_weekly_point"`
	CreditUSDPerUnit  *float64 `json:"credit_usd_per_unit"`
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

func GetDeviMonSettlementSummary(ctx context.Context, window string, now time.Time) (DeviMonSettlementSummary, error) {
	period := 24 * time.Hour
	switch window {
	case "", "24h":
		window = "24h"
	case "7d":
		period = 7 * 24 * time.Hour
	default:
		return DeviMonSettlementSummary{}, ErrDeviMonSettlementWindow
	}
	from, to := now.Add(-period).Unix(), now.Unix()
	latest, err := model.GetLatestDeviMonSettlement(ctx)
	if err != nil {
		return DeviMonSettlementSummary{}, err
	}
	var rows []model.DeviMonSettlement
	if latest != nil {
		var readings []deviMonSettlementObservation
		latest.PoolMatched = latest.PoolMatched && common.Unmarshal(latest.Observations, &readings) == nil && deviMonSameObservedPool(deviMonPairedReads(readings), deviMonPairedReads(readings))
		rows, err = model.GetDeviMonSettlementWindow(ctx, from, min(to, latest.EndAt))
		if err != nil {
			return DeviMonSettlementSummary{}, err
		}
	}
	summary := summarizeDeviMonSettlements(window, from, to, latest, rows)
	if latest != nil && latest.BalanceObservedAt == 0 {
		observed, err := model.GetLastObservedDeviMonBalance(ctx, latest.EndAt)
		if err != nil {
			return DeviMonSettlementSummary{}, err
		}
		if observed != nil {
			summary.BalanceObservedAt = &observed.BalanceObservedAt
			summary.WeeklyRemainingPoints, summary.CreditRemaining = observed.WeeklyRemainingPoints, observed.CreditRemaining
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
	if latest.BalanceObservedAt > 0 {
		summary.BalanceObservedAt = &latest.BalanceObservedAt
	}
	var revenue, weekly, credit, weeklySample, creditSample deviMonWindowCoverage
	weeklySampleRevenue := 0.0
	creditRevenueMissing := false
	clipped, missingReadings, weeklyPartial, creditPartial, unverifiedRevenue, incompleteAttribution := false, false, false, false, false, false
	for _, row := range rows {
		if row.EndAt <= from || row.EndAt > to {
			continue
		}
		point := DeviMonPricePoint{EndAt: row.EndAt}
		if row.Status != "baseline" && row.StartAt != nil && *row.StartAt >= from {
			point.RevenueUSD = row.RevenueUSD
			point.USDPerWeeklyPoint, point.CreditUSDPerUnit = row.USDPerWeeklyPoint, row.CreditUSDPerUnit
		}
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
		if row.WeeklyUsedPoints != nil {
			weekly.add(start, row.EndAt, *row.WeeklyUsedPoints)
		}
		if row.CreditUsed != nil {
			credit.add(start, row.EndAt, *row.CreditUsed)
		}
		weeklyPartial = weeklyPartial || row.WeeklyUsedPoints == nil || slices.Contains(row.Issues, "weekly_coverage_incomplete")
		creditPartial = creditPartial || row.CreditUsed == nil || slices.Contains(row.Issues, "credit_coverage_incomplete")
		weeklySampleAvailable := row.ReceiptScope == "" && row.WeeklyEstimate != nil
		if weeklySampleAvailable {
			weeklySample.add(start, row.EndAt, row.WeeklyEstimate.Used)
			weeklySampleRevenue += row.WeeklyEstimate.RevenueUSD
		}
		if row.CreditRevenueUSD == nil {
			creditRevenueMissing = true
		} else {
			creditSample.add(start, row.EndAt, *row.CreditRevenueUSD)
		}
		if weeklySampleAvailable || row.CreditEstimate != nil {
			summary.ValuatableIntervalCount++
		}
	}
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
	if !creditRevenueMissing && creditSample.count > 0 && credit.sum > 0 {
		if price := creditSample.sum / credit.sum; !math.IsInf(price, 0) && !math.IsNaN(price) {
			summary.CreditSampleCount, summary.CreditCoveredSeconds = creditSample.count, creditSample.seconds
			summary.CreditCoverageStartAt, summary.CreditCoverageEndAt = creditSample.start, creditSample.end
			summary.CreditSampleRevenueUSD, summary.CreditSampleUsed = creditSample.total(), credit.total()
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
