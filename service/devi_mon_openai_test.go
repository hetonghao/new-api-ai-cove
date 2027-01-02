package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// deviMonOpenAIFake answers the organization endpoints the balance reader
// calls. Costs and daily usage are filtered the way OpenAI filters them: a day
// is dropped when its bucket ends after the requested end_time. The hourly
// fixture is keyed by the exact range, because OpenAI trims that range to the
// second instead of dropping a partially covered hour.
type deviMonOpenAIFake struct {
	costs  map[string]float64
	hourly map[string]int64
	models map[string]int64
}

func deviMonOpenAIServer(t *testing.T, fake deviMonOpenAIFake) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		query := request.URL.Query()
		start, _ := strconv.ParseInt(query.Get("start_time"), 10, 64)
		end, _ := strconv.ParseInt(query.Get("end_time"), 10, 64)
		var buckets []string
		switch request.URL.Path {
		case "/v1/organization/costs":
			for day, amount := range fake.costs {
				bucketStart := deviMonOpenAIHour(t, day+"T00:00:00Z")
				if bucketStart < start || bucketStart+86400 > end {
					continue
				}
				buckets = append(buckets, `{"object":"bucket","start_time":`+strconv.FormatInt(bucketStart, 10)+
					`,"end_time":`+strconv.FormatInt(bucketStart+86400, 10)+
					`,"results":[{"object":"organization.costs.result","line_item":"gpt-6.1-sol, cache writes","amount":{"currency":"usd","value":`+
					strconv.FormatFloat(amount, 'f', -1, 64)+`}}]}`)
			}
		case "/v1/organization/usage/completions":
			if query.Get("bucket_width") == "1h" {
				key := time.Unix(start, 0).UTC().Format(time.RFC3339) + "/" + time.Unix(end, 0).UTC().Format(time.RFC3339)
				tokens, ok := fake.hourly[key]
				if !ok {
					t.Errorf("unexpected hourly usage range %s", key)
					writer.WriteHeader(http.StatusNotFound)
					return
				}
				buckets = append(buckets, `{"object":"bucket","start_time":`+strconv.FormatInt(start, 10)+
					`,"end_time":`+strconv.FormatInt(end, 10)+
					`,"results":[{"object":"organization.usage.completions.result","num_model_requests":1,"input_tokens":`+
					strconv.FormatInt(tokens-1, 10)+`,"output_tokens":1}]}`)
				break
			}
			for day, tokens := range fake.models {
				bucketStart := deviMonOpenAIHour(t, day+"T00:00:00Z")
				if bucketStart < start || bucketStart+86400 > end {
					continue
				}
				buckets = append(buckets, `{"object":"bucket","start_time":`+strconv.FormatInt(bucketStart, 10)+
					`,"end_time":`+strconv.FormatInt(bucketStart+86400, 10)+
					`,"results":[{"object":"organization.usage.completions.result","model":"gpt-6.1-sol","num_model_requests":1,"input_tokens":`+
					strconv.FormatInt(tokens-1, 10)+`,"output_tokens":1,"input_cached_tokens":0}]}`)
			}
		default:
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = writer.Write([]byte(`{"object":"page","data":[` + joinDeviMonOpenAIBuckets(buckets) + `],"has_more":false}`))
	}))
}

func joinDeviMonOpenAIBuckets(buckets []string) string {
	return strings.Join(buckets, ",")
}

func deviMonOpenAIStore(t *testing.T, email string, limitUSD float64) {
	t.Helper()
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	require.NoError(t, model.SaveDeviMonOpenAIAccount(t.Context(), &model.DeviMonOpenAIAccount{
		Email: email, AdminKey: mustEncryptDeviMonKey(t, "sk-admin-test"), LimitUSD: limitUSD,
	}))
}

// deviMonOpenAIBindProxy gives an email the ChatGPT row that carries an
// account's egress proxy, without needing a signed-in session.
func deviMonOpenAIBindProxy(t *testing.T, email, proxyURL string) {
	t.Helper()
	require.NoError(t, model.SaveDeviMonChatGPTAccount(t.Context(), &model.DeviMonChatGPTAccount{
		Email: email, AccountID: "acct-" + email, Channel: model.DeviMonChannelChatGPT,
	}))
	require.NoError(t, SetDeviMonAccountProxy(t.Context(), email, proxyURL))
}

