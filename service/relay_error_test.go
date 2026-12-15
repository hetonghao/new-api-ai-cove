package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestShouldRetryRelayErrorHonorsChannelPinOnChannelError(t *testing.T) {
	err := types.NewError(errors.New("channel failed"), types.ErrorCodeChannelNoAvailableKey)
	for _, test := range []struct {
		name      string
		pin       *dto.ChannelPin
		wantRetry bool
	}{
		{name: "unrestricted channel error", wantRetry: true},
		{
			name: "single attempt pin suppresses channel error retry",
			pin: &dto.ChannelPin{
				ChannelId: 1, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt,
			},
			wantRetry: false,
		},
		{
			name: "origin task pin permits retry on the same channel",
			pin: &dto.ChannelPin{
				ChannelId: 1, Source: dto.PinSourceOriginTask, Rank: dto.PinRankOriginTask, RetryMode: dto.PinRetrySameChannel,
			},
			wantRetry: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			if test.pin != nil {
				GetChannelConstraints(c).AddPin(*test.pin)
			}
			assert.Equal(t, test.wantRetry, ShouldRetryRelayError(c, err, 1))
		})
	}
}

func TestProcessChannelErrorMasksDisableReasonAndNotification(t *testing.T) {
	previousDB, previousType := model.DB, common.MainDatabaseType()
	previousCache, previousRedis := common.MemoryCacheEnabled, common.RedisEnabled
	previousAutoDisable, previousErrorLog := common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled
	previousNotifyLimit := constant.NotifyLimitCount
	previousClient, previousWorker := httpClient, system_setting.WorkerUrl
	fetch := system_setting.GetFetchSetting()
	previousFetch := *fetch
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.MemoryCacheEnabled, common.RedisEnabled = previousCache, previousRedis
		common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = previousAutoDisable, previousErrorLog
		constant.NotifyLimitCount = previousNotifyLimit
		httpClient, system_setting.WorkerUrl = previousClient, previousWorker
		*fetch = previousFetch
	})
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.User{}))
	model.DB = database
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled, common.RedisEnabled = false, false
	common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = true, false
	constant.NotifyLimitCount = 10
	channel := &model.Channel{Name: "relay-review", Key: "fixture-key", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "test-model", OtherSettings: `{"channel_status_notify_enabled":true}`}
	require.NoError(t, channel.Insert())
	notifications := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		notifications <- body
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	httpClient, system_setting.WorkerUrl = server.Client(), ""
	fetch.EnableSSRFProtection = false
	settings, err := common.Marshal(kitdto.UserSetting{NotifyType: kitdto.NotifyTypeWebhook, WebhookUrl: server.URL})
	require.NoError(t, err)
	root := &model.User{Username: "notification-test-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled, Setting: string(settings)}
	require.NoError(t, database.Create(root).Error)
	notifyKey := fmt.Sprintf("%d:%s:%s", root.Id, formatNotifyType(channel.Id, common.ChannelStatusAutoDisabled), time.Now().Format("2006010215"))
	notifyLimitStore.Delete(notifyKey)
	t.Cleanup(func() { notifyLimitStore.Delete(notifyKey) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://private.example.com")
	apiErr := types.NewErrorWithStatusCode(errors.New("upstream https://private.example.com/path?token=review-token api_key:review-secret"), types.ErrorCodeChannelNoAvailableKey, http.StatusUnauthorized)
	ProcessChannelError(c, types.ChannelError{ChannelId: channel.Id, ChannelName: channel.Name, AutoBan: true}, apiErr, nil)
	var notification WebhookPayload
	select {
	case payload := <-notifications:
		require.NoError(t, common.Unmarshal(payload, &notification))
	case <-time.After(5 * time.Second):
		t.Fatal("automatic channel-disable notification was not delivered")
	}
	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, loaded.Status)
	wantReason := "status_code=401, upstream https://***.com/***?token=*** api_key:***"
	assert.Equal(t, wantReason, loaded.GetOtherInfo()["status_reason"])
	assert.Contains(t, notification.Content, wantReason)
	assert.NotContains(t, notification.Content, "review-token")
	assert.NotContains(t, notification.Content, "review-secret")
	assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
}

func TestProcessChannelFailureSkipsAutoDisableForQualityInspection(t *testing.T) {
	previousDB, previousType := model.DB, common.MainDatabaseType()
	previousCache, previousRedis := common.MemoryCacheEnabled, common.RedisEnabled
	previousAutoDisable := common.AutomaticDisableChannelEnabled
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.MemoryCacheEnabled, common.RedisEnabled = previousCache, previousRedis
		common.AutomaticDisableChannelEnabled = previousAutoDisable
	})
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.User{}))
	model.DB = database
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled, common.RedisEnabled = false, false
	common.AutomaticDisableChannelEnabled = true
	channel := &model.Channel{Name: "inspection-exempt", Key: "fixture-key", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "test-model"}
	require.NoError(t, channel.Insert())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set(common.QualityInspectionHeader, "1")
	apiErr := types.NewError(errors.New("upstream 503"), types.ErrorCodeChannelNoAvailableKey)
	ProcessChannelError(c, types.ChannelError{ChannelId: channel.Id, ChannelName: channel.Name, AutoBan: true}, apiErr, nil)

	time.Sleep(300 * time.Millisecond)
	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, loaded.Status)
}

