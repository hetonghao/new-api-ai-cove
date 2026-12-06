package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestDeviMonSettlementUsesPerAccountDeltas(t *testing.T) {
	start := int64(1796601600)
	end := start + 3600
	window := end + 86400
	reading := func(key string, at int64, used float64, credits string) deviMonSettlementObservation {
		return deviMonSettlementObservation{Key: key, DevinCredential: key, ObservedAtUS: at * 1e6,
			UsedPercent: &used, WindowEnd: window, CreditBalance: credits}
	}
	previous := []deviMonSettlementObservation{
		reading("a", start-20, 10, "20"), reading("b", start-15, 20, "20"),
	}
	for _, test := range []struct {
		name                string
		first, second       string
		creditUsed          float64
		weeklyPriceExpected bool
		creditPriceExpected bool
	}{
		{name: "observed weekly-only sample", first: "20", second: "20", weeklyPriceExpected: true},
		{name: "mixed spend", first: "19.50", second: "20", creditUsed: 0.5},
		{name: "a top-up cannot cancel another account's spend", first: "19.50", second: "20.50", creditUsed: 0.5},
		{name: "observed Credit-only sample", first: "19.50", second: "20", creditUsed: 0.5, creditPriceExpected: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			firstUsed, secondUsed, weeklyUsed := 15.0, 23.0, 8.0
			if test.creditPriceExpected {
				firstUsed, secondUsed, weeklyUsed = 10, 20, 0
			}
			accounts := []deviMonSettlementAccount{
				{Closing: reading("b", end-15, secondUsed, test.second)},
				{Closing: reading("a", end-20, firstUsed, test.first)},
			}
			row := model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
			settleDeviMonUsage(&row, true, previous, accounts)
			require.Equal(t, weeklyUsed, *row.WeeklyUsedPoints)
			require.Equal(t, test.creditUsed, *row.CreditUsed)
			require.Contains(t, row.Issues, "credit_balance_delta_estimate")
			require.Nil(t, row.AttributableWeeklyRevenueUSD)
			if test.weeklyPriceExpected {
				require.Equal(t, 0.5, *row.USDPerWeeklyPoint)
				require.Equal(t, deviMonChannelObservedPrice, row.WeeklyPriceSource)
			} else {
				require.Nil(t, row.USDPerWeeklyPoint)
			}
			if test.creditPriceExpected {
				require.Equal(t, 8.0, *row.CreditUSDPerUnit)
				require.Equal(t, deviMonChannelObservedPrice, row.CreditPriceSource)
			} else {
				require.Nil(t, row.CreditUSDPerUnit)
			}
		})
	}
	row := model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
	settleDeviMonUsage(&row, true, previous, []deviMonSettlementAccount{
		{Closing: reading("a", end-20, 15, "20")}, {Closing: reading("new", end-15, 30, "10")},
	})
	require.Equal(t, 5.0, *row.WeeklyUsedPoints)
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
		return deviMonSettlementObservation{Key: "a", DevinCredential: "a", ObservedAtUS: at * 1e6, UsedPercent: &used, WindowEnd: window, CreditBalance: "0"}
	}
	previous := reading(start-6, oldWindow, 95)
	closing := reading(end-3, newWindow, 3)
	row := model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
	settleDeviMonUsage(&row, true, []deviMonSettlementObservation{previous}, []deviMonSettlementAccount{{Closing: closing}})
	require.NotNil(t, row.WeeklyUsedPoints)
	require.Equal(t, 3.0, *row.WeeklyUsedPoints)
	require.Zero(t, row.WeeklyComparableAccounts)
	require.Nil(t, row.USDPerWeeklyPoint)
	require.Contains(t, row.Issues, "weekly_reset_in_interval")

	beforeCard := reading(end-110, oldWindow, 100)
	row = model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
	settleDeviMonUsage(&row, true, []deviMonSettlementObservation{previous}, []deviMonSettlementAccount{{Closing: closing, BeforeReset: &beforeCard, CardApplied: true}})
	require.Equal(t, 8.0, *row.WeeklyUsedPoints)
	require.Equal(t, 1, row.WeeklyComparableAccounts)
	require.Nil(t, row.USDPerWeeklyPoint)

	row = model.DeviMonSettlement{StartAt: &start, EndAt: end, RevenueUSD: ptrFloat(4), PoolMatched: true}
	settleDeviMonUsage(&row, true, []deviMonSettlementObservation{previous}, []deviMonSettlementAccount{{Closing: deviMonSettlementObservation{Key: "a"}}})
	require.Nil(t, row.WeeklyUsedPoints)
	require.Nil(t, row.CreditUsed)
	require.Equal(t, "partial", row.Status)
}

