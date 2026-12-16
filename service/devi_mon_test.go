package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deviMonReplaceBase points the collector at a local server and removes the
// inter-account gap, returning a restore function for t.Cleanup.
func deviMonReplaceBase(t *testing.T, base string) func() {
	t.Helper()
	t.Setenv("CPA_MANAGEMENT_KEY", "test-key")
	codexBase, devinBase := deviMonCodexBase, deviMonDevinBase
	gapMin, gapMax := deviMonAccountGapMin, deviMonAccountGapMax
	deviMonCodexBase, deviMonDevinBase = base, base
	deviMonAccountGapMin, deviMonAccountGapMax = 0, 0
	return func() {
		deviMonCodexBase, deviMonDevinBase = codexBase, devinBase
		deviMonAccountGapMin, deviMonAccountGapMax = gapMin, gapMax
	}
}

// deviMonTestAccount builds one Codex credential entry as CPA lists it.
func deviMonTestAccount(email string, index string, accountID string, snapshotUntil string) map[string]any {
	idToken := map[string]any{"chatgpt_account_id": accountID}
	if snapshotUntil != "" {
		idToken["chatgpt_subscription_active_until"] = snapshotUntil
	}
	return map[string]any{
		"email":      email,
		"auth_index": index,
		"provider":   "codex",
		"disabled":   false,
		"id_token":   idToken,
	}
}