// Only addresses the admin configured are masked: a channel on the base URL
// new-api presets reaches a public official endpoint, and so do adaptors that
// build official endpoints themselves.
func TestUpstreamAddressesMaskOnlyConfiguredAddresses(t *testing.T) {
	for _, tc := range []struct {
		name        string
		channelType int
		baseURL     string
		origin      string
		proxyEnv    string
		message     string
		want        string
	}{
		{
			name:        "preset base URL stays readable",
			channelType: constant.ChannelTypeAnthropic,
			baseURL:     "https://api.anthropic.com",
			origin:      "https://api.anthropic.com",
			message:     "request to https://api.anthropic.com/v1/messages failed, see https://platform.claude.com/docs/en/build-with-claude/task-budgets",
			want:        "request to https://api.anthropic.com/v1/messages failed, see https://platform.claude.com/docs/en/build-with-claude/task-budgets",
		},
		{
			name:        "official endpoint built by the adaptor stays readable",
			channelType: constant.ChannelTypeVertexAi,
			origin:      "https://us-central1-aiplatform.googleapis.com",
			message:     "request to https://us-central1-aiplatform.googleapis.com/v1/projects failed",
			want:        "request to https://us-central1-aiplatform.googleapis.com/v1/projects failed",
		},
		{
			name:        "configured base URL is masked",
			channelType: constant.ChannelTypeOpenAI,
			baseURL:     "https://relay.private.example",
			origin:      "https://relay.private.example",
			message:     "request to https://relay.private.example/v1/chat/completions failed",
			want:        "request to https://***.example/***/***/*** failed",
		},
		{
			name:        "absolute Advanced Custom route is masked",
			channelType: constant.ChannelTypeAdvancedCustom,
			origin:      "https://route.private.example",
			message:     "dial tcp: lookup route.private.example: no such host",
			want:        "dial tcp: lookup ***.***.example: no such host",
		},
		{
			name:        "environment proxy is masked on a preset channel",
			channelType: constant.ChannelTypeAnthropic,
			baseURL:     "https://api.anthropic.com",
			proxyEnv:    "http://egress.private.invalid:8080",
			message:     "proxyconnect tcp: dial tcp: lookup egress.private.invalid: no such host",
			want:        "proxyconnect tcp: dial tcp: lookup ***.***.invalid: no such host",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", tc.proxyEnv)
			t.Setenv("HTTP_PROXY", "")
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			common.SetContextKey(c, constant.ContextKeyChannelType, tc.channelType)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, tc.baseURL)
			common.SetContextKey(c, constant.ContextKeyUpstreamRequestOrigin, tc.origin)
			apiErr := types.NewErrorWithStatusCode(errors.New(tc.message), types.ErrorCodeBadResponseStatusCode, http.StatusBadGateway)

			assert.Equal(t, tc.want, apiErr.ToOpenAIError(common.UpstreamAddresses(c)...).Message)
		})
	}
}