func deviMonOpenAIHour(t *testing.T, value string) int64 {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)
	return parsed.Unix()
}

// The cycle starts at 13:49 on 12-18. That day's $10 was billed across the
// whole day, so only the tokens after 13:49 belong to the new cycle. The
// current day is still counted even though the cycle has not ended.
func TestDeviMonOpenAIBalanceCountsOnlyTheCurrentCycle(t *testing.T) {
	deviMonOpenAIStore(t, "owner@example.com", 200)
	server := deviMonOpenAIServer(t, deviMonOpenAIFake{
		costs: map[string]float64{"2026-12-18": 10, "2026-12-19": 5, "2026-12-20": 2},
		hourly: map[string]int64{
			"2026-12-18T00:00:00Z/2026-12-19T00:00:00Z": 300,
			"2026-12-18T13:49:00Z/2026-12-19T00:00:00Z": 200,
		},
		models: map[string]int64{"2026-12-18": 100, "2026-12-19": 50, "2026-12-20": 10},
	})
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	balance, err := readDeviMonOpenAIBalance(t.Context(), "owner@example.com",
		"2027-01-18T13:49:00Z", "2026-12-18T13:49:00Z", time.Date(2026, 12, 20, 6, 30, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NotNil(t, balance)
	spent := 10*200.0/300.0 + 5 + 2
	assert.InDelta(t, spent, balance.SpentUSD, 1e-9)
	assert.InDelta(t, 200-spent, balance.RemainingUSD, 1e-9)
	assert.Equal(t, 200.0, balance.LimitUSD)
	assert.Equal(t, deviMonOpenAIHour(t, "2026-12-18T13:49:00Z"), balance.CycleStartAt)
	assert.Equal(t, deviMonOpenAIHour(t, "2027-01-18T13:49:00Z"), balance.CycleEndAt)
	require.Len(t, balance.Daily, 3)
	assert.Equal(t, "2026-12-18", balance.Daily[0].Date)
	assert.InDelta(t, 10*200.0/300.0, balance.Daily[0].AmountUSD, 1e-9)
	assert.Equal(t, "2026-12-19", balance.Daily[1].Date)
	assert.InDelta(t, 2.0, balance.Daily[2].AmountUSD, 1e-9)
	require.Len(t, balance.Composition, 1)
	assert.Equal(t, "cache_writes", balance.Composition[0].Category)
	assert.InDelta(t, spent, balance.Composition[0].AmountUSD, 1e-9)
	require.NotEmpty(t, balance.Models)
	assert.Equal(t, "gpt-6.1-sol", balance.Models[0].Model)
}

// The balance reads the organization API from the gateway, so it must exit
// through the account's own proxy instead of the gateway's default route.
func TestDeviMonOpenAIBalanceUsesTheAccountProxy(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	ctx := t.Context()
	require.NoError(t, model.SaveDeviMonOpenAIAccount(ctx, &model.DeviMonOpenAIAccount{
		Email: "owner@example.com", AdminKey: mustEncryptDeviMonKey(t, "sk-admin-test"), LimitUSD: 200,
	}))
	server := deviMonOpenAIServer(t, deviMonOpenAIFake{
		costs:  map[string]float64{"2026-12-19": 5},
		models: map[string]int64{"2026-12-19": 50},
	})
	defer server.Close()
	deviMonOpenAIBindProxy(t, "owner@example.com", server.URL)
	restore := deviMonReplaceOpenAIBase(t, "http://openai.invalid/v1")
	defer restore()

	balance, err := readDeviMonOpenAIBalance(ctx, "owner@example.com",
		"2027-01-19T00:00:00Z", "2026-12-19T00:00:00Z", time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NotNil(t, balance)
	assert.InDelta(t, 5.0, balance.SpentUSD, 1e-9)
	require.NotEmpty(t, balance.Models)
}

// A start claim older than the month before the renewal is a sign-in
// snapshot from an earlier cycle and must not widen the window.
func TestDeviMonOpenAIBalanceIgnoresAStaleStartClaim(t *testing.T) {
	deviMonOpenAIStore(t, "owner@example.com", 200)
	server := deviMonOpenAIServer(t, deviMonOpenAIFake{
		costs:  map[string]float64{"2026-11-17": 40, "2026-11-20": 4},
		models: map[string]int64{"2026-11-20": 10},
	})
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	balance, err := readDeviMonOpenAIBalance(t.Context(), "owner@example.com",
		"2026-12-18T13:49:00Z", "2025-01-01T00:00:00Z", time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NotNil(t, balance)
	assert.Equal(t, deviMonOpenAIHour(t, "2026-11-18T13:49:00Z"), balance.CycleStartAt)
	assert.InDelta(t, 4.0, balance.SpentUSD, 1e-9)
}

// A cycle that already ended is measured to its end, not to now.
func TestDeviMonOpenAIBalanceStopsAtTheCycleEnd(t *testing.T) {
	deviMonOpenAIStore(t, "owner@example.com", 200)
	server := deviMonOpenAIServer(t, deviMonOpenAIFake{
		costs: map[string]float64{"2026-11-18": 6, "2026-11-19": 4, "2026-12-01": 50},
		hourly: map[string]int64{
			"2026-11-18T00:00:00Z/2026-11-19T00:00:00Z": 300,
			"2026-11-18T00:00:00Z/2026-11-18T13:49:00Z": 200,
		},
		models: map[string]int64{"2026-11-18": 30},
	})
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	balance, err := readDeviMonOpenAIBalance(t.Context(), "owner@example.com",
		"2026-11-18T13:49:00Z", "2026-10-18T13:49:00Z", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NotNil(t, balance)
	assert.InDelta(t, 6*200.0/300.0, balance.SpentUSD, 1e-9)
	assert.InDelta(t, 200-6*200.0/300.0, balance.RemainingUSD, 1e-9)
	assert.Equal(t, deviMonOpenAIHour(t, "2026-11-18T13:49:00Z"), balance.CycleEndAt)
}

// An over-spent cycle reports a negative balance instead of hiding it.
func TestDeviMonOpenAIBalanceReportsOverspend(t *testing.T) {
	deviMonOpenAIStore(t, "owner@example.com", 20)
	server := deviMonOpenAIServer(t, deviMonOpenAIFake{
		costs:  map[string]float64{"2026-12-19": 30},
		models: map[string]int64{"2026-12-19": 10},
	})
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	balance, err := readDeviMonOpenAIBalance(t.Context(), "owner@example.com",
		"2027-01-18T13:49:00Z", "2026-12-18T13:49:00Z", time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NotNil(t, balance)
	assert.InDelta(t, -10.0, balance.RemainingUSD, 1e-9)
}

func TestDeviMonOpenAIBalanceSkipsAccountsWithoutAKey(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))

	balance, err := readDeviMonOpenAIBalance(t.Context(), "none@example.com",
		"2027-01-18T13:49:00Z", "2026-12-18T13:49:00Z", time.Now())
	require.NoError(t, err)
	assert.Nil(t, balance)
}

func TestDeviMonOpenAIBalanceRejectsAnUnusableKey(t *testing.T) {
	deviMonOpenAIStore(t, "owner@example.com", 200)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
		_, _ = writer.Write([]byte(`{"error":{"message":"invalid key"}}`))
	}))
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	_, err := readDeviMonOpenAIBalance(t.Context(), "owner@example.com",
		"2027-01-18T13:49:00Z", "2026-12-18T13:49:00Z", time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC))
	require.ErrorIs(t, err, ErrDeviMonOpenAIKeyRejected)
}