// deviMonFakeUpstream serves the CPA management API plus the Codex endpoints
// that api-call proxies, so the collector runs end to end without a network.
func deviMonFakeUpstream(t *testing.T, usage map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/v0/management/auth-files":
			assert.Equal(t, "Bearer test-key", request.Header.Get("Authorization"))
			_ = json.NewEncoder(writer).Encode(map[string]any{"files": usage["files"]})
		case "/v0/management/api-call":
			var body map[string]any
			require.NoError(t, json.NewDecoder(request.Body).Decode(&body))
			target, _ := body["url"].(string)
			index, _ := body["auth_index"].(string)
			reply := map[string]any{"status_code": 200, "body": "{}"}
			// Per-account bodies keyed by auth_index keep both accounts distinct.
			perAccount, _ := usage[index].(map[string]string)
			switch {
			case strings.HasSuffix(target, "/wham/usage"):
				reply["body"] = perAccount["usage"]
			case strings.HasSuffix(target, "/wham/rate-limit-reset-credits"):
				reply["body"] = perAccount["cards"]
			case strings.Contains(target, "/subscriptions"):
				reply["body"] = perAccount["subscription"]
			}
			if reply["body"] == "" {
				reply["body"] = "{}"
			}
			_ = json.NewEncoder(writer).Encode(reply)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestDeviMonCollectsAllowanceCardsAndDevinState(t *testing.T) {
	upstream := deviMonFakeUpstream(t, map[string]any{
		"files": []any{
			deviMonTestAccount("late@example.com", "idx-late", "acct-late", "2026-11-18T05:49:34+00:00"),
			deviMonTestAccount("early@example.com", "idx-early", "acct-early", ""),
			map[string]any{"email": "early@example.com", "auth_index": "d-early", "provider": "devin", "disabled": true},
		},
		"idx-early": map[string]string{
			"usage":        `{"plan_type":"pro","account_id":"acct-early","rate_limit":{"primary_window":{"used_percent":25,"reset_at":1795865529}},"credits":{"balance":"22824.03","unlimited":false}}`,
			"cards":        `{"credits":[{"status":"available","expires_at":"2026-12-13T06:39:00Z"},{"status":"redeemed","expires_at":"2026-12-01T04:03:00Z"}]}`,
			"subscription": `{"active_until":"2026-12-18T05:49:34Z"}`,
		},
		"idx-late": map[string]string{
			"usage":        `{"plan_type":"pro","account_id":"acct-late","rate_limit":{"primary_window":{"used_percent":73,"reset_at":1796066400}},"credits":{"balance":"15873.43","unlimited":false}}`,
			"cards":        `{}`,
			"subscription": `{"active_until":"2026-12-20T05:49:34Z"}`,
		},
	})
	defer upstream.Close()

	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	snapshot, err := collectDeviMon(context.Background(), nil, false)
	require.NoError(t, err)
	require.Len(t, snapshot.Accounts, 2)

	// Ordered by weekly reset time, earliest first.
	assert.Equal(t, "early@example.com", snapshot.Accounts[0].Email)
	assert.Equal(t, "late@example.com", snapshot.Accounts[1].Email)
	assert.Equal(t, "", snapshot.Accounts[0].Error)
	require.NotNil(t, snapshot.Accounts[0].UsedPercent)
	assert.InDelta(t, 25, *snapshot.Accounts[0].UsedPercent, 0.01)
	assert.Equal(t, "22824.03", snapshot.Accounts[0].CreditBalance)
	require.Len(t, snapshot.Accounts[0].Cards, 1)
	assert.Equal(t, "2026-12-13T06:39:00Z", snapshot.Accounts[0].Cards[0].ExpiresAt)
	require.NotNil(t, snapshot.Accounts[0].DevinDisabled)
	assert.True(t, *snapshot.Accounts[0].DevinDisabled)
	assert.Equal(t, &DeviMonRouting{}, snapshot.Accounts[0].DevinRouting)
	assert.Nil(t, snapshot.Accounts[1].DevinRouting)

	// The live subscription endpoint wins over the stale id_token snapshot:
	// late@example.com carries 2026-11-18 in id_token but renews on 2026-12-20.
	assert.Equal(t, "2026-12-20T05:49:34Z", snapshot.Accounts[1].RenewAt)
	assert.Equal(t, "live", snapshot.Accounts[1].RenewSource)
}

func TestDeviMonListsDevinAccountsWithoutCodexTwin(t *testing.T) {
	codex := deviMonTestAccount("paired@example.com", "idx-1", "acct-1", "")
	codex["priority"], codex["weight"] = 99, 88
	upstream := deviMonFakeUpstream(t, map[string]any{
		"files": []any{
			codex,
			map[string]any{"email": " Paired@Example.com ", "auth_index": "d-1", "provider": "devin", "disabled": true, "priority": -4, "weight": 0},
			map[string]any{"email": "orphan@example.com", "auth_index": "d-2", "provider": "devin", "disabled": false, "weight": 25},
		},
		"idx-1": map[string]string{"usage": `{}`, "cards": `{}`, "subscription": `{}`},
	})
	defer upstream.Close()

	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	snapshot, err := collectDeviMon(context.Background(), nil, false)
	require.NoError(t, err)
	require.Len(t, snapshot.Accounts, 1)
	require.NotNil(t, snapshot.Accounts[0].DevinDisabled)
	assert.True(t, *snapshot.Accounts[0].DevinDisabled)
	paired := snapshot.Accounts[0].DevinRouting
	require.NotNil(t, paired)
	require.NotNil(t, paired.Priority)
	require.NotNil(t, paired.Weight)
	assert.EqualValues(t, -4, *paired.Priority)
	assert.Zero(t, *paired.Weight)
	require.Len(t, snapshot.UnpairedDevin, 1)
	assert.Equal(t, "orphan@example.com", snapshot.UnpairedDevin[0].Email)
	assert.False(t, snapshot.UnpairedDevin[0].Disabled)
	orphan := snapshot.UnpairedDevin[0].Routing
	require.NotNil(t, orphan)
	assert.Nil(t, orphan.Priority)
	require.NotNil(t, orphan.Weight)
	assert.EqualValues(t, 25, *orphan.Weight)
}

func TestDeviMonRequiresManagementKey(t *testing.T) {
	t.Setenv("CPA_MANAGEMENT_KEY", "")
	_, err := collectDeviMon(context.Background(), nil, false)
	require.Error(t, err)
}

func TestDeviMonInterruptedCollectionKeepsLastCompleteInventoryAndSharedSchedule(t *testing.T) {
	truncate(t)
	handler := deviMonTask{}
	withSystemTaskRegistry(t, handler)
	var interrupt atomic.Pointer[context.CancelFunc]
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v0/management/auth-files" {
			_, _ = w.Write([]byte(`{"files":[{"provider":"codex","email":"first@example.com","auth_index":"1"},{"provider":"codex","email":"user888@example.com","auth_index":"2"},{"provider":"devin","email":"user888@example.com","disabled":true}]}`))
			return
		}
		if cancel := interrupt.Load(); cancel != nil {
			(*cancel)()
		}
		_, _ = w.Write([]byte(`{"status_code":200,"body":"{}"}`))
	}))
	defer upstream.Close()
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))

	runSystemTaskScheduler(common.GetTimestamp())
	queued, created, err := EnqueueSystemTask(handler.Type(), nil)
	require.NoError(t, err)
	require.False(t, created, "manual and scheduled collection share one job")
	claim := func(task *model.SystemTask) *model.SystemTask {
		t.Helper()
		claimed, ok, err := model.ClaimSystemTask(task.ID, task.Type, "primary", common.GetTimestamp()+60)
		require.NoError(t, err)
		require.True(t, ok)
		return claimed
	}
	handler.Run(context.Background(), claim(queued), "primary")
	state, err := GetDeviMonState()
	require.NoError(t, err)
	require.NotNil(t, state.Snapshot)
	require.Len(t, state.Snapshot.Accounts, 2)
	require.Equal(t, "user888@example.com", state.Snapshot.Accounts[1].Email)
	require.Empty(t, state.Snapshot.UnpairedDevin)
	complete := state.Snapshot

	queued, created, err = EnqueueSystemTask(handler.Type(), nil)
	require.NoError(t, err)
	require.True(t, created)
	state, err = GetDeviMonState()
	require.NoError(t, err)
	require.True(t, state.Collecting)
	require.Equal(t, complete, state.Snapshot)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	interrupt.Store(&cancel)
	deviMonAccountGapMin, deviMonAccountGapMax = time.Hour, time.Hour
	handler.Run(ctx, claim(queued), "primary")

	terminal, err := model.GetSystemTaskByTaskID(queued.TaskID)
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskStatusFailed, terminal.Status)
	oldSettings := operation_setting.GetDeviMonSettings()
	t.Cleanup(func() { require.NoError(t, operation_setting.SetDeviMonSettings(oldSettings)) })
	require.NoError(t, operation_setting.SetDeviMonSettings(operation_setting.DeviMonSettings{IntervalMinutes: 23, CardWarningDays: 2.25}))
	state, err = GetDeviMonState()
	require.NoError(t, err)
	require.False(t, state.Collecting)
	require.NotEmpty(t, state.LastError)
	require.Equal(t, terminal.UpdatedAt+23*60, state.NextRunAt)
	require.Equal(t, 2.25, state.CardWarningDays)
	require.Equal(t, complete, state.Snapshot)
}

