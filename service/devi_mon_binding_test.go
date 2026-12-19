package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deviMonBindingUpstream serves the CPA credential list plus the ChatGPT
// endpoints a stored session reads directly, and counts the calls CPA would
// have proxied so a shadowed credential is observable.
func deviMonBindingUpstream(t *testing.T, email, accountID string, files func() []any, proxied *atomic.Int64) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/v0/management/auth-files":
			list := files()
			if list == nil {
				list = []any{}
			}
			raw, _ := common.Marshal(map[string]any{"files": list})
			_, _ = writer.Write(raw)
		case "/v0/management/api-call":
			proxied.Add(1)
			_, _ = writer.Write([]byte(`{"status_code":200,"body":"{}"}`))
		case "/v0/management/auth-files/status", "/v0/management/auth-files/fields":
			_, _ = writer.Write([]byte(`{"status":"ok","disabled":true}`))
		case "/api/auth/session":
			if !strings.Contains(request.Header.Get("Cookie"), "__Secure-next-auth.session-token") {
				writer.WriteHeader(http.StatusUnauthorized)
				return
			}
			raw, _ := common.Marshal(map[string]any{
				"accessToken": "renewed-access-token", "sessionToken": "renewed-session-token",
				"expires": "2027-02-25T08:49:22.981Z",
				"user":    map[string]any{"email": email}, "account": map[string]any{"id": accountID},
			})
			_, _ = writer.Write(raw)
		case "/backend-api/wham/usage":
			_, _ = writer.Write([]byte(`{"account_id":"` + accountID + `","plan_type":"pro","rate_limit":{"primary_window":{"used_percent":42,"limit_window_seconds":604800,"reset_at":1795864535}},"credits":{"balance":"1234","unlimited":false}}`))
		case "/backend-api/wham/rate-limit-reset-credits":
			_, _ = writer.Write([]byte(`{"credits":[]}`))
		case "/backend-api/subscriptions":
			_, _ = writer.Write([]byte(`{"active_until":"2026-12-21T11:07:14Z"}`))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
}

// seedDeviMonSnapshot stores one successful collection as the monitor's last
// complete inventory.
func seedDeviMonSnapshot(t *testing.T, snapshot *DeviMonSnapshot) {
	t.Helper()
	raw, err := common.Marshal(snapshot)
	require.NoError(t, err)
	now := common.GetTimestamp()
	require.NoError(t, model.DB.Create(&model.SystemTask{
		TaskID: "binding-seed", Type: model.SystemTaskTypeDevinMonitor, Status: model.SystemTaskStatusSucceeded,
		Result: string(raw), CreatedAt: now, UpdatedAt: now,
	}).Error)
}

// A session pasted into a rebound account's dialog belongs to that Devin
// account, so the collection pairs them and never reads the CPA credential the
// binding shadows.
func TestDeviMonCollectionPairsABoundSessionWithItsDevinAccount(t *testing.T) {
	truncate(t)
	resetDeviMonChatGPTAccounts(t)
	var proxied atomic.Int64
	files := []any{
		deviMonTestAccount("devin@example.test", "idx-devin", "acct-devin", ""),
		map[string]any{"email": "devin@example.test", "auth_index": "d-1", "name": "devin.json", "provider": "devin", "disabled": true},
	}
	upstream := deviMonBindingUpstream(t, "session@example.test", "acct-session", func() []any { return files }, &proxied)
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	deviMonReplaceChatGPTTargets(t, upstream.URL)

	account, err := DeviMonSaveSession(context.Background(), deviMonSessionJSON("session@example.test", "acct-session", "paste-me"), "Devin@Example.test")
	require.NoError(t, err)
	assert.Equal(t, "session@example.test", account.Email)
	assert.Equal(t, "devin@example.test", account.DevinEmail)

	snapshot, err := collectDeviMon(context.Background(), nil, false)
	require.NoError(t, err)
	require.Len(t, snapshot.Accounts, 1)
	reading := snapshot.Accounts[0]
	assert.Equal(t, "session@example.test", reading.Email)
	assert.Equal(t, "devin@example.test", reading.DevinEmail)
	assert.Equal(t, model.DeviMonChannelChatGPT, reading.Channel)
	require.NotNil(t, reading.DevinDisabled)
	assert.True(t, *reading.DevinDisabled)
	assert.Empty(t, snapshot.UnpairedDevin)
	assert.Zero(t, proxied.Load(), "the shadowed CPA credential must not be read")
}