// deviMonOpenAIOrgServer answers the three verification calls a saved key makes.
// A member list that still has more pages must not be read as a mismatch.
func deviMonOpenAIOrgServer(t *testing.T, memberEmail string, hasMore ...bool) *httptest.Server {
	t.Helper()
	more := len(hasMore) > 0 && hasMore[0]
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/v1/organization":
			_, _ = writer.Write([]byte(`{"id":"org-test","object":"organization"}`))
		case "/v1/organization/users":
			_, _ = writer.Write([]byte(`{"object":"list","data":[{"id":"user-1","email":"` + memberEmail + `","role":"owner"}],"has_more":` + strconv.FormatBool(more) + `}`))
		default:
			_, _ = writer.Write([]byte(`{"object":"page","data":[],"has_more":false}`))
		}
	}))
}

func TestDeviMonSaveOpenAIAccountRejectsAKeyFromAnotherOrganization(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	server := deviMonOpenAIOrgServer(t, "someone-else@example.com")
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	err := DeviMonSaveOpenAIAccount(t.Context(), "owner@example.com", "sk-admin-test", 200)
	require.ErrorIs(t, err, ErrDeviMonOpenAIOrganizationMismatch)
	_, err = model.GetDeviMonOpenAIAccount(t.Context(), "owner@example.com")
	require.ErrorIs(t, err, model.ErrDeviMonOpenAIAccountMissing)
}