func TestDeviMonCollectionUsesLocalClockSlots(t *testing.T) {
	local := time.FixedZone("UTC+8", 8*60*60)
	for _, tc := range []struct {
		minutes     int
		after, want string
	}{
		{60, "2026-11-28 10:03:17", "2026-11-28 11:00:00"},
		{60, "2026-11-28 11:00:00", "2026-11-28 12:00:00"},
		{30, "2026-11-28 10:11:04", "2026-11-28 10:30:00"},
		{15, "2026-11-28 23:59:58", "2026-11-29 00:00:00"},
		{180, "2026-11-28 10:03:17", "2026-11-28 12:00:00"},
		{1440, "2026-11-28 17:30:00", "2026-11-29 00:00:00"},
		{10080, "2026-11-28 17:30:00", "2026-11-30 00:00:00"},
		{23, "2026-11-28 10:03:17", "2026-11-28 10:26:17"},
	} {
		after, err := time.ParseInLocation(time.DateTime, tc.after, local)
		require.NoError(t, err)
		got := nextDeviMonCollection(after, time.Duration(tc.minutes)*time.Minute)
		assert.Equal(t, tc.want, got.Format(time.DateTime), "%d minutes after %s", tc.minutes, after)
	}
	// A spring-forward skips a clock slot; the fall-back hour occurs at two distinct instants.
	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	for _, tc := range []struct {
		hours       int
		after, want string
	}{
		{3, "2026-03-08T00:15:00-05:00", "2026-03-08T03:00:00-04:00"},
		{1, "2026-11-01T01:59:40-04:00", "2026-11-01T01:00:00-05:00"},
	} {
		after, err := time.Parse(time.RFC3339, tc.after)
		require.NoError(t, err)
		assert.Equal(t, tc.want, nextDeviMonCollection(after.In(newYork), time.Duration(tc.hours)*time.Hour).Format(time.RFC3339))
	}
}

