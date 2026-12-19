package service

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestDeviMonSettlementUsesPerAccountDeltas(t *testing.T) {
	start := int64(1796601600)
	end := start + 3600
	window := end + 86400
	reading := func(key string, at int64, used float64, credits string) deviMonSettlementObservation {
		return deviMonSettlementObservation{Key: key, DevinCredential: key, ObservedAtUS: at * 1e6, PlanType: "pro",
			UsedPercent: &used, WindowEnd: window, CreditBalance: credits}
	}
	previous := []deviMonSettlementObservation{
		reading("a", start-20, 10, "20"), reading("b", start-15, 20, "20"),
	}
	for _, test := range []struct {
		name          string
		first, second string
		weeklyUsed    float64
		creditUsed    float64
		creditOnly    bool
	}{
		{name: "observed weekly-only sample", first: "20", second: "20", weeklyUsed: 16},
		{name: "mixed spend", first: "19.50", second: "20", weeklyUsed: 16, creditUsed: 0.5},
		// The topped-up account cannot be measured, so it is skipped whole: its
		// 3 weekly points leave with it and it cannot cancel the other spend.
		{name: "a topped-up account is skipped without cancelling another account's spend", first: "19.50", second: "20.50", weeklyUsed: 10, creditUsed: 0.5},
		{name: "observed Credit-only sample", first: "19.50", second: "20", creditUsed: 0.5, creditOnly: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			firstUsed, secondUsed := 15.0, 23.0
			if test.creditOnly {
				firstUsed, secondUsed = 10, 20
			}
			accounts := []deviMonSettlementAccount{
				{Closing: reading("b", end-15, secondUsed, test.second)},
				{Closing: reading("a", end-20, firstUsed, test.first)},
			}
			row := model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
			settleDeviMonUsage(&row, previous, accounts)
			require.Equal(t, test.weeklyUsed, *row.WeeklyUsedPoints)
			require.Equal(t, test.creditUsed, *row.CreditUsed)
			require.Contains(t, row.Issues, "credit_balance_delta_estimate")
			require.Nil(t, row.AttributableWeeklyRevenueUSD)
			if test.second == "20.50" {
				require.Contains(t, row.Issues, "credit_balance_increased")
				require.Equal(t, 1, row.WeeklyComparableAccounts)
				require.Equal(t, 1, row.CreditComparableAccounts)
			}
		})
	}
	row := model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
	settleDeviMonUsage(&row, previous, []deviMonSettlementAccount{
		{Closing: reading("a", end-20, 15, "20")}, {Closing: reading("new", end-15, 30, "10")},
	})
	require.Equal(t, 10.0, *row.WeeklyUsedPoints)
	require.Equal(t, 2, row.EligibleAccounts)
	require.Equal(t, 1, row.WeeklyComparableAccounts)
	require.Contains(t, row.Issues, "account_inventory_changed_or_ambiguous")
	require.Nil(t, row.USDPerWeeklyPoint)
}

func TestDeviMonSettlementUsesResetEvidenceAndKeepsGaps(t *testing.T) {
	start := int64(1796601600)
	end := start + 3600
	oldWindow := end - 100
	newWindow := oldWindow + int64(7*24*time.Hour/time.Second)
	reading := func(at, window int64, used float64) deviMonSettlementObservation {
		return deviMonSettlementObservation{Key: "a", DevinCredential: "a", ObservedAtUS: at * 1e6, PlanType: "pro", UsedPercent: &used, WindowEnd: window, CreditBalance: "0"}
	}
	previous := reading(start-6, oldWindow, 95)
	closing := reading(end-3, newWindow, 3)
	row := model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
	settleDeviMonUsage(&row, []deviMonSettlementObservation{previous}, []deviMonSettlementAccount{{Closing: closing}})
	require.Nil(t, row.WeeklyUsedPoints)
	require.Zero(t, row.WeeklyComparableAccounts)
	require.Nil(t, row.USDPerWeeklyPoint)
	require.Contains(t, row.Issues, "weekly_window_rolled_over")

	beforeCard := reading(end-110, oldWindow, 100)
	row = model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
	settleDeviMonUsage(&row, []deviMonSettlementObservation{previous}, []deviMonSettlementAccount{{Closing: closing, BeforeReset: &beforeCard, CardApplied: true}})
	require.Nil(t, row.WeeklyUsedPoints)
	require.Zero(t, row.WeeklyComparableAccounts)
	require.Contains(t, row.Issues, "weekly_card_reset")
	require.Nil(t, row.USDPerWeeklyPoint)

	row = model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
	settleDeviMonUsage(&row, []deviMonSettlementObservation{previous}, []deviMonSettlementAccount{{Closing: deviMonSettlementObservation{Key: "a"}}})
	require.Nil(t, row.WeeklyUsedPoints)
	require.Nil(t, row.CreditUsed)
	require.Equal(t, "partial", row.Status)

	for _, tc := range []struct {
		name          string
		priorUsed     float64
		windowOffset  int64
		priorOffset   int64
		closingOffset int64
		cardAttempt   int64
		wantRollover  bool
	}{
		{name: "full consecutive windows exactly 10080 minutes apart", priorUsed: 100, wantRollover: true},
		{name: "full consecutive windows with a slightly later read", priorUsed: 100, closingOffset: 43, wantRollover: true},
		{name: "full consecutive windows with a slightly earlier read", priorUsed: 100, closingOffset: -43, wantRollover: true},
		{name: "old window remaining excluded", priorUsed: 95, wantRollover: true},
		{name: "missed weekly window", priorUsed: 100, windowOffset: deviMonWeeklySeconds},
		{name: "overlapping reported windows", priorUsed: 100, windowOffset: -60},
		{name: "baseline before its reported window", priorUsed: 100, priorOffset: -deviMonWeeklySeconds},
		{name: "closing read before its reported window", priorUsed: 100, closingOffset: 3600 - deviMonWeeklySeconds - 1},
		{name: "unknown card outcome", priorUsed: 100, cardAttempt: oldWindow + 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end := oldWindow-3600+tc.priorOffset, newWindow-3600+tc.windowOffset+tc.closingOffset
			prior := reading(start, oldWindow, tc.priorUsed)
			next := reading(end, newWindow+tc.windowOffset, 100)
			row := model.DeviMonSettlement{StartAt: &start, EndAt: end, PoolMatched: true}
			settleDeviMonUsage(&row, []deviMonSettlementObservation{prior}, []deviMonSettlementAccount{{Closing: next, CardAttemptAt: tc.cardAttempt}})
			require.Nil(t, row.WeeklyUsedPoints)
			require.Zero(t, row.WeeklyComparableAccounts)
			require.Contains(t, row.Issues, "weekly_coverage_incomplete")
			if tc.wantRollover {
				require.Contains(t, row.Issues, "weekly_window_rolled_over")
			}
			require.Nil(t, row.USDPerWeeklyPoint)
		})
	}
}

// An account one interval cannot measure is skipped on its own: the accounts
// that could be measured still settle and still price the interval.
func TestDeviMonIntervalSkipsOnlyTheAccountsItCannotMeasure(t *testing.T) {
	start := time.Now().Add(-2 * time.Hour).Truncate(time.Hour).Unix()
	end := start + 3600
	reading := func(key, credential string, at int64, used float64) deviMonSettlementObservation {
		return deviMonSettlementObservation{Key: key, DevinCredential: credential, FullPool: true, ObservedAtUS: at * 1e6, PlanType: "pro",
			UsedPercent: &used, WindowEnd: end + 86400, CreditBalance: "20"}
	}
	measure := func(t *testing.T, prior, closing deviMonSettlementObservation) model.DeviMonSettlement {
		t.Helper()
		truncate(t)
		quota := int64(500000)
		require.NoError(t, model.LOG_DB.Create(&model.Log{ChannelId: model.DeviMonRevenueChannel, Type: model.LogTypeConsume,
			ModelName: "gpt-6-fixture", Quota: int(quota), CreatedAt: start + 1800}).Error)
		oldReads := []deviMonSettlementObservation{reading("paired", "devin-a", start-20, 10), prior}
		newReads := []deviMonSettlementObservation{reading("paired", "devin-a", end-15, 15), closing}
		row := model.DeviMonSettlement{StartAt: &start, EndAt: end, PoolMatched: true, RevenueQuota: &quota,
			RevenueUSD: ptrFloat(float64(quota) / common.QuotaPerUnit)}
		settleDeviMonUsage(&row, oldReads, []deviMonSettlementAccount{{Closing: newReads[0]}, {Closing: newReads[1]}})
		estimateDeviMonInterval(t.Context(), &row, oldReads, newReads)
		return row
	}
	for _, tc := range []struct {
		name           string
		prior, closing func() deviMonSettlementObservation
	}{
		{name: "account without a Devin credential",
			prior:   func() deviMonSettlementObservation { return reading("other", "devin-b", start-15, 20) },
			closing: func() deviMonSettlementObservation { return reading("other", "", end-10, 40) }},
		{name: "account whose weekly window is not comparable",
			prior: func() deviMonSettlementObservation { return reading("other", "devin-b", start-15, 20) },
			closing: func() deviMonSettlementObservation {
				// A window that has not started slides with every read, so its
				// two readings cannot be compared.
				closing := reading("other", "devin-b", end-10, 40)
				closing.WindowEnd = end + 60
				return closing
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := measure(t, tc.prior(), tc.closing())
			require.Equal(t, ptrFloat(10), row.WeeklyUsedPoints)
			require.Equal(t, ptrFloat(0), row.CreditUsed)
			require.Equal(t, 2, row.EligibleAccounts)
			require.Equal(t, 1, row.WeeklyComparableAccounts)
			require.Equal(t, 1, row.CreditComparableAccounts)
			require.Equal(t, "partial", row.Status)
			require.NotContains(t, row.Issues, "attribution_pool_unverified")
			require.Equal(t, row.RevenueUSD, row.PairedRevenueUSD)
			require.Equal(t, ptrFloat(0.1), row.USDPerWeeklyPoint)
		})
	}
}