func TestDeviMonSaveOpenAIAccountRejectsAKeyWithoutUsageAccess(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/v1/organization/costs" {
			writer.WriteHeader(http.StatusForbidden)
			_, _ = writer.Write([]byte(`{"error":{"message":"Missing scopes: api.usage.read"}}`))
			return
		}
		_, _ = writer.Write([]byte(`{"id":"org-test","object":"organization"}`))
	}))
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	err := DeviMonSaveOpenAIAccount(t.Context(), "owner@example.com", "sk-admin-test", 200)
	require.ErrorIs(t, err, ErrDeviMonOpenAIKeyScope)
}

// Key verification calls OpenAI before storing the key, so it has to use the
// account's proxy as well.
func TestDeviMonSaveOpenAIAccountUsesTheAccountProxy(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	ctx := t.Context()
	server := deviMonOpenAIOrgServer(t, "owner@example.com")
	defer server.Close()
	deviMonOpenAIBindProxy(t, "owner@example.com", server.URL)
	restore := deviMonReplaceOpenAIBase(t, "http://openai.invalid/v1")
	defer restore()

	require.NoError(t, DeviMonSaveOpenAIAccount(ctx, "owner@example.com", "sk-admin-test", 200))
	_, err := model.GetDeviMonOpenAIAccount(ctx, "owner@example.com")
	require.NoError(t, err)
}

func TestDeviMonSaveOpenAIAccountStoresTheKeyEncrypted(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	server := deviMonOpenAIOrgServer(t, "Owner@Example.com")
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	require.NoError(t, DeviMonSaveOpenAIAccount(t.Context(), " Owner@Example.com ", "sk-admin-secret", 250))
	saved, err := model.GetDeviMonOpenAIAccount(t.Context(), "owner@example.com")
	require.NoError(t, err)
	assert.NotEqual(t, "sk-admin-secret", saved.AdminKey)
	assert.NotContains(t, saved.AdminKey, "sk-admin-secret")
	assert.Equal(t, 250.0, saved.LimitUSD)

	views, err := GetDeviMonOpenAIAccountViews(t.Context())
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.True(t, views[0].Configured)
	assert.Equal(t, 250.0, views[0].LimitUSD)
	assert.Equal(t, "owner@example.com", views[0].Email)
}

func TestDeviMonChannelKeyFollowsReorderAndRejectsReplacement(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}, &model.Channel{}))
	server := deviMonOpenAIOrgServer(t, "owner@example.com")
	defer server.Close()
	defer deviMonReplaceOpenAIBase(t, server.URL+"/v1")()
	channel := model.Channel{Type: 1, Key: "first-fake-key\nsecond-fake-key", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2}}
	require.NoError(t, model.DB.Create(&channel).Error)
	ctx := t.Context()
	link := &DeviMonChannelLink{KeyRef: channel.KeyRef("second-fake-key")}
	require.ErrorIs(t, SaveDeviMonOpenAILink(ctx, "owner@example.com", "", 200, link), ErrDeviMonOpenAIKeyRejected)
	require.NoError(t, SaveDeviMonOpenAILink(ctx, "owner@example.com", "sk-admin-test", 200, link))
	row, err := model.GetDeviMonOpenAIAccount(ctx, "owner@example.com")
	require.NoError(t, err)
	adminKey, err := common.DecryptCredential(row.AdminKey)
	require.NoError(t, err)
	assert.Equal(t, "sk-admin-test", adminKey)
	require.NotNil(t, row.ChannelKeyRef)
	assert.Equal(t, link.KeyRef, *row.ChannelKeyRef)
	require.NoError(t, model.DB.Model(&channel).Update("key", "second-fake-key\nfirst-fake-key").Error)
	require.NoError(t, SaveDeviMonOpenAILink(ctx, "owner@example.com", "", 300, link))
	views, err := GetDeviMonOpenAIAccountViews(ctx)
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.True(t, views[0].Configured)
	encoded, err := common.Marshal(views)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "fake-key")
	assert.NotContains(t, string(encoded), "sk-admin-test")
	require.NoError(t, model.DB.Model(&channel).Update("key", "replacement\nfirst-fake-key").Error)
	require.ErrorIs(t, SaveDeviMonOpenAILink(ctx, "owner@example.com", "", 300, link), ErrDeviMonChannelKeyMissing)
}