func TestDeviMonSchedulerQueuesAtTheDisplayedBoundary(t *testing.T) {
	truncate(t)
	t.Setenv("CPA_MANAGEMENT_KEY", "fixture")
	previous := operation_setting.GetDeviMonSettings()
	t.Cleanup(func() { require.NoError(t, operation_setting.SetDeviMonSettings(previous)) })
	require.NoError(t, operation_setting.SetDeviMonSettings(operation_setting.DeviMonSettings{IntervalMinutes: 60}))
	h := deviMonTask{}
	withSystemTaskRegistry(t, h)
	// This collection crossed 10:00. Do not replay that slot or drift to 11:03.
	finished := time.Date(2026, 11, 28, 10, 3, 0, 0, time.Local)
	require.NoError(t, model.DB.Create(&model.SystemTask{
		TaskID: "clock-slot", Type: h.Type(), Status: model.SystemTaskStatusSucceeded, Result: "{}",
		CreatedAt: finished.Add(-5 * time.Minute).Unix(), UpdatedAt: finished.Unix(),
	}).Error)
	want := time.Date(2026, 11, 28, 11, 0, 0, 0, time.Local).Unix()
	state, err := GetDeviMonState()
	require.NoError(t, err)
	require.Equal(t, want, state.NextRunAt)
	runSystemTaskScheduler(want - 1)
	require.EqualValues(t, 1, countSystemTasks(t, h.Type()))
	runSystemTaskScheduler(want)
	runSystemTaskScheduler(want + 15)
	require.EqualValues(t, 2, countSystemTasks(t, h.Type()))
	queued, err := model.GetActiveSystemTask(h.Type())
	require.NoError(t, err)
	require.NotNil(t, queued)
	require.JSONEq(t, `{"auto_reset":true}`, queued.Payload)
}

func TestDeviMonRecollectsOnceAfterRunnerReplacement(t *testing.T) {
	truncate(t)
	t.Setenv("CPA_MANAGEMENT_KEY", "fixture")
	h := deviMonTask{}
	withSystemTaskRegistry(t, h)
	previous, err := model.CreateSystemTask(h.Type(), nil, nil)
	require.NoError(t, err)
	_, ok, err := model.ClaimSystemTask(previous.ID, h.Type(), "old", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, ok)
	snapshot := &DeviMonSnapshot{CollectedAt: 123, Accounts: []DeviMonAccount{{Email: "paired@example.test"}}}
	require.NoError(t, model.FinishSystemTask(previous.TaskID, "old", model.SystemTaskStatusSucceeded, snapshot, ""))
	interrupted, _, err := EnqueueSystemTask(h.Type(), nil)
	require.NoError(t, err)
	expire := func(task *model.SystemTask, owner string) {
		t.Helper()
		_, ok, err := model.ClaimSystemTask(task.ID, task.Type, owner, common.GetTimestamp()+60)
		require.NoError(t, err)
		require.True(t, ok)
		require.NoError(t, model.DB.Model(&model.SystemTaskLock{}).Where("task_id = ?", task.TaskID).Update("locked_until", common.GetTimestamp()-1).Error)
		require.NoError(t, model.ExpireStaleSystemTaskLocks(common.GetTimestamp()))
		require.ErrorIs(t, model.FinishSystemTask(task.TaskID, owner, model.SystemTaskStatusSucceeded, nil, ""), model.ErrSystemTaskLockLost)
	}
	expire(interrupted, "old")
	failed, err := model.GetSystemTaskByTaskID(interrupted.TaskID)
	require.NoError(t, err)
	state, err := GetDeviMonState()
	require.NoError(t, err)
	require.Equal(t, snapshot, state.Snapshot)
	require.Equal(t, failed.UpdatedAt+60, state.NextRunAt, "retry after one minute rather than a full collection interval")
	runSystemTaskScheduler(common.GetTimestamp())
	require.EqualValues(t, 2, countSystemTasks(t, h.Type()))
	require.NoError(t, model.DB.Model(failed).Update("updated_at", common.GetTimestamp()-61).Error)
	runSystemTaskScheduler(common.GetTimestamp())
	runSystemTaskScheduler(common.GetTimestamp())
	retry, created, err := EnqueueSystemTask(h.Type(), nil)
	require.NoError(t, err)
	require.False(t, created, "manual collection must reuse the pending recovery")
	require.EqualValues(t, 3, countSystemTasks(t, h.Type()))
	state, err = GetDeviMonState()
	require.NoError(t, err)
	require.True(t, state.Collecting)
	require.Equal(t, snapshot, state.Snapshot)
	expire(retry, "replacement")
	retry, err = model.GetSystemTaskByTaskID(retry.TaskID)
	require.NoError(t, err)
	finished := time.Date(2026, 11, 30, 0, 0, 0, 0, time.Local).Unix()
	require.NoError(t, model.DB.Model(retry).Update("updated_at", finished).Error)
	runSystemTaskScheduler(finished + 61)
	require.EqualValues(t, 3, countSystemTasks(t, h.Type()), "an interrupted retry must not loop")
	state, err = GetDeviMonState()
	require.NoError(t, err)
	require.Equal(t, retry.UpdatedAt+int64(h.Interval().Seconds()), state.NextRunAt)
	require.NotEmpty(t, state.LastError)
	require.Equal(t, snapshot, state.Snapshot)

	// After the normal interval, a healthy run replaces the old snapshot and
	// clears the warning. The one-retry limit is per collection, not permanent.
	runSystemTaskScheduler(state.NextRunAt)
	next, err := model.GetActiveSystemTask(h.Type())
	require.NoError(t, err)
	require.NotNil(t, next)
	require.JSONEq(t, `{"auto_reset":true}`, next.Payload)
	upstream := deviMonFakeUpstream(t, map[string]any{"files": []any{deviMonTestAccount("new@example.test", "idx", "acct", "")}})
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	claimed, ok, err := model.ClaimSystemTask(next.ID, next.Type, "healthy", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, ok)
	h.Run(context.Background(), claimed, "healthy")
	state, err = GetDeviMonState()
	require.NoError(t, err)
	require.Empty(t, state.LastError)
	require.False(t, state.Collecting)
	require.NotNil(t, state.Snapshot)
	require.Len(t, state.Snapshot.Accounts, 1)
	require.Equal(t, "new@example.test", state.Snapshot.Accounts[0].Email)
}