func TestDecideRelayRetryReasons(t *testing.T) {
	upstream := func(status int) *types.NewAPIError {
		return types.NewOpenAIError(errors.New("upstream"), types.ErrorCodeBadResponseStatusCode, status)
	}
	for _, tc := range []struct {
		name    string
		err     *types.NewAPIError
		retries int
		setup   func(*gin.Context)
		want    PolicyDecision
	}{
		{name: "retry status matched", err: upstream(http.StatusTooManyRequests), retries: 1, want: PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "global"}},
		{name: "status outside retry rules", err: upstream(http.StatusBadRequest), retries: 1, want: PolicyDecision{Action: "stop", Reason: "status_not_retryable", Source: "global"}},
		{name: "attempt budget exhausted", err: upstream(http.StatusTooManyRequests), retries: 0, want: PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}},
		{name: "always skipped status", err: upstream(http.StatusGatewayTimeout), retries: 1, want: PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}},
		{name: "success status never retries", err: upstream(http.StatusOK), retries: 1, want: PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}},
		{name: "skip retry error", err: types.NewErrorWithStatusCode(errors.New("local"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry()), retries: 1, want: PolicyDecision{Action: "stop", Reason: "non_retryable_error", Source: "system"}},
		{name: "channel error retries within budget", err: types.NewError(errors.New("no key"), types.ErrorCodeChannelNoAvailableKey), retries: 1, want: PolicyDecision{Action: "retry", Reason: "channel_error", Source: "system"}},
		// 预算耗尽优先于渠道错误：WebSocket 容量回退与计费重绑依赖这条安全边界。
		{name: "channel error honors exhausted budget", err: types.NewError(errors.New("no key"), types.ErrorCodeChannelNoAvailableKey), retries: 0, want: PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}},
		{name: "channel error honors skip retry", err: types.NewError(errors.New("no key"), types.ErrorCodeChannelNoAvailableKey, types.ErrOptionWithSkipRetry()), retries: 1, want: PolicyDecision{Action: "stop", Reason: "non_retryable_error", Source: "system"}},
		{name: "single attempt pin", err: upstream(http.StatusTooManyRequests), retries: 1, setup: func(c *gin.Context) {
			GetChannelConstraints(c).AddPin(dto.ChannelPin{ChannelId: 1, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt})
		}, want: PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}},
		{name: "strict session", err: upstream(http.StatusTooManyRequests), retries: 1, setup: func(c *gin.Context) {
			c.Set(ginKeyChannelAffinitySkipRetry, true)
			RequestPolicy(c).SessionModeSource = "global"
		}, want: PolicyDecision{Action: "stop", Reason: "strict_session", Source: "global"}},
		{name: "nil error", retries: 1, want: PolicyDecision{Action: "stop", Reason: "request_completed", Source: "system"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			if tc.setup != nil {
				tc.setup(c)
			}
			decision := DecideRelayRetry(c, tc.err, tc.retries)
			assert.Equal(t, tc.want, decision)
			assert.Equal(t, tc.want.Action == "retry", ShouldRetryRelayError(c, tc.err, tc.retries))
		})
	}
}

func TestRequestPolicyEventsReachLogAdminInfo(t *testing.T) {
	previousAutoDisable := common.AutomaticDisableChannelEnabled
	common.AutomaticDisableChannelEnabled = true
	t.Cleanup(func() { common.AutomaticDisableChannelEnabled = previousAutoDisable })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("auto_ban", true)
	c.Set("channel_id", 7)
	state := RequestPolicy(c)
	state.BeginAttempt(&model.Channel{Id: 7}, "default")
	apiErr := types.NewOpenAIError(errors.New("invalid credential"), types.ErrorCodeBadResponseStatusCode, http.StatusUnauthorized)
	RecordPolicyFailure(c, 7, apiErr, DecideRelayRetry(c, apiErr, 0))

	failed := model.NewLogOther()
	AppendRelayLogAdminInfo(c, nil, failed)
	events, ok := failed.Snapshot()["admin_info"].(map[string]any)["request_policy"].([]PolicyEvent)
	require.True(t, ok, "a failed relay exposes its decision events to administrators")
	require.Len(t, events, 3)
	assert.Equal(t, PolicyDecision{Action: "attempt", Reason: "channel_selected", Source: "routing"}, events[0].Decision)
	assert.Equal(t, "default", events[0].Group)
	assert.Equal(t, PolicyDecision{Action: "failure", Reason: "upstream_failure", Source: "upstream"}, events[1].Decision)
	assert.Equal(t, http.StatusUnauthorized, events[1].Status)
	assert.Equal(t, PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}, events[2].Decision)
	assert.Equal(t, "channel_disable_requested", events[2].Health, "the health entry follows the automatic disable rules")
	common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, true)
	RecordPolicyFailure(c, 7, apiErr, DecideRelayRetry(c, apiErr, 0))
	assert.Equal(t, "key_disable_requested", state.Events()[4].Health)

	state.BeginAttempt(&model.Channel{Id: 8}, "default")
	c.Set("channel_id", 8)
	MarkRequestPolicySuccess(c, nil)
	MarkRequestPolicySuccess(c, nil)
	succeeded := model.NewLogOther()
	AppendRelayLogAdminInfo(c, nil, succeeded)
	events, ok = succeeded.Snapshot()["admin_info"].(map[string]any)["request_policy"].([]PolicyEvent)
	require.True(t, ok, "a successful relay exposes its decision events to administrators")
	require.Len(t, events, 7, "the outcome is recorded once")
	assert.Equal(t, PolicyDecision{Action: "success", Reason: "request_completed", Source: "upstream"}, events[6].Decision)
	assert.Equal(t, 8, events[6].ChannelID)
	assert.Equal(t, 2, events[6].Attempt)
	assert.True(t, state.Successful)

	untouched, _ := gin.CreateTestContext(httptest.NewRecorder())
	other := model.NewLogOther()
	AppendRelayLogAdminInfo(untouched, nil, other)
	assert.NotContains(t, other.Snapshot()["admin_info"], "request_policy", "requests without decisions do not carry an empty record")
}