func TestDeviMonLegacyChannelLinkRequiresAnAdminKeyForCosts(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	ctx := t.Context()
	ref := "1:legacy"
	const email = "owner@example.com"
	require.NoError(t, model.SaveDeviMonOpenAIAccount(ctx, &model.DeviMonOpenAIAccount{
		Email: email, ChannelKeyRef: &ref, LimitUSD: 200,
	}))
	views, err := GetDeviMonOpenAIAccountViews(ctx)
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.False(t, views[0].Configured)
	assert.Equal(t, &DeviMonChannelLink{KeyRef: ref}, views[0].ChannelLink)
	balance, err := readDeviMonOpenAIBalance(ctx, email, "", "", time.Now())
	require.NoError(t, err)
	assert.Nil(t, balance)
	require.ErrorIs(t, DeviMonSaveOpenAIAccount(ctx, email, "", 250), ErrDeviMonOpenAIKeyRejected)
}

func TestDeviMonSaveOpenAIAccountRejectsANonPositiveLimit(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))

	require.ErrorIs(t, DeviMonSaveOpenAIAccount(t.Context(), "owner@example.com", "sk-admin-test", 0), ErrDeviMonOpenAIInvalidLimit)
	require.ErrorIs(t, DeviMonSaveOpenAIAccount(t.Context(), "owner@example.com", "sk-admin-test", -5), ErrDeviMonOpenAIInvalidLimit)
}

// The cycle credit is configurable on its own: an empty key keeps the stored
// credential and only the limit changes, without calling OpenAI again.
func TestDeviMonSaveOpenAIAccountUpdatesTheLimitWithoutAKey(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	require.NoError(t, model.SaveDeviMonOpenAIAccount(t.Context(), &model.DeviMonOpenAIAccount{
		Email: "owner@example.com", AdminKey: mustEncryptDeviMonKey(t, "sk-admin-stored"), LimitUSD: 200,
	}))
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		t.Errorf("unexpected OpenAI call %s", request.URL.Path)
		writer.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	require.NoError(t, DeviMonSaveOpenAIAccount(t.Context(), "owner@example.com", "", 350))
	saved, err := model.GetDeviMonOpenAIAccount(t.Context(), "owner@example.com")
	require.NoError(t, err)
	assert.Equal(t, 350.0, saved.LimitUSD)
	decrypted, err := common.DecryptCredential(saved.AdminKey)
	require.NoError(t, err)
	assert.Equal(t, "sk-admin-stored", decrypted)
}

// Without a stored credential there is nothing to keep, so an empty key is
// still rejected.
func TestDeviMonSaveOpenAIAccountRejectsAnEmptyKeyWithoutAStoredOne(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))

	require.ErrorIs(t, DeviMonSaveOpenAIAccount(t.Context(), "owner@example.com", "", 200), ErrDeviMonOpenAIKeyRejected)
}

// A member list that is still paged cannot prove a mismatch, so the key is
// stored instead of being rejected for an organization that simply has more
// members than one page.
func TestDeviMonSaveOpenAIAccountAcceptsATruncatedMemberList(t *testing.T) {
	previous := model.DB
	model.DB = deviMonOpenAITestDB(t)
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	server := deviMonOpenAIOrgServer(t, "someone-else@example.com", true)
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	require.NoError(t, DeviMonSaveOpenAIAccount(t.Context(), "owner@example.com", "sk-admin-test", 200))
	saved, err := model.GetDeviMonOpenAIAccount(t.Context(), "owner@example.com")
	require.NoError(t, err)
	assert.Equal(t, 200.0, saved.LimitUSD)
}

