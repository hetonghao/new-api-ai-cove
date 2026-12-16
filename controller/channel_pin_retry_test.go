package controller

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaydto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func disableRetryTestMetrics(t *testing.T) {
	t.Helper()
	perfSetting := config.GlobalConfig.Get("perf_metrics_setting").(*perf_metrics_setting.PerfMetricsSetting)
	previousPerfEnabled := perfSetting.Enabled
	perfSetting.Enabled = false
	t.Cleanup(func() { perfSetting.Enabled = previousPerfEnabled })
}

func TestRelayMultiKeyChannelAffinity(t *testing.T) {
	require.NoError(t, i18n.Init())
	disableRetryTestMetrics(t)
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skipf("%s not configured", dialect.env)
			}
			for _, cached := range []bool{false, true} {
				t.Run(fmt.Sprintf("cache=%t", cached), func(t *testing.T) {
					db := setupResponsesWebSocketHandlerTest(t)
					if dialect.env != "" {
						db = modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
						require.NoError(t, db.AutoMigrate(&model.Log{}))
						require.NoError(t, db.Create(&model.User{Id: 42, Username: "responses-ws-test", Password: "responses-ws-test-password", Status: common.UserStatusEnabled, Quota: 1_000_000, Group: "default", Setting: `{"billing_preference":"wallet_only"}`}).Error)
						require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0}`))
						require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o-mini":0.075}`))
					}
					common.MemoryCacheEnabled = cached
					affinity := operation_setting.GetChannelAffinitySetting()
					previousAffinity, previousCount := *affinity, constant.CountToken
					previousRetryCodes := operation_setting.AutomaticRetryStatusCodesToString()
					*affinity = operation_setting.ChannelAffinitySetting{
						Enabled: true, SwitchOnSuccess: true, DefaultTTLSeconds: 60, MaxEntries: 100,
						Rules: []operation_setting.ChannelAffinityRule{{
							Name: t.Name(), ModelRegex: []string{"^gpt-4o-mini$"}, SessionMode: "prefer",
							KeySources: []operation_setting.ChannelAffinityKeySource{{Type: "request_header", Key: "X-Session"}},
						}},
					}
					constant.CountToken = false
					require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString("429"))
					t.Cleanup(func() {
						*affinity, constant.CountToken = previousAffinity, previousCount
						require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString(previousRetryCodes))
					})
					for _, session := range []string{t.Name(), t.Name() + "/legacy"} {
						t.Cleanup(func() {
							ctx := newPinRetryContext()
							ctx.Request.Header.Set("X-Session", session)
							service.GetPreferredChannelByAffinity(ctx, "gpt-4o-mini", "default")
							service.ClearCurrentChannelAffinityCache(ctx)
						})
					}
					require.NoError(t, db.AutoMigrate(&model.Token{}))
					require.NoError(t, db.Create(&model.Token{Id: 43, UserId: 42, Key: "affinity-test-token", Status: common.TokenStatusEnabled, UnlimitedQuota: true}).Error)

					selectedKeys := make(chan string, 4)
					var failStatus atomic.Int32
					var rejectFirstChannel atomic.Bool
					var pinChannel atomic.Bool
					upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						selectedKeys <- r.Header.Get("Authorization")
						w.Header().Set("Content-Type", "application/json")
						if rejectFirstChannel.Load() && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer primary-") {
							failStatus.Store(http.StatusTooManyRequests)
						}
						if status := failStatus.Swap(0); status != 0 {
							w.WriteHeader(int(status))
							_, _ = io.WriteString(w, `{"error":{"message":"rate limited","type":"rate_limit_error","code":"rate_limit_exceeded"}}`)
							return
						}
						_, _ = io.WriteString(w, `{"id":"chat-test","object":"chat.completion","model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
					}))
					t.Cleanup(upstream.Close)
					insertResponsesWebSocketTestChannel(t, db, responsesWebSocketTestChannel{id: 2401, baseURL: upstream.URL, priority: 100})
					require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 2401).Updates(map[string]any{
						"key": "key-a\nkey-b", "auto_ban": 0, "channel_info": model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling},
					}).Error)
					model.InitChannelCache()
					service.InitHttpClient()
					engine := gin.New()
					engine.POST("/v1/chat/completions", func(c *gin.Context) {
						common.SetContextKey(c, constant.ContextKeyUserId, 42)
						common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
						common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
						common.SetContextKey(c, constant.ContextKeyUserQuota, 1_000_000)
						common.SetContextKey(c, constant.ContextKeyUserSetting, relaydto.UserSetting{BillingPreference: "wallet_only"})
						common.SetContextKey(c, constant.ContextKeyTokenId, 43)
						common.SetContextKey(c, constant.ContextKeyTokenKey, "affinity-test-token")
						common.SetContextKey(c, constant.ContextKeyTokenGroup, "default")
						common.SetContextKey(c, constant.ContextKeyTokenUnlimited, true)
						if pinChannel.Load() {
							service.GetChannelConstraints(c).AddPin(dto.ChannelPin{ChannelId: 2401, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt})
						}
					}, middleware.Distribute(), func(c *gin.Context) { Relay(c, types.RelayFormatOpenAI) })

					send := func(session string) (int, []string) {
						request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello"}]}`))
						request.Header.Set("Content-Type", "application/json")
						request.Header.Set("X-Session", session)
						recorder := httptest.NewRecorder()
						engine.ServeHTTP(recorder, request)
						keys := make([]string, 0, len(selectedKeys))
						for len(selectedKeys) > 0 {
							keys = append(keys, <-selectedKeys)
						}
						return recorder.Code, keys
					}
					status, first := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					require.Len(t, first, 1)
					require.Contains(t, []string{"Bearer key-a", "Bearer key-b"}, first[0])
					status, second := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, first, second, "the same session should keep the same upstream key")

					failStatus.Store(http.StatusTooManyRequests)
					status, retried := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					require.Len(t, retried, 2)
					assert.Equal(t, first[0], retried[0])
					assert.NotEqual(t, retried[0], retried[1], "a retry on the same channel must avoid the failed key")

					setKeys := func(keys string, info model.ChannelInfo) {
						require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 2401).Updates(map[string]any{"key": keys, "channel_info": info}).Error)
						model.InitChannelCache()
					}
					info := model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling}
					setKeys("key-b\nkey-a", info)
					status, reordered := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, first, reordered, "reordering keys must retain the same credential")

					info.MultiKeyStatusList = map[int]int{0: common.ChannelStatusManuallyDisabled}
					setKeys("key-a\nkey-b", info)
					status, disabledZero := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, []string{"Bearer key-b"}, disabledZero)
					info.MultiKeyStatusList = map[int]int{1: common.ChannelStatusManuallyDisabled}
					setKeys("key-a\nkey-b", info)
					status, enabledZero := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, []string{"Bearer key-a"}, enabledZero)
					info.MultiKeyStatusList[0] = common.ChannelStatusManuallyDisabled
					setKeys("key-a\nkey-b", info)
					status, allDisabled := send(t.Name())
					assert.NotEqual(t, http.StatusOK, status)
					assert.Empty(t, allDisabled)

					info.MultiKeyStatusList = nil
					info.MultiKeySize = 1
					setKeys(strings.TrimPrefix(retried[1], "Bearer "), info)
					status, removed := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, []string{retried[1]}, removed, "a removed key must not be selected")
					failStatus.Store(http.StatusTooManyRequests)
					status, exhausted := send(t.Name())
					assert.Equal(t, http.StatusTooManyRequests, status)
					assert.Equal(t, []string{retried[1]}, exhausted, "the only failed key must not be retried")

					info.MultiKeySize = 2
					setKeys("key-a\nkey-b", info)
					status, ordinaryFirst := send("")
					require.Equal(t, http.StatusOK, status)
					status, ordinarySecond := send("")
					require.Equal(t, http.StatusOK, status)
					require.Len(t, ordinaryFirst, 1)
					require.Len(t, ordinarySecond, 1)
					assert.NotEqual(t, ordinaryFirst, ordinarySecond, "requests without a session rule retain polling")
					affinity.Rules[0].SessionMode = "off"
					status, offFirst := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					status, offSecond := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					require.Len(t, offFirst, 1)
					require.Len(t, offSecond, 1)
					assert.NotEqual(t, offFirst, offSecond, "a disabled session rule retains polling")
					affinity.Rules[0].SessionMode = "prefer"

					legacy := newPinRetryContext()
					legacy.Request.Header.Set("X-Session", t.Name()+"/legacy")
					_, found := service.GetPreferredChannelByAffinity(legacy, "gpt-4o-mini", "default")
					require.False(t, found)
					service.RecordChannelAffinity(legacy, 2401)
					status, legacyFirst := send(t.Name() + "/legacy")
					require.Equal(t, http.StatusOK, status)
					status, legacySecond := send(t.Name() + "/legacy")
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, legacyFirst, legacySecond, "legacy channel-only bindings must support key affinity")

					failStatus.Store(http.StatusBadRequest)
					status, nonRetryable := send(t.Name())
					assert.Equal(t, http.StatusBadRequest, status)
					assert.Len(t, nonRetryable, 1)
					common.RetryTimes = 0
					failStatus.Store(http.StatusTooManyRequests)
					status, noBudget := send(t.Name())
					assert.Equal(t, http.StatusTooManyRequests, status)
					assert.Len(t, noBudget, 1)
					common.RetryTimes = 1
					affinity.Rules[0].SessionMode = "strict"
					failStatus.Store(http.StatusTooManyRequests)
					status, strict := send(t.Name())
					assert.Equal(t, http.StatusTooManyRequests, status)
					assert.Len(t, strict, 1)
					affinity.Rules[0].SessionMode = "prefer"
					common.RetryTimes = 0
					setKeys("key-b\nkey-a\nkey-c", model.ChannelInfo{
						IsMultiKey: true, MultiKeySize: 3, MultiKeyMode: constant.MultiKeyModeWeighted, MultiKeyRetries: 1,
						KeyPolicies: map[int]model.ChannelKeyPolicy{1: {Priority: 10}, 0: {Priority: 5}, 2: {Priority: 1}},
					})
					failStatus.Store(http.StatusTooManyRequests)
					status, local := send("")
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, []string{"Bearer key-a", "Bearer key-b"}, local)
					common.RetryTimes = 1
					affinity.Rules[0].SessionMode = "strict"

					setKeys("key-single", model.ChannelInfo{})
					status, single := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, []string{"Bearer key-single"}, single)

					affinity.Rules[0].SessionMode = "prefer"
					setKeys("key-a\nkey-b", info)
					pinChannel.Store(true)
					status, pinnedFirst := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					status, pinnedSecond := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					require.Len(t, pinnedFirst, 1)
					require.Len(t, pinnedSecond, 1)
					assert.NotEqual(t, pinnedFirst, pinnedSecond, "a channel pin bypasses the session rule and retains polling")
					pinChannel.Store(false)
					insertResponsesWebSocketTestChannel(t, db, responsesWebSocketTestChannel{id: 2402, baseURL: upstream.URL, priority: 0})
					require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 2402).Updates(map[string]any{
						"key": "key-c\nkey-d", "auto_ban": 0, "channel_info": info,
					}).Error)
					model.InitChannelCache()
					failStatus.Store(http.StatusTooManyRequests)
					status, crossChannel := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					require.Len(t, crossChannel, 2)
					assert.Contains(t, []string{"Bearer key-a", "Bearer key-b"}, crossChannel[0])
					assert.Contains(t, []string{"Bearer key-c", "Bearer key-d"}, crossChannel[1])
					status, rebound := send(t.Name())
					require.Equal(t, http.StatusOK, status)
					assert.Equal(t, crossChannel[1:], rebound)
					rejectFirstChannel.Store(true)
					setKeys("primary-a\nprimary-b\nprimary-c", model.ChannelInfo{
						IsMultiKey: true, MultiKeySize: 3, MultiKeyMode: constant.MultiKeyModeWeighted, MultiKeyRetries: 1,
						KeyPolicies: map[int]model.ChannelKeyPolicy{0: {Priority: 10}, 1: {Priority: 5}},
					})
					status, attempts := send("")
					require.Equal(t, http.StatusOK, status)
					require.Len(t, attempts, 3)
					assert.Equal(t, []string{"Bearer primary-a", "Bearer primary-b"}, attempts[:2])
					assert.Contains(t, []string{"Bearer key-c", "Bearer key-d"}, attempts[2])

					var logs []model.Log
					require.NoError(t, db.Find(&logs).Error)
					for _, entry := range logs {
						for _, key := range []string{"key-a", "key-b", "key-c", "key-d", "key-single"} {
							assert.NotContains(t, entry.Other, key)
						}
					}
				})
			}
		})
	}
}

