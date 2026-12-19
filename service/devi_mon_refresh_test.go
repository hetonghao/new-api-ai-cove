package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeviMonRefreshOnlyRequestedAccountAndPreserveSchedule(t *testing.T) {
	truncate(t)
	// The full inventory contains another Codex account. The upstream fixture
	// rejects any quota probe not made with the selected account's credential.
	files := []any{deviMonTestAccount("one@example.test", "idx-one", "acct-one", ""), deviMonTestAccount("two@example.test", "idx-two", "acct-two", ""), map[string]any{"email": "orphan@example.test", "provider": "devin", "disabled": true, "weight": 4}}
	failURL := ""
	probes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v0/management/auth-files" {
			raw, _ := common.Marshal(map[string]any{"files": files})
			_, _ = w.Write(raw)
			return
		}
		var call struct {
			Index string `json:"auth_index"`
			URL   string `json:"url"`
		}
		if err := common.DecodeJson(r.Body, &call); err != nil || call.Index != "idx-one" {
			t.Errorf("unexpected credential for request: %q", call.Index)
			w.WriteHeader(400)
			return
		}
		probes++
		if call.URL == failURL || (failURL == "renewal" && strings.HasPrefix(call.URL, deviMonSubscribeURL+"?")) {
			w.WriteHeader(502)
			return
		}
		body := "{}"
		if call.URL == deviMonUsageURL {
			body = `{"credits":{"balance":"90"},"rate_limit":{"primary_window":{"used_percent":30}}}`
		}
		raw, _ := common.Marshal(map[string]any{"status_code": 200, "body": body})
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(deviMonReplaceBase(t, srv.URL))
	stale := time.Now().Add(-time.Hour)
	task, err := model.CreateSystemTask(model.SystemTaskTypeDevinMonitor, nil, nil)
	require.NoError(t, err)
	_, ok, err := model.ClaimSystemTask(task.ID, task.Type, "full", time.Now().Unix()+60)
	require.NoError(t, err)
	require.True(t, ok)
	old := DeviMonSnapshot{CollectedAt: stale.Unix(), DurationMS: 3000, Accounts: []DeviMonAccount{{Email: "one@example.test", CreditBalance: "10"}, {Email: "two@example.test", CreditBalance: "20"}}, UnpairedDevin: []DeviMonDevin{{Email: "orphan@example.test"}}}
	require.NoError(t, model.FinishSystemTask(task.TaskID, "full", model.SystemTaskStatusSucceeded, old, ""))
	before, err := GetDeviMonState()
	require.NoError(t, err)
	require.NoError(t, RefreshDeviMonAccount(context.Background(), " ONE@example.test "))
	require.Equal(t, 3, probes)
	require.ErrorIs(t, RefreshDeviMonAccount(context.Background(), "orphan@example.test"), ErrDeviMonDevinQuota)
	require.Equal(t, 3, probes)
	require.ErrorIs(t, RefreshDeviMonAccount(context.Background(), "missing@example.test"), ErrDeviMonAccountMissing)
	require.Equal(t, 3, probes)
	failURL = "renewal"
	require.Error(t, RefreshDeviMonAccount(context.Background(), "one@example.test"))
	failURL = deviMonUsageURL
	require.Error(t, RefreshDeviMonAccount(context.Background(), "one@example.test"))
	after, err := GetDeviMonState()
	require.NoError(t, err)
	require.Equal(t, before.NextRunAt, after.NextRunAt)
	require.Equal(t, before.Snapshot.CollectedAt, after.Snapshot.CollectedAt)
	require.Equal(t, old.DurationMS, after.Snapshot.DurationMS)
	require.Equal(t, "90", after.Snapshot.Accounts[0].CreditBalance)
	require.Equal(t, old.Accounts[1], after.Snapshot.Accounts[1])
	require.True(t, after.Snapshot.UnpairedDevin[0].Disabled)
	require.EqualValues(t, 4, *after.Snapshot.UnpairedDevin[0].Routing.Weight)
	require.EqualValues(t, 1, countSystemTasks(t, task.Type))
	files = append(files, deviMonTestAccount("ONE@example.test", "duplicate", "other-id", ""))
	previousProbes := probes
	require.ErrorIs(t, RefreshDeviMonAccount(context.Background(), "one@example.test"), ErrDeviMonAmbiguousAccount)
	require.Equal(t, previousProbes, probes)
}

