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
		require.NoError(t, SetDeviMonAccountPolicy(ctx, email, account().ResetKey, action, nil))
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