func TestDeviMonWeeklyExpiryJitterIsNotAReset(t *testing.T) {
	start := int64(1796594626)
	end := start + 3600
	reading := deviMonSettlementObservation{Key: "a", DevinCredential: "a", ObservedAtUS: start * 1e6, PlanType: "pro",
		UsedPercent: ptrFloat(100), WindowEnd: end + 290000, CreditBalance: "100"}
	closing := reading
	closing.ObservedAtUS, closing.WindowEnd = (end-1)*1e6, reading.WindowEnd+1
	row := model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(1), PoolMatched: true}
	settleDeviMonUsage(&row, []deviMonSettlementObservation{reading}, []deviMonSettlementAccount{{Closing: closing}})
	require.Equal(t, ptrFloat(0), row.WeeklyUsedPoints)
	require.NotContains(t, row.Issues, "weekly_card_reset")
	require.NotContains(t, row.Issues, "weekly_window_rolled_over")
	require.NotContains(t, row.Issues, "weekly_coverage_incomplete")
}

func TestDeviMonSettlementSummaryWeightsOnlyMatchingSamples(t *testing.T) {
	now := int64(1796691600)
	row := func(fromHours, toHours int64, revenue, weekly, credit *float64) model.DeviMonSettlement {
		start := now - fromHours*3600
		return model.DeviMonSettlement{StartAt: &start, EndAt: now - toHours*3600,
			RevenueUSD: revenue, PairedRevenueUSD: revenue, CreditRevenueUSD: revenue, WeeklyUsedPoints: weekly, CreditUsed: credit, Status: "complete"}
	}
	older := row(72, 48, ptrFloat(30), ptrFloat(30), ptrFloat(0))
	older.WeeklyPriceSource, older.USDPerWeeklyPoint = deviMonChannelObservedPrice, ptrFloat(1)
	older.WeeklyEstimate = &model.DeviMonEstimateSample{RevenueUSD: 30, Used: 30}
	cross := row(25, 23, ptrFloat(2), nil, nil)
	cross.Status = "partial"
	first := row(23, 22, ptrFloat(3), ptrFloat(10), ptrFloat(0))
	first.WeeklyPriceSource, first.USDPerWeeklyPoint = deviMonChannelObservedPrice, ptrFloat(0.3)
	first.WeeklyEstimate = &model.DeviMonEstimateSample{RevenueUSD: 3, Used: 10}
	second := row(22, 21, ptrFloat(5), ptrFloat(30), ptrFloat(0))
	second.WeeklyPriceSource, second.USDPerWeeklyPoint = deviMonChannelObservedPrice, ptrFloat(5.0/30)
	second.WeeklyEstimate = &model.DeviMonEstimateSample{RevenueUSD: 5, Used: 30}
	credits := row(21, 20, ptrFloat(4), ptrFloat(0), ptrFloat(20))
	credits.CreditPriceSource, credits.CreditUSDPerUnit = deviMonChannelObservedPrice, ptrFloat(0.2)
	credits.CreditEstimate = &model.DeviMonEstimateSample{RevenueUSD: 4, Used: 20}
	latest := row(20, 19, ptrFloat(10), ptrFloat(2), ptrFloat(1))
	latest.WeeklyPriceSource, latest.USDPerWeeklyPoint = deviMonChannelObservedPrice, ptrFloat(5)
	latest.WeeklyEstimate = &model.DeviMonEstimateSample{RevenueUSD: 10, Used: 2}
	latest.WeeklyRemainingPoints, latest.CreditRemaining, latest.PoolMatched = ptrFloat(250), ptrFloat(300), true
	latest.BalanceObservedAt = latest.EndAt - 30
	rows := []model.DeviMonSettlement{older, cross, first, second, credits, latest}
	day := summarizeDeviMonSettlements("24h", now-24*3600, now, &latest, rows)
	require.Equal(t, 22.0, *day.RevenueUSD)
	require.Equal(t, 42.0, *day.WeeklyUsedPoints)
	require.Equal(t, 21.0, *day.CreditUsed)
	// (3 + 5 + 10) / (10 + 30 + 2)
	require.InDelta(t, 18.0/42, *day.USDPerWeeklyPoint, 1e-9)
	require.InDelta(t, 250*(18.0/42), *day.WeeklyCapacityUSD, 1e-9)
	// Pure Credit interval only: 4 / 20
	require.Equal(t, ptrFloat(4), day.CreditSampleRevenueUSD)
	require.Equal(t, ptrFloat(20), day.CreditSampleUsed)
	require.Equal(t, 0.2, *day.CreditUSDPerUnit)
	require.InDelta(t, 300*0.2, *day.CreditCapacityUSD, 1e-9)
	require.Equal(t, 5, day.IntervalCount)
	require.Equal(t, 4, day.ValuatableIntervalCount)
	require.Equal(t, 3, day.WeeklySampleCount)
	require.Equal(t, 1, day.CreditSampleCount)
	require.Equal(t, first.EndAt-3600, *day.RevenueCoverageStartAt)
	require.Equal(t, latest.EndAt, *day.RevenueCoverageEndAt)
	require.EqualValues(t, 4*3600, day.RevenueCoveredSeconds)
	require.Contains(t, day.Issues, "window_start_clipped")
	week := summarizeDeviMonSettlements("7d", now-7*24*3600, now, &latest, rows)
	require.Equal(t, 54.0, *week.RevenueUSD)
	require.Equal(t, 72.0, *week.WeeklyUsedPoints)
	// (30 + 3 + 5 + 10) / (30 + 10 + 30 + 2)
	require.InDelta(t, 48.0/72, *week.USDPerWeeklyPoint, 1e-9)
	require.InDelta(t, 250*(48.0/72), *week.WeeklyCapacityUSD, 1e-9)
	require.Equal(t, day.BalanceObservedAt, week.BalanceObservedAt)
	require.Equal(t, ptrFloat(4), week.CreditSampleRevenueUSD)
	require.Equal(t, ptrFloat(20), week.CreditSampleUsed)
	require.Equal(t, 0.2, *week.CreditUSDPerUnit)
	require.InDelta(t, 300*0.2, *week.CreditCapacityUSD, 1e-9)
	require.Len(t, day.Trend, 5)
	require.Equal(t, cross.EndAt, day.Trend[0].EndAt)
	require.Nil(t, day.Trend[0].USDPerWeeklyPoint)
	require.Equal(t, latest.EndAt, day.Trend[4].EndAt)

	// Missing CreditRevenueUSD on a non-credit row no longer wipes out the credit estimate.
	rows[2].CreditRevenueUSD = nil
	incomplete := summarizeDeviMonSettlements("24h", now-24*3600, now, &latest, rows)
	require.Equal(t, day.RevenueUSD, incomplete.RevenueUSD)
	require.Equal(t, day.CreditUsed, incomplete.CreditUsed)
	require.Equal(t, day.CreditUSDPerUnit, incomplete.CreditUSDPerUnit)
	require.Equal(t, day.CreditSampleRevenueUSD, incomplete.CreditSampleRevenueUSD)
	require.Equal(t, day.USDPerWeeklyPoint, incomplete.USDPerWeeklyPoint)

	// An interval whose accounts were all skipped due to rollover keeps its
	// revenue in the weekly numerator without adding points.
	rolloverOnly := row(19, 18, ptrFloat(6), nil, nil)
	rolloverOnly.Issues = []string{"weekly_window_rolled_over"}
	withRollover := summarizeDeviMonSettlements("24h", now-24*3600, now, &latest, append(rows, rolloverOnly))
	require.InDelta(t, 24.0/42, *withRollover.USDPerWeeklyPoint, 1e-9)
}

func TestDeviMonBalanceExpiresWhenScheduledCollectionIsMissing(t *testing.T) {
	truncate(t)
	ctx := t.Context()
	settings := operation_setting.GetDeviMonSettings()
	t.Cleanup(func() { require.NoError(t, operation_setting.SetDeviMonSettings(settings)) })
	require.NoError(t, operation_setting.SetDeviMonSettings(operation_setting.DeviMonSettings{IntervalMinutes: 60}))
	end := time.Date(2026, 12, 7, 10, 2, 0, 0, time.UTC)
	start := end.Add(-time.Hour).Unix()
	row := model.DeviMonSettlement{TaskID: "balance-freshness", StartAt: &start, EndAt: end.Unix(), Status: "complete",
		Issues:      []string{model.DeviMonGPTRevenueScope},
		PoolMatched: true, BalanceObservedAt: end.Unix(), WeeklyRemainingPoints: ptrFloat(55), Observations: []byte(`[{"key":"a","devin_credential":"a","full_pool":true}]`),
		WeeklyUsedPoints: ptrFloat(5), USDPerWeeklyPoint: ptrFloat(1), WeeklyPriceSource: deviMonChannelObservedPrice, RevenueUSD: ptrFloat(5), PairedRevenueUSD: ptrFloat(5),
		WeeklyEstimate: &model.DeviMonEstimateSample{RevenueUSD: 5, Used: 5}}
	require.NoError(t, model.DB.Create(&row).Error)
	fresh, err := GetDeviMonSettlementSummary(ctx, DeviMonSettlementWindow{Window: "24h"}, end.Add(30*time.Minute))
	require.NoError(t, err)
	require.Equal(t, 55.0, *fresh.WeeklyCapacityUSD)
	require.NoError(t, model.DB.Create(&model.SystemTask{TaskID: "next-scheduled", Type: model.SystemTaskTypeDevinMonitor,
		Status: model.SystemTaskStatusRunning, LockedBy: "runner", UpdatedAt: end.Truncate(time.Hour).Add(time.Hour).Unix(), Payload: "{\"auto_reset\":true}"}).Error)
	later := end.Add(70 * time.Minute)
	require.NoError(t, model.DB.Create(&model.SystemTaskLock{Type: model.SystemTaskTypeDevinMonitor, TaskID: "next-scheduled",
		LockedBy: "runner", LockedUntil: later.Unix() + 10}).Error)
	stillRunning, err := GetDeviMonSettlementSummary(ctx, DeviMonSettlementWindow{Window: "24h"}, later)
	require.NoError(t, err)
	require.Equal(t, 55.0, *stillRunning.WeeklyCapacityUSD)
	expired, err := GetDeviMonSettlementSummary(ctx, DeviMonSettlementWindow{Window: "24h"}, later.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, fresh.BalanceObservedAt, expired.BalanceObservedAt)
	require.Equal(t, fresh.WeeklyRemainingPoints, expired.WeeklyRemainingPoints)
	require.Nil(t, expired.WeeklyCapacityUSD)
	require.Contains(t, expired.Issues, "balance_stale")
	require.Equal(t, fresh.Trend, expired.Trend)
}