func TestDeviMonRefreshDoesNotRewindOrResurrectAccounts(t *testing.T) {
	truncate(t)
	save := func(email, balance string, stamp int64) {
		t.Helper()
		raw, err := common.Marshal(deviMonReading{Account: &DeviMonAccount{Email: email, CreditBalance: balance}})
		require.NoError(t, err)
		require.NoError(t, model.SaveDeviMonAccountRefresh(context.Background(), &model.DeviMonAccountRefresh{Email: email, StartedAtUS: stamp, Data: string(raw)}))
	}
	save("a", "newer manual", 20)
	save("a", "late old request", 10)
	save("b", "older manual", 30)
	save("gone", "removed", 40)
	snap := DeviMonSnapshot{StartedAtUS: 5, Accounts: []DeviMonAccount{{Email: "a", ObservedAtUS: 15}, {Email: "b", CreditBalance: "newer full", ObservedAtUS: 35}}}
	require.NoError(t, applyDeviMonRefreshes(&snap))
	require.Len(t, snap.Accounts, 2)
	require.Equal(t, "newer manual", snap.Accounts[0].CreditBalance)
	require.Equal(t, "newer full", snap.Accounts[1].CreditBalance)
	require.NoError(t, model.DeleteDeviMonRefreshesBefore(30))
	left, err := model.GetDeviMonRefreshesSince(0)
	require.NoError(t, err)
	require.Len(t, left, 2)
}

