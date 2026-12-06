package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeviMonWaitsForQuotaRecoveryWhenEnablingOnExhaustion(t *testing.T) {
	truncate(t)
	ctx := t.Context()
	handler := deviMonTask{}
	withSystemTaskRegistry(t, handler)
	const email = "waiting@example.test"
	windowEnd := time.Now().Add(4 * 24 * time.Hour).Unix()
	expiry := time.Now().Add(14 * 24 * time.Hour).Format(time.RFC3339)
	var used, redemptions atomic.Int32
	var cardsUnavailable atomic.Bool
	used.Store(60)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v0/management/auth-files" {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"files": []any{deviMonTestAccount(email, "waiting", "waiting-id", "")}}))
			return
		}
		var call struct {
			URL string `json:"url"`
		}
		if !assert.NoError(t, common.DecodeJson(r.Body, &call)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body := "{}"
		switch call.URL {
		case deviMonUsageURL:
			body = fmt.Sprintf(`{"rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":%d,"reset_at":%d}}}`, used.Load(), windowEnd)
		case deviMonCardsURL:
			if cardsUnavailable.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			body = fmt.Sprintf(`{"credits":[{"id":"waiting-card","status":"available","expires_at":%q}]}`, expiry)
		case deviMonCardsURL + "/consume":
			redemptions.Add(1)
			used.Store(5)
			body = `{"code":"reset"}`
		}
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"status_code": 200, "body": body}))
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))

	account := func() DeviMonAccount {
		t.Helper()
		state, err := GetDeviMonState()
		require.NoError(t, err)
		require.NotNil(t, state.Snapshot)
		require.Len(t, state.Snapshot.Accounts, 1)
		return state.Snapshot.Accounts[0]
	}
	collect := func(auto bool) {
		t.Helper()
		task, _, err := EnqueueSystemTask(handler.Type(), deviMonTaskPayload{AutoReset: auto})
		require.NoError(t, err)
		claimed, ok, err := model.ClaimSystemTask(task.ID, task.Type, "test", common.GetTimestamp()+60)
		require.NoError(t, err)
		require.True(t, ok)
		handler.Run(ctx, claimed, "test")
	}
	setPolicy := func(action model.DeviMonExhaustionAction) {
		t.Helper()
		saveDeviMonTestPolicy(t, email, account().ResetKey, action, nil)
	}
	collect(false)
	setPolicy(model.DeviMonUseCardOnExhaustion)
	used.Store(100)
	collect(false)
	require.NotNil(t, account().ResetOffer)
	staleOffer := account().ResetOffer.ID

	setPolicy(model.DeviMonSilentOnExhaustion)
	setPolicy(model.DeviMonUseCardOnExhaustion)
	assert.Equal(t, model.DeviMonUseCardOnExhaustion, account().ExhaustionAction)
	assert.True(t, account().WaitingForQuotaReset)
	assert.Nil(t, account().ResetOffer, "enabling on an exhausted account suppresses an old offer")
	_, err := ConfirmDeviMonAccountReset(ctx, email, staleOffer)
	require.ErrorIs(t, err, ErrDeviMonResetOfferChanged)
	require.NoError(t, RefreshDeviMonAccount(ctx, email))
	assert.Nil(t, account().ResetOffer)
	collect(false)
	assert.Nil(t, account().ResetOffer)
	collect(true)
	require.Zero(t, redemptions.Load(), "no entry point may spend a card from the already exhausted window")

	for _, action := range []model.DeviMonExhaustionAction{model.DeviMonSilentOnExhaustion, model.DeviMonDisableOnExhaustion} {
		setPolicy(action)
		assert.False(t, account().WaitingForQuotaReset)
		setPolicy(model.DeviMonUseCardOnExhaustion)
		assert.True(t, account().WaitingForQuotaReset, "enabling again while exhausted starts a new wait")
	}
	used.Store(20)
	collect(false)
	assert.True(t, account().WaitingForQuotaReset, "exactly 80% remaining preserves the mark")
	used.Store(100)
	collect(true)
	require.Zero(t, redemptions.Load(), "exactly 80% remaining leaves the wait in place")

	used.Store(19)
	cardsUnavailable.Store(true)
	require.Error(t, RefreshDeviMonAccount(ctx, email))
	assert.False(t, account().WaitingForQuotaReset, "the verified quota recovery does not depend on the card list")
	assert.Zero(t, redemptions.Load(), "quota recovery itself doesn't redeem a card")
	cardsUnavailable.Store(false)
	used.Store(100)
	_, err = ConfirmDeviMonAccountReset(ctx, email, staleOffer)
	require.ErrorIs(t, err, ErrDeviMonResetOfferChanged)
	require.Zero(t, redemptions.Load(), "an old confirmation cannot redeem during a later exhaustion")
	collect(true)
	require.EqualValues(t, 1, redemptions.Load(), "a recovered account can auto-redeem on the next exhaustion even before the old reset time")
	collect(true)
	assert.EqualValues(t, 1, redemptions.Load())
}

func saveDeviMonTestPolicy(t *testing.T, email, key string, action model.DeviMonExhaustionAction, resume *bool) {
	t.Helper()
	_, err := SetDeviMonAccountPolicy(t.Context(), DeviMonPolicyChange{
		Email: email, ResetKey: key, ExhaustionAction: action, EnableAfterReset: resume,
	})
	require.NoError(t, err)
}

