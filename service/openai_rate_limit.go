package service

import (
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	rateTemporary = "rate_limit_exceeded"
	rateTooLarge  = "request_too_large"
)

func openAILimitKind(err *types.NewAPIError) string {
	if err == nil || (!err.IsUpstreamHTTP429() && err.StatusCode != http.StatusTooManyRequests) {
		return ""
	}
	upstream, ok := err.RelayError.(types.OpenAIError)
	if !ok || err.GetErrorType() != types.ErrorTypeOpenAIError {
		return ""
	}
	msg := strings.ToLower(upstream.Message)
	switch err.GetErrorCode() {
	case "insufficient_quota", "quota_exceeded", "billing_hard_limit_reached", "insufficient_balance":
		return ""
	}
	if upstream.Type == "insufficient_quota" || strings.Contains(msg, "exceeded your current quota") || strings.Contains(msg, "insufficient quota") || strings.Contains(msg, "insufficient balance") || strings.Contains(msg, "credit balance is too low") {
		return ""
	}
	if strings.Contains(msg, "request too large") && (strings.Contains(msg, "tokens per min") || strings.Contains(msg, "(tpm)")) {
		return rateTooLarge
	}
	if err.GetErrorCode() == rateTemporary || upstream.Type == "rate_limit_error" || strings.Contains(msg, "rate limit reached") && (strings.Contains(msg, "tokens per min") || strings.Contains(msg, "requests per min")) {
		return rateTemporary
	}
	return ""
}

//go:embed openai_rate_limit.lua
var rateLimitLua string
var openAIBudgets = redis.NewScript(rateLimitLua)

type poolRejection struct {
	until    time.Time
	attempts int
}

type openAIRateState struct {
	keys       []string
	scope      string
	retryAfter time.Duration
	headers    http.Header
	waited     time.Duration
	rejected   map[string]poolRejection

	retry *RetryParam
}

func rateKey(scope, id string) string {
	return fmt.Sprintf("openai:rate:%x", sha256.Sum256([]byte(scope+"/"+id)))
}

func openAIRateKeys(scope, credential, organization, projectID string) []string {
	key := rateKey(scope, "key/"+credential)
	org, project := key, key+":project"
	if organization != "" {
		org = rateKey(scope, "org/"+organization)
	}
	if projectID != "" {
		project = rateKey(scope, "project/"+projectID)
	}
	return []string{org, key, project}
}

// Only re-read rewritten requests. The replay cursor leaves the outbound body intact.
func openAIWireRequest(req *http.Request) (dto.Request, string) {
	body, err := req.GetBody()
	if err != nil {
		return nil, ""
	}
	defer body.Close()
	if strings.HasSuffix(req.URL.Path, "/responses") {
		var request dto.OpenAIResponsesRequest
		if common.DecodeJson(body, &request) == nil {
			return &request, request.Model
		}
	} else {
		var request dto.GeneralOpenAIRequest
		if common.DecodeJson(body, &request) == nil {
			return &request, request.Model
		}
	}
	return nil, ""
}