func TestAppendErrorRequestBodySnapshotRecordsShapeNotPayload(t *testing.T) {
	previous := constant.ErrorLogRequestBodySnapshotEnabled
	constant.ErrorLogRequestBodySnapshotEnabled = true
	t.Cleanup(func() { constant.ErrorLogRequestBodySnapshotEnabled = previous })

	body := `{"model":"gpt-6-sol","messages":[{"role":"user","content":"hello"}],"stream":true}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))

	other := model.NewLogOther()
	AppendErrorRequestBodySnapshot(c, other)
	admin := other.Snapshot()["admin_info"].(map[string]any)

	assert.Equal(t, len(body), admin["error_body_bytes"])
	assert.Equal(t, []string{"messages", "model", "stream"}, admin["error_body_fields"])
	assert.Equal(t, body, admin["error_body_head"], "a small body is captured whole")
}

func TestAppendErrorRequestBodySnapshotDisablingLeavesNoTrace(t *testing.T) {
	previous := constant.ErrorLogRequestBodySnapshotEnabled
	constant.ErrorLogRequestBodySnapshotEnabled = false
	t.Cleanup(func() { constant.ErrorLogRequestBodySnapshotEnabled = previous })

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-6-sol"}`))

	other := model.NewLogOther()
	AppendErrorRequestBodySnapshot(c, other)
	assert.NotContains(t, other.Snapshot(), "admin_info", "disabled snapshotting writes nothing at all")
}

func TestTruncateErrorBodyHeadKeepsValidUTF8(t *testing.T) {
	// A multi-byte rune straddling the limit must not be split.
	body := []byte(strings.Repeat("能", 10))
	head := truncateErrorBodyHead(body, 4)
	assert.True(t, utf8.ValidString(head), "truncated head stays valid UTF-8")
	assert.LessOrEqual(t, len(head), 4)
}