func TestDeviMonSwitchFromVisibleAllowanceAppliesPreviousExhaustionPolicy(t *testing.T) {
	for _, test := range []struct {
		name          string
		previous      model.DeviMonExhaustionAction
		refuseDisable bool
		usedPercent   int64
	}{
		{name: "disable", previous: model.DeviMonDisableOnExhaustion, usedPercent: 100},
		{name: "silent", previous: model.DeviMonSilentOnExhaustion, usedPercent: 100},
		{name: "disable refused", previous: model.DeviMonDisableOnExhaustion, refuseDisable: true, usedPercent: 100},
		{name: "still available", previous: model.DeviMonDisableOnExhaustion, usedPercent: 89},
	} {
		t.Run(test.name, func(t *testing.T) {
			truncate(t)
			ctx := t.Context()
			handler := deviMonTask{}
			withSystemTaskRegistry(t, handler)
			const email = "depleted@example.test"
			codex := deviMonTestAccount(email, "codex-index", "codex-id", "")
			windowEnd := time.Now().Add(4 * 24 * time.Hour).Unix()
			var used atomic.Int64
			var disabled atomic.Bool
			used.Store(89)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v8/management/credentials/refresh":
					w.WriteHeader(http.StatusBadGateway)
				case "/v0/management/auth-files":
					devin := map[string]any{"email": email, "provider": "devin", "name": "paired.json", "auth_index": "paired", "disabled": disabled.Load()}
					assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"files": []any{codex, devin}}))
				case "/v0/management/auth-files/status":
					var patch map[string]any
					if !assert.NoError(t, common.DecodeJson(r.Body, &patch)) {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					assert.Equal(t, map[string]any{"name": "paired.json", "auth_index": "paired", "disabled": true}, patch)
					if test.refuseDisable {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					disabled.Store(true)
					assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"status": "ok"}))
				case "/v0/management/api-call":
					var call struct{ URL string }
					if !assert.NoError(t, common.DecodeJson(r.Body, &call)) {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					body := "{}"
					if call.URL == deviMonUsageURL {
						body = fmt.Sprintf(`{"rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":%d,"reset_at":%d}}}`, used.Load(), windowEnd)
					}
					assert.NotEqual(t, deviMonCardsURL+"/consume", call.URL)
					assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"status_code": 200, "body": body}))
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(upstream.Close)
			t.Cleanup(deviMonReplaceBase(t, upstream.URL))
			_, accountKey := deviMonCodexIdentity(codex)
			saveDeviMonTestPolicy(t, email, accountKey, test.previous, nil)
			task, _, err := EnqueueSystemTask(handler.Type(), deviMonTaskPayload{})
			require.NoError(t, err)
			claimed, ok, err := model.ClaimSystemTask(task.ID, task.Type, "test", common.GetTimestamp()+60)
			require.NoError(t, err)
			require.True(t, ok)
			handler.Run(ctx, claimed, "test")
			state, err := GetDeviMonState()
			require.NoError(t, err)
			require.NotNil(t, state.Snapshot)
			require.Len(t, state.Snapshot.Accounts, 1)
			require.NotNil(t, state.Snapshot.Accounts[0].UsedPercent)
			require.Equal(t, 89.0, *state.Snapshot.Accounts[0].UsedPercent)

			used.Store(test.usedPercent)
			change := DeviMonPolicyChange{
				Email: email, ResetKey: accountKey, ExhaustionAction: model.DeviMonUseCardOnExhaustion, QuotaWasAvailable: true,
			}
			result, err := SetDeviMonAccountPolicy(ctx, change)
			if test.refuseDisable {
				require.Error(t, err)
				require.Nil(t, result)
				policy, err := model.GetDeviMonResetPolicy(ctx, accountKey)
				require.NoError(t, err)
				require.Equal(t, test.previous, policy.ExhaustionAction())
				require.False(t, policy.WaitingForQuotaReset)
				return
			}
			require.NoError(t, err)
			if test.usedPercent < 100 {
				require.Nil(t, result)
				require.False(t, disabled.Load())
				policy, err := model.GetDeviMonResetPolicy(ctx, accountKey)
				require.NoError(t, err)
				require.Equal(t, model.DeviMonUseCardOnExhaustion, policy.ExhaustionAction())
				require.False(t, policy.WaitingForQuotaReset)
				return
			}
			require.NotNil(t, result)
			require.Equal(t, test.previous, result.PreviousAction)
			require.True(t, result.Account.WaitingForQuotaReset)
			require.Equal(t, test.previous == model.DeviMonDisableOnExhaustion, disabled.Load())
			state, err = GetDeviMonState()
			require.NoError(t, err)
			require.NotNil(t, state.Snapshot)
			require.Len(t, state.Snapshot.Accounts, 1)
			account := state.Snapshot.Accounts[0]
			require.NotNil(t, account.UsedPercent)
			require.NotNil(t, account.DevinDisabled)
			require.Equal(t, 100.0, *account.UsedPercent)
			require.Equal(t, disabled.Load(), *account.DevinDisabled)
			require.True(t, account.WaitingForQuotaReset)
			require.Nil(t, account.ResetOffer)
			result, err = SetDeviMonAccountPolicy(ctx, change)
			require.NoError(t, err)
			require.Nil(t, result)
		})
	}
}