// The list follows the gateway's own configuration: a session bound to an
// orphaned Devin account joins that row as soon as it is saved, without
// waiting for the next collection.
func TestDeviMonBindingShowsThePairingWithoutACollection(t *testing.T) {
	truncate(t)
	resetDeviMonChatGPTAccounts(t)
	var proxied atomic.Int64
	var files []any
	upstream := deviMonBindingUpstream(t, "session@example.test", "acct-session", func() []any { return files }, &proxied)
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	deviMonReplaceChatGPTTargets(t, upstream.URL)

	_, err := DeviMonSaveSession(context.Background(), deviMonSessionJSON("session@example.test", "acct-session", "paste-me"), "devin@example.test")
	require.NoError(t, err)
	seedDeviMonSnapshot(t, &DeviMonSnapshot{
		StartedAtUS:   10,
		Accounts:      []DeviMonAccount{},
		UnpairedDevin: []DeviMonDevin{{Email: "devin@example.test", Disabled: false}},
	})

	state, err := GetDeviMonState()
	require.NoError(t, err)
	require.NotNil(t, state.Snapshot)
	require.Len(t, state.Snapshot.Accounts, 1)
	account := state.Snapshot.Accounts[0]
	assert.Equal(t, "session@example.test", account.Email)
	assert.Equal(t, "devin@example.test", account.DevinEmail)
	require.NotNil(t, account.DevinDisabled)
	assert.False(t, *account.DevinDisabled)
	assert.Empty(t, state.Snapshot.UnpairedDevin)
	assert.Zero(t, proxied.Load(), "reading the list must not probe an account")

	// A Devin-side flip is stored under the Devin account, so it still lands on
	// a row whose subscription mailbox differs.
	files = []any{map[string]any{"email": "devin@example.test", "auth_index": "d-1", "name": "devin.json", "provider": "devin", "disabled": false}}
	require.NoError(t, SetDeviMonDevinDisabled(context.Background(), "devin@example.test", true))
	state, err = GetDeviMonState()
	require.NoError(t, err)
	require.Len(t, state.Snapshot.Accounts, 1)
	require.NotNil(t, state.Snapshot.Accounts[0].DevinDisabled)
	assert.True(t, *state.Snapshot.Accounts[0].DevinDisabled)
}

// Two credentials claiming one Devin account would leave the account paired
// with neither, which is the orphaned row this binding exists to fix.
func TestDeviMonBindingRefusesASecondSessionForOneDevinAccount(t *testing.T) {
	truncate(t)
	resetDeviMonChatGPTAccounts(t)
	var proxied atomic.Int64
	upstream := deviMonBindingUpstream(t, "first@example.test", "acct-first", func() []any { return nil }, &proxied)
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	deviMonReplaceChatGPTTargets(t, upstream.URL)
	ctx := context.Background()

	_, err := DeviMonSaveSession(ctx, deviMonSessionJSON("first@example.test", "acct-first", "paste-me"), "devin@example.test")
	require.NoError(t, err)

	// Saving the bound session again from its own row keeps the binding.
	saved, err := DeviMonSaveSession(ctx, deviMonSessionJSON("first@example.test", "acct-first", "paste-me"), "devin@example.test")
	require.NoError(t, err)
	assert.Equal(t, "devin@example.test", saved.DevinEmail)

	_, err = DeviMonSaveSession(ctx, deviMonSessionJSON("second@example.test", "acct-second", "paste-me"), "devin@example.test")
	require.ErrorIs(t, err, ErrDeviMonDevinAlreadyBound)

	// A session stored for the Devin mailbox itself claims the account too.
	_, err = DeviMonSaveSession(ctx, deviMonSessionJSON("devin@example.test", "acct-devin", "paste-me"), "")
	require.NoError(t, err)
	_, err = DeviMonSaveSession(ctx, deviMonSessionJSON("third@example.test", "acct-third", "paste-me"), "devin@example.test")
	require.ErrorIs(t, err, ErrDeviMonDevinAlreadyBound)
}