// A window that spans more daily buckets than one page follows the cursor, so
// the newest days are not dropped from the spend.
func TestDeviMonOpenAIBalanceFollowsCostPagination(t *testing.T) {
	deviMonOpenAIStore(t, "owner@example.com", 200)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path != "/v1/organization/costs" {
			_, _ = writer.Write([]byte(`{"object":"page","data":[],"has_more":false}`))
			return
		}
		if request.URL.Query().Get("page") == "" {
			_, _ = writer.Write([]byte(`{"object":"page","data":[{"object":"bucket","start_time":` +
				strconv.FormatInt(deviMonOpenAIHour(t, "2026-12-19T00:00:00Z"), 10) +
				`,"end_time":` + strconv.FormatInt(deviMonOpenAIHour(t, "2026-12-20T00:00:00Z"), 10) +
				`,"results":[{"object":"organization.costs.result","line_item":"gpt-6.1-sol, output","amount":{"currency":"usd","value":5}}]}],"has_more":true,"next_page":"page-2"}`))
			return
		}
		_, _ = writer.Write([]byte(`{"object":"page","data":[{"object":"bucket","start_time":` +
			strconv.FormatInt(deviMonOpenAIHour(t, "2026-12-20T00:00:00Z"), 10) +
			`,"end_time":` + strconv.FormatInt(deviMonOpenAIHour(t, "2026-12-21T00:00:00Z"), 10) +
			`,"results":[{"object":"organization.costs.result","line_item":"gpt-6.1-sol, output","amount":{"currency":"usd","value":2}}]}],"has_more":false}`))
	}))
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	balance, err := readDeviMonOpenAIBalance(t.Context(), "owner@example.com",
		"2027-01-18T13:49:00Z", "2026-12-18T13:49:00Z", time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NotNil(t, balance)
	assert.InDelta(t, 7.0, balance.SpentUSD, 1e-9)
}

// A boundary day without completions tokens cannot be split, so its spend stays
// out of the cycle but is reported instead of disappearing.
func TestDeviMonOpenAIBalanceReportsUnattributedBoundarySpend(t *testing.T) {
	deviMonOpenAIStore(t, "owner@example.com", 200)
	// The cycle starts mid-day on 12-18 and that day is billed, but the account
	// has no completions tokens at all, so the day cannot be split.
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path != "/v1/organization/costs" {
			_, _ = writer.Write([]byte(`{"object":"page","data":[],"has_more":false}`))
			return
		}
		_, _ = writer.Write([]byte(`{"object":"page","data":[` +
			`{"object":"bucket","start_time":` + strconv.FormatInt(deviMonOpenAIHour(t, "2026-12-18T00:00:00Z"), 10) +
			`,"end_time":` + strconv.FormatInt(deviMonOpenAIHour(t, "2026-12-19T00:00:00Z"), 10) +
			`,"results":[{"object":"organization.costs.result","line_item":"gpt-image-1, images","amount":{"currency":"usd","value":10}}]},` +
			`{"object":"bucket","start_time":` + strconv.FormatInt(deviMonOpenAIHour(t, "2026-12-19T00:00:00Z"), 10) +
			`,"end_time":` + strconv.FormatInt(deviMonOpenAIHour(t, "2026-12-20T00:00:00Z"), 10) +
			`,"results":[{"object":"organization.costs.result","line_item":"gpt-6.1-sol, output","amount":{"currency":"usd","value":5}}]}],"has_more":false}`))
	}))
	defer server.Close()
	restore := deviMonReplaceOpenAIBase(t, server.URL+"/v1")
	defer restore()

	balance, err := readDeviMonOpenAIBalance(t.Context(), "owner@example.com",
		"2027-01-18T13:49:00Z", "2026-12-18T13:49:00Z", time.Date(2026, 12, 20, 6, 30, 0, 0, time.UTC))
	require.NoError(t, err)
	require.NotNil(t, balance)
	assert.InDelta(t, 5.0, balance.SpentUSD, 1e-9)
	assert.InDelta(t, 10.0, balance.UnattributedUSD, 1e-9)
	assert.InDelta(t, 195.0, balance.RemainingUSD, 1e-9)
}

