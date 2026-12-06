package service

import (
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

func TestDeviMonInitialMissingCollectionCountsWithoutInventingAnInterval(t *testing.T) {
	row := model.DeviMonSettlement{EndAt: 1796691600, Issues: []string{}}
	settleDeviMonUsage(&row, false, nil, nil)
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
	windowEnd := time.Now().Add(36 * time.Hour).Unix()
	codex := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/management/auth-files":
			if inventoryFailure {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = fmt.Fprint(w, `{"files":[{"provider":"codex","email":"paired@example.test","auth_index":"codex-idx","id_token":{"chatgpt_account_id":"codex-account"}}]}`)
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
				body = fmt.Sprintf(`{"account_id":"codex-account","rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":%d,"reset_at":%d}},"credits":{"balance":"30"}}`, used, windowEnd)
			}
			_, _ = fmt.Fprintf(w, `{"status_code":200,"body":%q}`, body)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	devin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v0/management/auth-files" {
			_, _ = fmt.Fprint(w, `{"files":[{"provider":"devin","email":"paired@example.test","name":"devin.json","auth_index":"devin-idx"}]}`)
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
			Type: model.LogTypeConsume, Quota: quota}).Error)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	one, two, three, four, five, six := day.Add(time.Hour), day.Add(2*time.Hour), day.Add(3*time.Hour), day.Add(4*time.Hour), day.Add(5*time.Hour), day.Add(6*time.Hour)
	schedule(one)
	first := run(model.SystemTaskStatusSucceeded)
	baseline := latest()
	require.Equal(t, first.TaskID, baseline.TaskID)
	require.Equal(t, "baseline", baseline.Status)
	require.Nil(t, baseline.RevenueUSD)
	require.Equal(t, 90.0, *baseline.WeeklyRemainingPoints)
	require.NotContains(t, string(baseline.Observations), "paired@example.test")

	advance(one.Add(30 * time.Minute))
	used = 20
	require.NoError(t, RefreshDeviMonAccount(ctx, "paired@example.test"))
	_, created, err := EnqueueSystemTask(handler.Type(), nil)
	require.NoError(t, err)
	require.True(t, created)
	run(model.SystemTaskStatusSucceeded)
	require.Equal(t, first.TaskID, latest().TaskID)

	charge(one, 500000)
	used = 25
	schedule(two)
	second := run(model.SystemTaskStatusSucceeded)
	valid := latest()
	require.Equal(t, second.TaskID, valid.TaskID)
	require.Equal(t, 15.0, *valid.WeeklyUsedPoints)
	require.Equal(t, 0.0, *valid.CreditUsed)
	require.Equal(t, 75.0, *valid.WeeklyRemainingPoints)
	require.Equal(t, deviMonChannelObservedPrice, valid.WeeklyPriceSource)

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
	checkpoint, err := GetDeviMonSettlementSummary(ctx, "24h", time.Now())
	require.NoError(t, err)
	require.Equal(t, 3, checkpoint.IntervalCount)
	require.Equal(t, 1, checkpoint.ValuatableIntervalCount)
	require.Equal(t, float64(3000000)/common.QuotaPerUnit, *checkpoint.RevenueUSD)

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
	summary, err := GetDeviMonSettlementSummary(ctx, "24h", time.Now())
	require.NoError(t, err)
	require.Equal(t, 5, summary.IntervalCount)
	require.Equal(t, 1, summary.ValuatableIntervalCount)
	require.Equal(t, float64(5000000)/common.QuotaPerUnit, *summary.RevenueUSD)
	require.Equal(t, retryAt.Unix(), *summary.BalanceObservedAt)
	require.Equal(t, 55.0, *summary.WeeklyRemainingPoints)
	require.Nil(t, summary.WeeklyCapacityUSD)
	rows, total, err := model.ListDeviMonSettlements(ctx, 0, 10)
	require.NoError(t, err)
	require.EqualValues(t, 6, total)
	require.Len(t, rows, 6)
	require.Equal(t, []string{failed.TaskID, retried.TaskID, resumedTask.TaskID, missingTask.TaskID, second.TaskID, first.TaskID},
		[]string{rows[0].TaskID, rows[1].TaskID, rows[2].TaskID, rows[3].TaskID, rows[4].TaskID, rows[5].TaskID})
	t.Logf("02:00 usage=15, 03:00 missing and billed quota=%d, 04:00 re-established observations and billed quota=%d, 05:00 retry reports zero usage, 06:00 inventory failure and zero bill, intervals=%d, valuation samples=%d",
		*missing.RevenueQuota, *resumed.RevenueQuota, summary.IntervalCount, summary.ValuatableIntervalCount)
}