func TestResponsesWebSocketMultiKeyAffinityPreservesChannelBinding(t *testing.T) {
	require.NoError(t, i18n.Init())
	disableRetryTestMetrics(t)
	db := setupResponsesWebSocketHandlerTest(t)
	affinity := operation_setting.GetChannelAffinitySetting()
	previousAffinity, previousCount := *affinity, constant.CountToken
	previousRetryCodes := operation_setting.AutomaticRetryStatusCodesToString()
	*affinity = operation_setting.ChannelAffinitySetting{
		Enabled: true, SwitchOnSuccess: true, DefaultTTLSeconds: 60, MaxEntries: 100,
		Rules: []operation_setting.ChannelAffinityRule{{
			Name: t.Name(), ModelRegex: []string{"^gpt-4o-mini$"}, SessionMode: "prefer",
			KeySources: []operation_setting.ChannelAffinityKeySource{{Type: "request_header", Key: "X-Session"}},
		}},
	}
	constant.CountToken = false
	require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString("503"))
	t.Cleanup(func() {
		*affinity, constant.CountToken = previousAffinity, previousCount
		require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString(previousRetryCodes))
	})
	primaryKeys, fallbackKeys := make(chan string, 2), make(chan string, 2)
	var failFallback atomic.Bool
	var primaryRecovers, failSecondTurn, rejectHandshake atomic.Bool
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryKeys <- r.Header.Get("Authorization")
		if rejectHandshake.Swap(false) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer conn.Close()
		if _, _, err = conn.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		if primaryRecovers.Load() {
			assert.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`)))
			_, _, _ = conn.ReadMessage()
			return
		}
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(responsesWebSocketCapacityCloseCode, responsesWebSocketCapacityCloseReason), time.Now().Add(time.Second))
	}))
	t.Cleanup(primary.Close)
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackKeys <- r.Header.Get("Authorization")
		if failFallback.Swap(false) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer conn.Close()
		if _, _, err = conn.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		assert.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`)))
		if _, _, err = conn.ReadMessage(); err == nil && failSecondTurn.Load() {
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(responsesWebSocketCapacityCloseCode, responsesWebSocketCapacityCloseReason), time.Now().Add(time.Second))
		}
	}))
	t.Cleanup(fallback.Close)
	info := model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling}
	for _, spec := range []struct {
		id       int
		baseURL  string
		keys     string
		priority int64
	}{{2401, primary.URL, "primary-a\nprimary-b", 100}, {2402, fallback.URL, "fallback-a\nfallback-b", 0}} {
		insertResponsesWebSocketTestChannel(t, db, responsesWebSocketTestChannel{id: spec.id, baseURL: spec.baseURL, priority: spec.priority})
		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", spec.id).Updates(map[string]any{"key": spec.keys, "auto_ban": 0, "channel_info": info}).Error)
	}
	service.InitHttpClient()
	seed := newPinRetryContext()
	seed.Request.Header.Set("X-Session", t.Name())
	_, found := service.GetPreferredChannelByAffinity(seed, "gpt-4o-mini", "default")
	require.False(t, found)
	service.RecordChannelAffinity(seed, 2401)
	t.Cleanup(func() { service.ClearCurrentChannelAffinityCache(seed) })

	var firstPrimary, firstFallback string
	for attempt := range 2 {
		client := dialResponsesWebSocketTestClientWithContext(t, func(c *gin.Context) {
			c.Request.Header.Set("X-Session", t.Name())
		})
		require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-4o-mini","input":[]}`)))
		require.Contains(t, string(readResponsesWebSocketTestEvent(t, client)), `"type":"response.completed"`)
		closeResponsesWebSocketTestClient(client)
		primaryKey, fallbackKey := <-primaryKeys, <-fallbackKeys
		if attempt == 0 {
			firstPrimary, firstFallback = primaryKey, fallbackKey
		} else {
			assert.Equal(t, firstPrimary, primaryKey)
			assert.Equal(t, firstFallback, fallbackKey)
		}
		bound, exists := service.GetPreferredChannelByAffinity(seed, "gpt-4o-mini", "default")
		require.True(t, exists)
		require.Equal(t, 2401, bound, "WebSocket retry must not change existing channel binding behavior")
	}
	common.RetryTimes = 2
	failFallback.Store(true)
	client := dialResponsesWebSocketTestClientWithContext(t, func(c *gin.Context) {
		c.Request.Header.Set("X-Session", t.Name())
	})
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-4o-mini","input":[]}`)))
	require.Contains(t, string(readResponsesWebSocketTestEvent(t, client)), `"type":"response.completed"`)
	closeResponsesWebSocketTestClient(client)
	assert.Equal(t, firstPrimary, <-primaryKeys)
	assert.NotEqual(t, <-fallbackKeys, <-fallbackKeys, "a repeated WebSocket channel must avoid the failed key")

	common.RetryTimes = 1
	info.MultiKeySize = 1
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 2401).Updates(map[string]any{"key": "primary-a", "channel_info": info}).Error)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 2402).Updates(map[string]any{"key": "fallback-a", "channel_info": info}).Error)
	client = dialResponsesWebSocketTestClientWithContext(t, func(c *gin.Context) {
		c.Request.Header.Set("X-Session", t.Name())
	})
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-4o-mini","input":[]}`)))
	require.Contains(t, string(readResponsesWebSocketTestEvent(t, client)), `"type":"response.completed"`)
	primaryRecovers.Store(true)
	failSecondTurn.Store(true)
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-4o-mini","input":[]}`)))
	require.Contains(t, string(readResponsesWebSocketTestEvent(t, client)), `"type":"response.completed"`)
	closeResponsesWebSocketTestClient(client)
	assert.Equal(t, "Bearer primary-a", <-primaryKeys)
	assert.Equal(t, "Bearer primary-a", <-primaryKeys)
	assert.Equal(t, "Bearer fallback-a", <-fallbackKeys)

	common.RetryTimes = 0
	require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString("429"))
	info.MultiKeySize, info.MultiKeyRetries = 2, 1
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 2401).Updates(map[string]any{"key": "primary-a\nprimary-b", "channel_info": info}).Error)
	rejectHandshake.Store(true)
	client = dialResponsesWebSocketTestClientWithContext(t, func(c *gin.Context) { c.Request.Header.Set("X-Session", t.Name()) })
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-4o-mini","input":[]}`)))
	require.Contains(t, string(readResponsesWebSocketTestEvent(t, client)), `"type":"response.completed"`)
	closeResponsesWebSocketTestClient(client)
	require.Len(t, primaryKeys, 2)
	assert.NotEqual(t, <-primaryKeys, <-primaryKeys)
	assert.Empty(t, fallbackKeys)
}