func TestDeviMonSettlementSummaryWeightsOnlyMatchingSamples(t *testing.T) {
	now := int64(1796691600)
	row := func(fromHours, toHours int64, revenue, weekly, credit *float64) model.DeviMonSettlement {
		start := now - fromHours*3600
		return model.DeviMonSettlement{StartAt: &start, EndAt: now - toHours*3600,
			RevenueUSD: revenue, WeeklyUsedPoints: weekly, CreditUsed: credit, Status: "complete"}
	}
	older := row(72, 48, ptrFloat(30), ptrFloat(30), ptrFloat(0))
	older.WeeklyPriceSource, older.USDPerWeeklyPoint = deviMonChannelObservedPrice, ptrFloat(1)
	cross := row(25, 23, ptrFloat(2), nil, nil)
	cross.Status = "partial"
	first := row(23, 22, ptrFloat(3), ptrFloat(10), ptrFloat(0))
	first.WeeklyPriceSource, first.USDPerWeeklyPoint = deviMonChannelObservedPrice, ptrFloat(0.3)
	second := row(22, 21, ptrFloat(5), ptrFloat(30), ptrFloat(0))
	second.WeeklyPriceSource, second.USDPerWeeklyPoint = deviMonChannelObservedPrice, ptrFloat(5.0/30)
	credits := row(21, 20, ptrFloat(4), ptrFloat(0), ptrFloat(20))
	credits.CreditPriceSource, credits.CreditUSDPerUnit = deviMonChannelObservedPrice, ptrFloat(0.2)
	latest := row(20, 19, ptrFloat(10), ptrFloat(2), ptrFloat(1))
	latest.WeeklyRemainingPoints, latest.CreditRemaining, latest.PoolMatched = ptrFloat(250), ptrFloat(300), true
	latest.BalanceObservedAt = latest.EndAt - 30
	rows := []model.DeviMonSettlement{older, cross, first, second, credits, latest}
	day := summarizeDeviMonSettlements("24h", now-24*3600, now, &latest, rows)
	require.Equal(t, 22.0, *day.RevenueUSD)
	require.Equal(t, 42.0, *day.WeeklyUsedPoints)
	require.Equal(t, 21.0, *day.CreditUsed)
	require.Equal(t, 0.2, *day.USDPerWeeklyPoint)
	require.Equal(t, 50.0, *day.WeeklyCapacityUSD)
	require.Equal(t, 0.2, *day.CreditUSDPerUnit)
	require.Equal(t, 60.0, *day.CreditCapacityUSD)
	require.Equal(t, 5, day.IntervalCount)
	require.Equal(t, 3, day.ValuatableIntervalCount)
	require.Equal(t, 2, day.WeeklySampleCount)
	require.Equal(t, 1, day.CreditSampleCount)
	require.Equal(t, first.EndAt-3600, *day.RevenueCoverageStartAt)
	require.Equal(t, latest.EndAt, *day.RevenueCoverageEndAt)
	require.EqualValues(t, 4*3600, day.RevenueCoveredSeconds)
	require.Contains(t, day.Issues, "window_start_clipped")
	week := summarizeDeviMonSettlements("7d", now-7*24*3600, now, &latest, rows)
	require.Equal(t, 54.0, *week.RevenueUSD)
	require.Equal(t, 72.0, *week.WeeklyUsedPoints)
	require.Equal(t, 38.0/70, *week.USDPerWeeklyPoint)
	require.InDelta(t, 250*(38.0/70), *week.WeeklyCapacityUSD, 1e-9)
	require.Equal(t, day.BalanceObservedAt, week.BalanceObservedAt)
	require.Equal(t, day.CreditCapacityUSD, week.CreditCapacityUSD)
}