// Automatic disabling only reacts to failures that say something about the
// channel. Errors new-api raised itself before or without an upstream answer
// never disable it, even when their text matches a disable keyword, while
// upstream credential failures and channel errors still do.
func TestShouldDisableChannelIgnoresLocalErrors(t *testing.T) {
	previousAutoDisable := common.AutomaticDisableChannelEnabled
	common.AutomaticDisableChannelEnabled = true
	t.Cleanup(func() { common.AutomaticDisableChannelEnabled = previousAutoDisable })
	upstreamKeyErr := types.WithOpenAIError(types.OpenAIError{Message: "Incorrect API key provided", Type: "invalid_request_error", Code: "invalid_api_key"}, http.StatusUnauthorized)
	for _, tc := range []struct {
		name        string
		err         *types.NewAPIError
		source      string
		wantDisable bool
		wantRetry   bool
	}{
		{name: "upstream invalid key", err: upstreamKeyErr, source: "upstream", wantDisable: true, wantRetry: true},
		{name: "upstream keyword in a 403 response", err: types.NewOpenAIError(errors.New("Permission denied"), types.ErrorCodeBadResponseStatusCode, http.StatusForbidden), source: "upstream", wantDisable: true, wantRetry: true},
		{name: "upstream keyword in an adaptor-parsed body", err: types.NewError(errors.New("Your credit balance is too low"), types.ErrorCodeBadResponseBody), source: "upstream", wantDisable: true, wantRetry: false},
		{name: "channel key error", err: types.NewError(errors.New("invalid auth"), types.ErrorCodeChannelInvalidKey), source: "channel", wantDisable: true, wantRetry: true},
		{name: "channel model mapping error", err: types.NewError(errors.New("bad mapping"), types.ErrorCodeChannelModelMappedError), source: "channel", wantDisable: true, wantRetry: true},
		{name: "channel model mapping error marked non-retryable", err: types.NewError(errors.New("bad mapping"), types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry()), source: "channel", wantDisable: true, wantRetry: false},
		{name: "local 401 from request conversion", err: types.NewErrorWithStatusCode(errors.New("bad image"), types.ErrorCodeConvertRequestFailed, http.StatusUnauthorized), source: "local", wantDisable: false, wantRetry: true},
		{name: "local error carrying a disable keyword from client input", err: types.NewError(errors.New("fetch https://x.invalid/Permission denied failed"), types.ErrorCodeConvertRequestFailed), source: "local", wantDisable: false, wantRetry: true},
		{name: "override condition type mismatch", err: types.NewErrorWithStatusCode(errors.New("comparison failed for path temperature"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry()), source: "local", wantDisable: false, wantRetry: false},
		{name: "local wrapper around an upstream key error", err: types.NewErrorWithStatusCode(upstreamKeyErr, types.ErrorCodeInvalidRequest, http.StatusUnauthorized), source: "upstream", wantDisable: true, wantRetry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			assert.Equal(t, tc.source, RelayErrorSource(tc.err))
			assert.Equal(t, tc.wantDisable, ShouldDisableChannel(tc.err, constant.ChannelTypeOpenAI))
			assert.Equal(t, tc.wantRetry, DecideRelayRetry(c, tc.err, 1).Action == "retry")

			c.Set("auto_ban", true)
			RecordPolicyFailure(c, 7, tc.err, DecideRelayRetry(c, tc.err, 1))
			events := RequestPolicy(c).Events()
			require.Len(t, events, 2)
			assert.Equal(t, tc.source, events[0].ErrorSource)
			wantHealth := "unchanged"
			if tc.wantDisable {
				wantHealth = "channel_disable_requested"
			}
			assert.Equal(t, wantHealth, events[1].Health, "the logged health matches the disable decision")
		})
	}
}

func TestOpenAIRateLimitDoesNotDisableHealthyKeys(t *testing.T) {
	old, codes := common.AutomaticDisableChannelEnabled, operation_setting.AutomaticDisableStatusCodeRanges
	common.AutomaticDisableChannelEnabled = true
	operation_setting.AutomaticDisableStatusCodeRanges = []operation_setting.StatusCodeRange{{Start: 429, End: 429}}
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, operation_setting.AutomaticDisableStatusCodeRanges = old, codes
	})
	for _, tc := range []struct {
		code, msg string
		disable   bool
	}{
		{"rate_limit_exceeded", "Request too large for model on tokens per min (TPM): Limit 100000, Requested 155122. Visit billing.", false},
		{"rate_limit_exceeded", "TPM limit reached", false},
		{"insufficient_quota", "You exceeded your current quota", true},
		{"rate_limit_exceeded", "Your credit balance is too low", true},
		{"unknown", "rejected", true},
	} {
		err := types.WithOpenAIError(types.OpenAIError{Code: tc.code, Message: tc.msg}, 429)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("channel_type", constant.ChannelTypeOpenAI)
		c.Set("auto_ban", true)
		RecordPolicyFailure(c, 1, err, DecideRelayRetry(c, err, 1))
		assert.Equal(t, tc.disable, RequestPolicy(c).Events()[1].Health == "channel_disable_requested", tc.msg)
	}
}