func TestShouldRetryHonorsPinRetryMode(t *testing.T) {
	openaiErr := types.NewOpenAIError(errors.New("upstream"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError)

	c := newPinRetryContext()
	assert.True(t, service.ShouldRetryRelayError(c, openaiErr, 1))

	origin := newPinRetryContext()
	service.GetChannelConstraints(origin).AddPin(dto.ChannelPin{
		ChannelId: 2,
		Source:    dto.PinSourceOriginTask,
		Rank:      dto.PinRankOriginTask,
		RetryMode: dto.PinRetrySameChannel,
	})
	assert.True(t, service.ShouldRetryRelayError(origin, openaiErr, 1), "origin pin retries on the same channel")

	token := newPinRetryContext()
	service.GetChannelConstraints(token).AddPin(dto.ChannelPin{
		ChannelId: 1,
		Source:    dto.PinSourceToken,
		Rank:      dto.PinRankToken,
		RetryMode: dto.PinRetrySingleAttempt,
	})
	assert.Equal(t, service.PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}, service.DecideRelayRetry(token, openaiErr, 1), "token pin suppresses retry")
}

func TestShouldRetryTaskRelayHonorsPinRetryMode(t *testing.T) {
	taskErr := &dto.TaskError{StatusCode: http.StatusInternalServerError}

	c := newPinRetryContext()
	assert.Equal(t, "retry", decideTaskRetry(c, taskErr, 1).Action)

	origin := newPinRetryContext()
	service.GetChannelConstraints(origin).AddPin(dto.ChannelPin{
		ChannelId: 2,
		Source:    dto.PinSourceOriginTask,
		Rank:      dto.PinRankOriginTask,
		RetryMode: dto.PinRetrySameChannel,
	})
	assert.Equal(t, "retry", decideTaskRetry(origin, taskErr, 1).Action)

	token := newPinRetryContext()
	service.GetChannelConstraints(token).AddPin(dto.ChannelPin{
		ChannelId: 1,
		Source:    dto.PinSourceToken,
		Rank:      dto.PinRankToken,
		RetryMode: dto.PinRetrySingleAttempt,
	})
	assert.Equal(t, service.PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}, decideTaskRetry(token, taskErr, 1))
}