func TestDeviMonProjectsLegacyRevenueAsGPTWithoutOverwritingHistory(t *testing.T) {
	end := time.Now().Truncate(time.Hour)
	start := end.Add(-time.Hour).Unix()
	gptCharge := model.Log{ChannelId: model.DeviMonRevenueChannel, Type: model.LogTypeConsume, ModelName: "GPT-6-legacy", CreatedAt: start + 120, Quota: 2000000}
	gptRefund := model.Log{ChannelId: model.DeviMonRevenueChannel, Type: model.LogTypeRefund, ModelName: "gpt-6-legacy", CreatedAt: start + 120, Quota: 500000}
	sweCharge := model.Log{ChannelId: model.DeviMonRevenueChannel, Type: model.LogTypeConsume, ModelName: "swe-2-flash", CreatedAt: start + 180, Quota: 3500000}
	for _, tc := range []struct {
		name           string
		logs           []model.Log
		quota, charges int64
		gptRevenue     *float64
	}{
		{name: "mixed ledger retained", logs: []model.Log{gptCharge, gptRefund, sweCharge}, quota: 5000000, charges: 2, gptRevenue: ptrFloat(3)},
		{name: "only non-GPT charges in complete ledger", logs: []model.Log{sweCharge}, quota: 3500000, charges: 1, gptRevenue: ptrFloat(0)},
		{name: "GPT logs purged from mixed ledger", logs: []model.Log{sweCharge}, quota: 5000000, charges: 2},
		{name: "all legacy logs purged", quota: 5000000, charges: 2},
		{name: "matching net despite missing charge", logs: []model.Log{sweCharge}, quota: 3500000, charges: 2},
		{name: "same charge count but missing refund", logs: []model.Log{gptCharge, sweCharge}, quota: 5000000, charges: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			if len(tc.logs) > 0 {
				require.NoError(t, model.LOG_DB.Create(&tc.logs).Error)
			}
			stored := float64(tc.quota) / 500000
			require.NoError(t, model.DB.Create(&model.DeviMonSettlement{TaskID: "legacy-receipt-history", StartAt: &start, EndAt: end.Unix(),
				Status: "complete", RevenueUSD: &stored, RevenueQuota: &tc.quota, RevenueChargeEntries: &tc.charges, QuotaPerUSD: ptrFloat(500000),
				PairedRevenueUSD: ptrFloat(7), WeeklyUsedPoints: ptrFloat(5), CreditUsed: ptrFloat(4),
				USDPerWeeklyPoint: ptrFloat(1.4), WeeklyPriceSource: deviMonChannelObservedPrice, ReceiptScope: "legacy"}).Error)
			rows, _, err := model.ListDeviMonSettlements(t.Context(), 0, 1)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, tc.gptRevenue, rows[0].RevenueUSD)
			require.Nil(t, rows[0].PairedRevenueUSD)
			require.Nil(t, rows[0].USDPerWeeklyPoint)
			summary, err := GetDeviMonSettlementSummary(t.Context(), DeviMonSettlementWindow{Window: "24h"}, end.Add(time.Minute))
			require.NoError(t, err)
			require.Equal(t, tc.gptRevenue, summary.RevenueUSD)
			require.Equal(t, ptrFloat(5), summary.WeeklyUsedPoints)
			require.Equal(t, ptrFloat(4), summary.CreditUsed)
			require.Nil(t, summary.USDPerWeeklyPoint)
			if tc.gptRevenue == nil {
				require.Nil(t, rows[0].RevenueQuota)
				require.Nil(t, rows[0].CreditUSDPerUnit)
				require.Nil(t, summary.CreditUSDPerUnit)
				require.Zero(t, summary.ValuatableIntervalCount)
			} else {
				// Legacy row has WeeklyUsedPoints=5, so it is a mixed interval
				// and must not produce a Credit-only unit price.
				require.Nil(t, rows[0].CreditUSDPerUnit)
				require.Nil(t, summary.CreditUSDPerUnit)
				require.Zero(t, summary.ValuatableIntervalCount)
			}
			var storedRevenue float64
			require.NoError(t, model.DB.Model(&model.DeviMonSettlement{}).Where("task_id = ?", "legacy-receipt-history").Pluck("revenue_usd", &storedRevenue).Error)
			require.Equal(t, stored, storedRevenue)
		})
	}
}

func TestDeviMonInitialMissingCollectionCountsWithoutInventingAnInterval(t *testing.T) {
	row := model.DeviMonSettlement{EndAt: 1796691600, Issues: []string{}}
	settleDeviMonUsage(&row, nil, nil)
	require.Equal(t, "unavailable", row.Status)
	require.Nil(t, row.StartAt)
	summary := summarizeDeviMonSettlements("24h", row.EndAt-3600, row.EndAt, &row, []model.DeviMonSettlement{row})
	require.Equal(t, 1, summary.IntervalCount)
	require.Zero(t, summary.ValuatableIntervalCount)
	require.Zero(t, summary.RevenueIntervalCount)
	require.Nil(t, summary.RevenueUSD)
	require.Nil(t, summary.WeeklyUsedPoints)
	require.Contains(t, summary.Issues, "collection_no_readings")
}

type deviMonSettlementTransport func(*http.Request) (*http.Response, error)

func (transport deviMonSettlementTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestDeviMonScheduledSettlementKeepsMissingRoundsAndFencesRetries(t *testing.T) {
	synctest.Test(t, testDeviMonScheduledSettlementTimeline)
}

func TestDeviMonManualCardBoundariesSurviveUntilScheduledSettlement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		truncate(t)
		ctx := t.Context()
		h := deviMonTask{}
		withSystemTaskRegistry(t, h)
		settings, local := operation_setting.GetDeviMonSettings(), time.Local
		t.Cleanup(func() { time.Local = local; require.NoError(t, operation_setting.SetDeviMonSettings(settings)) })
		time.Local = time.UTC
		require.NoError(t, operation_setting.SetDeviMonSettings(operation_setting.DeviMonSettings{IntervalMinutes: 60}))
		t.Cleanup(deviMonReplaceBase(t, "http://card-observation.test"))
		// An account without a Devin credential cannot be measured at all, so
		// the Devin inventory answers on its own host.
		devinBase := deviMonDevinBase
		deviMonDevinBase = "http://devin-card-observation.test"
		t.Cleanup(func() { deviMonDevinBase = devinBase })
		originalTransport := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = originalTransport })
		day := time.Now().UTC().Truncate(24 * time.Hour)
		windowEnd := day.Add(36 * time.Hour).Unix()
		used, cards := 90, 0
		const email = "card@example.test"
		http.DefaultTransport = deviMonSettlementTransport(func(req *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			if req.URL.Path == "/v0/management/auth-files" {
				if req.URL.Hostname() == "devin-card-observation.test" {
					_, _ = fmt.Fprint(w, `{"files":[{"provider":"devin","email":"card@example.test","name":"devin.json","auth_index":"devin-idx"}]}`)
					return w.Result(), nil
				}
				_, _ = fmt.Fprint(w, `{"files":[{"provider":"codex","email":"card@example.test","auth_index":"codex-idx","id_token":{"chatgpt_account_id":"codex-account"}}]}`)
				return w.Result(), nil
			}
			var call struct{ URL string }
			if err := common.DecodeJson(req.Body, &call); err != nil {
				return nil, err
			}
			body := "{}"
			switch call.URL {
			case deviMonUsageURL:
				body = fmt.Sprintf(`{"account_id":"codex-account","plan_type":"pro","rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":%d,"reset_at":%d}},"credits":{"balance":"30"}}`, used, windowEnd)
			case deviMonCardsURL:
				body = fmt.Sprintf(`{"credits":[{"id":"fixture-card-%d","status":"available","expires_at":%q}]}`, cards, day.Add(48*time.Hour).Format(time.RFC3339))
			case deviMonCardsURL + "/consume":
				cards++
				used = 0
				windowEnd += deviMonWeeklySeconds
				time.Sleep(time.Millisecond)
				body = `{"code":"reset"}`
			}
			_, _ = fmt.Fprintf(w, `{"status_code":200,"body":%q}`, body)
			return w.Result(), nil
		})
		at := func(hour, minute int) {
			t.Helper()
			time.Sleep(time.Until(day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)))
		}
		collect := func(hour int) *model.DeviMonSettlement {
			t.Helper()
			at(hour, 0)
			runSystemTaskScheduler(time.Now().Unix())
			pending, err := model.GetActiveSystemTask(h.Type())
			require.NoError(t, err)
			require.NotNil(t, pending)
			claimed, ok, err := model.ClaimSystemTask(pending.ID, pending.Type, "fixture", time.Now().Unix()+60)
			require.NoError(t, err)
			require.True(t, ok)
			h.Run(ctx, claimed, "fixture")
			row, err := model.GetLatestDeviMonSettlement(ctx)
			require.NoError(t, err)
			require.Equal(t, pending.TaskID, row.TaskID)
			return row
		}
		card := func(hour, minute int) {
			t.Helper()
			at(hour, minute)
			used = 100
			require.NoError(t, RefreshDeviMonAccount(ctx, email))
			state, err := GetDeviMonState()
			require.NoError(t, err)
			require.NotNil(t, state.Snapshot.Accounts[0].ResetOffer)
			offer := state.Snapshot.Accounts[0].ResetOffer.ID
			updated, err := ConfirmDeviMonAccountReset(ctx, email, offer)
			require.NoError(t, err)
			require.Equal(t, deviMonResetApplied, updated.ResetOutcome)
			require.Equal(t, 0.0, *updated.UsedPercent)
			_, err = ConfirmDeviMonAccountReset(ctx, email, offer)
			require.ErrorIs(t, err, ErrDeviMonResetOfferChanged)
		}
		baseline := collect(10)
		state, err := GetDeviMonState()
		require.NoError(t, err)
		saveDeviMonTestPolicy(t, email, state.Snapshot.Accounts[0].ResetKey, model.DeviMonUseCardOnExhaustion, nil)
		card(10, 20)
		used = 10
		first := collect(11)
		require.Equal(t, baseline.EndAt, *first.StartAt)
		require.Nil(t, first.WeeklyUsedPoints)
		require.Zero(t, first.WeeklyComparableAccounts)
		require.Contains(t, first.Issues, "weekly_card_reset")
		require.Nil(t, first.USDPerWeeklyPoint)
		card(11, 15)
		card(11, 35)
		used = 10
		second := collect(12)
		require.Equal(t, first.EndAt, *second.StartAt)
		require.Nil(t, second.WeeklyUsedPoints)
		require.Zero(t, second.WeeklyComparableAccounts)
		require.Contains(t, second.Issues, "weekly_card_reset")
		_, total, err := model.ListDeviMonSettlements(ctx, 0, 10)
		require.NoError(t, err)
		require.EqualValues(t, 3, total)
		require.Equal(t, 3, cards)
		t.Logf("one manual reset skipped; two manual resets skipped; three scheduled rows")
	})
}