func TestDeviMonResetRechecksUsageAndDoesNotSpendAnotherCard(t *testing.T) {
	for _, tc := range []struct {
		name       string
		manual     bool
		code       int
		staleUsage bool
		outcome    DeviMonResetOutcome
	}{
		{name: "manual refresh requires confirmation", manual: true, code: 200, outcome: deviMonResetApplied},
		{name: "scheduler refreshes after a lost redemption response", code: 502, outcome: deviMonResetUnverified},
		{name: "scheduler hides the stale reading after a reset", code: 200, staleUsage: true, outcome: deviMonResetUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			ctx := context.Background()
			handler := deviMonTask{}
			withSystemTaskRegistry(t, handler)
			now := time.Now()
			end := now.Add(time.Hour).Unix()
			const enabled = "selected@example.test"
			const other = "opt-out@example.test"
			var posts, usageAfter, cardsAfter atomic.Int32
			var paused, exhausted atomic.Bool
			paused.Store(true)
			files := []any{deviMonTestAccount(enabled, "selected", "acct-selected", ""), deviMonTestAccount(other, "opt-out", "acct-other", "")}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v8/management/credentials/refresh" {
					// A failed Devin probe must not change Codex card confirmation or redemption.
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				if r.URL.Path == "/v0/management/auth-files/status" {
					var body struct {
						Name     string
						Disabled bool
					}
					require.NoError(t, common.DecodeJson(r.Body, &body))
					require.Equal(t, "selected-devin.json", body.Name)
					require.False(t, body.Disabled)
					paused.Store(false)
					_, _ = w.Write([]byte(`{"disabled":false}`))
					return
				}
				if r.URL.Path == "/v0/management/auth-files" {
					devin := map[string]any{"provider": "devin", "name": "selected-devin.json", "auth_index": "devin-selected", "email": enabled, "disabled": paused.Load()}
					body, err := common.Marshal(map[string]any{"files": append(files, devin)})
					if assert.NoError(t, err) {
						_, _ = w.Write(body)
					}
					return
				}
				assert.Equal(t, "/v0/management/api-call", r.URL.Path)
				var call struct {
					Index  string            `json:"auth_index"`
					URL    string            `json:"url"`
					Method string            `json:"method"`
					Header map[string]string `json:"header"`
					Data   string            `json:"data"`
				}
				if err := common.DecodeJson(r.Body, &call); !assert.NoError(t, err) {
					w.WriteHeader(400)
					return
				}
				didSpend := posts.Load() > 0 && call.Index == "selected"
				status := 200
				body := `{}`
				switch call.URL {
				case deviMonUsageURL:
					used, resetAt := 100, end
					if call.Index == "selected" && !exhausted.Load() {
						used = 60
					}
					if didSpend {
						usageAfter.Add(1)
						if !tc.staleUsage {
							used, resetAt = 21, end+deviMonWeeklySeconds
						}
					}
					body = fmt.Sprintf(`{"rate_limit":{"primary_window":{"used_percent":17,"limit_window_seconds":18000},"secondary_window":{"used_percent":%d,"reset_at":%d,"limit_window_seconds":604800}}}`, used, resetAt)
				case deviMonCardsURL:
					count := `{"id":"late","status":"available","expires_at":%q}`
					cards := fmt.Sprintf(count, now.Add(4*time.Hour).Format(time.RFC3339))
					if didSpend {
						cardsAfter.Add(1)
					} else {
						cards += fmt.Sprintf(`,{"id":"expired","status":"available","expires_at":%q},{"id":"used","status":"redeemed","expires_at":%q},{"id":"first","status":"available","expires_at":%q}`,
							now.Add(-time.Hour).Format(time.RFC3339), now.Add(time.Minute).Format(time.RFC3339), now.Add(2*time.Hour).Format(time.RFC3339))
					}
					body = `{"credits":[` + cards + `]}`
				case deviMonCardsURL + "/consume":
					posts.Add(1)
					assert.Equal(t, http.MethodPost, call.Method)
					assert.Equal(t, "selected", call.Index)
					assert.Equal(t, "acct-selected", call.Header["ChatGPT-Account-Id"])
					var request map[string]string
					assert.NoError(t, common.UnmarshalJsonStr(call.Data, &request))
					assert.Equal(t, "first", request["credit_id"])
					assert.NotEmpty(t, request["redeem_request_id"])
					status, body = tc.code, `{"code":"reset","windows_reset":1}`
				}
				raw, err := common.Marshal(map[string]any{"status_code": status, "body": body})
				if assert.NoError(t, err) {
					_, _ = w.Write(raw)
				}
			}))
			t.Cleanup(srv.Close)
			t.Cleanup(deviMonReplaceBase(t, srv.URL))
			run := func(task *model.SystemTask) {
				t.Helper()
				claimed, ok, err := model.ClaimSystemTask(task.ID, task.Type, "test", common.GetTimestamp()+60)
				require.NoError(t, err)
				require.True(t, ok)
				handler.Run(ctx, claimed, "test")
			}
			find := func(email string) DeviMonAccount {
				t.Helper()
				state, err := GetDeviMonState()
				require.NoError(t, err)
				require.NotNil(t, state.Snapshot)
				for _, account := range state.Snapshot.Accounts {
					if account.Email == email {
						return account
					}
				}
				t.Fatalf("%s is missing from snapshot", email)
				return DeviMonAccount{}
			}
			task, _, err := EnqueueSystemTask(handler.Type(), nil)
			require.NoError(t, err)
			run(task)
			account := find(enabled)
			require.False(t, account.AutoReset)
			saveDeviMonTestPolicy(t, enabled, account.ResetKey, model.DeviMonUseCardOnExhaustion, nil)
			exhausted.Store(true)
			task, _, err = EnqueueSystemTask(handler.Type(), nil)
			require.NoError(t, err)
			run(task)
			require.NotNil(t, find(enabled).ResetOffer, "manual full collection presents an offer")
			require.Nil(t, find(other).ResetOffer, "the other exhausted account was not opted in")
			require.Zero(t, posts.Load(), "neither enabling nor manual collection consumes a card")
			if tc.manual {
				require.NoError(t, RefreshDeviMonAccount(ctx, enabled))
				offer := find(enabled).ResetOffer
				require.NotNil(t, offer)
				require.Zero(t, posts.Load(), "manual refresh must not consume a card")
				for _, action := range []model.DeviMonExhaustionAction{model.DeviMonDisableOnExhaustion, model.DeviMonSilentOnExhaustion} {
					saveDeviMonTestPolicy(t, enabled, account.ResetKey, action, nil)
					account = find(enabled)
					require.Equal(t, action, account.ExhaustionAction)
					require.Nil(t, account.ResetOffer, "suppress offers from an older snapshot")
					_, err := ConfirmDeviMonAccountReset(ctx, enabled, offer.ID)
					require.ErrorIs(t, err, ErrDeviMonResetOfferChanged)
				}
				require.NoError(t, RefreshDeviMonAccount(ctx, enabled))
				require.Nil(t, find(enabled).ResetOffer)
				scheduled, _, err := EnqueueSystemTask(handler.Type(), handler.NewPayload())
				require.NoError(t, err)
				run(scheduled)
				require.Nil(t, find(enabled).ResetOffer)
				require.True(t, paused.Load())
				require.Zero(t, posts.Load(), "neither a stale confirmation nor the scheduler may spend a card in silent mode")
				exhausted.Store(false)
				saveDeviMonTestPolicy(t, enabled, account.ResetKey, model.DeviMonUseCardOnExhaustion, nil)
				exhausted.Store(true)
				require.NoError(t, RefreshDeviMonAccount(ctx, enabled))
				offer = find(enabled).ResetOffer
				require.NotNil(t, offer)
				updated, err := ConfirmDeviMonAccountReset(ctx, enabled, offer.ID)
				require.NoError(t, err)
				require.Equal(t, tc.outcome, updated.ResetOutcome)
				require.Equal(t, 21.0, *updated.UsedPercent)
			} else {
				require.NoError(t, model.DB.Model(task).Update("updated_at", now.Add(-24*time.Hour).Unix()).Error)
				runSystemTaskScheduler(common.GetTimestamp())
				scheduled, err := model.GetActiveSystemTask(handler.Type())
				require.NoError(t, err)
				require.NotNil(t, scheduled)
				run(scheduled)
			}
			updated := find(enabled)
			require.Equal(t, tc.staleUsage, paused.Load(), "resume only with a verified reset")
			require.NotNil(t, updated.DevinDisabled)
			require.Equal(t, paused.Load(), *updated.DevinDisabled, "stored post-card reading must match CPA")
			require.Equal(t, tc.outcome, updated.ResetOutcome)
			require.Nil(t, updated.ResetOffer)
			require.Len(t, updated.Cards, 1)
			if tc.staleUsage {
				require.Nil(t, updated.UsedPercent, "pre-reset usage must not be published as a new reading")
			} else {
				require.NotNil(t, updated.UsedPercent)
				require.Equal(t, 21.0, *updated.UsedPercent)
			}
			require.Positive(t, usageAfter.Load())
			require.Positive(t, cardsAfter.Load())
			require.EqualValues(t, 1, posts.Load())
			require.NoError(t, RefreshDeviMonAccount(ctx, enabled))
			refreshed := find(enabled)
			require.Nil(t, refreshed.ResetOffer, "the same window cannot offer a second card")
			if tc.staleUsage {
				require.Nil(t, refreshed.UsedPercent, "another poll of the old window must not restore stale 0%")
				require.Equal(t, deviMonResetUnverified, refreshed.ResetOutcome)
			}
		})
	}
}