func TestOpenAIRateAdmission(t *testing.T) {
	server := useRiskModerationMiniRedis(t)
	server.SetTime(time.Unix(1700000000, 0))
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, Organization: "org-a", ApiKey: "key-a", UpstreamModelName: "example"}, Request: &kitdto.OpenAIResponsesRequest{}}
	info.SetEstimatePromptTokens(50)
	attempt := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
		return c
	}
	req := httptest.NewRequest("POST", "https://api.openai.com/v1/responses", nil)
	req.Header.Set("OpenAI-Organization", info.Organization)
	c := attempt()
	require.Nil(t, AdmitOpenAI(c, info, req))
	h := http.Header{}
	h.Set("X-RateLimit-Limit-Tokens", "100")
	h.Set("X-RateLimit-Remaining-Tokens", "60")
	h.Set("X-RateLimit-Limit-Requests", "10")
	h.Set("X-RateLimit-Remaining-Requests", "8")
	ObserveOpenAIHeaders(c, &http.Response{StatusCode: 200, Header: h})
	info.ApiKey = "key-b"
	require.Nil(t, AdmitOpenAI(attempt(), info, req))
	err := AdmitOpenAI(attempt(), info, req)
	require.NotNil(t, err)
	require.Equal(t, 429, err.StatusCode)
	info.SetEstimatePromptTokens(101)
	require.EqualValues(t, "request_too_large", AdmitOpenAI(attempt(), info, req).GetErrorCode())
	req.Header.Set("OpenAI-Organization", "org-b")
	require.Nil(t, AdmitOpenAI(attempt(), info, req))
	req.Header.Set("OpenAI-Organization", "org-a")
	info.SetEstimatePromptTokens(100)
	server.SetTime(time.Unix(1700000061, 0))
	require.Nil(t, AdmitOpenAI(attempt(), info, req), "a full bucket can serve a request at the limit")
}

func TestOpenAIConcurrentAdmissionAndCancellation(t *testing.T) {
	server := useRiskModerationMiniRedis(t)
	req := httptest.NewRequest("POST", "https://api.openai.com/v1/responses", nil)
	attempt := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = req.Clone(t.Context())
		return c
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ApiKey: "never-store-this", UpstreamModelName: "example"}, Request: &kitdto.OpenAIResponsesRequest{}}
	info.SetEstimatePromptTokens(10)
	c := attempt()
	require.Nil(t, AdmitOpenAI(c, info, req))
	h := http.Header{}
	h.Set("X-RateLimit-Limit-Requests", "3")
	h.Set("X-RateLimit-Remaining-Requests", "1")
	h.Set("OpenAI-Organization", "org-secret")
	ObserveOpenAIHeaders(c, &http.Response{StatusCode: 200, Header: h})
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for range 12 {
		wg.Go(func() {
			if AdmitOpenAI(attempt(), info, req) == nil {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, accepted.Load())
	for _, key := range server.Keys() {
		require.NotContains(t, key, "never-store-this")
		require.NotContains(t, key, "org-secret")
	}
	info.UpstreamModelName = "another"
	c = attempt()
	require.Nil(t, AdmitOpenAI(c, info, req))
	h.Set("Retry-After", "3")
	ObserveOpenAIHeaders(c, &http.Response{StatusCode: 429, Header: h})
	RecordOpenAIRateFailure(c, types.WithOpenAIError(types.OpenAIError{Code: "rate_limit_exceeded"}, 429))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c = attempt()
	c.Request = req.Clone(ctx)
	timer := time.AfterFunc(50*time.Millisecond, cancel)
	defer timer.Stop()
	start := time.Now()
	err := AdmitOpenAI(c, info, req)
	require.ErrorIs(t, err, context.Canceled)
	require.True(t, types.IsSkipRetryError(err))
	require.Less(t, time.Since(start), time.Second)
	require.Equal(t, "wait", RequestPolicy(c).Events()[0].Decision.Action)
}

func TestOpenAIRateUsesOutboundOverrides(t *testing.T) {
	useRiskModerationMiniRedis(t)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ApiKey: "original", Organization: "original", UpstreamModelName: "original", ParamOverride: map[string]any{"model": "actual"}}, Request: &kitdto.OpenAIResponsesRequest{}}
	call := func(limit int, org string) (*gin.Context, *types.NewAPIError) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
		req, err := http.NewRequest("POST", "https://api.openai.com/v1/responses", strings.NewReader(fmt.Sprintf(`{"model":"actual","max_output_tokens":%d,"input":"hello"}`, limit)))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer effective")
		req.Header.Set("OpenAI-Organization", org)
		return c, AdmitOpenAI(c, info, req)
	}
	c, err := call(10, "east")
	require.Nil(t, err)
	h := http.Header{}
	h.Set("X-RateLimit-Limit-Tokens", "100")
	h.Set("X-RateLimit-Remaining-Tokens", "90")
	ObserveOpenAIHeaders(c, &http.Response{StatusCode: 200, Header: h})
	info.ApiKey = "second"
	info.UpstreamModelName = "second"
	info.Organization = "second"
	_, err = call(101, "east")
	require.EqualValues(t, "request_too_large", err.GetErrorCode())
	_, err = call(101, "west")
	require.Nil(t, err)
}