func TestSameChannelPinsMergeToStricterRetryMode(t *testing.T) {
	c := newPinRetryContext()
	constraints := service.GetChannelConstraints(c)
	constraints.AddPin(dto.ChannelPin{
		ChannelId: 7,
		Source:    dto.PinSourceOriginTask,
		Rank:      dto.PinRankOriginTask,
		RetryMode: dto.PinRetrySameChannel,
	})
	constraints.AddPin(dto.ChannelPin{
		ChannelId: 7,
		Source:    dto.PinSourceToken,
		Rank:      dto.PinRankToken,
		RetryMode: dto.PinRetrySingleAttempt,
	})
	pin, found, overridden := constraints.ResolvedPin()
	require.True(t, found)
	assert.Equal(t, 7, pin.ChannelId)
	assert.Equal(t, dto.PinRetrySingleAttempt, pin.RetryMode)
	assert.Empty(t, overridden)
	assert.False(t, service.ShouldRetryRelayError(c, types.NewOpenAIError(errors.New("upstream"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError), 1))
}

func newPinRetryContext() *gin.Context {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

func TestRequestPolicyConfigReturnsSettingsWithoutMigration(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	GetRequestPolicy(ctx)
	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.Contains(t, response.Data, "options")
	assert.NotContains(t, response.Data, "migration")
	assert.NotContains(t, response.Data, "differences")
}

func TestChannelAffinityRetryPriorities(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			dsn := ""
			if dialect.env != "" {
				dsn = os.Getenv(dialect.env)
				if dsn == "" {
					t.Skipf("%s not configured", dialect.env)
				}
			}
			db := modelManagementDB(t, dialect.kind, dsn)
			previousRetryTimes := common.RetryTimes
			previousGroups := setting.UserUsableGroups2JSONString()
			previousMaxGroups := setting.GetMaxTokenAutoGroups()
			affinity := operation_setting.GetChannelAffinitySetting()
			previousAffinity := *affinity
			t.Cleanup(func() {
				common.RetryTimes = previousRetryTimes
				*affinity = previousAffinity
				require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousGroups))
				require.NoError(t, setting.UpdateMaxTokenAutoGroups(fmt.Sprint(previousMaxGroups)))
			})
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","empty":"Empty"}`))
			require.NoError(t, setting.UpdateMaxTokenAutoGroups("2"))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"empty":1}`))
			const modelName = "affinity-retry-test"
			for _, spec := range []struct {
				id       int
				priority int64
				group    string
			}{{24, 4, "default"}, {27, 3, "default"}, {30, 2, "default"}, {34, 4, "vip"}, {37, 3, "vip"}} {
				channel := model.Channel{
					Id: spec.id, Name: fmt.Sprintf("channel-%d", spec.id), Type: constant.ChannelTypeOpenAI,
					Key: "test-only", Status: common.ChannelStatusEnabled, Models: modelName, Group: spec.group,
					Priority: common.GetPointer(spec.priority), Weight: common.GetPointer(uint(1)),
				}
				require.NoError(t, db.Create(&channel).Error)
				require.NoError(t, channel.AddAbilities(db))
			}
			for _, cached := range []bool{false, true} {
				common.MemoryCacheEnabled = cached
				model.InitChannelCache()
				for _, tc := range []struct {
					name, mode string
					binding    int
					retries    int
					autoGroups []string
					crossGroup bool
					want       []int
				}{
					{name: "ordinary routing", mode: "off", retries: 2, want: []int{24, 27, 30}},
					{name: "affinity miss", mode: "prefer", retries: 2, want: []int{24, 27, 30}},
					{name: "affinity hit", mode: "prefer", binding: 27, retries: 2, want: []int{27, 24, 27}},
					{name: "no retry budget", mode: "prefer", binding: 27, want: []int{27}},
					{name: "one retry", mode: "prefer", binding: 27, retries: 1, want: []int{27, 24}},
					{name: "strict session", mode: "strict", binding: 27, retries: 2, want: []int{27}},
					{name: "auto group", mode: "prefer", binding: 27, retries: 1, autoGroups: []string{"default", "vip"}, want: []int{27, 24}},
					// AI Cove keeps one logical retry budget across every auto group.
					{name: "cross group", mode: "prefer", binding: 27, retries: 1, autoGroups: []string{"default", "vip"}, crossGroup: true, want: []int{27, 24}},
					{name: "skip empty group", mode: "prefer", binding: 27, retries: 1, autoGroups: []string{"empty", "default"}, want: []int{27, 24}},
				} {
					t.Run(fmt.Sprintf("cache=%t/%s", cached, tc.name), func(t *testing.T) {
						common.RetryTimes = tc.retries
						*affinity = operation_setting.ChannelAffinitySetting{
							Enabled: true, DefaultTTLSeconds: 60, MaxEntries: 100,
							Rules: []operation_setting.ChannelAffinityRule{{
								Name: t.Name(), ModelRegex: []string{"^" + modelName + "$"}, SessionMode: tc.mode,
								KeySources: []operation_setting.ChannelAffinityKeySource{{Type: "request_header", Key: "X-Session"}},
							}},
						}
						ctx := newPinRetryContext()
						ctx.Request.Header.Set("X-Session", t.Name())
						group := "default"
						common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
						if tc.autoGroups != nil {
							group = "auto"
							common.SetContextKey(ctx, constant.ContextKeyTokenAutoGroups, tc.autoGroups)
							common.SetContextKey(ctx, constant.ContextKeyTokenCrossGroupRetry, tc.crossGroup)
						}
						if tc.binding != 0 {
							_, found := service.GetPreferredChannelByAffinity(ctx, modelName, group)
							require.False(t, found)
							service.RecordChannelAffinity(ctx, tc.binding)
							t.Cleanup(func() { service.ClearCurrentChannelAffinityCache(ctx) })
						}
						// HTTP distribution and the relay loop use separate RetryParam values.
						channel, _, selectionErr := service.SelectChannelForRequest(ctx, modelName, &service.RetryParam{Ctx: ctx, TokenGroup: group, ModelName: modelName})
						require.Nil(t, selectionErr)
						require.NotNil(t, channel)
						retry := &service.RetryParam{Ctx: ctx, TokenGroup: group, ModelName: modelName}
						upstreamErr := types.NewOpenAIError(errors.New("upstream failure"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError)
						var attempts []int
						for ; retry.GetRetry() <= common.RetryTimes; retry.IncreaseRetry() {
							if len(attempts) > 0 {
								var err error
								channel, _, err = service.CacheGetRandomSatisfiedChannel(retry)
								require.NoError(t, err)
								if channel == nil {
									break
								}
							}
							service.AppendUsedChannel(ctx, channel.Id)
							attempts = append(attempts, channel.Id)
							require.LessOrEqual(t, len(attempts), len(tc.want), "retry budget must not increase")
							if service.DecideRelayRetry(ctx, upstreamErr, common.RetryTimes-retry.GetRetry()).Action != "retry" {
								break
							}
						}
						assert.Equal(t, tc.want, attempts)
					})
				}
			}
		})
	}
}

func TestRequestPolicyRoutingDatabaseMatrix(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			dsn := ""
			if dialect.env != "" {
				dsn = os.Getenv(dialect.env)
				if dsn == "" {
					t.Skipf("%s not configured", dialect.env)
				}
			}
			db := modelManagementDB(t, dialect.kind, dsn)
			previousGroups := setting.UserUsableGroups2JSONString()
			previousRatios, err := common.Marshal(ratio_setting.GetGroupRatioCopy())
			require.NoError(t, err)
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default"}`))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
			t.Cleanup(func() {
				require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousGroups))
				require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(previousRatios)))
			})
			// Channel 1 holds the session binding but is no longer usable.
			channels := []model.Channel{
				{Id: 1, Name: "A", Type: 1, Key: "test-only", Status: common.ChannelStatusAutoDisabled, Models: "policy-test", Group: "default", Priority: common.GetPointer(int64(10))},
				{Id: 2, Name: "B", Type: 1, Key: "test-only", Status: common.ChannelStatusEnabled, Models: "policy-test", Group: "default", Priority: common.GetPointer(int64(5))},
			}
			for i := range channels {
				require.NoError(t, db.Create(&channels[i]).Error)
				require.NoError(t, channels[i].AddAbilities(db))
			}
			affinity := operation_setting.GetChannelAffinitySetting()
			previousAffinity := *affinity
			t.Cleanup(func() { *affinity = previousAffinity })
			for _, cached := range []bool{false, true} {
				for _, keep := range []bool{false, true} {
					for _, tc := range []struct {
						globalMode, ruleMode string
						blocked              bool
					}{
						{"strict", "inherit", true},
						{"prefer", "strict", true},
						{"prefer", "inherit", false},
						{"strict", "prefer", false},
					} {
						t.Run(fmt.Sprintf("cache=%t/keep=%t/global=%s/rule=%s", cached, keep, tc.globalMode, tc.ruleMode), func(t *testing.T) {
							common.MemoryCacheEnabled = cached
							model.InitChannelCache()
							snapshot, err := model.BuildRequestPolicy(map[string]string{
								"channel_affinity_setting.enabled":                  "true",
								"channel_affinity_setting.session_mode":             tc.globalMode,
								"channel_affinity_setting.keep_on_channel_disabled": fmt.Sprint(keep),
								"channel_affinity_setting.rules":                    fmt.Sprintf(`[{"name":"session","model_regex":[".*"],"key_sources":[{"type":"request_header","key":"X-Session"}],"session_mode":%q}]`, tc.ruleMode),
							})
							require.NoError(t, err)
							*affinity = snapshot.Affinity
							seed := newPinRetryContext()
							seed.Request.Header.Set("X-Session", t.Name())
							_, found := service.GetPreferredChannelByAffinity(seed, "policy-test", "default")
							require.False(t, found)
							seed.Set("channel_id", 1)
							service.RecordChannelAffinity(seed, 1)
							t.Cleanup(func() { service.ClearCurrentChannelAffinityCache(seed) })
							bound, found := service.GetPreferredChannelByAffinity(seed, "policy-test", "default")
							require.True(t, found)
							require.Equal(t, 1, bound)

							request := newPinRetryContext()
							request.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"policy-test"}`))
							request.Request.Header.Set("Content-Type", "application/json")
							request.Request.Header.Set("X-Session", t.Name())
							common.SetContextKey(request, constant.ContextKeyUsingGroup, "default")
							middleware.Distribute()(request)
							events := service.RequestPolicy(request).Events()
							assert.True(t, slices.ContainsFunc(events, func(event service.PolicyEvent) bool { return event.Decision.Reason == "session_rule_matched" }), "decision events are recorded for every request")
							bound, found = service.GetPreferredChannelByAffinity(seed, "policy-test", "default")
							if tc.blocked {
								assert.Equal(t, http.StatusServiceUnavailable, request.Writer.Status())
								assert.True(t, request.IsAborted())
								assert.Equal(t, keep, found, "binding retention is independent of strict request handling")
								if found {
									assert.Equal(t, 1, bound)
								}
								return
							}
							assert.False(t, request.IsAborted())
							assert.Equal(t, 2, common.GetContextKeyInt(request, constant.ContextKeyChannelId), "prefer falls back to the next eligible channel")
							require.True(t, found)
							assert.Equal(t, 2, bound, "a successful fallback rebinds the session")
						})
					}
				}
			}
		})
	}
}

func TestRelayOpenAIRateRecovery(t *testing.T) {
	disableRetryTestMetrics(t)
	require.NoError(t, i18n.Init())
	db := setupResponsesWebSocketHandlerTest(t)
	service.InitHttpClient()
	original := common.RDB
	server := miniredis.RunT(t)
	common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RedisEnabled = true
	t.Cleanup(func() { _ = common.RDB.Close(); common.RDB = original })
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch calls.Add(1) {
		case 5, 6, 7:
			w.Header().Set("X-RateLimit-Reset-Requests", "10ms")
			w.WriteHeader(429)
			_, _ = io.WriteString(w, `{"error":{"code":"rate_limit_exceeded","message":"RPM limit reached"}}`)
		case 1:
			w.Header().Set("Retry-After", "15")
			w.WriteHeader(429)
			_, _ = io.WriteString(w, `{"error":{"code":"rate_limit_exceeded","message":"Rate limit reached on tokens per min"}}`)
		case 2:
			w.WriteHeader(429)
			_, _ = io.WriteString(w, `{"error":{"code":"rate_limit_exceeded","message":"Request too large for model in organization private-org on tokens per min (TPM): Limit 100000, Requested 155122."}}`)
		case 3:
			w.Header().Set("x-ratelimit-reset-tokens", "60ms")
			w.WriteHeader(429)
			_, _ = io.WriteString(w, `{"error":{"code":"rate_limit_exceeded","message":"TPM limit reached"}}`)
		default:
			_, _ = io.WriteString(w, `{"id":"chat-test","object":"chat.completion","model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		}
	}))
	defer upstream.Close()
	insertResponsesWebSocketTestChannel(t, db, responsesWebSocketTestChannel{id: 2401, baseURL: upstream.URL, priority: 100})
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	require.NoError(t, db.Create(&model.Token{Id: 43, UserId: 42, Key: "rate-test", Status: common.TokenStatusEnabled, UnlimitedQuota: true}).Error)
	engine := gin.New()
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUserId, 42)
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		common.SetContextKey(c, constant.ContextKeyUserQuota, 1000000)
		common.SetContextKey(c, constant.ContextKeyUserSetting, relaydto.UserSetting{BillingPreference: "wallet_only"})
		common.SetContextKey(c, constant.ContextKeyTokenId, 43)
		common.SetContextKey(c, constant.ContextKeyTokenKey, "rate-test")
		common.SetContextKey(c, constant.ContextKeyTokenGroup, "default")
		common.SetContextKey(c, constant.ContextKeyTokenUnlimited, true)
	}, middleware.Distribute(), func(c *gin.Context) { Relay(c, types.RelayFormatOpenAI) })
	send := func(tokens int) *httptest.ResponseRecorder {
		request := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(fmt.Sprintf(`{"model":"gpt-4o-mini","max_tokens":%d,"messages":[{"role":"user","content":"hello"}]}`, tokens)))
		request.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, request)
		return w
	}
	w := send(20)
	require.Equal(t, 429, w.Code, w.Body.String())
	require.Equal(t, "15", w.Header().Get("Retry-After"))
	require.EqualValues(t, 1, calls.Load())
	require.Equal(t, 429, send(20).Code)
	require.EqualValues(t, 1, calls.Load())
	server.FastForward(16 * time.Second)
	for range 2 {
		w = send(155122)
		require.Equal(t, 429, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "request_too_large")
		require.NotContains(t, w.Body.String(), "private-org")
		require.Empty(t, w.Header().Get("Retry-After"))
	}
	require.EqualValues(t, 2, calls.Load())
	start := time.Now()
	w = send(20)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.GreaterOrEqual(t, time.Since(start), 50*time.Millisecond)
	require.Empty(t, w.Header().Get("Retry-After"))
	require.EqualValues(t, 4, calls.Load())
	common.RetryTimes = 4
	w = send(20)
	require.Equal(t, 429, w.Code)
	require.EqualValues(t, 6, calls.Load(), "a transient rejection can replay the same request only once on the same pool")
}

