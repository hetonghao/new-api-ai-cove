package service

import (
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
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

type openAIRateState struct {
	keys       []string
	scope      string
	retryAfter time.Duration
	headers    http.Header
	waited     time.Duration
	rejected   map[string]time.Time
	retries    int
	retry      *RetryParam
}

func rateKey(scope, id string) string {
	return fmt.Sprintf("openai:rate:%x", sha256.Sum256([]byte(scope+"/"+id)))
}

func AdmitOpenAI(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request) *types.NewAPIError {
	if info.GetChannelType() != constant.ChannelTypeOpenAI || info.IsChannelTest || info.UpstreamModelName == "" || info.ApiKey == "" {
		return nil
	}
	var output uint
	switch request := info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		output = request.GetMaxTokens()
	case *dto.OpenAIResponsesRequest:
		if request.MaxOutputTokens != nil {
			output = *request.MaxOutputTokens
		}
	default:
		return nil
	}
	state := &RequestPolicy(c).rate
	state.scope = req.URL.Host + "/" + info.UpstreamModelName
	key := rateKey(state.scope, "key/"+info.ApiKey)
	org, project := key, key+":project"
	if info.Organization != "" {
		org = rateKey(state.scope, "org/"+info.Organization)
	}
	if id := req.Header.Get("OpenAI-Project"); id != "" {
		project = rateKey(state.scope, "project/"+id)
	}
	state.keys = []string{org, key, project}
	until, rejected := state.rejected[org]
	if rejected && until.IsZero() {
		return rateAdmissionError(rateTooLarge)
	}
	input := info.GetEstimatePromptTokens()
	if input == 0 && !constant.CountToken && common.RedisEnabled && common.RDB != nil {
		input = tokenkit.Estimate(info.UpstreamModelName, info.Request.GetTokenCountMeta().CombineText)
	}
	cost := max(uint(max(input, 1)), output)
	ctx := c.Request.Context()
	for {
		if ctx.Err() != nil {
			return types.NewError(ctx.Err(), types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
		}
		delay := time.Until(until)
		if delay <= 0 && common.RedisEnabled && common.RDB != nil {
			ms, err := openAIBudgets.Run(ctx, common.RDB, state.keys, cost, "").Int64()
			if err != nil {
				if ctx.Err() != nil {
					return types.NewError(ctx.Err(), types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
				}
				// A failed forecast must not take the upstream offline.
				logger.LogWarn(c, "OpenAI rate forecast unavailable")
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
		if delay > 5*time.Second-state.waited || c.Writer.Written() || state.hasAlternative(c, info) {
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

func (state *openAIRateState) hasAlternative(c *gin.Context, info *relaycommon.RelayInfo) bool {
	p := state.retry
	if p == nil || !ShouldRetryRelayError(c, rateAdmissionError(rateTemporary), 1) {
		return false
	}
	if info.ChannelIsMultiKey && info.Organization == "" && RequestPolicy(c).Attempts == 1 {
		v, _ := c.Get("selected_multi_key_channel")
		if ch, ok := v.(*model.Channel); ok && ch.ChannelInfo.MultiKeyRetries > 0 {
			_, _, available := ch.SelectUntriedKey("", map[[32]byte]struct{}{sha256.Sum256([]byte(info.ApiKey)): {}})
			if available {
				return true
			}
		}
	}
	if p.GetRetry() >= common.RetryTimes {
		return false
	}
	candidate, err := model.GetRandomSatisfiedChannelWithSelection(info.UsingGroup, p.ModelName, 0, p.RequestPath, false, retryExcludedChannelIDs(p), channelSelectionFilters(c))
	return err == nil && candidate != nil
}

func ObserveOpenAIHeaders(c *gin.Context, resp *http.Response) {
	state := &RequestPolicy(c).rate
	if len(state.keys) == 0 {
		return
	}
	state.headers = resp.Header
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		state.update(c, resp.Header)
	}
}

func (state *openAIRateState) update(c *gin.Context, h http.Header) {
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
	if changed {
		if err := openAIBudgets.Run(c.Request.Context(), common.RDB, state.keys, args...).Err(); err != nil && c.Request.Context().Err() == nil {
			logger.LogWarn(c, "OpenAI rate feedback unavailable")
		}
	}
}

var rateTPMLimit = regexp.MustCompile("(?i)limit +([0-9]+),? +requested +([0-9]+)")

func (s *RequestPolicyState) TrackOpenAIRetries(p *RetryParam) { s.rate.retry = p }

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
		state.rejected = make(map[string]time.Time)
	}
	if _, alreadyRejected := state.rejected[state.keys[0]]; alreadyRejected || c.Writer.Written() || c.Request.Context().Err() != nil {
		types.ErrOptionWithSkipRetry()(err)
	}
	h := state.headers
	if kind == rateTooLarge {
		state.rejected[state.keys[0]] = time.Time{}
		if match := rateTPMLimit.FindStringSubmatch(err.Error()); match != nil && h.Get("X-RateLimit-Remaining-Tokens") == "" {
			h = h.Clone()
			if h == nil {
				h = make(http.Header)
			}
			h.Set("X-RateLimit-Limit-Tokens", match[1])
			h.Set("X-RateLimit-Remaining-Tokens", match[1])
		}
	} else {
		state.retries++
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
			delay = (250 * time.Millisecond << min(state.retries-1, 4)) + rand.N(250*time.Millisecond)
		}
		state.retryAfter = min(delay, 24*time.Hour)
		state.rejected[state.keys[0]] = time.Now().Add(state.retryAfter)
	}
	state.update(c, h)
}