func TestDeviMonManualCardLeavesAnUnverifiedGapAndDoesNotRepeatAlreadyObservedUsage(t *testing.T) {
	const firstWindow, newWindow = 2000, 3000
	prior := deviMonSettlementObservation{ObservedAtUS: 1000 * 1e6, WindowEnd: firstWindow, UsedPercent: ptrFloat(90)}
	next := deviMonSettlementObservation{ObservedAtUS: 1300 * 1e6, WindowEnd: newWindow, UsedPercent: ptrFloat(5)}
	card := model.DeviMonCardObservation{AttemptedAtUS: 1102 * 1e6, BeforeObservedAtUS: 1100 * 1e6,
		BeforeWindowEnd: firstWindow, BeforeUsedPercent: ptrFloat(100)}
	usage := deviMonWeeklyWithManualCards(prior, next, 1102, []model.DeviMonCardObservation{card}, true)
	require.False(t, usage.complete)
	require.True(t, usage.cardReset)
	prior.ObservedAtUS, prior.WindowEnd, prior.UsedPercent = 1110*1e6, newWindow, ptrFloat(2)
	card.AfterObservedAtUS, card.AfterWindowEnd, card.AfterUsedPercent = 1120*1e6, newWindow, ptrFloat(3)
	usage = deviMonWeeklyWithManualCards(prior, next, 1102, []model.DeviMonCardObservation{card}, true)
	require.Equal(t, 3.0, usage.points)
	require.True(t, usage.complete)
	require.False(t, usage.cardReset)
}

func TestDeviMonSettlementUsesOnlyComparableIntervalRevenue(t *testing.T) {
	for _, tc := range []struct {
		name, issue, reset               string
		outside                          time.Duration
		refund, creditOnly, mixed, topUp bool
		oldBaseline, unpaired, otherPool bool
		unconfirmed, zeroCharge          bool
		wantQuota                        int64
	}{
		{name: "weekly only", wantQuota: 500000},
		{name: "confirmed rollover counts remaining and new usage", reset: "rollover", wantQuota: 500000},
		{name: "confirmed card counts remaining and new usage", reset: "card", wantQuota: 500000},
		{name: "unknown card outcome", reset: "unknown card", issue: "weekly_coverage_incomplete", wantQuota: 500000},
		{name: "credit top-up during rollover", reset: "rollover", topUp: true, issue: "credit_balance_increased", wantQuota: 500000},
		{name: "mixed resources during rollover", reset: "rollover", mixed: true, issue: "weekly_window_rolled_over", wantQuota: 500000},
		{name: "credit-only spend with rollover", reset: "rollover", creditOnly: true, issue: "weekly_window_rolled_over", wantQuota: 500000},
		// A bill before the interval belongs to the previous settlement. Both
		// the quota writer and the coverage check scan from start_at, so it is
		// excluded on both sides instead of voiding this interval's price.
		{name: "rollover with a bill from the previous interval", reset: "rollover", outside: time.Minute, wantQuota: 500000},
		{name: "credit only", creditOnly: true, wantQuota: 500000},
		{name: "both resources", mixed: true, issue: "mixed_resource_use", wantQuota: 500000},
		{name: "unverified pool inventory", mixed: true, unpaired: true, issue: "attribution_pool_unverified", wantQuota: 500000},
		{name: "channel points elsewhere", otherPool: true, issue: "attribution_pool_unverified", wantQuota: 500000},
		{name: "legacy baseline lacks full pool evidence", oldBaseline: true, issue: "attribution_pool_unverified", wantQuota: 500000},
		{name: "bill before the interval belongs to the previous interval", outside: time.Minute, wantQuota: 500000},
		// A bill after the closing reading is still inside the settlement
		// interval, and the revenue quota already counts it. The observations
		// bound when the accounts were seen, not when billing stops.
		{name: "bill after the closing reading still belongs to the interval", outside: time.Hour + time.Minute, wantQuota: 1000000},
		{name: "refund reduces net revenue without comparable usage", refund: true, wantQuota: 250000},
		{name: "refund reduces credit revenue", refund: true, creditOnly: true, wantQuota: 250000},
		{name: "confirmed zero credit revenue", creditOnly: true, zeroCharge: true},
		{name: "unconfirmed debit leaves credit revenue unknown", mixed: true, unconfirmed: true, issue: deviMonIncompleteAttribution, wantQuota: 500000},
		{name: "unconfirmed zero debit stays unknown", creditOnly: true, zeroCharge: true, unconfirmed: true, issue: deviMonIncompleteAttribution},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			ctx := t.Context()
			base := time.Now().Add(-3 * time.Hour).Truncate(time.Hour)
			previousEnd := base.Add(2 * time.Minute).Unix()
			currentEnd := base.Add(time.Hour + 2*time.Minute).Unix()
			prior := deviMonSettlementObservation{Key: "account", DevinCredential: "paired", FullPool: !tc.oldBaseline, PlanType: "pro",
				ObservedAtUS: base.UnixMicro(), UsedPercent: ptrFloat(10), WindowEnd: base.Add(24 * time.Hour).Unix(), CreditBalance: "30"}
			closing := prior
			closing.ObservedAtUS, closing.UsedPercent = base.Add(time.Hour).UnixMicro(), ptrFloat(12)
			wantWeekly := ptrFloat(4)
			if tc.creditOnly || tc.mixed {
				closing.CreditBalance = "26"
			}
			if tc.topUp {
				closing.CreditBalance = "40"
			}
			if tc.creditOnly {
				closing.UsedPercent = prior.UsedPercent
				wantWeekly = ptrFloat(0)
			}
			var account deviMonSettlementAccount
			if tc.reset != "" {
				prior.UsedPercent, closing.UsedPercent = ptrFloat(80), ptrFloat(10)
				wantWeekly = nil
				resetAt := base.Add(25 * time.Minute)
				closing.WindowEnd = resetAt.Unix() + deviMonWeeklySeconds
				if tc.reset == "rollover" {
					prior.WindowEnd = resetAt.Unix()
					if tc.creditOnly {
						prior.UsedPercent, closing.UsedPercent = ptrFloat(100), ptrFloat(0)
					}
				} else {
					before := prior
					before.ObservedAtUS = resetAt.Add(-time.Second).UnixMicro()
					account.BeforeReset, account.CardApplied = &before, tc.reset == "card"
				}
			}
			if tc.topUp {
				// A topped-up account cannot report what it spent, so it is
				// skipped whole instead of cancelling the other accounts.
				wantWeekly = nil
			}
			account.Closing = closing
			observations, err := common.Marshal([]deviMonSettlementObservation{prior})
			require.NoError(t, err)
			require.NoError(t, model.DB.Create(&model.DeviMonSettlement{TaskID: "observation-baseline", EndAt: previousEnd,
				BalanceObservedAt: base.Unix(), Status: "baseline", Observations: observations, PoolMatched: true, ConsumeLogEnabled: true,
				QuotaPerUSD: ptrFloat(common.QuotaPerUnit)}).Error)
			target := deviMonDevinBase
			if tc.otherPool {
				target = "http://other-pool.test"
			}
			require.NoError(t, model.DB.Create(&model.Channel{Id: model.DeviMonRevenueChannel, BaseURL: &target}).Error)
			logs := []model.Log{
				{ChannelId: model.DeviMonRevenueChannel, Type: model.LogTypeConsume, ModelName: "gpt-6-fixture", Quota: 500000, CreatedAt: base.Add(30 * time.Minute).Unix()},
				{ChannelId: model.DeviMonRevenueChannel, Type: model.LogTypeConsume, ModelName: "gpt-6-fixture", CreatedAt: base.Add(35 * time.Minute).Unix()},
			}
			if tc.zeroCharge {
				logs[0].Quota = 0
			}
			if tc.unconfirmed {
				other := model.NewLogOther()
				other.SetAdmin("cpa_devin_settlement_unconfirmed", true)
				logs[0].Other = other.JSONString()
			}
			if tc.outside != 0 {
				logs = append(logs, model.Log{ChannelId: model.DeviMonRevenueChannel, Type: model.LogTypeConsume, ModelName: "gpt-6-fixture", Quota: 500000, CreatedAt: base.Add(tc.outside).Unix()})
			}
			if tc.refund {
				logs = append(logs, model.Log{ChannelId: model.DeviMonRevenueChannel, Type: model.LogTypeRefund, ModelName: "gpt-6-fixture", Quota: 250000, CreatedAt: base.Add(40 * time.Minute).Unix()})
			}
			require.NoError(t, model.LOG_DB.Create(&logs).Error)
			task, err := model.CreateSystemTask(model.SystemTaskTypeDevinMonitor, (deviMonTask{}).NewPayload(), nil)
			require.NoError(t, err)
			claimed, ok, err := model.ClaimSystemTask(task.ID, task.Type, "fixture", time.Now().Unix()+60)
			require.NoError(t, err)
			require.True(t, ok)
			snapshot := &DeviMonSnapshot{CollectedAt: currentEnd, settlementPoolComplete: !tc.unpaired,
				settlementAccounts: []deviMonSettlementAccount{account}}
			require.NoError(t, finishScheduledDeviMon(ctx, claimed, "fixture", snapshot, nil, currentEnd))
			row, err := model.GetLatestDeviMonSettlement(ctx)
			require.NoError(t, err)
			require.Equal(t, wantWeekly, row.WeeklyUsedPoints)
			require.Equal(t, &tc.wantQuota, row.RevenueQuota)
			require.Equal(t, ptrFloat(float64(tc.wantQuota)/common.QuotaPerUnit), row.RevenueUSD)
			if tc.creditOnly && tc.reset == "" && !tc.unconfirmed {
				require.Equal(t, ptrFloat(4), row.CreditUsed)
				require.Equal(t, &model.DeviMonEstimateSample{RevenueUSD: *row.RevenueUSD, Used: 4}, row.CreditEstimate)
				require.Equal(t, ptrFloat(*row.RevenueUSD/4), row.CreditUSDPerUnit)
			} else {
				require.Nil(t, row.CreditEstimate)
				require.Nil(t, row.CreditUSDPerUnit)
			}
			if tc.issue != "" && !(tc.mixed && tc.issue == "mixed_resource_use" && tc.reset == "" && !tc.unconfirmed) {
				require.Contains(t, row.Issues, tc.issue)
				require.Nil(t, row.PairedRevenueUSD)
				require.Nil(t, row.USDPerWeeklyPoint)
				if tc.unconfirmed {
					deleted, err := model.DeleteOldLogBatch(ctx, logs[0].CreatedAt+1, 100)
					require.NoError(t, err)
					require.EqualValues(t, 1, deleted)
					history, _, err := model.ListDeviMonSettlements(ctx, 0, 1)
					require.NoError(t, err)
					require.Len(t, history, 1)
					require.Equal(t, row.RevenueUSD, history[0].RevenueUSD)
					require.Contains(t, history[0].Issues, deviMonIncompleteAttribution)
					require.Nil(t, history[0].CreditUSDPerUnit)
					require.Nil(t, history[0].CreditEstimate)
					summary, err := GetDeviMonSettlementSummary(ctx, DeviMonSettlementWindow{Window: "24h"}, time.Now())
					require.NoError(t, err)
					require.Equal(t, row.RevenueUSD, summary.RevenueUSD)
					require.Equal(t, row.CreditUsed, summary.CreditUsed)
					require.Contains(t, summary.Issues, deviMonIncompleteAttribution)
					require.Nil(t, summary.CreditUSDPerUnit)
				}
				return
			}
			if tc.creditOnly || tc.reset != "" {
				require.Nil(t, row.PairedRevenueUSD)
				require.Nil(t, row.USDPerWeeklyPoint)
			} else {
				require.Equal(t, row.RevenueUSD, row.PairedRevenueUSD)
				require.Equal(t, &model.DeviMonEstimateSample{RevenueUSD: *row.RevenueUSD, Used: *wantWeekly}, row.WeeklyEstimate)
				require.Equal(t, ptrFloat(*row.RevenueUSD / *wantWeekly), row.USDPerWeeklyPoint)
				require.Nil(t, row.CreditUSDPerUnit)
			}
		})
	}
}