func TestDeviMonCannotPublishUnpairedAccountsFromFailedInventory(t *testing.T) {
	upstream := deviMonFakeUpstream(t, map[string]any{"files": []any{map[string]any{"email": "paired@example.com", "provider": "devin"}}})
	defer upstream.Close()
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer broken.Close()
	deviMonCodexBase = broken.URL
	snapshot, err := collectDeviMon(context.Background(), nil, false)
	require.ErrorContains(t, err, "cpa-pro-2: HTTP 502")
	require.Nil(t, snapshot)
}

func TestDeviMonRetriesFailedAccountsOnceAfterTheWholeCollection(t *testing.T) {
	truncate(t)
	resetDeviMonChatGPTAccounts(t)
	const (
		broken = "broken@example.com"
		flaky  = "flaky@example.com"
		steady = "steady@example.com"
		orphan = "orphan@example.com"
	)
	sessions := map[string]struct{ email, accountID string }{
		"session-broken": {broken, "acct-broken"},
		"session-flaky":  {flaky, "acct-flaky"},
		"session-steady": {steady, "acct-steady"},
	}
	accountByID := map[string]string{
		"acct-broken": broken,
		"acct-flaky":  flaky,
		"acct-steady": steady,
	}
	var mu sync.Mutex
	var events []string
	record := func(event string) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
	}
	var brokenSubscriptions, flakySubscriptions, steadySubscriptions, orphanRefresh atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/session":
			token, ok := strings.CutPrefix(r.Header.Get("Cookie"), "__Secure-next-auth.session-token=")
			session, known := sessions[token]
			if !ok || !known {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			raw, _ := common.Marshal(map[string]any{
				"accessToken":  deviMonTestJWT(map[string]any{"exp": time.Now().Add(2 * time.Hour).Unix()}),
				"sessionToken": token,
				"expires":      "2027-02-25T08:49:22.981Z",
				"user":         map[string]any{"email": session.email},
				"account":      map[string]any{"id": session.accountID},
			})
			_, _ = w.Write(raw)
		case "/v0/management/auth-files":
			raw, _ := common.Marshal(map[string]any{"files": []any{
				map[string]any{"email": orphan, "provider": "devin", "name": "orphan.json", "auth_index": "dev-orphan", "disabled": false},
			}})
			_, _ = w.Write(raw)
		case "/v8/management/credentials/refresh":
			var body map[string]string
			if common.DecodeJson(r.Body, &body) != nil || body["name"] != "orphan.json" || body["auth_index"] != "dev-orphan" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			count := orphanRefresh.Add(1)
			record(fmt.Sprintf("orphan:refresh:%d", count))
			if count == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			raw, _ := common.Marshal(map[string]any{"ok": true, "auth": map[string]any{
				"provider": "devin", "email": orphan, "name": "orphan.json", "auth_index": "dev-orphan",
				"quota": map[string]any{
					"observed_at": time.Now().UTC().Format(time.RFC3339Nano),
					"signals":     map[string]string{"weekly_quota_remaining_percent": "82%"},
				},
			}})
			_, _ = w.Write(raw)
		case "/backend-api/wham/usage":
			accountID := r.Header.Get("ChatGPT-Account-Id")
			if accountByID[accountID] == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprintf(w, `{"account_id":%q,"plan_type":"pro","rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":25,"reset_at":1795865529}},"credits":{"balance":"100"}}`, accountID)
		case "/backend-api/wham/rate-limit-reset-credits":
			_, _ = w.Write([]byte(`{"credits":[]}`))
		case "/backend-api/subscriptions":
			accountID := r.Header.Get("ChatGPT-Account-Id")
			switch accountID {
			case "acct-broken":
				count := brokenSubscriptions.Add(1)
				record(fmt.Sprintf("broken:subscriptions:%d", count))
				w.WriteHeader(http.StatusInternalServerError)
			case "acct-flaky":
				count := flakySubscriptions.Add(1)
				record(fmt.Sprintf("flaky:subscriptions:%d", count))
				if count == 1 {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(`{"active_until":"2027-01-14T15:27:21Z"}`))
			case "acct-steady":
				count := steadySubscriptions.Add(1)
				record(fmt.Sprintf("steady:subscriptions:%d", count))
				_, _ = w.Write([]byte(`{"active_until":"2027-01-14T06:37:31Z"}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	deviMonReplaceChatGPTTargets(t, upstream.URL)

	ctx := context.Background()
	for token, session := range sessions {
		_, err := DeviMonSaveSession(ctx, deviMonSessionJSON(session.email, session.accountID, token), "")
		require.NoError(t, err)
	}
	snapshot, err := collectDeviMon(ctx, nil, false)
	require.NoError(t, err)
	require.Len(t, snapshot.Accounts, 3)
	require.Len(t, snapshot.UnpairedDevin, 1)
	byEmail := make(map[string]DeviMonAccount, len(snapshot.Accounts))
	for _, account := range snapshot.Accounts {
		byEmail[account.Email] = account
	}
	assert.Equal(t, "subscription: HTTP 500", byEmail[broken].Error)
	assert.EqualValues(t, 2, brokenSubscriptions.Load())
	assert.Empty(t, byEmail[flaky].Error)
	assert.Equal(t, "2027-01-14T15:27:21Z", byEmail[flaky].RenewAt)
	assert.Equal(t, "live", byEmail[flaky].RenewSource)
	assert.EqualValues(t, 2, flakySubscriptions.Load())
	assert.Empty(t, byEmail[steady].Error)
	assert.EqualValues(t, 1, steadySubscriptions.Load())
	assert.Empty(t, snapshot.Errors)
	orphanQuota := snapshot.UnpairedDevin[0].Quota
	require.NotNil(t, orphanQuota)
	assert.False(t, orphanQuota.RefreshFailed)
	require.NotNil(t, orphanQuota.WeeklyRemaining)
	assert.Equal(t, 82, *orphanQuota.WeeklyRemaining)
	assert.EqualValues(t, 2, orphanRefresh.Load())
	mu.Lock()
	gotEvents := slices.Clone(events)
	mu.Unlock()
	assert.Equal(t, []string{
		"broken:subscriptions:1",
		"flaky:subscriptions:1",
		"steady:subscriptions:1",
		"orphan:refresh:1",
		"broken:subscriptions:2",
		"flaky:subscriptions:2",
		"orphan:refresh:2",
	}, gotEvents)
}