// Exercise real collection, independently stored policies, and CPA management
// writes. Only the local HTTP boundary is replaced.
func TestDeviMonQuotaPolicyTargetsPairedDevinAndWaitsForReset(t *testing.T) {
	truncate(t)
	const email = "quota-policy@example.test"
	ctx := context.Background()
	end := time.Now().Add(time.Hour).Unix()
	var disabled atomic.Bool
	var used, window, seconds atomic.Int64
	used.Store(100)
	window.Store(end)
	seconds.Store(deviMonWeeklySeconds)
	var statusWrites, cardsSpent atomic.Int32
	codex := deviMonTestAccount(email, "codex-index", "codex-id", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data any
		switch r.URL.Path {
		case "/v8/management/credentials/refresh":
			w.WriteHeader(http.StatusBadGateway)
			return
		case "/v0/management/auth-files":
			data = map[string]any{"files": []any{codex, map[string]any{"email": email, "provider": "devin", "name": "devin-one.json", "auth_index": "devin-one", "disabled": disabled.Load()}}}
		case "/v0/management/auth-files/status":
			var body struct {
				Name      string
				AuthIndex string `json:"auth_index"`
				Disabled  bool
			}
			require.NoError(t, common.DecodeJson(r.Body, &body))
			assert.Equal(t, "devin-one.json", body.Name)
			assert.Equal(t, "devin-one", body.AuthIndex)
			disabled.Store(body.Disabled)
			statusWrites.Add(1)
			data = map[string]bool{"disabled": body.Disabled}
		case "/v0/management/api-call":
			var call struct{ URL string }
			require.NoError(t, common.DecodeJson(r.Body, &call))
			body := "{}"
			if call.URL == deviMonUsageURL {
				body = fmt.Sprintf(`{"rate_limit":{"primary_window":{"limit_window_seconds":%d,"used_percent":%d,"reset_at":%d}}}`, seconds.Load(), used.Load(), window.Load())
			}
			if call.URL == deviMonCardsURL+"/consume" {
				cardsSpent.Add(1)
			}
			data = map[string]any{"status_code": 200, "body": body}
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(400)
			return
		}
		raw, err := common.Marshal(data)
		require.NoError(t, err)
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(deviMonReplaceBase(t, srv.URL))
	_, accountKey := deviMonCodexIdentity(codex)
	refresh := func() { t.Helper(); require.NoError(t, RefreshDeviMonAccount(ctx, email)) }
	// The displayed fallback for an unspecified interval is never sufficient to change routing.
	seconds.Store(0)
	refresh()
	require.Zero(t, statusWrites.Load())
	seconds.Store(deviMonWeeklySeconds)
	saveDeviMonTestPolicy(t, email, accountKey, model.DeviMonSilentOnExhaustion, nil)
	refresh()
	require.Zero(t, statusWrites.Load(), "silent exhaustion leaves the active Devin credential alone")
	saveDeviMonTestPolicy(t, email, accountKey, model.DeviMonDisableOnExhaustion, nil)
	refresh()
	require.True(t, disabled.Load())
	require.EqualValues(t, 1, statusWrites.Load())
	refresh()
	require.EqualValues(t, 1, statusWrites.Load())
	used.Store(20)
	refresh()
	require.True(t, disabled.Load(), "a better reading in the same window is not a reset")
	window.Store(end + deviMonWeeklySeconds)
	refresh()
	require.False(t, disabled.Load())
	require.EqualValues(t, 2, statusWrites.Load())
	saveDeviMonTestPolicy(t, email, accountKey, model.DeviMonUseCardOnExhaustion, nil)
	used.Store(100)
	refresh()
	require.False(t, disabled.Load(), "card mode without a card never falls through to disable")
	saveDeviMonTestPolicy(t, email, accountKey, model.DeviMonDisableOnExhaustion, nil)
	off := false
	saveDeviMonTestPolicy(t, email, accountKey, "", &off)
	refresh()
	require.True(t, disabled.Load())
	used.Store(0)
	window.Add(deviMonWeeklySeconds)
	refresh()
	require.True(t, disabled.Load(), "resume was turned off")
	on := true
	saveDeviMonTestPolicy(t, email, accountKey, "", &on)
	refresh()
	require.True(t, disabled.Load(), "enabling the preference is not a reset")
	saveDeviMonTestPolicy(t, email, accountKey, model.DeviMonSilentOnExhaustion, nil)
	used.Store(100)
	writes := statusWrites.Load()
	refresh()
	require.Equal(t, writes, statusWrites.Load(), "also leave a disabled account alone until its actual reset")
	used.Store(0)
	window.Add(deviMonWeeklySeconds)
	refresh()
	require.False(t, disabled.Load(), "also recover a previously disabled account after observing its exhausted week reset")
	require.Zero(t, cardsSpent.Load())
}

func TestDeviMonRoutingUsesOnlyUniqueDevinAndKeepsRequestsSeparate(t *testing.T) {
	const email = "routing@example.test"
	ctx := context.Background()
	var duplicate atomic.Bool
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/management/auth-files":
			d := map[string]any{"provider": "devin", "email": email, "name": "devin.json", "priority": -7, "weight": 0, "success": 101, "failed": 9, "recent_requests": []any{map[string]int{"success": 5, "failed": 5}}}
			files := []any{map[string]any{"provider": "codex", "email": email, "name": "codex.json", "success": 2500}, d}
			if duplicate.Load() {
				files = append(files, d)
			}
			raw, err := common.Marshal(map[string]any{"files": files})
			require.NoError(t, err)
			_, _ = w.Write(raw)
		case "/v0/management/auth-files/fields":
			var body map[string]any
			require.NoError(t, common.DecodeJson(r.Body, &body))
			assert.Equal(t, http.MethodPatch, r.Method)
			assert.Equal(t, map[string]any{"name": "devin.json", "weight": float64(0)}, body)
			writes.Add(1)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		default:
			t.Errorf("unexpected call %s", r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(deviMonReplaceBase(t, srv.URL))
	data, err := ListDeviMonDevin(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 101, data[email].Requests.Success)
	require.EqualValues(t, 9, data[email].Requests.Failed)
	require.Equal(t, []DeviMonRequestBucket{{Success: 5, Failed: 5}}, data[email].Requests.Recent)
	require.NoError(t, SetDeviMonRouting(ctx, strings.ToUpper(email), "weight", 0))
	require.ErrorIs(t, SetDeviMonRouting(ctx, email, "weight", 1_000_001), ErrDeviMonInvalidRouting)
	require.ErrorIs(t, SetDeviMonRouting(ctx, email, "disabled", 1), ErrDeviMonInvalidRouting)
	duplicate.Store(true)
	require.ErrorIs(t, SetDeviMonRouting(ctx, email, "priority", -2), ErrDeviMonDevinAccountMissing)
	require.EqualValues(t, 1, writes.Load())
}

func TestDeviMonRefreshesOnlyTheSameMailboxAcrossProviders(t *testing.T) {
	truncate(t)
	ctx := context.Background()
	const paired = "one@example.test"
	const orphan = "solo@example.test"
	const other = "codex-only@example.test"
	codex := deviMonFakeUpstream(t, map[string]any{
		"files":     []any{deviMonTestAccount(paired, "codex-one", "acct-one", ""), deviMonTestAccount(other, "codex-other", "acct-other", "")},
		"codex-one": map[string]string{"usage": `{"rate_limit":{"primary_window":{"used_percent":25}}}`},
	})
	defer codex.Close()
	var codexDown atomic.Bool
	cg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if codexDown.Load() && r.URL.Path == "/v0/management/api-call" {
			w.WriteHeader(502)
			return
		}
		codex.Config.Handler.ServeHTTP(w, r)
	}))
	defer cg.Close()
	t.Cleanup(deviMonReplaceBase(t, cg.URL))
	var selectedReads, soloReads atomic.Int64
	var foreignReply atomic.Bool
	base := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	entry := func(email, name string, generation int64) map[string]any {
		return map[string]any{"name": name + ".json", "auth_index": "dev-" + name, "provider": "devin", "email": email, "disabled": true,
			"quota": map[string]any{"observed_at": base.Add(time.Duration(generation) * time.Hour), "signals": map[string]string{"daily_quota_remaining_percent": "0%", "weekly_quota_remaining_percent": fmt.Sprintf("%d%%", 83-generation), "daily_quota_reset_at": "2026-12-01T00:00:00Z", "weekly_quota_reset_at": "2026-12-06T00:00:00Z", "plan_end": "2026-12-24T00:30:00Z", "private-test-marker": "never-emit-this"}}}
	}
	devin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		var response any
		switch r.URL.Path {
		case "/v0/management/auth-files":
			response = map[string]any{"files": []any{entry(" ONE@Example.test ", "one", selectedReads.Load()), entry(orphan, "solo", soloReads.Load())}}
		case "/v8/management/credentials/refresh":
			assert.Equal(t, http.MethodPost, r.Method)
			var body map[string]string
			if !assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				return
			}
			var auth map[string]any
			switch body["name"] {
			case "one.json":
				assert.Equal(t, map[string]string{"name": "one.json", "auth_index": "dev-one"}, body)
				if foreignReply.Load() {
					auth = entry(orphan, "solo", 10)
				} else {
					auth = entry(paired, "one", selectedReads.Add(1))
				}
			case "solo.json":
				assert.Equal(t, map[string]string{"name": "solo.json", "auth_index": "dev-solo"}, body)
				auth = entry(orphan, "solo", soloReads.Add(1))
			default:
				t.Errorf("unexpected Devin target %q", body["name"])
				w.WriteHeader(400)
				return
			}
			response = map[string]any{"ok": true, "auth": auth}
		default:
			t.Errorf("unexpected Devin operation %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		raw, err := common.Marshal(response)
		if assert.NoError(t, err) {
			_, _ = w.Write(raw)
		}
	}))
	defer devin.Close()
	deviMonDevinBase = devin.URL
	snapshot, err := collectDeviMon(ctx, nil, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, selectedReads.Load())
	require.EqualValues(t, 1, soloReads.Load())
	require.Len(t, snapshot.UnpairedDevin, 1)
	require.Equal(t, 82, *snapshot.UnpairedDevin[0].Quota.WeeklyRemaining)
	read := func() DeviMonAccount {
		t.Helper()
		require.NoError(t, applyDeviMonRefreshes(snapshot))
		for _, a := range snapshot.Accounts {
			if a.Email == paired {
				return a
			}
		}
		t.Fatal("missing paired account")
		return DeviMonAccount{}
	}
	require.NoError(t, RefreshDeviMonAccount(ctx, " ONE@example.test "))
	a := read()
	require.NotNil(t, a.DevinQuota)
	assert.Equal(t, 25.0, *a.UsedPercent)
	assert.Equal(t, 0, *a.DevinQuota.DailyRemaining)
	assert.Equal(t, 81, *a.DevinQuota.WeeklyRemaining)
	assert.Equal(t, base.AddDate(0, 0, 2).Unix(), a.DevinQuota.DailyResetAt)
	assert.Equal(t, base.AddDate(0, 0, 7).Unix(), a.DevinQuota.WeeklyResetAt)
	assert.Equal(t, time.Date(2026, 12, 24, 0, 30, 0, 0, time.UTC).Unix(), a.DevinQuota.PlanEndsAt)
	assert.False(t, a.DevinQuota.RefreshFailed)
	assert.True(t, *a.DevinDisabled)
	require.NoError(t, RefreshDeviMonAccount(ctx, other))
	assert.EqualValues(t, 2, selectedReads.Load())
	assert.EqualValues(t, 1, soloReads.Load())
	foreignReply.Store(true)
	require.NoError(t, RefreshDeviMonAccount(ctx, paired))
	q := read().DevinQuota
	assert.True(t, q.RefreshFailed)
	assert.Equal(t, a.DevinQuota.ObservedAtMS, q.ObservedAtMS)
	assert.Equal(t, 81, *q.WeeklyRemaining)
	foreignReply.Store(false)
	codexDown.Store(true)
	require.ErrorIs(t, RefreshDeviMonAccount(ctx, paired), ErrDeviMonChatGPTQuota)
	live, err := GetDeviMonLiveInventory(ctx)
	require.NoError(t, err)
	require.Equal(t, 80, *live[paired].Quota.WeeklyRemaining)
	require.Equal(t, 25.0, *read().UsedPercent)
	blob, err := common.Marshal(live)
	require.NoError(t, err)
	assert.NotContains(t, string(blob), "never-emit-this")
	assert.NotContains(t, string(blob), "dev-one")
	require.NoError(t, RefreshDeviMonAccount(ctx, orphan))
	require.EqualValues(t, 2, soloReads.Load())
	require.EqualValues(t, 3, selectedReads.Load())
}