func TestOpenAIWaitsWhenAlternativeHasNoBudget(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	useRiskModerationMiniRedis(t)
	common.RetryTimes = 1
	createChannelSelectAutoGroupsChannel(t, db, 2392, "default", "example")
	model.InitChannelCache()
	req := httptest.NewRequest("POST", "https://api.openai.com/v1/responses", nil)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ApiKey: "key-2392", UpstreamModelName: "example"}, UsingGroup: "default", Request: &kitdto.OpenAIResponsesRequest{}}
	setup := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = req.Clone(t.Context())
		c.Set("channel_type", constant.ChannelTypeOpenAI)
		return c
	}
	for _, tt := range []struct{ key, reset string }{{"key-2392", "30s"}, {"key-2391", "200ms"}} {
		info.ApiKey = tt.key
		c := setup()
		require.Nil(t, AdmitOpenAI(c, info, req))
		h := http.Header{}
		h.Set("X-RateLimit-Reset-Tokens", tt.reset)
		ObserveOpenAIHeaders(c, &http.Response{StatusCode: 429, Header: h})
		RecordOpenAIRateFailure(c, types.WithOpenAIError(types.OpenAIError{Code: "rate_limit_exceeded"}, 429))
	}
	c := setup()
	p := &RetryParam{Ctx: c, TokenGroup: "default", ModelName: "example", RequestPath: "/v1/responses"}
	p.RecordChannel(&model.Channel{Id: 2391})

	require.Nil(t, AdmitOpenAI(c, info, req))
	require.NotEmpty(t, RequestPolicy(c).Events())
}

func TestOpenAIRetryBudgetIsPerPool(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	c.Set("channel_type", constant.ChannelTypeOpenAI)
	req := httptest.NewRequest("POST", "https://api.openai.com/v1/responses", nil)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ApiKey: "key", UpstreamModelName: "example"}, Request: &kitdto.OpenAIResponsesRequest{}}
	useRiskModerationMiniRedis(t)
	req.Header.Set("OpenAI-Organization", "first")
	for range 2 {
		require.Nil(t, AdmitOpenAI(c, info, req))
		h := http.Header{}
		h.Set("X-RateLimit-Reset-Tokens", "1ms")
		ObserveOpenAIHeaders(c, &http.Response{StatusCode: 429, Header: h})
		err := types.WithOpenAIError(types.OpenAIError{Code: "rate_limit_exceeded"}, 429)
		RecordOpenAIRateFailure(c, err)
		require.True(t, ShouldRetryRelayError(c, err, 1), "other eligible pools must remain available")
	}
	require.EqualValues(t, "rate_limit_exceeded", AdmitOpenAI(c, info, req).GetErrorCode())
	req.Header.Set("OpenAI-Organization", "second")
	require.Nil(t, AdmitOpenAI(c, info, req))
}

func TestOpenAIProjectCooldownStaysInProject(t *testing.T) {
	useRiskModerationMiniRedis(t)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, ApiKey: "key", UpstreamModelName: "example"}, Request: &kitdto.OpenAIResponsesRequest{}}
	attempt := func(project string) (*gin.Context, *types.NewAPIError) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
		req := httptest.NewRequest("POST", "https://api.openai.com/v1/responses", nil)
		req.Header.Set("OpenAI-Organization", "shared")
		req.Header.Set("OpenAI-Project", project)
		return c, AdmitOpenAI(c, info, req)
	}
	c, err := attempt("a")
	require.Nil(t, err)
	h := http.Header{}
	h.Set("Retry-After", "30")
	h.Set("X-RateLimit-Remaining-Project-Tokens", "0")
	h.Set("X-RateLimit-Remaining-Tokens", "10000")
	ObserveOpenAIHeaders(c, &http.Response{StatusCode: 429, Header: h})
	RecordOpenAIRateFailure(c, types.WithOpenAIError(types.OpenAIError{Code: "rate_limit_exceeded"}, 429))
	_, err = attempt("a")
	require.EqualValues(t, "rate_limit_exceeded", err.GetErrorCode())
	_, err = attempt("b")
	require.Nil(t, err)
}