func TestDeviMonRemovesAnAccountWhoseDevinCredentialIsGone(t *testing.T) {
	truncate(t)
	resetDeviMonChatGPTAccounts(t)
	ctx := context.Background()

	var devinFiles []any
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/v0/management/auth-files" {
			list := devinFiles
			if list == nil {
				list = []any{}
			}
			raw, _ := common.Marshal(map[string]any{"files": list})
			_, _ = writer.Write(raw)
			return
		}
		writer.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))

	row := model.DeviMonChatGPTAccount{
		Email: "session@example.test", AccountID: "acct-session", Channel: model.DeviMonChannelChatGPT,
		ProxyURL:     "http://proxy.example.test",
		SessionToken: "cipher-session", AccessToken: "cipher-access", DevinEmail: "devin@example.test",
	}
	require.NoError(t, model.SaveDeviMonChatGPTAccount(ctx, &row))
	require.NoError(t, model.SaveDeviMonOpenAIAccount(ctx, &model.DeviMonOpenAIAccount{Email: "session@example.test", AdminKey: "cipher-key", LimitUSD: 200}))
	_, resetKey := deviMonCodexIdentity(deviMonChatGPTFile(row))
	require.NotEmpty(t, resetKey)
	require.NoError(t, model.SetDeviMonResetPolicy(ctx, resetKey, model.DeviMonDisableOnExhaustion, nil))
	require.NoError(t, model.SaveDeviMonAccountRefresh(ctx, &model.DeviMonAccountRefresh{
		Email: "session@example.test", StartedAtUS: 20, Data: `{"account":{"email":"session@example.test"}}`,
	}))
	seedDeviMonSnapshot(t, &DeviMonSnapshot{
		StartedAtUS:   10,
		Accounts:      []DeviMonAccount{{Email: "session@example.test", DevinEmail: "devin@example.test", ResetKey: resetKey}},
		UnpairedDevin: []DeviMonDevin{},
	})

	// A temporary removal must not be mistaken for a deletion.
	require.NoError(t, model.UpdateDeviMonAccountNotes(ctx, "devin@example.test", model.DeviMonNoteUpdate{Remark: new("renewal pending"), DevinCard: new("primary"), ChatGPTCard: new("backup")}))
	devinFiles = []any{map[string]any{"email": "devin@example.test", "auth_index": "d-1", "name": "devin.json", "provider": "devin"}}
	require.ErrorIs(t, DeleteDeviMonAccount(ctx, "session@example.test", "devin@example.test"), ErrDeviMonDevinStillPresent)
	_, err := model.GetDeviMonChatGPTAccount(ctx, "session@example.test")
	require.NoError(t, err, "a refused removal must not delete anything")
	before, err := GetDeviMonState()
	require.NoError(t, err)
	assert.Equal(t, "renewal pending", before.AccountRemarks["devin@example.test"])
	assert.Equal(t, model.DeviMonAccountCards{DevinCard: "primary", ChatGPTCard: "backup"}, before.AccountCards["devin@example.test"])

	devinFiles = nil
	require.NoError(t, DeleteDeviMonAccount(ctx, "session@example.test", "devin@example.test"))

	_, err = model.GetDeviMonChatGPTAccount(ctx, "session@example.test")
	require.ErrorIs(t, err, model.ErrDeviMonChatGPTAccountMissing)
	_, err = model.GetDeviMonOpenAIAccount(ctx, "session@example.test")
	require.ErrorIs(t, err, model.ErrDeviMonOpenAIAccountMissing)
	policy, err := model.GetDeviMonResetPolicy(ctx, resetKey)
	require.NoError(t, err)
	assert.Empty(t, policy.AccountKey)
	refreshes, err := model.GetDeviMonRefreshesSince(0)
	require.NoError(t, err)
	assert.Empty(t, refreshes)

	state, err := GetDeviMonState()
	require.NoError(t, err)
	require.NotNil(t, state.Snapshot)
	assert.Empty(t, state.Snapshot.Accounts, "the row leaves the list immediately")
	assert.NotContains(t, state.AccountRemarks, "devin@example.test")
	assert.NotContains(t, state.AccountCards, "devin@example.test")

	// The marker only describes the snapshot it was written for.
	require.NoError(t, model.DeleteDeviMonRemovalsBefore(ctx, 20))
	removals, err := model.GetDeviMonRemovals(ctx)
	require.NoError(t, err)
	assert.Empty(t, removals)
}