func testDeviMonScheduledSettlementTimeline(t *testing.T) {
	truncate(t)
	ctx := t.Context()
	handler := deviMonTask{}
	withSystemTaskRegistry(t, handler)
	settings := operation_setting.GetDeviMonSettings()
	t.Cleanup(func() { require.NoError(t, operation_setting.SetDeviMonSettings(settings)) })
	require.NoError(t, operation_setting.SetDeviMonSettings(operation_setting.DeviMonSettings{IntervalMinutes: 60}))
	local := time.Local
	t.Cleanup(func() { time.Local = local })
	time.Local = time.UTC
	used := 10
	probeFailure, inventoryFailure := false, false
	diskFallbackEntry, partialInventory := false, false
	onlyDevinIndex := "devin-only-idx"
	windowEnd := time.Now().Add(36 * time.Hour).Unix()
	codex := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/management/auth-files":
			if inventoryFailure {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = fmt.Fprint(w, `{"files":[{"provider":"codex","email":"paired@example.test","auth_index":"codex-idx","id_token":{"chatgpt_account_id":"codex-account"}}`)
			if diskFallbackEntry {
				_, _ = fmt.Fprint(w, `,{"type":"codex","name":"disk-only.json","email":"devin-only@example.test"}`)
			}
			if partialInventory {
				_, _ = fmt.Fprint(w, `],"page":1,"total":2,"has_more":true}`)
			} else {
				_, _ = fmt.Fprint(w, `]}`)
			}
		case "/v0/management/api-call":
			var call struct{ URL string }
			if common.DecodeJson(r.Body, &call) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body := "{}"
			if call.URL == deviMonUsageURL {
				if probeFailure {
					_, _ = fmt.Fprint(w, `{"status_code":503,"body":"{}"}`)
					return
				}
				body = fmt.Sprintf(`{"account_id":"codex-account","plan_type":"pro","rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":%d,"reset_at":%d}},"credits":{"balance":"30"}}`, used, windowEnd)
			}
			_, _ = fmt.Fprintf(w, `{"status_code":200,"body":%q}`, body)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	devin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v0/management/auth-files" {
			_, _ = fmt.Fprintf(w, `{"files":[{"provider":"devin","email":"paired@example.test","name":"devin.json","auth_index":"devin-idx"},{"provider":"devin","email":"devin-only@example.test","name":"devin-only.json","auth_index":%q}]}`, onlyDevinIndex)
			return
		}
		if r.URL.Path == "/v8/management/credentials/refresh" {
			_, _ = fmt.Fprintf(w, `{"ok":true,"auth":{"provider":"devin","email":"paired@example.test","name":"devin.json","auth_index":"devin-idx","quota":{"observed_at":%q,"signals":{"weekly_quota_remaining_percent":"80%%"}}}}`, time.Now().UTC().Format(time.RFC3339Nano))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	t.Cleanup(deviMonReplaceBase(t, "http://codex.test"))
	deviMonDevinBase = "http://devin.test"
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	http.DefaultTransport = deviMonSettlementTransport(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch r.URL.Hostname() {
		case "codex.test":
			codex.ServeHTTP(w, r)
		case "devin.test":
			devin.ServeHTTP(w, r)
		default:
			return nil, fmt.Errorf("unexpected request host %q", r.URL.Hostname())
		}
		return w.Result(), nil
	})
	require.NoError(t, model.DB.Create(&model.Channel{Id: model.DeviMonRevenueChannel, Name: "fixture", BaseURL: &deviMonDevinBase}).Error)

	claim := func(runner string, lease time.Duration) *model.SystemTask {
		t.Helper()
		pending, err := model.GetActiveSystemTask(handler.Type())
		require.NoError(t, err)
		require.NotNil(t, pending)
		claimed, ok, err := model.ClaimSystemTask(pending.ID, pending.Type, runner, time.Now().Add(lease).Unix())
		require.NoError(t, err)
		require.True(t, ok)
		return claimed
	}
	run := func(status model.SystemTaskStatus) *model.SystemTask {
		t.Helper()
		task := claim("fixture-runner", time.Minute)
		handler.Run(ctx, task, "fixture-runner")
		result, err := model.GetSystemTaskByTaskID(task.TaskID)
		require.NoError(t, err)
		require.Equal(t, status, result.Status, result.Error)
		return result
	}
	advance := func(at time.Time) {
		t.Helper()
		require.False(t, time.Now().After(at))
		time.Sleep(time.Until(at))
	}
	schedule := func(at time.Time) {
		advance(at)
		runSystemTaskScheduler(time.Now().Unix())
	}
	latest := func() *model.DeviMonSettlement {
		t.Helper()
		row, err := model.GetLatestDeviMonSettlement(ctx)
		require.NoError(t, err)
		require.NotNil(t, row)
		return row
	}
	charge := func(at time.Time, quota int) {
		t.Helper()
		require.NoError(t, model.LOG_DB.Create(&model.Log{ChannelId: model.DeviMonRevenueChannel, CreatedAt: at.Unix(),
			Type: model.LogTypeConsume, ModelName: "GPT-6-fixture", Quota: quota}).Error)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	one, two, three, four, five, six := day.Add(time.Hour), day.Add(2*time.Hour), day.Add(3*time.Hour), day.Add(4*time.Hour), day.Add(5*time.Hour), day.Add(6*time.Hour)
	schedule(one)
	first := run(model.SystemTaskStatusSucceeded)
	baseline := latest()
	require.Equal(t, first.TaskID, baseline.TaskID)
	require.Equal(t, "baseline", baseline.Status)
	require.Nil(t, baseline.RevenueUSD)
	require.Equal(t, 180.0, *baseline.WeeklyRemainingPoints)
	require.NotContains(t, string(baseline.Observations), "paired@example.test")

	advance(one.Add(30 * time.Minute))
	used = 20
	require.NoError(t, RefreshDeviMonAccount(ctx, "paired@example.test"))
	_, created, err := EnqueueSystemTask(handler.Type(), nil)
	require.NoError(t, err)
	require.True(t, created)
	run(model.SystemTaskStatusSucceeded)
	require.Equal(t, first.TaskID, latest().TaskID)

	charge(one, 3500000)
	charge(one, 1500000)
	used = 20
	failedWrites, keepFailing := 0, false
	callback := model.DB.Callback().Create()
	require.NoError(t, callback.Before("gorm:create").Register("test_devin_transient_settlement_write", func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "DeviMonSettlement" && (failedWrites == 0 || keepFailing) {
			failedWrites++
			_ = tx.AddError(errors.New("fixture transient settlement write failure"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, callback.Remove("test_devin_transient_settlement_write")) })
	schedule(two)
	second := run(model.SystemTaskStatusSucceeded)
	require.Equal(t, 1, failedWrites)
	valid := latest()
	require.Equal(t, second.TaskID, valid.TaskID)
	require.Equal(t, 20.0, *valid.WeeklyUsedPoints)
	require.Equal(t, 0.0, *valid.CreditUsed)
	require.Equal(t, 160.0, *valid.WeeklyRemainingPoints)
	require.Equal(t, 1, valid.EligibleAccounts)
	require.Equal(t, ptrFloat(10), valid.RevenueUSD)
	require.Equal(t, deviMonChannelObservedPrice, valid.WeeklyPriceSource)
	require.Equal(t, ptrFloat(0.5), valid.USDPerWeeklyPoint)
	state, err := GetDeviMonState()
	require.NoError(t, err)
	require.Len(t, state.Snapshot.UnpairedDevin, 1)
	require.Equal(t, "devin-only@example.test", state.Snapshot.UnpairedDevin[0].Email)

	charge(two, 1000000)
	probeFailure = true
	schedule(three)
	missingTask := run(model.SystemTaskStatusSucceeded)
	missing := latest()
	require.Equal(t, missingTask.TaskID, missing.TaskID)
	require.Equal(t, three.Unix(), missing.EndAt)
	require.Equal(t, "partial", missing.Status)
	require.Nil(t, missing.WeeklyUsedPoints)
	require.Nil(t, missing.CreditUsed)
	require.Equal(t, 1, missing.EligibleAccounts)
	require.Contains(t, missing.Issues, "collection_no_readings")
	require.EqualValues(t, 1000000, *missing.RevenueQuota)

	probeFailure = false
	advance(three.Add(30 * time.Minute))
	used = 32
	require.NoError(t, RefreshDeviMonAccount(ctx, "paired@example.test"))
	require.Equal(t, missingTask.TaskID, latest().TaskID)
	charge(three, 1500000)
	used = 45
	schedule(four)
	resumedTask := run(model.SystemTaskStatusSucceeded)
	resumed := latest()
	require.Equal(t, resumedTask.TaskID, resumed.TaskID)
	require.Equal(t, three.Unix(), *resumed.StartAt)
	require.Equal(t, four.Unix(), resumed.EndAt)
	require.Nil(t, resumed.WeeklyUsedPoints)
	require.Nil(t, resumed.CreditUsed)
	require.Nil(t, resumed.USDPerWeeklyPoint)
	require.Contains(t, resumed.Issues, "previous_collection_no_readings")
	require.NotContains(t, resumed.Issues, "account_inventory_changed_or_ambiguous")
	require.EqualValues(t, 1500000, *resumed.RevenueQuota)
	checkpoint, err := GetDeviMonSettlementSummary(ctx, DeviMonSettlementWindow{Window: "24h"}, time.Now())
	require.NoError(t, err)
	require.Equal(t, 3, checkpoint.IntervalCount)
	require.Equal(t, 1, checkpoint.ValuatableIntervalCount)
	require.Equal(t, float64(7500000)/common.QuotaPerUnit, *checkpoint.RevenueUSD)

	charge(four, 2000000)
	schedule(five)
	stale := claim("expired-runner", 10*time.Second)
	advance(five.Add(11 * time.Second))
	require.NoError(t, model.ExpireStaleSystemTaskLocks(time.Now().Unix()))
	expired, err := model.GetSystemTaskByTaskID(stale.TaskID)
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskLeaseExpiredMessage, expired.Error)
	require.Equal(t, resumedTask.TaskID, latest().TaskID)
	inventoryFailure = true
	handler.Run(ctx, stale, "expired-runner")
	require.Equal(t, resumedTask.TaskID, latest().TaskID)
	inventoryFailure = false
	retryAt := time.Unix(expired.UpdatedAt, 0).Add(deviMonInterruptedRetryDelay)
	schedule(retryAt)
	retried := run(model.SystemTaskStatusSucceeded)
	var payload deviMonTaskPayload
	require.NoError(t, retried.DecodePayload(&payload))
	require.Equal(t, stale.TaskID, payload.RetryOf)
	retriedRow := latest()
	require.Equal(t, retried.TaskID, retriedRow.TaskID)
	require.Equal(t, four.Unix(), *retriedRow.StartAt)
	require.Equal(t, retryAt.Unix(), retriedRow.EndAt)
	require.Equal(t, 0.0, *retriedRow.WeeklyUsedPoints)
	require.Equal(t, 0.0, *retriedRow.CreditUsed)
	require.EqualValues(t, 2000000, *retriedRow.RevenueQuota)

	inventoryFailure = true
	schedule(six)
	failed := run(model.SystemTaskStatusFailed)
	require.Contains(t, failed.Error, "503")
	failedRow := latest()
	require.Equal(t, failed.TaskID, failedRow.TaskID)
	require.Equal(t, "partial", failedRow.Status)
	require.Equal(t, six.Unix(), failedRow.EndAt)
	require.Equal(t, retryAt.Unix(), *failedRow.StartAt)
	require.Equal(t, 0.0, *failedRow.RevenueUSD)
	require.Nil(t, failedRow.WeeklyUsedPoints)
	require.Contains(t, failedRow.Issues, "collection_failed")
	require.Contains(t, failedRow.Issues, "collection_no_readings")
	monitor, err := GetDeviMonState()
	require.NoError(t, err)
	require.Equal(t, retryAt.Unix(), monitor.Snapshot.CollectedAt)
	summary, err := GetDeviMonSettlementSummary(ctx, DeviMonSettlementWindow{Window: "24h"}, time.Now())
	require.NoError(t, err)
	require.Equal(t, 5, summary.IntervalCount)
	require.Equal(t, 1, summary.ValuatableIntervalCount)
	require.Equal(t, float64(9500000)/common.QuotaPerUnit, *summary.RevenueUSD)
	require.Equal(t, retryAt.Unix(), *summary.BalanceObservedAt)
	require.Equal(t, 110.0, *summary.WeeklyRemainingPoints)
	require.Nil(t, summary.WeeklyCapacityUSD)
	rows, total, err := model.ListDeviMonSettlements(ctx, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 6, total)
	require.Len(t, rows, 6)
	require.Equal(t, []string{failed.TaskID, retried.TaskID, resumedTask.TaskID, missingTask.TaskID, second.TaskID, first.TaskID},
		[]string{rows[0].TaskID, rows[1].TaskID, rows[2].TaskID, rows[3].TaskID, rows[4].TaskID, rows[5].TaskID})
	t.Logf("02:00 usage=10 and revenue=$10 with one Devin-only account, 03:00 missing and billed quota=%d, 04:00 re-established observations and billed quota=%d, 05:00 retry reports zero usage, 06:00 inventory failure and zero bill, intervals=%d, valuation samples=%d",
		*missing.RevenueQuota, *resumed.RevenueQuota, summary.IntervalCount, summary.ValuatableIntervalCount)
	keepFailing, inventoryFailure = true, false
	seven := six.Add(time.Hour)
	schedule(seven)
	unwritten := claim("cannot-persist", time.Minute)
	handler.Run(ctx, unwritten, "cannot-persist")
	require.Equal(t, 4, failedWrites)
	stillRunning, err := model.GetSystemTaskByTaskID(unwritten.TaskID)
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskStatusRunning, stillRunning.Status)
	require.Equal(t, failed.TaskID, latest().TaskID)
	keepFailing = false
	advance(seven.Add(time.Minute + time.Second))
	require.NoError(t, model.ExpireStaleSystemTaskLocks(time.Now().Unix()))
	schedule(time.Now().Add(deviMonInterruptedRetryDelay))
	recovered := run(model.SystemTaskStatusSucceeded)
	require.NoError(t, recovered.DecodePayload(&payload))
	require.Equal(t, unwritten.TaskID, payload.RetryOf)
	require.Equal(t, recovered.TaskID, latest().TaskID)
	_, total, err = model.ListDeviMonSettlements(ctx, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 7, total)

	anchor := day.Add(8 * time.Hour)
	used, windowEnd = 100, anchor.Add(90*time.Minute).Unix()
	schedule(anchor)
	run(model.SystemTaskStatusSucceeded)
	schedule(anchor.Add(time.Hour))
	run(model.SystemTaskStatusSucceeded)
	sameWindow := latest()
	require.Equal(t, ptrFloat(0), sameWindow.WeeklyUsedPoints)
	require.Equal(t, 1, sameWindow.WeeklyComparableAccounts)

	windowEnd += deviMonWeeklySeconds
	schedule(anchor.Add(2 * time.Hour))
	run(model.SystemTaskStatusSucceeded)
	naturalRollover := latest()
	require.Nil(t, naturalRollover.WeeklyUsedPoints)
	require.Zero(t, naturalRollover.WeeklyComparableAccounts)
	require.Contains(t, naturalRollover.Issues, "weekly_window_rolled_over")
	require.Nil(t, naturalRollover.USDPerWeeklyPoint)

	windowEnd += 60
	schedule(anchor.Add(3 * time.Hour))
	run(model.SystemTaskStatusSucceeded)
	unverifiedRollover := latest()
	require.Nil(t, unverifiedRollover.WeeklyUsedPoints)
	require.Zero(t, unverifiedRollover.WeeklyComparableAccounts)
	require.Contains(t, unverifiedRollover.Issues, "weekly_coverage_incomplete")

	baseRead := anchor.Add(4 * time.Hour)
	used, windowEnd = 20, baseRead.Add(24*time.Hour).Unix()
	schedule(baseRead)
	run(model.SystemTaskStatusSucceeded)
	for i, tc := range []struct {
		name    string
		prepare func()
	}{
		{"changed Devin-only identity", func() { onlyDevinIndex = "replacement-idx" }},
		{"disk fallback entry", func() { diskFallbackEntry = true }},
		{"previous inventory was degraded", func() { diskFallbackEntry = false }},
		{"incomplete inventory", func() { partialInventory = true }},
	} {
		tc.prepare()
		used += 10
		charge(baseRead.Add(time.Duration(i)*time.Hour+time.Minute), 500000)
		schedule(baseRead.Add(time.Duration(i+1) * time.Hour))
		run(model.SystemTaskStatusSucceeded)
		row := latest()
		require.Equal(t, ptrFloat(20), row.WeeklyUsedPoints, tc.name)
		require.Equal(t, ptrFloat(1), row.RevenueUSD, tc.name)
		require.Nil(t, row.USDPerWeeklyPoint, tc.name)
		require.Contains(t, row.Issues, "attribution_pool_unverified", tc.name)
	}
}

// A weekly point is a share of one account's own allowance, so points from
// different tiers only add up once each account's tier weight is applied.
func TestDeviMonSettlementWeightsWeeklyPointsByTier(t *testing.T) {
	start := int64(1796601600)
	end := start + 3600
	window := end + 86400
	reading := func(key, plan string, at int64, used float64) deviMonSettlementObservation {
		return deviMonSettlementObservation{Key: key, DevinCredential: key, ObservedAtUS: at * 1e6, PlanType: plan,
			UsedPercent: &used, WindowEnd: window, CreditBalance: "20"}
	}
	previous := []deviMonSettlementObservation{
		reading("a", "pro", start-20, 10), reading("b", "prolite", start-15, 20), reading("c", "promax", start-10, 30),
	}
	closing := func(planA, planB, planC string) []deviMonSettlementAccount {
		return []deviMonSettlementAccount{
			{Closing: reading("a", planA, end-20, 15)},
			{Closing: reading("b", planB, end-15, 25)},
			{Closing: reading("c", planC, end-10, 35)},
		}
	}
	settle := func(prior []deviMonSettlementObservation, accounts []deviMonSettlementAccount) model.DeviMonSettlement {
		row := model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
		settleDeviMonUsage(&row, prior, accounts)
		return row
	}

	row := settle(previous, closing("pro", "prolite", "promax"))
	// Every account spent 5 points: 5×2 + 5×1 + 5×5.
	require.Equal(t, 40.0, *row.WeeklyUsedPoints)
	require.Equal(t, 3, row.WeeklyComparableAccounts)
	// (100-15)×2 + (100-25)×1 + (100-35)×5.
	require.Equal(t, 570.0, *row.WeeklyRemainingPoints)
	require.NotContains(t, row.Issues, "weekly_tier_unverified")
	require.Equal(t, 3, row.CreditComparableAccounts)
	require.Equal(t, "complete", row.Status)

	// The upstream tier name is not case-sensitive.
	row = settle(previous, closing(" Pro ", "ProLite", "PROMAX"))
	require.Equal(t, 40.0, *row.WeeklyUsedPoints)

	// The account left out of the weekly totals spent 0.5 of credit, which
	// the interval still settles: credit does not depend on the tier.
	spendCredit := func(accounts []deviMonSettlementAccount, index int) []deviMonSettlementAccount {
		accounts[index].Closing.CreditBalance = "19.50"
		return accounts
	}

	t.Run("an account whose tier cannot be read is left out of the weekly points only", func(t *testing.T) {
		row := settle(previous, spendCredit(closing("pro", "", "promax"), 1))
		require.Equal(t, 35.0, *row.WeeklyUsedPoints)
		require.Equal(t, 2, row.WeeklyComparableAccounts)
		require.Contains(t, row.Issues, "weekly_tier_unverified")
		require.Equal(t, ptrFloat(0.5), row.CreditUsed)
		require.Equal(t, 3, row.CreditComparableAccounts)
		require.Equal(t, "partial", row.Status)
		// The unreadable tier is excluded from the remaining subtotal while
		// the known accounts still report their subtotal and flag the gap.
		require.Equal(t, ptrFloat(495), row.WeeklyRemainingPoints)
		require.Contains(t, row.Issues, "weekly_balance_incomplete")
	})

	t.Run("an account that changed tier is left out of the weekly points only", func(t *testing.T) {
		row := settle(previous, spendCredit(closing("promax", "prolite", "promax"), 0))
		require.Equal(t, 30.0, *row.WeeklyUsedPoints)
		require.Equal(t, 2, row.WeeklyComparableAccounts)
		require.Contains(t, row.Issues, "weekly_tier_unverified")
		require.Equal(t, ptrFloat(0.5), row.CreditUsed)
		require.Equal(t, 3, row.CreditComparableAccounts)
	})

	t.Run("a baseline written before tiers were recorded is left out of the weekly points only", func(t *testing.T) {
		legacy := []deviMonSettlementObservation{
			reading("a", "", start-20, 10), previous[1], previous[2],
		}
		row := settle(legacy, spendCredit(closing("pro", "prolite", "promax"), 0))
		require.Equal(t, 30.0, *row.WeeklyUsedPoints)
		require.Equal(t, 2, row.WeeklyComparableAccounts)
		require.Contains(t, row.Issues, "weekly_tier_unverified")
		require.Equal(t, ptrFloat(0.5), row.CreditUsed)
		require.Equal(t, 3, row.CreditComparableAccounts)
	})
}

// Intervals written before weekly points were weighted by tier cannot be added
// to weighted ones, so a window that spans the change totals and prices only
// the intervals that share the latest row's basis.
func TestDeviMonSettlementSummaryKeepsWeeklyBasesApart(t *testing.T) {
	now := int64(1796691600)
	row := func(fromHours, toHours int64, basis string, revenue, weekly, price float64) model.DeviMonSettlement {
		start := now - fromHours*3600
		return model.DeviMonSettlement{StartAt: &start, EndAt: now - toHours*3600, WeeklyBasis: basis, Status: "complete",
			RevenueUSD: ptrFloat(revenue), PairedRevenueUSD: ptrFloat(revenue), WeeklyUsedPoints: ptrFloat(weekly), CreditUsed: ptrFloat(0),
			WeeklyPriceSource: deviMonChannelObservedPrice, USDPerWeeklyPoint: ptrFloat(price),
			WeeklyEstimate: &model.DeviMonEstimateSample{RevenueUSD: revenue, Used: weekly}}
	}
	legacy := row(3, 2, "", 10, 5, 2)
	weighted := row(2, 1, deviMonWeeklyBasisEquivalent, 4, 100, 0.04)
	latest := row(1, 0, deviMonWeeklyBasisEquivalent, 2, 200, 0.01)
	latest.WeeklyRemainingPoints, latest.PoolMatched = ptrFloat(1500), true
	summary := summarizeDeviMonSettlements("24h", now-24*3600, now, &latest, []model.DeviMonSettlement{legacy, weighted, latest})

	require.Equal(t, deviMonWeeklyBasisEquivalent, summary.WeeklyBasis)
	// Revenue does not depend on the weekly basis.
	require.Equal(t, 16.0, *summary.RevenueUSD)
	require.Equal(t, 300.0, *summary.WeeklyUsedPoints)
	// (4 + 2) over (100 + 200): the legacy interval prices nothing.
	require.Equal(t, 0.02, *summary.USDPerWeeklyPoint)
	require.Equal(t, 2, summary.WeeklySampleCount)
	require.Equal(t, 30.0, *summary.WeeklyCapacityUSD)
	require.Contains(t, summary.Issues, "weekly_basis_changed")
	require.Contains(t, summary.Issues, "weekly_coverage_incomplete")
	require.Len(t, summary.Trend, 3)
	require.Nil(t, summary.Trend[0].USDPerWeeklyPoint)
	require.Equal(t, ptrFloat(0.04), summary.Trend[1].USDPerWeeklyPoint)
	require.Equal(t, ptrFloat(0.01), summary.Trend[2].USDPerWeeklyPoint)
}

// A stale balance stands in for the latest row only when it was measured the
// same way: a weekly balance of another basis is not this row's allowance.
func TestDeviMonStaleBalanceOfAnotherBasisIsNotAdopted(t *testing.T) {
	truncate(t)
	ctx := t.Context()
	now := time.Now().Truncate(time.Hour)
	legacyStart := now.Add(-2 * time.Hour).Unix()
	legacy := model.DeviMonSettlement{TaskID: "legacy-balance", StartAt: &legacyStart, EndAt: now.Add(-time.Hour).Unix(), Status: "complete",
		Issues: []string{model.DeviMonGPTRevenueScope}, PoolMatched: true, BalanceObservedAt: now.Add(-time.Hour).Unix(),
		WeeklyRemainingPoints: ptrFloat(250), CreditRemaining: ptrFloat(300), WeeklyUsedPoints: ptrFloat(5),
		RevenueUSD: ptrFloat(5), PairedRevenueUSD: ptrFloat(5), USDPerWeeklyPoint: ptrFloat(1), WeeklyPriceSource: deviMonChannelObservedPrice,
		WeeklyEstimate: &model.DeviMonEstimateSample{RevenueUSD: 5, Used: 5}}
	require.NoError(t, model.DB.Create(&legacy).Error)
	latestStart := now.Add(-time.Hour).Unix()
	latest := model.DeviMonSettlement{TaskID: "latest-without-readings", StartAt: &latestStart, EndAt: now.Unix(), Status: "partial",
		Issues: []string{deviMonNoReadings}, WeeklyBasis: deviMonWeeklyBasisEquivalent}
	require.NoError(t, model.DB.Create(&latest).Error)

	summary, err := GetDeviMonSettlementSummary(ctx, DeviMonSettlementWindow{Window: "24h"}, now.Add(time.Minute))
	require.NoError(t, err)
	require.Contains(t, summary.Issues, "balance_stale")
	require.Nil(t, summary.WeeklyRemainingPoints)
	// The credit balance does not depend on the weekly basis.
	require.Equal(t, ptrFloat(300), summary.CreditRemaining)

	// The same basis is still adopted.
	require.NoError(t, model.DB.Model(&model.DeviMonSettlement{}).Where("task_id = ?", "legacy-balance").Update("weekly_basis", deviMonWeeklyBasisEquivalent).Error)
	summary, err = GetDeviMonSettlementSummary(ctx, DeviMonSettlementWindow{Window: "24h"}, now.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, ptrFloat(250), summary.WeeklyRemainingPoints)
}

func TestDeviMonBalanceSummaryBackfillsSubtotalsAndMissingCounts(t *testing.T) {
	readings := []deviMonSettlementObservation{
		{Key: "a", PlanType: "pro", UsedPercent: ptrFloat(20), CreditBalance: "50.25"},
		{Key: "b", PlanType: "", UsedPercent: ptrFloat(10), CreditBalance: ""},
		{Key: "c", PlanType: "promax", UsedPercent: ptrFloat(40), CreditBalance: "100.5"},
	}
	latest := model.DeviMonSettlement{PoolMatched: true}
	summary := DeviMonSettlementSummary{
		USDPerWeeklyPoint: ptrFloat(5),
		CreditUSDPerUnit:  ptrFloat(0.2),
	}
	applyDeviMonBalanceSummary(&summary, &latest, readings)
	require.Equal(t, 2, summary.WeeklyBalanceObservedAccounts)
	require.Equal(t, 1, summary.WeeklyBalanceMissingAccounts)
	// (100-20)*2 + (100-40)*5 = 160 + 300 = 460
	require.Equal(t, ptrFloat(460), summary.WeeklyRemainingPoints)
	require.Equal(t, ptrFloat(2300), summary.WeeklyCapacityUSD)
	require.Equal(t, 2, summary.CreditBalanceObservedAccounts)
	require.Equal(t, 1, summary.CreditBalanceMissingAccounts)
	// 50.25 + 100.5 = 150.75
	require.Equal(t, ptrFloat(150.75), summary.CreditRemaining)
	require.InDelta(t, 30.15, *summary.CreditCapacityUSD, 1e-9)
}

func TestDeviMonNewAccountStartedInIntervalCountsInitialWeeklyUsage(t *testing.T) {
	t0 := int64(1796601600)
	t1 := t0 + 3600
	existingWinEnd := t1 + 86400
	previous := []deviMonSettlementObservation{
		{Key: "old-a", DevinCredential: "c-a", FullPool: true, ObservedAtUS: t0 * 1e6, PlanType: "prolite", UsedPercent: ptrFloat(42), WindowEnd: existingWinEnd, CreditBalance: "0"},
		{Key: "old-b", DevinCredential: "c-b", FullPool: true, ObservedAtUS: t0 * 1e6, PlanType: "pro", UsedPercent: ptrFloat(1), WindowEnd: existingWinEnd, CreditBalance: "0"},
	}
	makeCurrent := func(newWinStart int64) []deviMonSettlementAccount {
		return []deviMonSettlementAccount{
			{Closing: deviMonSettlementObservation{Key: "old-a", DevinCredential: "c-a", FullPool: true, ObservedAtUS: t1 * 1e6, PlanType: "prolite", UsedPercent: ptrFloat(50), WindowEnd: existingWinEnd, CreditBalance: "0"}},
			{Closing: deviMonSettlementObservation{Key: "old-b", DevinCredential: "c-b", FullPool: true, ObservedAtUS: t1 * 1e6, PlanType: "pro", UsedPercent: ptrFloat(2), WindowEnd: existingWinEnd, CreditBalance: "0"}},
			{Closing: deviMonSettlementObservation{Key: "new-c", DevinCredential: "c-c", FullPool: true, ObservedAtUS: t1 * 1e6, PlanType: "prolite", UsedPercent: ptrFloat(17), WindowEnd: newWinStart + deviMonWeeklySeconds, CreditBalance: "0"}},
		}
	}

	// New account opened inside [t0, t1] with no prior unpaired pool: count its 17 points.
	start := t0
	row := model.DeviMonSettlement{StartAt: &start, EndAt: t1, WeeklyBasis: deviMonWeeklyBasisEquivalent, Issues: []string{}}
	settleDeviMonUsage(&row, previous, makeCurrent(t0+600))
	require.Equal(t, ptrFloat(27), row.WeeklyUsedPoints) // 8 + 2 + 17
	require.Equal(t, 3, row.WeeklyComparableAccounts)
	require.Contains(t, row.Issues, "account_inventory_changed_or_ambiguous")

	// Cross-interval new account (opened before t0): do not attribute all 17 points to this interval.
	rowCross := model.DeviMonSettlement{StartAt: &start, EndAt: t1, WeeklyBasis: deviMonWeeklyBasisEquivalent, Issues: []string{}}
	settleDeviMonUsage(&rowCross, previous, makeCurrent(t0-600))
	require.Equal(t, ptrFloat(10), rowCross.WeeklyUsedPoints) // 8 + 2 only
	require.Equal(t, 2, rowCross.WeeklyComparableAccounts)

	// Previous collection had an unpaired Devin account: do not attribute blindly.
	previousWithUnpaired := append([]deviMonSettlementObservation(nil), previous...)
	previousWithUnpaired[0].DevinOnlyPool = "unpaired-hash"
	rowUnpaired := model.DeviMonSettlement{StartAt: &start, EndAt: t1, WeeklyBasis: deviMonWeeklyBasisEquivalent, Issues: []string{}}
	settleDeviMonUsage(&rowUnpaired, previousWithUnpaired, makeCurrent(t0+600))
	require.Equal(t, ptrFloat(10), rowUnpaired.WeeklyUsedPoints) // 8 + 2 only
	require.Equal(t, 2, rowUnpaired.WeeklyComparableAccounts)
}

func TestDeviMonSummaryMergesTransientUnpairedPoolSpan(t *testing.T) {
	t0 := int64(1796601600) // 12:06
	t1 := t0 + 3600         // 13:07
	t2 := t1 + 3600         // 14:08
	oldWin := t2 + 86400
	newWinStart := t0 + 48*60 // 12:54 (inside [t0, t1])

	mustObs := func(obs []deviMonSettlementObservation) []byte {
		data, err := common.Marshal(obs)
		require.NoError(t, err)
		return data
	}

	obs0 := mustObs([]deviMonSettlementObservation{
		{Key: "a", DevinCredential: "ca", FullPool: true, ObservedAtUS: t0 * 1e6, PlanType: "prolite", UsedPercent: ptrFloat(34), WindowEnd: oldWin},
		{Key: "b", DevinCredential: "cb", FullPool: true, ObservedAtUS: t0 * 1e6, PlanType: "pro", UsedPercent: ptrFloat(0), WindowEnd: oldWin},
		{Key: "unreadable", DevinCredential: "cu", FullPool: true}, // like 4b1e1a
	})
	obs1 := mustObs([]deviMonSettlementObservation{
		{Key: "a", DevinCredential: "ca", FullPool: true, DevinOnlyPool: "unpaired-hash", ObservedAtUS: t1 * 1e6, PlanType: "prolite", UsedPercent: ptrFloat(42), WindowEnd: oldWin},
		{Key: "b", DevinCredential: "cb", FullPool: true, DevinOnlyPool: "unpaired-hash", ObservedAtUS: t1 * 1e6, PlanType: "pro", UsedPercent: ptrFloat(1), WindowEnd: oldWin},
		{Key: "unreadable", DevinCredential: "cu", FullPool: true, DevinOnlyPool: "unpaired-hash"},
	})
	obs2 := mustObs([]deviMonSettlementObservation{
		{Key: "a", DevinCredential: "ca", FullPool: true, ObservedAtUS: t2 * 1e6, PlanType: "prolite", UsedPercent: ptrFloat(50), WindowEnd: oldWin},
		{Key: "b", DevinCredential: "cb", FullPool: true, ObservedAtUS: t2 * 1e6, PlanType: "pro", UsedPercent: ptrFloat(3), WindowEnd: oldWin},
		{Key: "new", DevinCredential: "cn", FullPool: true, ObservedAtUS: t2 * 1e6, PlanType: "prolite", UsedPercent: ptrFloat(17), WindowEnd: newWinStart + deviMonWeeklySeconds},
		{Key: "unreadable", DevinCredential: "cu", FullPool: true},
	})

	start1, start2 := t0, t1
	rows := []model.DeviMonSettlement{
		{TaskID: "base", EndAt: t0, Status: "baseline", WeeklyBasis: deviMonWeeklyBasisEquivalent, PoolMatched: true, Observations: obs0},
		{TaskID: "gap-1", StartAt: &start1, EndAt: t1, Status: "partial", WeeklyBasis: deviMonWeeklyBasisEquivalent, PoolMatched: true, RevenueUSD: ptrFloat(63.60), WeeklyUsedPoints: ptrFloat(10), Observations: obs1, Issues: []string{"attribution_pool_unverified", "billing_attribution_incomplete"}},
		{TaskID: "gap-2", StartAt: &start2, EndAt: t2, Status: "partial", WeeklyBasis: deviMonWeeklyBasisEquivalent, PoolMatched: true, RevenueUSD: ptrFloat(139.22), WeeklyUsedPoints: ptrFloat(12), Observations: obs2, Issues: []string{"attribution_pool_unverified", "billing_attribution_incomplete", "account_inventory_changed_or_ambiguous"}},
	}

	summary := summarizeDeviMonSettlements("24h", t0-600, t2+600, &rows[2], rows)
	// Total revenue = 63.60 + 139.22 = 202.82
	// Total points = (50-34)*1 + (3-0)*2 + 17*1 = 16 + 6 + 17 = 39
	wantPrice := 202.82 / 39
	require.NotNil(t, summary.USDPerWeeklyPoint)
	require.InDelta(t, wantPrice, *summary.USDPerWeeklyPoint, 1e-9)
	require.Len(t, summary.Trend, 3)
	for _, idx := range []int{1, 2} {
		pt := summary.Trend[idx]
		require.True(t, pt.WeeklyMerged)
		require.NotNil(t, pt.USDPerWeeklyPoint)
		require.InDelta(t, wantPrice, *pt.USDPerWeeklyPoint, 1e-9)
		require.Equal(t, &t0, pt.WeeklyMergedStartAt)
		require.Equal(t, &t2, pt.WeeklyMergedEndAt)
		require.Equal(t, 2, pt.WeeklyMergedIntervals)
		require.InDelta(t, 202.82, *pt.WeeklyMergedRevenue, 1e-9)
		require.InDelta(t, 39, *pt.WeeklyMergedPoints, 1e-9)
	}

	// Negative case: if a reset occurred inside the span, do not merge.
	rowsWithReset := append([]model.DeviMonSettlement(nil), rows...)
	rowsWithReset[1].Issues = append([]string(nil), rows[1].Issues...)
	rowsWithReset[1].Issues = append(rowsWithReset[1].Issues, "weekly_card_reset")
	summaryReset := summarizeDeviMonSettlements("24h", t0-600, t2+600, &rowsWithReset[2], rowsWithReset)
	require.Nil(t, summaryReset.USDPerWeeklyPoint)
	require.False(t, summaryReset.Trend[1].WeeklyMerged)
	require.False(t, summaryReset.Trend[2].WeeklyMerged)
}