func TestDeviMonDevinQuotaDistinguishesMissingSignalsFromZero(t *testing.T) {
	file := map[string]any{"quota": map[string]any{"signals": map[string]any{
		"daily_quota_remaining_percent": "0%", "weekly_quota_remaining_percent": "110%",
		"plan_end": "0001-01-01T00:00:00Z", "weekly_quota_reset_at": "not a timestamp",
	}}}
	q := deviMonDevinQuota(file)
	require.NotNil(t, q)
	require.NotNil(t, q.DailyRemaining)
	assert.Zero(t, *q.DailyRemaining)
	assert.Nil(t, q.WeeklyRemaining)
	assert.Zero(t, q.PlanEndsAt)
	assert.Zero(t, q.WeeklyResetAt)
	assert.Nil(t, deviMonDevinQuota(map[string]any{"quota": map[string]any{"observed_at": time.Now().Format(time.RFC3339)}}))
}

func TestDeviMonDevinStatusPreservesNewerQuotaReading(t *testing.T) {
	truncate(t)
	ctx := context.Background()
	const email = "upgraded@example.test"
	var disabled atomic.Bool
	disabled.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v0/management/auth-files":
			raw, _ := common.Marshal(map[string]any{"files": []any{
				map[string]any{"name": "devin-upgraded.json", "auth_index": "devin-1", "email": email, "provider": "devin", "disabled": disabled.Load()},
			}})
			_, _ = w.Write(raw)
		case r.URL.Path == "/v0/management/auth-files/status" && r.Method == http.MethodPatch:
			var body struct {
				Disabled bool `json:"disabled"`
			}
			require.NoError(t, common.DecodeJson(r.Body, &body))
			disabled.Store(body.Disabled)
			raw, _ := common.Marshal(map[string]any{"status": "ok", "disabled": body.Disabled})
			_, _ = w.Write(raw)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))

	now := time.Now().UnixMicro()
	snapStart := now - 20_000_000
	refreshAt := now - 10_000_000

	// 1. Old full snapshot has 0% used and disabled=true.
	snap := DeviMonSnapshot{
		StartedAtUS: snapStart,
		Accounts: []DeviMonAccount{{
			Email:         email,
			ObservedAtUS:  snapStart,
			UsedPercent:   ptrFloat(0),
			DevinDisabled: ptrBool(true),
		}},
	}
	// 2. Session replacement / manual refresh records 100% used at refreshAt.
	require.NoError(t, saveDeviMonReading(ctx, email, refreshAt, deviMonReading{
		Account: &DeviMonAccount{
			Email:         email,
			ObservedAtUS:  refreshAt,
			UsedPercent:   ptrFloat(100),
			DevinDisabled: ptrBool(true),
		},
	}))

	// 3. Operator enables the Devin account.
	require.NoError(t, SetDeviMonDevinDisabled(ctx, email, false))

	// 4. Snapshot overlay must show 100% (not rewind to 0%) AND disabled=false.
	applied := snap
	require.NoError(t, applyDeviMonRefreshes(&applied))
	require.Len(t, applied.Accounts, 1)
	require.NotNil(t, applied.Accounts[0].DevinDisabled)
	assert.False(t, *applied.Accounts[0].DevinDisabled)
	require.NotNil(t, applied.Accounts[0].UsedPercent)
	assert.InDelta(t, 100, *applied.Accounts[0].UsedPercent, 0.001)

	// 5. If a newer full collection ran between refreshAt and the status flip,
	// applying the flip must keep the newer collection's quota (50%) while
	// still applying disabled=false.
	newerSnap := DeviMonSnapshot{
		StartedAtUS: refreshAt + 1_000_000,
		Accounts: []DeviMonAccount{{
			Email:         email,
			ObservedAtUS:  refreshAt + 2_000_000,
			UsedPercent:   ptrFloat(50),
			DevinDisabled: ptrBool(true),
		}},
	}
	require.NoError(t, applyDeviMonRefreshes(&newerSnap))
	require.Len(t, newerSnap.Accounts, 1)
	require.NotNil(t, newerSnap.Accounts[0].DevinDisabled)
	assert.False(t, *newerSnap.Accounts[0].DevinDisabled)
	require.NotNil(t, newerSnap.Accounts[0].UsedPercent)
	assert.InDelta(t, 50, *newerSnap.Accounts[0].UsedPercent, 0.001)
}

func ptrBool(v bool) *bool { return &v }