// Pasting a session into a removed account restores it, so the marker written
// for the removal must stop hiding the row the gateway serves again. This is
// the rebound account an operator removes and then configures once more.
func TestDeviMonRestoredSessionIsNotHiddenByAnEarlierRemoval(t *testing.T) {
	truncate(t)
	resetDeviMonChatGPTAccounts(t)
	var proxied atomic.Int64
	upstream := deviMonBindingUpstream(t, "session@example.test", "acct-session", func() []any { return nil }, &proxied)
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))
	deviMonReplaceChatGPTTargets(t, upstream.URL)
	ctx := context.Background()

	// The collection the list still shows, and the removal that hides the row.
	seedDeviMonSnapshot(t, &DeviMonSnapshot{
		StartedAtUS:   10,
		Accounts:      []DeviMonAccount{{Email: "session@example.test", Channel: model.DeviMonChannelChatGPT}},
		UnpairedDevin: []DeviMonDevin{{Email: "devin@example.test"}},
	})
	require.NoError(t, model.SaveDeviMonRemoval(ctx, "session@example.test", 10))
	require.NoError(t, model.SaveDeviMonRemoval(ctx, "devin@example.test", 10))

	state, err := GetDeviMonState()
	require.NoError(t, err)
	require.NotNil(t, state.Snapshot)
	assert.Empty(t, state.Snapshot.Accounts, "a removed account leaves the list")
	assert.Empty(t, state.Snapshot.UnpairedDevin)

	_, err = DeviMonSaveSession(ctx, deviMonSessionJSON("session@example.test", "acct-session", "paste-me"), "devin@example.test")
	require.NoError(t, err)

	state, err = GetDeviMonState()
	require.NoError(t, err)
	require.Len(t, state.Snapshot.Accounts, 1, "the restored row is back immediately")
	account := state.Snapshot.Accounts[0]
	assert.Equal(t, "session@example.test", account.Email)
	assert.Equal(t, "devin@example.test", account.DevinEmail)
	assert.Empty(t, state.Snapshot.UnpairedDevin)

	removals, err := model.GetDeviMonRemovals(ctx)
	require.NoError(t, err)
	assert.Empty(t, removals, "restoring an account drops its markers")

	// A marker written before the session was stored must not hide it either.
	require.NoError(t, model.SaveDeviMonRemoval(ctx, "session@example.test", 10))
	state, err = GetDeviMonState()
	require.NoError(t, err)
	require.Len(t, state.Snapshot.Accounts, 1)
	assert.Equal(t, "devin@example.test", state.Snapshot.Accounts[0].DevinEmail)
}

func TestDeviMonNewSameEmailSessionAppearsBeforeNextCollection(t *testing.T) {
	truncate(t)
	resetDeviMonChatGPTAccounts(t)
	ctx := t.Context()
	const email = "new@example.test"
	seedDeviMonSnapshot(t, &DeviMonSnapshot{StartedAtUS: 10, Accounts: []DeviMonAccount{{Email: "existing@example.test", CreditBalance: "20"}}})
	for _, mailbox := range []string{email, "existing@example.test"} {
		require.NoError(t, model.SaveDeviMonChatGPTAccount(ctx, &model.DeviMonChatGPTAccount{
			Email: mailbox, Channel: model.DeviMonChannelChatGPT,
		}))
	}
	for _, mailbox := range []string{email, "removed@example.test"} {
		require.NoError(t, saveDeviMonReading(ctx, mailbox, 20, deviMonReading{Account: &DeviMonAccount{
			Email: mailbox, DevinEmail: mailbox, Channel: model.DeviMonChannelChatGPT, ObservedAtUS: 20, CreditBalance: "90",
		}}))
	}
	state, err := GetDeviMonState()
	require.NoError(t, err)
	require.NotNil(t, state.Snapshot)
	require.Len(t, state.Snapshot.Accounts, 2)
	balances := map[string]string{}
	for _, account := range state.Snapshot.Accounts {
		balances[account.Email] = account.CreditBalance
	}
	assert.Equal(t, map[string]string{email: "90", "existing@example.test": "20"}, balances)
	assert.Empty(t, state.Snapshot.UnpairedDevin)
}