func TestRelayOpenAIKeyForecast(t *testing.T) {
	server := miniredis.RunT(t)
	server.SetTime(time.Unix(1700000000, 0))
	oldRedis, enabled := common.RDB, common.RedisEnabled
	oldCodes := operation_setting.AutomaticRetryStatusCodesToString()
	common.RDB, common.RedisEnabled = redis.NewClient(&redis.Options{Addr: server.Addr()}), true
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RDB, common.RedisEnabled = oldRedis, enabled
		require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString(oldCodes))
	})
	require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString("429"))
	ch := &model.Channel{Id: 76, Type: constant.ChannelTypeOpenAI, Key: "primary\nbackup", AutoBan: common.GetPointer(1), ChannelInfo: model.ChannelInfo{
		IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModeWeighted, MultiKeyRetries: 1,
		KeyPolicies: map[int]model.ChannelKeyPolicy{0: {Priority: 10}, 1: {SkipAutoDisable: true}},
	}}
	req := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/chat/completions", nil)
	seed := func(key string, left string) {
		c := newPinRetryContext()
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: ch.Type, ApiKey: key, UpstreamModelName: "example"}, Request: &relaydto.GeneralOpenAIRequest{}}
		info.SetEstimatePromptTokens(1)
		require.Nil(t, service.AdmitOpenAI(c, info, req))
		h := http.Header{}
		h.Set("X-RateLimit-Limit-Tokens", "100")
		h.Set("X-RateLimit-Remaining-Tokens", left)
		service.ObserveOpenAIHeaders(c, &http.Response{StatusCode: 200, Header: h})
	}
	seed("primary", "25")
	seed("backup", "70")
	selectKey := func(tokens int, mode string, want int, blocked bool) {
		t.Helper()
		c := newPinRetryContext()
		if mode == "pinned" {
			service.GetChannelConstraints(c).AddPin(dto.ChannelPin{ChannelId: ch.Id, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt})
		}
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, ch, "alias"))
		info := &relaycommon.RelayInfo{OriginModelName: "alias", Request: &relaydto.GeneralOpenAIRequest{Model: "example"}}
		info.SetEstimatePromptTokens(tokens)
		_, err := getChannel(c, info, &service.RetryParam{Ctx: c})
		require.Nil(t, err)
		info.InitChannelMeta(c)
		info.UpstreamModelName = "example"
		info.UseRuntimeHeadersOverride = true
		info.RuntimeHeadersOverride = map[string]any{"User-Agent": "test"}
		if mode == "override" {
			info.RuntimeHeadersOverride["Authorization"] = "Bearer primary"
		}
		wire := req.Clone(t.Context())
		wire.Header.Set("Authorization", "Bearer "+info.ApiKey)
		admissionErr := service.AdmitOpenAI(c, info, wire)
		if blocked {
			require.NotNil(t, admissionErr)
			assert.Equal(t, http.StatusTooManyRequests, admissionErr.StatusCode)
		} else {
			require.Nil(t, admissionErr)
		}
		assert.Equal(t, "Bearer "+ch.GetKeys()[want], wire.Header.Get("Authorization"))
		assert.Equal(t, want, common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex))
		assert.Equal(t, want, info.ChannelMultiKeyIndex)
		assert.Equal(t, ch.GetKeys()[want], info.ApiKey)
		assert.Equal(t, want == 0, common.GetContextKeyBool(c, constant.ContextKeyChannelAutoBan))
		assert.Equal(t, 1, service.RequestPolicy(c).Attempts)
	}
	selectKey(10, "", 0, false)
	selectKey(50, "pinned", 0, true)
	selectKey(50, "override", 0, true)
	selectKey(50, "", 1, false)
	selectKey(50, "", 0, true) // Both budgets are now short.
	server.SetTime(time.Unix(1700000061, 0))
	selectKey(50, "", 0, false)
}