func AdmitOpenAI(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request) *types.NewAPIError {
	if info.GetChannelType() != constant.ChannelTypeOpenAI || info.IsChannelTest || info.UpstreamModelName == "" || info.ApiKey == "" {
		return nil
	}
	switch info.Request.(type) {
	case *dto.GeneralOpenAIRequest, *dto.OpenAIResponsesRequest:
	default:
		return nil
	}
	payload, modelName := info.Request, info.UpstreamModelName
	input := info.GetEstimatePromptTokens()
	if req.GetBody != nil && (len(info.ParamOverride) > 0 || len(info.RequestPluginSteps) > 0) {
		if wire, name := openAIWireRequest(req); wire != nil && name != "" {
			payload, modelName = wire, name
			input = tokenkit.Estimate(name, wire.GetTokenCountMeta().CombineText)
		}
	}
	var output uint
	switch request := payload.(type) {
	case *dto.GeneralOpenAIRequest:
		output = request.GetMaxTokens()
	case *dto.OpenAIResponsesRequest:
		if request.MaxOutputTokens != nil {
			output = *request.MaxOutputTokens
		}
	}
	state := &RequestPolicy(c).rate
	state.scope = req.URL.Host + "/" + modelName
	credential := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
	if credential == "" {
		credential = info.ApiKey
	}
	state.keys = openAIRateKeys(state.scope, credential, req.Header.Get("OpenAI-Organization"), req.Header.Get("OpenAI-Project"))
	refusal, rejected := state.rejection(state.keys)
	if rejected && refusal.until.IsZero() {
		return rateAdmissionError(rateTooLarge)
	}
	if refusal.attempts >= 2 {
		state.retryAfter = max(time.Second, time.Until(refusal.until))
		return rateAdmissionError(rateTemporary)
	}
	if input == 0 && !constant.CountToken && common.RedisEnabled && common.RDB != nil {
		input = tokenkit.Estimate(modelName, payload.GetTokenCountMeta().CombineText)
	}
	cost := max(uint(max(input, 1)), output)
	ctx := c.Request.Context()
	for {
		if ctx.Err() != nil {
			return types.NewError(ctx.Err(), types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
		}
		delay := time.Until(refusal.until)
		if delay <= 0 && common.RedisEnabled && common.RDB != nil {
			ms, err := openAIBudgets.Run(ctx, common.RDB, state.keys, cost, "").Int64()
			if err != nil {
				if ctx.Err() != nil {
					return types.NewError(ctx.Err(), types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
				}
				// A failed forecast must not take the upstream offline.
				logger.LogWarn(c, common.LogText("OpenAI rate forecast unavailable"))
				return nil
			}
			if ms != 0 && state.admitAlternateKey(c, info, req, cost) {
				return nil
			}
			if ms < 0 {
				return rateAdmissionError(rateTooLarge)
			}
			delay = time.Duration(ms) * time.Millisecond
		}
		if delay <= 0 {
			state.retryAfter = 0
			return nil
		}
		state.retryAfter = delay
		if delay > 5*time.Second-state.waited || c.Writer.Written() || state.hasAlternative(c, info, cost) {
			return rateAdmissionError(rateTemporary)
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			return rateAdmissionError(rateTemporary)
		}
		select {
		case rateWaiters <- struct{}{}:
		default:
			return rateAdmissionError(rateTemporary)
		}
		start := time.Now()
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
		<-rateWaiters
		waited := time.Since(start)
		state.waited += waited
		RequestPolicy(c).AddEvent(PolicyEvent{ChannelID: info.ChannelId, WaitMS: waited.Milliseconds(), Decision: PolicyDecision{Action: "wait", Reason: "upstream_rate_limit", Source: "routing"}})
	}
}

var rateWaiters = make(chan struct{}, 128)

func rateAdmissionError(kind string) *types.NewAPIError {
	return types.NewErrorWithStatusCode(errors.New(kind), types.ErrorCode(kind), http.StatusTooManyRequests)
}

func (state *openAIRateState) rejection(keys []string) (poolRejection, bool) {
	org, ok := state.rejected[keys[0]]
	project, hasProject := state.rejected[keys[2]]
	if !ok {
		return project, hasProject
	}
	if hasProject && !org.until.IsZero() {
		org.attempts = max(org.attempts, project.attempts)
		if project.until.After(org.until) {
			org.until = project.until
		}
	}
	return org, true
}

func (state *openAIRateState) ready(c *gin.Context, keys []string, cost uint) bool {
	if r, rejected := state.rejection(keys); rejected && (r.attempts >= 2 || r.until.IsZero() || time.Now().Before(r.until)) {
		return false
	}
	if !common.RedisEnabled || common.RDB == nil {
		return true
	}
	ms, err := openAIBudgets.Run(c.Request.Context(), common.RDB, keys, cost, "", "probe").Int64()
	return err == nil && ms == 0
}

// The first key was denied locally, before any upstream submission. Use the
// effective model and headers, reserving each candidate atomically. A denied
// reservation leaves all budgets unchanged and is not a failed relay attempt.
func (state *openAIRateState) admitAlternateKey(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request, cost uint) bool {
	if !info.ChannelIsMultiKey || state.retry == nil || RequestPolicy(c).Attempts != 1 || c.Writer.Written() ||
		!ShouldRetryRelayError(c, rateAdmissionError(rateTemporary), 1) || req.Header.Get("Authorization") != "Bearer "+info.ApiKey {
		return false
	}
	selected, _ := c.Get("selected_multi_key_channel")
	channel, ok := selected.(*model.Channel)
	if !ok || channel.Id != info.ChannelId || !channel.ChannelInfo.IsMultiKey || channel.ChannelInfo.MultiKeyRetries <= 0 {
		return false
	}
	// Only the adaptor's own bearer header may follow a key switch.
	for name, value := range relaycommon.GetEffectiveHeaderOverride(info) {
		template, _ := value.(string)
		if strings.EqualFold(strings.TrimSpace(name), "Authorization") || strings.Contains(template, "{api_key}") {
			return false
		}
	}
	excluded := map[[32]byte]struct{}{sha256.Sum256([]byte(info.ApiKey)): {}}
	for range channel.ChannelInfo.MultiKeyRetries {
		key, index, available := channel.SelectUntriedKey("", excluded)
		if !available {
			return false
		}
		excluded[sha256.Sum256([]byte(key))] = struct{}{}
		keys := openAIRateKeys(state.scope, key, req.Header.Get("OpenAI-Organization"), req.Header.Get("OpenAI-Project"))
		ms, err := openAIBudgets.Run(c.Request.Context(), common.RDB, keys, cost, "").Int64()
		if err != nil {
			return false
		}
		if ms != 0 {
			continue
		}
		RecordChannelAffinityKeyFailure(c, channel.Id)
		SetSelectedChannelKey(c, channel, key, index)
		info.ApiKey, info.ChannelMultiKeyIndex = key, index
		req.Header.Set("Authorization", "Bearer "+key)
		state.keys, state.retryAfter = keys, 0
		RequestPolicy(c).AddEvent(PolicyEvent{ChannelID: channel.Id, Decision: PolicyDecision{Action: "select", Reason: "key_budget_available", Source: "routing"}})
		return true
	}
	return false
}

func (state *openAIRateState) hasAlternative(c *gin.Context, info *relaycommon.RelayInfo, cost uint) bool {
	p := state.retry
	if p == nil || !ShouldRetryRelayError(c, rateAdmissionError(rateTemporary), 1) {
		return false
	}
	if info.ChannelIsMultiKey && state.keys[0] == state.keys[1] && RequestPolicy(c).Attempts == 1 {
		v, _ := c.Get("selected_multi_key_channel")
		if ch, ok := v.(*model.Channel); ok && ch.ChannelInfo.MultiKeyRetries > 0 {
			key, _, available := ch.SelectUntriedKey("", map[[32]byte]struct{}{sha256.Sum256([]byte(info.ApiKey)): {}})
			if available {
				return state.ready(c, openAIRateKeys(state.scope, key, "", ""), cost)
			}
		}
	}
	if p.GetRetry() >= common.RetryTimes {
		return false
	}
	var candidate *model.Channel
	var err error
	if p.TokenGroup == "auto" && common.GetContextKeyBool(c, constant.ContextKeyTokenCrossGroupRetry) {
		groups := GetRequestAutoGroups(c, common.GetContextKeyString(c, constant.ContextKeyUserGroup))
		candidate, _, _, err = selectRetryCandidateAcrossGroups(p, groups, common.GetContextKeyInt(c, constant.ContextKeyAutoGroupIndex))
	} else {
		candidate, err = model.GetRandomSatisfiedChannelWithSelection(info.UsingGroup, p.ModelName, 0, p.RequestPath, false, retryExcludedChannelIDs(p), channelSelectionFilters(c))
	}
	if err != nil || candidate == nil {
		return false
	}
	if candidate.Type != constant.ChannelTypeOpenAI {
		return true
	}
	// An override can change both the account and the cost. Keep the known short wait.
	if len(candidate.GetHeaderOverride()) > 0 || len(candidate.GetParamOverride()) > 0 || candidate.GetModelMapping() != "" && candidate.GetModelMapping() != "{}" {
		return false
	}
	base := candidate.GetBaseURL()
	if base == "" {
		base = constant.GetChannelBaseURL(candidate.Type)
	}
	endpoint, err := url.Parse(base)
	if err != nil {
		return false
	}
	key := candidate.Key
	if candidate.ChannelInfo.IsMultiKey {
		var ok bool
		key, _, ok = candidate.SelectUntriedKey(channelAffinityKeySeed(c), nil)
		if !ok {
			return false
		}
	}
	org := ""
	if candidate.OpenAIOrganization != nil {
		org = *candidate.OpenAIOrganization
	}
	return state.ready(c, openAIRateKeys(endpoint.Host+"/"+p.ModelName, key, org, ""), cost)
}

func ObserveOpenAIHeaders(c *gin.Context, resp *http.Response) {
	state := &RequestPolicy(c).rate
	if len(state.keys) == 0 {
		return
	}
	state.headers = resp.Header
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		state.update(c, resp.Header, false)
	}
}

func (state *openAIRateState) update(c *gin.Context, h http.Header, projectOnly bool) {
	if len(state.keys) == 0 || !common.RedisEnabled || common.RDB == nil {
		return
	}
	org := ""
	if id := h.Get("OpenAI-Organization"); id != "" && state.keys[0] == state.keys[1] {
		org = rateKey(state.scope, "org/"+id)
	}
	args := []any{0, org, state.retryAfter.Milliseconds()}
	changed := org != "" || state.retryAfter > 0
	for _, dimension := range []string{"requests", "tokens", "project-tokens"} {
		limit, e := strconv.ParseUint(h.Get("X-RateLimit-Limit-"+dimension), 10, 40)
		remaining, e2 := strconv.ParseUint(h.Get("X-RateLimit-Remaining-"+dimension), 10, 40)
		reset, _ := time.ParseDuration(h.Get("X-RateLimit-Reset-" + dimension))
		if e != nil || e2 != nil || remaining > limit {
			limit = 0
		}
		changed = changed || limit > 0
		args = append(args, limit, remaining, reset.Milliseconds())
	}
	if !changed {
		return
	}
	if projectOnly {
		args = append(args, "project")
	}
	if err := openAIBudgets.Run(c.Request.Context(), common.RDB, state.keys, args...).Err(); err != nil && c.Request.Context().Err() == nil {
		logger.LogWarn(c, common.LogText("OpenAI rate feedback unavailable"))
	}
}

var rateTPMLimit = regexp.MustCompile("(?i)limit +([0-9]+),? +requested +([0-9]+)")

func IsOpenAIRateError(c *gin.Context, err *types.NewAPIError) bool {
	if c == nil || err == nil || c.GetInt("channel_type") != constant.ChannelTypeOpenAI {
		return false
	}
	return openAILimitKind(err) != "" || (err.GetErrorType() == types.ErrorTypeNewAPIError && err.StatusCode == 429 && (err.GetErrorCode() == rateTooLarge || err.GetErrorCode() == rateTemporary))
}

func OpenAIRetryAfter(c *gin.Context, err *types.NewAPIError) int {
	if !IsOpenAIRateError(c, err) || err.StatusCode != http.StatusTooManyRequests {
		return 0
	}
	return int((RequestPolicy(c).rate.retryAfter + time.Second - 1) / time.Second)
}

func RecordOpenAIRateFailure(c *gin.Context, err *types.NewAPIError) {
	state := &RequestPolicy(c).rate
	if len(state.keys) == 0 {
		return
	}
	kind := openAILimitKind(err)
	if kind == "" {
		return
	}
	if state.rejected == nil {
		state.rejected = make(map[string]poolRejection)
	}
	if c.Writer.Written() || c.Request.Context().Err() != nil {
		types.ErrOptionWithSkipRetry()(err)
	}
	h := state.headers
	projectOnly := kind == rateTemporary && h.Get("X-RateLimit-Remaining-Project-Tokens") == "0" && h.Get("X-RateLimit-Remaining-Tokens") != "0" && h.Get("X-RateLimit-Remaining-Requests") != "0"
	if kind == rateTooLarge {
		state.rejected[state.keys[0]] = poolRejection{}
		if match := rateTPMLimit.FindStringSubmatch(err.Error()); match != nil && h.Get("X-RateLimit-Remaining-Tokens") == "" {
			h = h.Clone()
			if h == nil {
				h = make(http.Header)
			}
			h.Set("X-RateLimit-Limit-Tokens", match[1])
			h.Set("X-RateLimit-Remaining-Tokens", match[1])
		}
	} else {
		pool := state.keys[0]
		if projectOnly {
			pool = state.keys[2]
		}
		refusal := state.rejected[pool]
		refusal.attempts++
		delay := time.Duration(0)
		raw := h.Get("Retry-After")
		if seconds, e := strconv.ParseUint(raw, 10, 32); e == nil {
			delay = time.Duration(seconds) * time.Second
		} else if at, e := http.ParseTime(raw); e == nil {
			delay = time.Until(at)
		}
		if delay <= 0 {
			for _, key := range []string{"tokens", "requests", "project-tokens"} {
				if value := h.Get("X-RateLimit-Remaining-" + key); value != "" && value != "0" {
					continue
				}
				reset, _ := time.ParseDuration(h.Get("X-RateLimit-Reset-" + key))
				delay = max(delay, reset)
			}
		}
		if delay <= 0 {
			delay = (250 * time.Millisecond << min(refusal.attempts-1, 4)) + rand.N(250*time.Millisecond)
		}
		state.retryAfter = min(delay, 24*time.Hour)
		refusal.until = time.Now().Add(state.retryAfter)
		state.rejected[pool] = refusal
	}
	state.update(c, h, projectOnly)
}