func TestDeviMonCollectionReadsTheOpenAIBalance(t *testing.T) {
	truncate(t)
	resetDeviMonChatGPTAccounts(t)
	// The cycle starts mid-day two days ago and renews in a month, so the
	// collection has to trim the start day and still count yesterday.
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
	start := day.Add(13*time.Hour + 49*time.Minute)
	end := start.AddDate(0, 1, 0)
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	t.Cleanup(func() {
		require.NoError(t, model.DeleteDeviMonOpenAIAccount(context.Background(), "owner@example.com"))
	})
	require.NoError(t, model.SaveDeviMonOpenAIAccount(t.Context(), &model.DeviMonOpenAIAccount{
		Email: "owner@example.com", AdminKey: mustEncryptDeviMonKey(t, "sk-admin-test"), LimitUSD: 200,
	}))
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	channel := model.Channel{Name: "OpenAI test", Type: 1, Key: "inference-a\ninference-b", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2}}
	require.NoError(t, model.DB.Create(&channel).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Delete(&channel).Error) })
	link := &DeviMonChannelLink{KeyRef: channel.KeyRef("inference-b")}
	require.NoError(t, SaveDeviMonOpenAILink(t.Context(), "owner@example.com", "", 200, link))

	upstream := deviMonFakeUpstream(t, map[string]any{
		"files": []any{
			map[string]any{
				"email": "owner@example.com", "auth_index": "idx-owner", "provider": "codex", "disabled": false,
				"id_token": map[string]any{
					"chatgpt_account_id":                "acct-owner",
					"chatgpt_subscription_active_start": start.Format(time.RFC3339),
				},
			},
		},
		"idx-owner": map[string]string{
			"usage":        `{"plan_type":"pro","account_id":"acct-owner","rate_limit":{"primary_window":{"used_percent":25,"reset_at":1795865529}},"credits":{"balance":"22824.03","unlimited":false}}`,
			"cards":        `{}`,
			"subscription": `{"active_until":"` + end.Format(time.RFC3339) + `"}`,
		},
	})
	defer upstream.Close()
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))

	openai := deviMonOpenAIServer(t, deviMonOpenAIFake{
		costs: map[string]float64{
			day.Format("2006-01-02"):                  10,
			day.AddDate(0, 0, 1).Format("2006-01-02"): 5,
		},
		hourly: map[string]int64{
			day.Format(time.RFC3339) + "/" + day.Add(24*time.Hour).Format(time.RFC3339):   300,
			start.Format(time.RFC3339) + "/" + day.Add(24*time.Hour).Format(time.RFC3339): 200,
		},
		models: map[string]int64{day.Format("2006-01-02"): 10},
	})
	defer openai.Close()
	t.Cleanup(deviMonReplaceOpenAIBase(t, openai.URL+"/v1"))

	snapshot, err := collectDeviMon(context.Background(), nil, false)
	require.NoError(t, err)
	require.Len(t, snapshot.Accounts, 1)
	account := snapshot.Accounts[0]
	assert.Equal(t, "owner@example.com", account.Email)
	assert.Equal(t, end.Format(time.RFC3339), account.RenewAt)
	assert.Equal(t, start.Format(time.RFC3339), account.RenewStart)
	require.NotNil(t, account.APIBalance)
	assert.InDelta(t, 10*200.0/300.0+5, account.APIBalance.SpentUSD, 1e-9)
	assert.Equal(t, start.Unix(), account.APIBalance.CycleStartAt)
	assert.Equal(t, 200.0, account.APIBalance.LimitUSD)
	seedDeviMonSnapshot(t, snapshot)
	keys, err := GetDeviMonChannelKeys(t.Context(), channel.Id)
	require.NoError(t, err)
	require.Len(t, keys, 2)
	assert.Nil(t, keys[0].RemainingUSD)
	require.NotNil(t, keys[1].RemainingUSD)
	assert.Nil(t, keys[0].LimitUSD)
	require.NotNil(t, keys[1].LimitUSD)
	assert.Equal(t, 200.0, *keys[1].LimitUSD)
	require.NotNil(t, keys[1].SpentUSD)
	assert.InDelta(t, 11.666666667, *keys[1].SpentUSD, 1e-8)
	assert.InDelta(t, 188.333333333, *keys[1].RemainingUSD, 1e-8)
	assert.Equal(t, end.Unix(), keys[1].RenewAt)
	t.Cleanup(func() { model.SetKeyRenewals(nil) })
	channel.ChannelInfo.AutoKeyWeight = true
	channel.ChannelInfo.MultiKeyMode = "weighted"
	require.NoError(t, SyncDeviMonKeyRenewals(t.Context()))
	assert.Equal(t, 1, channel.KeyWeights(channel.GetKeys(), time.Now())[1].Multiplier)
	account.APIBalance.RemainingUSD = 0
	account.ObservedAtUS = time.Now().UnixMicro()
	require.NoError(t, saveDeviMonReading(t.Context(), account.Email, account.ObservedAtUS, deviMonReading{Account: &account}))
	require.NoError(t, SyncDeviMonKeyRenewals(t.Context()))
	assert.True(t, channel.KeyWeights(channel.GetKeys(), time.Now())[1].Exhausted)
	account.ObservedAtUS = time.Now().UnixMicro()
	account.RenewAt = time.Now().Add(48 * time.Hour).Format(time.RFC3339)
	require.NoError(t, saveDeviMonReading(t.Context(), account.Email, account.ObservedAtUS, deviMonReading{Account: &account}))
	require.NoError(t, SyncDeviMonKeyRenewals(t.Context()))
	assert.Equal(t, 15, channel.KeyWeights(channel.GetKeys(), time.Now())[1].Multiplier)
	link.KeyRef = channel.KeyRef("inference-a")
	require.NoError(t, SaveDeviMonOpenAILink(t.Context(), "owner@example.com", "", 200, link))
	keys, err = GetDeviMonChannelKeys(t.Context(), channel.Id)
	require.NoError(t, err)
	assert.Nil(t, keys[0].RemainingUSD)
	assert.Nil(t, keys[1].RemainingUSD)
	require.NoError(t, SyncDeviMonKeyRenewals(t.Context()))
	assert.Zero(t, channel.KeyWeights(channel.GetKeys(), time.Now())[1])
	assert.Equal(t, 15, channel.KeyWeights(channel.GetKeys(), time.Now())[0].Multiplier)
	account.ObservedAtUS++
	account.RenewAt = time.Now().Add(29 * 24 * time.Hour).Format(time.RFC3339)
	require.NoError(t, saveDeviMonReading(t.Context(), account.Email, account.ObservedAtUS, deviMonReading{Account: &account}))
	require.NoError(t, SyncDeviMonKeyRenewals(t.Context()))
	assert.Equal(t, 1, channel.KeyWeights(channel.GetKeys(), time.Now())[0].Multiplier)
	require.NoError(t, DeviMonForgetOpenAIAccount(t.Context(), account.Email))
	require.NoError(t, SyncDeviMonKeyRenewals(t.Context()))
	assert.Zero(t, channel.KeyWeights(channel.GetKeys(), time.Now())[0])
}