func TestDeviMonScheduledSettlementIgnoresManualCollections(t *testing.T) {
	truncate(t)
	ctx := t.Context()
	handler := deviMonTask{}
	withSystemTaskRegistry(t, handler)
	var used atomic.Int32
	used.Store(10)
	windowEnd := time.Now().Add(36 * time.Hour).Unix()
	codex := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/management/auth-files":
			_, _ = fmt.Fprint(w, `{"files":[{"provider":"codex","email":"paired@example.test","auth_index":"codex-idx","id_token":{"chatgpt_account_id":"codex-account"}}]}`)
		case "/v0/management/api-call":
			var call struct{ URL string }
			if common.DecodeJson(r.Body, &call) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body := "{}"
			if call.URL == deviMonUsageURL {
				body = fmt.Sprintf(`{"account_id":"codex-account","rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":%d,"reset_at":%d}},"credits":{"balance":"30"}}`, used.Load(), windowEnd)
			}
			_, _ = fmt.Fprintf(w, `{"status_code":200,"body":%q}`, body)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(codex.Close)
	devin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v0/management/auth-files" {
			_, _ = fmt.Fprint(w, `{"files":[{"provider":"devin","email":"paired@example.test","name":"devin.json","auth_index":"devin-idx"}]}`)
			return
		}
		if r.URL.Path == "/v8/management/credentials/refresh" {
			_, _ = fmt.Fprintf(w, `{"ok":true,"auth":{"provider":"devin","email":"paired@example.test","name":"devin.json","auth_index":"devin-idx","quota":{"observed_at":%q,"signals":{"weekly_quota_remaining_percent":"80%%"}}}}`, time.Now().UTC().Format(time.RFC3339Nano))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(devin.Close)
	t.Cleanup(deviMonReplaceBase(t, codex.URL))
	deviMonDevinBase = devin.URL
	require.NoError(t, model.DB.Create(&model.Channel{Id: model.DeviMonRevenueChannel, Name: "fixture", BaseURL: &devin.URL}).Error)

	run := func() *model.SystemTask {
		t.Helper()
		pending, err := model.GetActiveSystemTask(handler.Type())
		require.NoError(t, err)
		require.NotNil(t, pending)
		claimed, ok, err := model.ClaimSystemTask(pending.ID, pending.Type, "fixture-runner", time.Now().Unix()+60)
		require.NoError(t, err)
		require.True(t, ok)
		handler.Run(ctx, claimed, "fixture-runner")
		result, err := model.GetSystemTaskByTaskID(pending.TaskID)
		require.NoError(t, err)
		require.Equal(t, model.SystemTaskStatusSucceeded, result.Status, result.Error)
		return result
	}
	runSystemTaskScheduler(time.Now().Unix())
	first := run()
	baseline, err := model.GetLatestDeviMonSettlement(ctx)
	require.NoError(t, err)
	require.NotNil(t, baseline)
	require.Equal(t, first.TaskID, baseline.TaskID)
	require.Equal(t, "baseline", baseline.Status)
	require.Nil(t, baseline.RevenueUSD)
	require.Equal(t, 90.0, *baseline.WeeklyRemainingPoints)
	require.NotContains(t, string(baseline.Observations), "paired@example.test")

	used.Store(20)
	require.NoError(t, RefreshDeviMonAccount(ctx, "paired@example.test"))
	_, created, err := EnqueueSystemTask(handler.Type(), nil)
	require.NoError(t, err)
	require.True(t, created)
	manual := run()
	latest, err := model.GetLatestDeviMonSettlement(ctx)
	require.NoError(t, err)
	require.Equal(t, first.TaskID, latest.TaskID)

	require.NoError(t, model.LOG_DB.Create(&model.Log{ChannelId: model.DeviMonRevenueChannel, CreatedAt: baseline.EndAt,
		Type: model.LogTypeConsume, Quota: 500000}).Error)
	if earliestEnd := time.Unix(baseline.EndAt+1, 0); time.Now().Before(earliestEnd) {
		time.Sleep(time.Until(earliestEnd))
	}
	used.Store(25)
	next, _ := handler.nextScheduledRun(manual, handler.Interval())
	runSystemTaskScheduler(next)
	last := run()
	rows, total, err := model.ListDeviMonSettlements(ctx, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Equal(t, last.TaskID, rows[0].TaskID)
	require.Equal(t, baseline.EndAt, *rows[0].StartAt)
	require.Equal(t, 15.0, *rows[0].WeeklyUsedPoints)
	require.Equal(t, 0.0, *rows[0].CreditUsed)
	require.Equal(t, 75.0, *rows[0].WeeklyRemainingPoints)
	require.Equal(t, float64(500000)/common.QuotaPerUnit, *rows[0].RevenueUSD)
	require.Equal(t, deviMonChannelObservedPrice, rows[0].WeeklyPriceSource)
}