// An account without a stored key keeps the row it had before this feature.
func TestDeviMonCollectionLeavesUnconfiguredAccountsAlone(t *testing.T) {
	require.NoError(t, model.DB.AutoMigrate(&model.DeviMonOpenAIAccount{}, &model.DeviMonChatGPTAccount{}))
	t.Cleanup(func() {
		require.NoError(t, model.DeleteDeviMonOpenAIAccount(context.Background(), "plain@example.com"))
	})
	upstream := deviMonFakeUpstream(t, map[string]any{
		"files": []any{deviMonTestAccount("plain@example.com", "idx-plain", "acct-plain", "2026-12-18T05:49:34+00:00")},
		"idx-plain": map[string]string{
			"usage":        `{"plan_type":"pro","account_id":"acct-plain","rate_limit":{"primary_window":{"used_percent":25,"reset_at":1795865529}},"credits":{"balance":"22824.03","unlimited":false}}`,
			"cards":        `{}`,
			"subscription": `{"active_until":"2026-12-18T05:49:34Z"}`,
		},
	})
	defer upstream.Close()
	t.Cleanup(deviMonReplaceBase(t, upstream.URL))

	snapshot, err := collectDeviMon(context.Background(), nil, false)
	require.NoError(t, err)
	require.Len(t, snapshot.Accounts, 1)
	assert.Nil(t, snapshot.Accounts[0].APIBalance)
}

// deviMonOpenAITestDB gives the balance tests a real SQLite handle, which is
// the dialect the gateway runs on by default.
func deviMonOpenAITestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	return db
}

func deviMonReplaceOpenAIBase(t *testing.T, base string) func() {
	t.Helper()
	previous := deviMonOpenAIBase
	deviMonOpenAIBase = base
	return func() { deviMonOpenAIBase = previous }
}

func mustEncryptDeviMonKey(t *testing.T, key string) string {
	t.Helper()
	encrypted, err := common.EncryptCredential(key)
	require.NoError(t, err)
	return encrypted
}
