package controller

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponsesWebSocketFirstResponseTimeExcludesMetadataEvents(t *testing.T) {
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		for _, event := range []string{
			`{"type":"response.created","response":{"id":"resp_ttft","status":"in_progress"}}`,
			`{"type":"response.in_progress","response":{"id":"resp_ttft","status":"in_progress"}}`,
		} {
			if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
				return
			}
		}
		time.Sleep(120 * time.Millisecond)
		for _, event := range []string{
			`{"type":"response.output_text.delta","delta":"hello"}`,
			`{"type":"response.completed","response":{"id":"resp_ttft","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}`,
		} {
			if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
				return
			}
		}
		_, _, _ = ws.ReadMessage()
	})
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hello","store":false}`)))
	for _, want := range []string{"response.created", "response.in_progress", "response.output_text.delta", "response.completed"} {
		assert.Equal(t, want, readResponsesWSTestEvent(t, fixture.client)["type"])
	}

	var frt float64
	require.Eventually(t, func() bool {
		var logs []model.Log
		if err := model.LOG_DB.Where("token_id = ? AND type = ?", fixture.token.Id, model.LogTypeConsume).Order("id").Find(&logs).Error; err != nil || len(logs) != 1 {
			return false
		}
		var other map[string]any
		if err := common.UnmarshalJsonStr(logs[0].Other, &other); err != nil {
			return false
		}
		value, ok := other["frt"].(float64)
		if !ok {
			return false
		}
		frt = value
		return true
	}, 3*time.Second, 10*time.Millisecond)
	assert.GreaterOrEqual(t, frt, float64(100), "frt must wait for the first output event, not response.created/in_progress")
}

func TestClaudeResponsesFailureFixedPrice(t *testing.T) {
	for _, tc := range []struct {
		name   string
		output bool
		quotas []int
	}{
		{name: "refund after creation"},
		{name: "charge once after output", output: true, quotas: []int{1000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, nil)
			require.NoError(t, model.DB.Model(fixture.channel).Update("type", constant.ChannelTypeAnthropic).Error)
			var attempts atomic.Int32
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				var token model.Token
				if assert.NoError(t, model.DB.First(&token, fixture.token.Id).Error) {
					assert.Equal(t, 2000, token.RemainQuota, "the fixed price is reserved before the request")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, `data: {"type":"message_start","message":{"id":"m1","model":"claude-test","usage":{"input_tokens":12,"output_tokens":1}}}`+"\n\n")
				if tc.output {
					_, _ = fmt.Fprint(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`+"\n\n")
				}
				_, _ = fmt.Fprint(w, `data: {"type":"error","error":{"type":"overloaded_error","message":"dial tcp backend.test:8080: i/o timeout"}}`+"\n\n")
			}
			request, err := http.NewRequest(http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hello","stream":true}`))
			require.NoError(t, err)
			request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
			request.Header.Set("Content-Type", "application/json")
			response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
			require.NoError(t, err)
			body, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			require.NoError(t, response.Body.Close())
			require.Equal(t, http.StatusOK, response.StatusCode, string(body))
			assert.Equal(t, int32(1), attempts.Load())
			assert.Equal(t, 1, strings.Count(string(body), "event: error\n"))
			assert.Equal(t, 1, strings.Count(string(body), "event: response.failed\n"))
			assert.NotContains(t, string(body), "[DONE]")
			assert.NotContains(t, string(body), "backend.test")
			assert.Equal(t, 2, strings.Count(string(body), "Network connection failed or server not responding"))
			if tc.output {
				var log model.Log
				require.NoError(t, model.LOG_DB.Where("token_id = ? AND type = ?", fixture.token.Id, model.LogTypeConsume).Take(&log).Error)
				assert.NotContains(t, log.Other, "backend.test")
				assert.Contains(t, log.Other, "Network connection failed or server not responding")
			} else {
				// Refund runs asynchronously and restores the token after the wallet.
				require.EventuallyWithT(t, func(check *assert.CollectT) {
					var token model.Token
					require.NoError(check, model.DB.First(&token, fixture.token.Id).Error)
					assert.Equal(check, 3000, token.RemainQuota)
				}, 3*time.Second, 10*time.Millisecond)
			}
			assertResponsesWSAccounting(t, fixture, tc.quotas)
		})
	}
}

func TestResponsesEmptyFailureBilling(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousErrorLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = false
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLog })

	const created = `{"type":"response.created","response":{"id":"r","status":"in_progress"}}`
	const failed = `{"type":"response.failed","response":{"id":"r","status":"failed","usage":{"input_tokens":60101,"output_tokens":0,"total_tokens":60101}}}`
	const incomplete = `{"type":"response.incomplete","response":{"id":"r","status":"incomplete","output":[]}}`
	const price = `tier("0_272k", p * 2 + c * 10)`
	for _, transport := range []string{"http-sse", "websocket"} {
		for _, tc := range []struct {
			name, expression       string
			events                 []string
			noCharge, emptyFailure bool
			wantQuota              int
		}{
			{name: "charge input by default", expression: price, events: []string{created, failed}, emptyFailure: true, wantQuota: 9616},
			{name: "waive input", expression: price, events: []string{created, failed}, noCharge: true, emptyFailure: true},
			{name: "search placeholder before failure", expression: price, events: []string{created, `{"type":"response.output_item.added","item":{"type":"web_search_call","status":"in_progress"}}`, failed}, noCharge: true, emptyFailure: true},
			{name: "refund reservation", expression: `tier("request", fixed(0.0125))`, events: []string{created, incomplete}, noCharge: true, emptyFailure: true},
			{name: "reasoning before failure", expression: price, events: []string{created, `{"type":"response.output_item.done","item":{"type":"reasoning","summary":[],"encrypted_content":"opaque"}}`, failed}, noCharge: true, wantQuota: 9616},
			{name: "bill delivered output despite reported zero", expression: price, events: []string{created, `{"type":"response.output_text.delta","delta":"hello"}`, failed}, noCharge: true, wantQuota: 9617},
		} {
			t.Run(transport+"/"+tc.name, func(t *testing.T) {
				fixture := newResponsesWSBillingTest(t, tc.expression, func(ws *websocket.Conn, _ *http.Request) {
					if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
						return
					}
					for _, event := range tc.events {
						if !assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(event))) {
							return
						}
					}
					_, _, _ = ws.ReadMessage()
				}, tc.events...)
				require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_ratio_setting.group_ratio": `{"default":0.16}`}))
				require.NoError(t, model.DB.Model(fixture.token).Update("remain_quota", 20000).Error)
				fixture.channel.SetSetting(dto.ChannelSettings{ResponsesWebSocketEnabled: true, NoChargeEmptyFailure: tc.noCharge})
				require.NoError(t, model.DB.Model(fixture.channel).Update("setting", fixture.channel.Setting).Error)

				if transport == "http-sse" {
					request, err := http.NewRequest(http.MethodPost, fixture.gatewayURL+"/v1/responses", strings.NewReader(`{"model":"ws-billing","input":"hi","stream":true}`))
					require.NoError(t, err)
					request.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
					request.Header.Set("Content-Type", "application/json")
					response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
					require.NoError(t, err)
					body, err := io.ReadAll(response.Body)
					require.NoError(t, err)
					require.NoError(t, response.Body.Close())
					require.Equal(t, http.StatusOK, response.StatusCode)
					assert.Equal(t, len(tc.events), strings.Count(string(body), "data: "), "no retry or extra error after a terminal")
					for _, event := range tc.events {
						assert.Contains(t, string(body), event)
					}
				} else {
					require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
					for _, event := range tc.events {
						actual, err := common.Marshal(readResponsesWSTestEvent(t, fixture.client))
						require.NoError(t, err)
						assert.JSONEq(t, event, string(actual))
					}
				}
				fixture.closeAndWait(t)
				require.NoError(t, service.WaitBillingRefunds(t.Context()))
				require.NoError(t, model.DB.First(fixture.user, fixture.user.Id).Error)
				require.NoError(t, model.DB.First(fixture.token, fixture.token.Id).Error)
				assert.Equal(t, 100000-tc.wantQuota, fixture.user.Quota)
				assert.Equal(t, 20000-tc.wantQuota, fixture.token.RemainQuota)
				assert.Equal(t, tc.wantQuota, fixture.user.UsedQuota)
				assert.Equal(t, tc.wantQuota, fixture.token.UsedQuota)
				require.NoError(t, model.DB.First(fixture.channel, fixture.channel.Id).Error)
				assert.EqualValues(t, tc.wantQuota, fixture.channel.UsedQuota)
				if tc.wantQuota == 0 {
					assert.Zero(t, fixture.user.RequestCount)
				}
				var logs []model.Log
				require.NoError(t, model.LOG_DB.Where("token_id = ?", fixture.token.Id).Find(&logs).Error)
				require.Len(t, logs, 1)
				assert.Equal(t, model.LogTypeConsume, logs[0].Type)
				assert.Equal(t, tc.wantQuota, logs[0].Quota)
				var other map[string]any
				require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
				assert.Equal(t, tc.emptyFailure, other["empty_failure"] == true)
				stream, ok := other["stream_status"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, "error", stream["status"])
			})
		}
	}
}

func (fixture *responsesWSBillingTest) relayTextEvents(t *testing.T, format types.RelayFormat, stream bool, upstreamPath string, events []string) *httptest.ResponseRecorder {
	t.Helper()
	var attempts atomic.Int32
	fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		assert.Equal(t, upstreamPath, r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}
	recorder := fixture.relayText(t, format, stream)
	assert.Equal(t, int32(1), attempts.Load(), "settling a stream must not replay the request")
	return recorder
}

func (fixture *responsesWSBillingTest) relayText(t *testing.T, format types.RelayFormat, stream bool) *httptest.ResponseRecorder {
	t.Helper()
	constant.CountToken = true
	path := "/v1/chat/completions"
	requestBody := fmt.Sprintf(`{"model":"ws-billing","stream":%t,"max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`, stream)
	switch format {
	case types.RelayFormatClaude:
		path = "/v1/messages"
	case types.RelayFormatGemini:
		path = "/v1beta/models/ws-billing:generateContent"
		if stream {
			path = "/v1beta/models/ws-billing:streamGenerateContent"
		}
		requestBody = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
	case types.RelayFormatOpenAIResponses:
		path = "/v1/responses"
		requestBody = fmt.Sprintf(`{"model":"ws-billing","stream":%t,"input":"hello"}`, stream)
	}
	return fixture.relayHTTP(t, format, path, requestBody)
}

// Gin's c.Stream calls CloseNotify even for a client that stays connected.
type relayStreamRecorder struct{ *httptest.ResponseRecorder }

func (relayStreamRecorder) CloseNotify() <-chan bool { return nil }

func (fixture *responsesWSBillingTest) relayHTTP(t *testing.T, format types.RelayFormat, path, requestBody string) *httptest.ResponseRecorder {
	t.Helper()
	engine := gin.New()
	engine.POST(path, middleware.TokenAuth(), middleware.Distribute(), func(c *gin.Context) { Relay(c, format) })
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(requestBody))
	req.Header.Set("Authorization", "Bearer sk-"+fixture.token.Key)
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(relayStreamRecorder{recorder}, req)
	require.NoError(t, service.WaitBillingRefunds(t.Context()))
	return recorder
}

func TestChatAndClaudeEmptyFailureBilling(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousErrorLog := constant.ErrorLogEnabled
	previousPolicy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	constant.ErrorLogEnabled = false
	t.Cleanup(func() {
		constant.ErrorLogEnabled = previousErrorLog
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = previousPolicy
	})
	const tool = "billing_lookup"
	operation_setting.SetToolPriceForTest(tool, 1)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest(tool) })
	const chat = "/v1/chat/completions"
	const messages = "/v1/messages"
	const responses = "/v1/responses"
	const role = `{"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`
	const input = `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":0,"total_tokens":1000}}`
	const chatError = `{"error":{"type":"server_error","message":"Overloaded"}}`
	const start = `{"type":"message_start","message":{"id":"m1","model":"gpt-4o","usage":{"input_tokens":1000,"output_tokens":0}}}`
	const created = `{"type":"response.created","response":{"id":"r","status":"in_progress"}}`
	const incomplete = `{"type":"response.incomplete","response":{"id":"r","status":"incomplete","output":[],"usage":{"input_tokens":1000,"output_tokens":0}}}`
	for _, tc := range []struct {
		name, path      string
		events          []string
		upstream        string
		upstreamFailure bool
		wantQuota       int
		wantMessage     string
	}{
		{name: "chat empty text part", path: chat, events: []string{`{"choices":[{"delta":{"content":[{"type":"text","text":""}]}}]}`, input}},
		{name: "responses via claude cut short", path: responses, upstream: messages, events: []string{start}},
		{name: "responses via claude normal stop", path: responses, upstream: messages, events: []string{start, `{"type":"message_stop"}`}, wantQuota: 1000},
		{name: "chat via claude hidden reasoning", path: chat, upstream: messages, events: []string{start, `{"type":"content_block_start","index":0,"content_block":{"type":"redacted_thinking","data":"opaque"}}`}, wantQuota: 1000},
		{name: "chat via responses encrypted reasoning", path: chat, upstream: responses, events: []string{created, `{"type":"response.output_item.done","item":{"type":"reasoning","summary":[],"encrypted_content":"opaque"}}`, incomplete}, wantQuota: 1000},
		{name: "responses via chat tool counted once", path: responses, upstream: chat, events: []string{role, `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"fn","type":"function","function":{"name":"billing_lookup","arguments":"{}"}}]}}]}`, input}, wantQuota: 1500},
		{name: "chat input only", path: chat, events: []string{role, input}},
		{name: "responses via chat cut short", path: responses, upstream: chat, events: []string{role, input}},
		{name: "responses via chat normal stop", path: responses, upstream: chat, events: []string{role, `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, input, "[DONE]"}, wantQuota: 1000},
		{name: "chat failure finish reason", path: chat, events: []string{role, `{"choices":[{"index":0,"delta":{},"finish_reason":"error"}]}`, input, "[DONE]"}},
		{name: "chat inline error", path: chat, events: []string{role, input, chatError, "[DONE]"}, wantMessage: "Overloaded"},
		{name: "chat error before usage", path: chat, events: []string{role, chatError, input, "[DONE]"}, wantMessage: "Overloaded"},
		{name: "chat error after output", path: chat, events: []string{role, `{"choices":[{"delta":{"content":"hello"}}]}`, chatError, input, "[DONE]"}, wantQuota: 1000, wantMessage: "Overloaded"},
		{name: "claude startup only", path: messages, events: []string{start}},
		{name: "claude explicit error", upstreamFailure: true, path: messages, events: []string{start, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}, wantMessage: "Overloaded"},
		{name: "chat via responses cut short", path: chat, upstream: responses, events: []string{created}},
		{name: "claude via responses incomplete", path: messages, upstream: responses, events: []string{created, incomplete}},
		{name: "chat delivered tool", path: chat, events: []string{role, `{"choices":[{"delta":{"tool_calls":[{"id":"call1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}]}`, input}, wantQuota: 1000},
		{name: "claude completed empty", path: messages, events: []string{start, `{"type":"message_stop"}`}, wantQuota: 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
				Enabled: tc.upstream == responses, AllChannels: true, ModelPatterns: []string{"^ws-billing$"},
			}
			fixture := newResponsesWSBillingTest(t, `tier("input", p * 2)`, nil)
			format := types.RelayFormatOpenAI
			switch tc.path {
			case messages:
				format = types.RelayFormatClaude
			case responses:
				format = types.RelayFormatOpenAIResponses
			}
			channelType := constant.ChannelTypeOpenAI
			upstreamPath := tc.upstream
			if upstreamPath == "" {
				upstreamPath = tc.path
			}
			switch upstreamPath {
			case messages:
				channelType = constant.ChannelTypeAnthropic
			case chat:
				if tc.path == responses {
					channelType = constant.ChannelTypeAdvancedCustom
					fixture.channel.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
						Routes: []dto.AdvancedCustomRoute{{IncomingPath: responses, UpstreamPath: chat, Converter: relayconvert.ConverterOpenAIResponsesToOpenAIChat}},
					}})
				}
			}
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{
				"type": channelType, "setting": fixture.channel.Setting, "settings": fixture.channel.OtherSettings,
			}).Error)
			recorder := fixture.relayTextEvents(t, format, true, upstreamPath, tc.events)
			body := recorder.Body.String()
			if tc.wantMessage != "" {
				assert.Equal(t, 1, strings.Count(body, tc.wantMessage), body)
			}
			if tc.upstreamFailure {
				assertResponsesWSAccounting(t, fixture, nil)
				assert.Equal(t, 1, strings.Count(body, "event: error\n"), body)
				return
			}
			assertResponsesWSAccounting(t, fixture, []int{tc.wantQuota})
			assert.Equal(t, http.StatusOK, recorder.Code)
			if tc.wantMessage == "" {
				assert.NotContains(t, body, `"error":`)
			}
			switch tc.path {
			case chat:
				assert.Equal(t, 1, strings.Count(body, "[DONE]"), body)
			case responses:
				assert.Equal(t, 1, strings.Count(body, "event: response.completed\n"), body)
			case messages:
				assert.NotContains(t, body, "event: error\n")
			}
		})
	}
}

func TestGeminiEmptyFailureBilling(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousErrorLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = false
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLog })
	const searchPrice = "google_search:ws-billing*"
	operation_setting.SetToolPriceForTest(searchPrice, 1)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest(searchPrice) })
	const input = `{"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":0,"totalTokenCount":1000}}`
	const upstreamError = `{"error":{"code":503,"message":"Overloaded","status":"UNAVAILABLE"}}`
	for _, tc := range []struct {
		name      string
		format    types.RelayFormat
		frame     string
		disabled  bool
		wantQuota int
	}{
		{name: "input only", format: types.RelayFormatGemini},
		{name: "switch off", format: types.RelayFormatGemini, disabled: true, wantQuota: 1000},
		{name: "inline error", format: types.RelayFormatGemini, frame: upstreamError},
		{name: "no image", format: types.RelayFormatGemini, frame: `{"candidates":[{"finishReason":"NO_IMAGE"}]}`},
		{name: "malformed response", format: types.RelayFormatGemini, frame: `{"candidates":[{"finishReason":"MALFORMED_RESPONSE"}]}`},
		{name: "failure after output", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"MALFORMED_FUNCTION_CALL"}]}`, wantQuota: 1000},
		{name: "empty part", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"text":""}]},"finishReason":"FINISH_REASON_UNSPECIFIED"}]}`},
		{name: "prompt blocked", format: types.RelayFormatGemini, frame: `{"promptFeedback":{"blockReason":"SAFETY"}}`, wantQuota: 1000},
		{name: "normal empty finish", format: types.RelayFormatGemini, frame: `{"candidates":[{"finishReason":"STOP"}]}`, wantQuota: 1000},
		{name: "text", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"text":"hello"}]}}]}`, wantQuota: 1000},
		{name: "function", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup","args":{}}}]}}]}`, wantQuota: 1000},
		{name: "grounded search", format: types.RelayFormatGemini, frame: `{"candidates":[{"groundingMetadata":{"webSearchQueries":["example"]}}]}`, wantQuota: 1500},
		{name: "reasoning usage", format: types.RelayFormatGemini, frame: `{"usageMetadata":{"thoughtsTokenCount":5,"totalTokenCount":1005}}`, wantQuota: 1000},
		{name: "inline image", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"YQ=="}}]}}]}`, wantQuota: 1000},
		{name: "non PCM audio", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/mpeg","data":"YQ=="}}]}}]}`, wantQuota: 1000},
		{name: "code", format: types.RelayFormatGemini, frame: `{"candidates":[{"content":{"parts":[{"executableCode":{"language":"PYTHON","code":"print(1)"}}]}}]}`, wantQuota: 1000},
		{name: "chat", format: types.RelayFormatOpenAI},
		{name: "claude", format: types.RelayFormatClaude},
		{name: "responses", format: types.RelayFormatOpenAIResponses},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("input", p * 2)`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: !tc.disabled})
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{
				"type": constant.ChannelTypeGemini, "setting": fixture.channel.Setting, "model_mapping": `{"ws-billing":"gemini-2.5-flash"}`,
			}).Error)
			events := []string{input}
			if tc.frame != "" {
				events = append(events, tc.frame)
			}
			recorder := fixture.relayTextEvents(t, tc.format, true, "/v1beta/models/gemini-2.5-flash:streamGenerateContent", events)
			body := recorder.Body.String()
			assertResponsesWSAccounting(t, fixture, []int{tc.wantQuota})
			assert.Equal(t, http.StatusOK, recorder.Code)
			if tc.format == types.RelayFormatGemini {
				assert.Equal(t, "data: "+strings.Join(events, "\n\ndata: ")+"\n\n", body)
			} else {
				assert.NotContains(t, body, "empty_response")
				assert.NotContains(t, body, "response.failed")
			}
		})
	}
}

func TestNonStreamEmptyFailureBilling(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousAudioRatio := ratio_setting.AudioRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateAudioRatioByJSONString(`{"ws-billing":1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateAudioRatioByJSONString(previousAudioRatio)) })
	previousErrorLog, previousRetries := constant.ErrorLogEnabled, common.RetryTimes
	previousPolicy := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	constant.ErrorLogEnabled = false
	t.Cleanup(func() {
		constant.ErrorLogEnabled, common.RetryTimes = previousErrorLog, previousRetries
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = previousPolicy
	})
	const (
		chat      = "/v1/chat/completions"
		responses = "/v1/responses"
		claude    = "/v1/messages"
		gemini    = "/v1beta/models/gemini-2.5-flash:generateContent"
		chatUsage = `"usage":{"prompt_tokens":1000,"completion_tokens":0,"total_tokens":1000}`
		usage     = `"usage":{"input_tokens":1000,"output_tokens":0,"total_tokens":1000}`
		metadata  = `"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":0,"totalTokenCount":1000}`
		failed    = `{"status":"failed","error":{"code":"server_error","message":"failed"},"output":[],` + usage + `}`
		forwarded = `"billing_usage":{"source":"oai_responses","openai_usage":{"input_tokens":1000,"output_tokens":0}}`
	)
	for _, tc := range []struct {
		name            string
		client          types.RelayFormat
		upstream, body  string
		upstreamStatus  int
		disabled, fixed bool
		audio           bool
		wantQuota       int
	}{
		{name: "http failure", client: types.RelayFormatOpenAIResponses, upstream: responses, upstreamStatus: http.StatusServiceUnavailable, body: `{"error":{"type":"server_error","message":"unavailable"}}`, fixed: true},
		{name: "empty body", client: types.RelayFormatOpenAI, upstream: chat, fixed: true},
		{name: "responses failed", client: types.RelayFormatOpenAIResponses, upstream: responses, body: failed},
		{name: "responses switch off", client: types.RelayFormatOpenAIResponses, upstream: responses, body: failed, disabled: true, wantQuota: 1000},
		{name: "responses incomplete fixed", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","output":[]}`, fixed: true},
		{name: "responses encrypted reasoning", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","output":[{"type":"reasoning","summary":[],"encrypted_content":"opaque"}],` + usage + `}`, wantQuota: 1000},
		{name: "responses content filter", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[],` + usage + `}`, wantQuota: 1000},
		{name: "responses completed", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"completed","output":[],` + usage + `}`, wantQuota: 1000},
		{name: "responses queued", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"queued","output":[],` + usage + `}`, wantQuota: 1000},
		{name: "responses partial text", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}],` + usage + `}`, wantQuota: 1000},
		{name: "forwarded responses text", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hello world"}]}],"usage":{"input_tokens":1000,` + forwarded + `}}`, wantQuota: 1020},
		{name: "forwarded chat text", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":"hello world"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,` + forwarded + `}}`, wantQuota: 1020},
		{name: "forwarded claude text", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"message","content":[{"type":"text","text":"hello world"}],"stop_reason":"end_turn","usage":{"input_tokens":1000,` + forwarded + `}}`, wantQuota: 1020},
		{name: "forwarded empty failure", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[],"usage":{"prompt_tokens":1000,` + forwarded + `}}`},
		{name: "responses reasoning", client: types.RelayFormatOpenAIResponses, upstream: responses, body: `{"status":"incomplete","output":[],"usage":{"input_tokens":1000,"output_tokens_details":{"reasoning_tokens":5}}}`, wantQuota: 1000},
		{name: "chat error", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":null},"finish_reason":"error"}],` + chatUsage + `}`},
		{name: "chat empty text part", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":[{"type":"text","text":""}]},"finish_reason":"error"}],` + chatUsage + `}`},
		{name: "chat delivered text part", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":[{"type":"text","text":"ok"}]},"finish_reason":"error"}],` + chatUsage + `}`, wantQuota: 1000},
		{name: "chat no choices", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[],` + chatUsage + `}`},
		{name: "chat audio input only", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[],"usage":{"prompt_tokens":1000,"prompt_tokens_details":{"audio_tokens":50},"total_tokens":1000}}`, audio: true, fixed: true},
		{name: "chat audio output details", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens_details":{"audio_tokens":50},"total_tokens":1050}}`, audio: true, fixed: true, wantQuota: 1000},
		{name: "chat partial audio", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"audio":{"data":"YQ=="}},"finish_reason":"error"}],` + chatUsage + `}`, wantQuota: 1000},
		{name: "chat stopped", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"content":""},"finish_reason":"stop"}],` + chatUsage + `}`, wantQuota: 1000},
		{name: "chat tool", client: types.RelayFormatOpenAI, upstream: chat, body: `{"choices":[{"message":{"tool_calls":[{"type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"error"}],` + chatUsage + `}`, wantQuota: 1000},
		{name: "claude no content", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"message","content":[],"stop_reason":null,` + usage + `}`},
		{name: "claude error", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"error","error":{"message":"failed"},` + usage + `}`},
		{name: "claude end turn", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"message","content":[],"stop_reason":"end_turn",` + usage + `}`, wantQuota: 1000},
		{name: "claude thinking", client: types.RelayFormatClaude, upstream: claude, body: `{"type":"message","content":[{"type":"thinking","thinking":"hello"}],` + usage + `}`, wantQuota: 1000},
		{name: "gemini no candidates", client: types.RelayFormatGemini, upstream: gemini, body: `{` + metadata + `}`},
		{name: "gemini empty candidate", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"content":{"parts":[{"text":""}]}}],` + metadata + `}`},
		{name: "gemini forwarded thoughts", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"content":{"parts":[{"text":"hello world"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"billing_usage":{"source":"gemini_chat","gemini_usage_metadata":{"promptTokenCount":1000,"thoughtsTokenCount":3}}}}`, wantQuota: 1030},
		{name: "gemini all zero snapshot", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"content":{"parts":[{"text":"hello world"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"billing_usage":{"source":"oai_responses","openai_usage":{"input_tokens":0,"output_tokens":0}}}}`, wantQuota: 1020},
		{name: "gemini malformed function call", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"finishReason":"MALFORMED_FUNCTION_CALL"}],` + metadata + `}`},
		{name: "gemini malformed response", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"finishReason":"MALFORMED_RESPONSE"}],` + metadata + `}`},
		{name: "gemini blocked", client: types.RelayFormatGemini, upstream: gemini, body: `{"promptFeedback":{"blockReason":"SAFETY"},` + metadata + `}`, wantQuota: 1000},
		{name: "gemini audio", client: types.RelayFormatGemini, upstream: gemini, body: `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"audio/mpeg","data":"YQ=="}}]}}],` + metadata + `}`, wantQuota: 1000},
		{name: "chat via gemini", client: types.RelayFormatOpenAI, upstream: gemini, body: `{"candidates":[],` + metadata + `}`},
		{name: "claude via responses", client: types.RelayFormatClaude, upstream: responses, body: failed},
		{name: "chat via buffered responses", client: types.RelayFormatOpenAI, upstream: responses, body: "data: " + `{"type":"response.created","response":{"status":"in_progress"}}` + "\n\n", fixed: true},
		{name: "buffered partial output", client: types.RelayFormatOpenAI, upstream: responses, body: "data: " + `{"type":"response.output_text.delta","delta":"hello"}` + "\n\n", fixed: true, wantQuota: 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
				Enabled: tc.upstream == responses && tc.client != types.RelayFormatOpenAIResponses, AllChannels: true, ModelPatterns: []string{"^ws-billing$"},
			}
			price := `tier("tokens", p * 2 + c * 20)`
			if tc.fixed {
				price = `tier("request", fixed(0.002))`
			}
			fixture := newResponsesWSBillingTest(t, price, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: !tc.disabled})
			channel := map[string]any{"type": constant.ChannelTypeOpenAI, "setting": fixture.channel.Setting}
			switch tc.upstream {
			case claude:
				channel["type"] = constant.ChannelTypeAnthropic
			case gemini:
				channel["type"] = constant.ChannelTypeGemini
				channel["model_mapping"] = `{"ws-billing":"gemini-2.5-flash"}`
			}
			require.NoError(t, model.DB.Model(fixture.channel).Updates(channel).Error)
			var attempts atomic.Int32
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				assert.Equal(t, tc.upstream, r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				if strings.HasPrefix(tc.body, "data:") {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				if tc.upstreamStatus != 0 {
					w.WriteHeader(tc.upstreamStatus)
				}
				_, _ = io.WriteString(w, tc.body)
			}
			// A failed generation in a valid reply must not cause a retry.
			// The HTTP and decode error controls exercise one failed attempt.
			common.RetryTimes = 2
			if tc.upstreamStatus != 0 || tc.body == "" {
				common.RetryTimes = 0
			}
			recorder := fixture.relayText(t, tc.client, false)
			assert.Equal(t, int32(1), attempts.Load())
			if tc.upstreamStatus != 0 || tc.body == "" {
				assertResponsesWSAccounting(t, fixture, nil)
				want := tc.upstreamStatus
				if want == 0 {
					want = http.StatusInternalServerError
				}
				assert.Equal(t, want, recorder.Code)
				return
			}
			assertResponsesWSAccounting(t, fixture, []int{tc.wantQuota})
			if tc.upstream == gemini && tc.client == types.RelayFormatOpenAI {
				// The converter already returned this error before settlement.
				assert.Equal(t, http.StatusInternalServerError, recorder.Code)
			} else {
				assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			}
			if tc.upstream == responses && tc.client == types.RelayFormatOpenAIResponses ||
				tc.upstream == chat || tc.upstream == claude || tc.client == types.RelayFormatGemini {
				assert.JSONEq(t, tc.body, recorder.Body.String())
			}
			var log model.Log
			require.NoError(t, model.LOG_DB.Where("token_id = ?", fixture.token.Id).Take(&log).Error)
			assert.False(t, log.IsStream)
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
			assert.Equal(t, tc.wantQuota == 0 || tc.disabled, other["empty_failure"] == true)
			if tc.audio {
				assert.Equal(t, true, other["audio"])
			}
			assert.NotContains(t, other, "stream_status")
		})
	}
}

// Chat estimates the missing prompt for the client. Settlement still sees
// reasoning reported exclusively in the original output details.
func TestChatPartialUsageSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	const body = `{"choices":[],"usage":{"completion_tokens":0,"completion_tokens_details":{"reasoning_tokens":12}}}`
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
			require.NoError(t, model.DB.Model(fixture.channel).Update("setting", fixture.channel.Setting).Error)
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprintf(w, "data: %s\n\n", body)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			}
			recorder := fixture.relayText(t, types.RelayFormatOpenAI, stream)
			require.Equal(t, http.StatusOK, recorder.Code)
			if stream {
				assert.Equal(t, 1, strings.Count(recorder.Body.String(), "[DONE]"))
			} else {
				var response dto.OpenAITextResponse
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				assert.Positive(t, response.Usage.PromptTokens)
				assert.Zero(t, response.Usage.CompletionTokenDetails.ReasoningTokens)
			}
			assertResponsesWSAccounting(t, fixture, []int{1000})
		})
	}
}

// Settlement must not depend on the converter's final usage snapshot or on
// whether the client requested a buffered reply. Keep the waiver disabled.
func TestConvertedStreamSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	prev := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	operation_setting.SetToolPriceForTest("billing_lookup", 1)
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = prev
		operation_setting.DeleteToolPriceForTest("billing_lookup")
	})
	const start = `{"type":"response.created","response":{"id":"r","status":"in_progress","usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":500}}}}`
	const text = `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"hello world"}`
	const end = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"output_tokens":5,"total_tokens":1005}}}`
	const inputOnly = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000}}}`
	const call = `{"type":"function_call","id":"fc_1","call_id":"call1","name":"billing_lookup","arguments":"{}","status":"completed"}`
	const item = `{"type":"response.output_item.done","output_index":0,"item":` + call + `}`
	const terminal = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[` + call + `],"usage":{"input_tokens":1000}}}`
	const added = `{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call1","name":"billing_lookup","status":"in_progress"}}`
	const doneByCall = `{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"call1","name":"billing_lookup","arguments":"{}"}}`
	const finalByID = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"type":"function_call","id":"fc_1","name":"billing_lookup","arguments":"{}"}],"usage":{"input_tokens":1000}}}`
	const cleared = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000,"output_tokens":5,"input_tokens_details":{"cached_tokens":0}}}}`
	const partial = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"output_tokens":5,"total_tokens":1005,"billing_usage":{"source":"oai_responses","openai_usage":{"output_tokens":5,"total_tokens":1005}}}}}`
	const nativeZero = `"billing_usage":{"source":"oai_responses","openai_usage":{"input_tokens":1000,"output_tokens":0}}`
	const initialZero = `{"type":"response.created","response":{"id":"r","status":"in_progress","usage":{"input_tokens":1000,` + nativeZero + `}}}`
	const noCount = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000,"output_tokens":0,` + nativeZero + `}}}`
	const finalZero = `{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000,"output_tokens":5,"total_tokens":1005,` + nativeZero + `}}}`
	const claudeStart = `{"type":"message_start","message":{"id":"m","model":"gpt-4o","usage":{"input_tokens":1000}}}`
	const claudeText = `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`
	const chat = types.RelayFormatOpenAI
	const messages = types.RelayFormatClaude
	const responsesPath = "/v1/responses"
	const claudePath = "/v1/messages"
	for _, tc := range []struct {
		name     string
		format   types.RelayFormat
		upstream string
		buffered bool
		events   []string
		wantBody string
		quota    int
	}{
		{"split usage", chat, responsesPath, false, []string{start, text, end}, "hello world", 600},
		{"buffered split usage", chat, responsesPath, true, []string{start, text, end}, "hello world", 600},
		{"buffered Claude split usage", messages, responsesPath, true, []string{start, text, end}, "hello world", 600},
		{"terminal cache correction", chat, responsesPath, false, []string{start, text, cleared}, "hello world", 1050},
		{"partial upstream billing usage", chat, responsesPath, false, []string{start, text, partial}, "hello world", 600},
		{"partial upstream billing usage buffered", messages, responsesPath, true, []string{start, text, partial}, "hello world", 600},
		{"initial zero still allows final output", chat, responsesPath, false, []string{initialZero, text, end}, "hello world", 1050},
		{"both counts zero with delivered text", chat, responsesPath, false, []string{text, noCount}, "hello world", 1020},
		{"forwarded zero keeps reported output", chat, responsesPath, false, []string{text, finalZero}, "hello world", 1050},
		{"missing output count", chat, responsesPath, false, []string{text, inputOnly}, "hello world", 1020},
		{"terminal tool", chat, responsesPath, false, []string{terminal}, "billing_lookup", 1500},
		{"replayed tool", chat, responsesPath, false, []string{item, item, terminal}, "billing_lookup", 1500},
		{"tool aliases across events", chat, responsesPath, false, []string{added, doneByCall, finalByID}, "billing_lookup", 1500},
		{"invalid Claude tool", chat, claudePath, false, []string{claudeStart, claudeText, `{"type":"content_block_start","content_block":{"type":"tool_use","name":"billing_lookup","id":"fn","input":{}}}`}, "missing index", 1010},
		{"orphan Claude arguments", chat, claudePath, false, []string{claudeStart, claudeText, `{"type":"content_block_delta","index":8,"delta":{"type":"input_json_delta","partial_json":"this should not be counted"}}`}, "unknown content block index", 1010},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viaResponses := tc.upstream == responsesPath
			model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
				Enabled: viaResponses, AllChannels: true, ModelPatterns: []string{"^ws-billing$"},
			}
			fixture := newResponsesWSBillingTest(t, `tier("tokens", p*2 + c*20 + cr*0.2)`, nil)
			if !viaResponses {
				require.NoError(t, model.DB.Model(fixture.channel).Update("type", constant.ChannelTypeAnthropic).Error)
			}
			rec := fixture.relayTextEvents(t, tc.format, !tc.buffered, tc.upstream, tc.events)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, 1, strings.Count(rec.Body.String(), tc.wantBody), rec.Body.String())
			if !viaResponses {
				assert.Contains(t, rec.Body.String(), "hello")
				assert.NotContains(t, rec.Body.String(), "billing_lookup")
				assert.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
			}
			assertResponsesWSAccounting(t, fixture, []int{tc.quota})
		})
	}
}

func TestResponsesClaudeRoundTripSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	prev := model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy
	t.Cleanup(func() { model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = prev })
	model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
		Enabled: true, AllChannels: true, ModelPatterns: []string{"^ws-billing$"},
	}
	f := newResponsesWSBillingTest(t, `tier("tokens", p*2 + c*20)`, nil)
	// Use the actual conversion as the next upstream. The original response omits
	// output_tokens, but the Claude message_delta serializes that counter as zero.
	first := f.relayTextEvents(t, types.RelayFormatClaude, true, "/v1/responses", []string{
		`{"type":"response.created","response":{"id":"r","model":"gpt-4o","status":"in_progress"}}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"hello world"}`,
		`{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1000}}}`,
	})
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	var events []string
	for line := range strings.SplitSeq(first.Body.String(), "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			events = append(events, data)
		}
	}
	require.NotEmpty(t, events)
	require.NoError(t, model.DB.Model(f.channel).Update("type", constant.ChannelTypeAnthropic).Error)
	second := f.relayTextEvents(t, types.RelayFormatOpenAIResponses, true, "/v1/messages", events)
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	var terminal dto.ResponsesStreamResponse
	for line := range strings.SplitSeq(second.Body.String(), "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok && strings.Contains(data, `"response.completed"`) {
			require.NoError(t, common.UnmarshalJsonStr(data, &terminal))
		}
	}
	require.NotNil(t, terminal.Response)
	require.NotNil(t, terminal.Response.Usage)
	usage := terminal.Response.Usage
	assert.Equal(t, 2, usage.OutputTokens)
	require.NotNil(t, usage.BillingUsage)
	require.NotNil(t, usage.BillingUsage.OpenAIUsage)
	assert.Zero(t, usage.BillingUsage.OpenAIUsage.OutputTokens)
	assertResponsesWSAccounting(t, f, []int{1020, 1020})
}

func TestChatCacheCorrectionSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	const start = `{"choices":[{"index":0,"delta":{"role":"assistant"}}],"usage":{"prompt_tokens":1000,"prompt_tokens_details":{"cached_tokens":500}}}`
	const answer = `{"choices":[{"index":0,"delta":{"content":"answer"}}]}`
	const stop = `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	const cleared = `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":5,"total_tokens":1005,"prompt_tokens_details":{"cached_tokens":0}}}`
	const omitted = `{"choices":[],"usage":{"completion_tokens":5,"total_tokens":1005}}`
	const forwarded = `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":0,"billing_usage":{"source":"oai_responses","openai_usage":{"input_tokens":1000,"output_tokens":0}}}}`
	for _, tc := range []struct {
		name   string
		format types.RelayFormat
		last   string
		quota  int
	}{
		{"omitted", types.RelayFormatOpenAI, omitted, 600},
		{"cleared", types.RelayFormatOpenAI, cleared, 1050},
		{"cleared before Claude conversion", types.RelayFormatClaude, cleared, 1050},
		{"cleared before Responses conversion", types.RelayFormatOpenAIResponses, cleared, 1050},
		{"forwarded Chat", types.RelayFormatOpenAI, forwarded, 560},
		{"forwarded before Claude conversion", types.RelayFormatClaude, forwarded, 560},
		{"forwarded before Responses conversion", types.RelayFormatOpenAIResponses, forwarded, 560},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("tokens", p*2+c*20+cr*0.2)`, nil)
			const chat = "/v1/chat/completions"
			if tc.format == types.RelayFormatOpenAIResponses {
				fixture.channel.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
					Routes: []dto.AdvancedCustomRoute{{IncomingPath: "/v1/responses", UpstreamPath: chat, Converter: relayconvert.ConverterOpenAIResponsesToOpenAIChat}},
				}})
				require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{"type": constant.ChannelTypeAdvancedCustom, "settings": fixture.channel.OtherSettings}).Error)
			}
			rec := fixture.relayTextEvents(t, tc.format, true, chat, []string{start, answer, stop, tc.last, "[DONE]"})
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Body.String(), "answer")
			if tc.format == types.RelayFormatOpenAI {
				assert.Contains(t, rec.Body.String(), tc.last)
				assert.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
			}
			assertResponsesWSAccounting(t, fixture, []int{tc.quota})
		})
	}
}

func TestReplayedToolSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	operation_setting.SetToolPriceForTest("billing_lookup", 1)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest("billing_lookup") })
	const claudeTool = `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"same","name":"billing_lookup","input":{}}}`
	const geminiTool = `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"same","name":"billing_lookup","args":{}}}]}}]}`
	for _, tc := range []struct {
		name    string
		channel int
		format  types.RelayFormat
		path    string
		events  []string
	}{
		{"Claude to Chat", constant.ChannelTypeAnthropic, types.RelayFormatOpenAI, "/v1/messages", []string{
			`{"type":"message_start","message":{"id":"m","model":"gpt-4o","usage":{"input_tokens":1000}}}`,
			claudeTool, claudeTool, `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`, `{"type":"message_stop"}`,
		}},
		{"Gemini", constant.ChannelTypeGemini, types.RelayFormatGemini, "/v1beta/models/gemini-2.5-flash:streamGenerateContent", []string{
			geminiTool, geminiTool, `{"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":5,"totalTokenCount":1005}}`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("tokens",p*2+c*20)`, nil)
			fields := map[string]any{"type": tc.channel}
			if tc.channel == constant.ChannelTypeGemini {
				fields["model_mapping"] = `{"ws-billing":"gemini-2.5-flash"}`
			}
			require.NoError(t, model.DB.Model(fixture.channel).Updates(fields).Error)
			rec := fixture.relayTextEvents(t, tc.format, true, tc.path, tc.events)
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, 2, strings.Count(rec.Body.String(), "billing_lookup"), "preserve both upstream frames")
			assertResponsesWSAccounting(t, fixture, []int{1550})
		})
	}
}

func TestXAIOutputWithoutUsage(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("waiver=%t", enabled), func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("tokens",c*2)`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: enabled})
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{"type": constant.ChannelTypeXai, "setting": fixture.channel.Setting}).Error)
			var attempts atomic.Int32
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"hey"},"finish_reason":"stop"}]}`)
			}
			rec := fixture.relayText(t, types.RelayFormatOpenAI, false)
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, int32(1), attempts.Load())
			assert.Contains(t, rec.Body.String(), `"usage":null`)
			assert.Contains(t, rec.Body.String(), `"content":"hey"`)
			assertResponsesWSAccounting(t, fixture, []int{1})
		})
	}
}

func TestProviderEmptyFailureSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	const role = `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}` + "\n\n"
	const stop = `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	const ollama = `{"done":false,"message":{"role":"assistant","content":""}}`
	const sse = "text/event-stream"
	const jsonBody = "application/json"
	for _, tc := range []struct {
		name              string
		channel           int
		contentType, body string
		billable          bool
	}{
		{"xAI interrupted", constant.ChannelTypeXai, sse, role, false},
		{"xAI missing usage", constant.ChannelTypeXai, jsonBody, `{"choices":[]}`, false},
		{"xAI failed", constant.ChannelTypeXai, jsonBody, `{"choices":[{"message":{"content":""},"finish_reason":"error"}],"usage":{"prompt_tokens":10,"total_tokens":10}}`, false},
		{"xAI reasoning", constant.ChannelTypeXai, sse, `data: {"choices":[{"delta":{"reasoning_content":"hi"}}]}` + "\n\n", true},
		{"Cloudflare interrupted", constant.ChannelCloudflare, sse, role, false},
		{"Cloudflare failed", constant.ChannelCloudflare, jsonBody, `{"choices":[{"message":{"content":null},"finish_reason":"error"}]}`, false},
		{"Cloudflare normal stop", constant.ChannelCloudflare, sse, role + stop, true},
		{"Dify error", constant.ChannelTypeDify, sse, `data: {"event":"error","status":500}` + "\n\n", false},
		{"Dify workflow failure", constant.ChannelTypeDify, jsonBody, `{"data":{"status":"failed"}}`, false},
		{"Dify partial answer", constant.ChannelTypeDify, sse, `data: {"event":"message","answer":"hello"}` + "\n\n" + `data: {"event":"error"}` + "\n\n", true},
		{"Dify completed", constant.ChannelTypeDify, sse, `data: {"event":"message_end"}` + "\n\n", true},
		{"Cohere failed", constant.ChannelTypeCohere, jsonBody, `{"finish_reason":"ERROR","text":"","meta":{"billed_units":{"input_tokens":1000}}}`, false},
		{"Cohere completed", constant.ChannelTypeCohere, jsonBody, `{"finish_reason":"COMPLETE","text":""}`, true},
		{"Cohere stream failure", constant.ChannelTypeCohere, "application/x-ndjson", `{"event_type":"stream-end","is_finished":true,"finish_reason":"ERROR"}`, false},
		{"Cohere stream completed", constant.ChannelTypeCohere, "application/x-ndjson", `{"event_type":"stream-end","is_finished":true,"finish_reason":"COMPLETE"}`, true},
		{"Ollama interrupted", constant.ChannelTypeOllama, "application/x-ndjson", ollama, false},
		{"Ollama completed", constant.ChannelTypeOllama, "application/x-ndjson", `{"done":true,"message":{"role":"assistant","content":""}}`, true},
		{"Ollama unfinished JSON", constant.ChannelTypeOllama, jsonBody, ollama, false},
		{"Ollama partial tool", constant.ChannelTypeOllama, "application/x-ndjson", `{"done":false,"message":{"tool_calls":[{"function":{"name":"lookup"}}]}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
			require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{"type": tc.channel, "setting": fixture.channel.Setting}).Error)
			var attempts atomic.Int32
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = io.WriteString(w, tc.body)
			}
			rec := fixture.relayText(t, types.RelayFormatOpenAI, tc.contentType != jsonBody)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, int32(1), attempts.Load())
			if tc.contentType == sse {
				assert.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
			}
			quota := 0
			if tc.billable {
				quota = 1000
			}
			assertResponsesWSAccounting(t, fixture, []int{quota})
		})
	}
}

// Input-only APIs must still charge for their work with the waiver enabled.
// Gemini embeddings share a relay mode with generation.
func TestInputOnlySettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	const batch = `{"embeddings":[{"values":[1,2]},{"values":[3,4]}],"usageMetadata":{"promptTokenCount":1000}}`
	for _, tc := range []struct {
		name                    string
		format                  types.RelayFormat
		channel                 int
		path, request, response string
	}{
		{"embedding", types.RelayFormatEmbedding, constant.ChannelTypeOpenAI, "/v1/embeddings",
			`{"model":"ws-billing","input":"hello"}`,
			`{"object":"list","data":[{"embedding":[1,2]}],"usage":{"prompt_tokens":1000,"total_tokens":1000}}`},
		{"gemini embedding", types.RelayFormatGemini, constant.ChannelTypeGemini, "/v1beta/models/ws-billing:embedContent",
			`{"model":"models/ws-billing","content":{"parts":[{"text":"hello"}]}}`,
			`{"embedding":{"values":[1,2]},"usageMetadata":{"promptTokenCount":1000}}`},
		{"gemini batch embedding", types.RelayFormatGemini, constant.ChannelTypeGemini, "/v1beta/models/ws-billing:batchEmbedContents",
			`{"requests":[{"model":"models/ws-billing","content":{"parts":[{"text":"hello"}]}},{"model":"models/ws-billing","content":{"parts":[{"text":"world"}]}}]}`,
			batch},
		{"OpenAI embedding via Gemini", types.RelayFormatEmbedding, constant.ChannelTypeGemini, "/v1/embeddings",
			`{"model":"ws-billing","input":["hello","world"]}`, batch},
		{"rerank", types.RelayFormatRerank, constant.ChannelTypeOpenAI, "/v1/rerank",
			`{"model":"ws-billing","query":"hello","documents":["hi","world"]}`,
			`{"results":[{"index":0,"relevance_score":0.8}],"usage":{"total_tokens":1000}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newResponsesWSBillingTest(t, `tier("input", p * 2)`, nil)
			fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
			fields := map[string]any{"type": tc.channel, "setting": fixture.channel.Setting}
			convertedEmbedding := tc.format == types.RelayFormatEmbedding && tc.channel == constant.ChannelTypeGemini
			if tc.channel == constant.ChannelTypeGemini {
				// The requested action must survive mapping to a model without an embedding prefix.
				fields["model_mapping"] = `{"ws-billing":"vector-v2"}`
			}
			require.NoError(t, model.DB.Model(fixture.channel).Updates(fields).Error)
			fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
				if convertedEmbedding {
					assert.Equal(t, "/v1beta/models/vector-v2:batchEmbedContents", r.URL.Path)
				}
				if tc.format == types.RelayFormatGemini {
					assert.Equal(t, strings.Replace(tc.path, "ws-billing", "vector-v2", 1), r.URL.Path)
					body, err := io.ReadAll(r.Body)
					if assert.NoError(t, err) {
						assert.JSONEq(t, strings.ReplaceAll(tc.request, "models/ws-billing", "models/vector-v2"), string(body))
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.response)
			}
			recorder := fixture.relayHTTP(t, tc.format, tc.path, tc.request)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			if tc.format == types.RelayFormatGemini {
				assert.JSONEq(t, tc.response, recorder.Body.String())
			}
			if convertedEmbedding {
				var reply dto.OpenAIEmbeddingResponse
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &reply))
				require.Len(t, reply.Data, 2)
				assert.Equal(t, 1, reply.Data[1].Index)
			}
			assertResponsesWSAccounting(t, fixture, []int{1000})
			var log model.Log
			require.NoError(t, model.LOG_DB.Where("token_id = ?", fixture.token.Id).Take(&log).Error)
			assert.Zero(t, log.CompletionTokens)
			assert.NotContains(t, log.Other, "empty_failure")
		})
	}
}

func TestUnsupportedGeminiBatchEmbeddingDoesNotGenerate(t *testing.T) {
	require.NoError(t, i18n.Init())
	prevRetries, prevLog := common.RetryTimes, constant.ErrorLogEnabled
	common.RetryTimes, constant.ErrorLogEnabled = 1, false
	t.Cleanup(func() { common.RetryTimes, constant.ErrorLogEnabled = prevRetries, prevLog })
	fixture := newResponsesWSBillingTest(t, `tier("request",fixed(0.002))`, nil)
	fixture.channel.SetOtherSettings(dto.ChannelOtherSettings{VertexKeyType: dto.VertexKeyTypeAPIKey})
	require.NoError(t, model.DB.Model(fixture.channel).Updates(map[string]any{
		"type": constant.ChannelTypeVertexAi, "settings": fixture.channel.OtherSettings,
		"model_mapping": `{"ws-billing":"gemini-embedding-001"}`,
	}).Error)
	var attempts atomic.Int32
	fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	rec := fixture.relayHTTP(t, types.RelayFormatGemini, "/v1beta/models/ws-billing:batchEmbedContents",
		`{"requests":[{"model":"models/ws-billing","content":{"parts":[{"text":"hello"}]}}]}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), `"code":"invalid_request"`)
	assert.Zero(t, attempts.Load())
	assertResponsesWSAccounting(t, fixture, nil)
}

func TestSubscriptionEmptyFailureSettlement(t *testing.T) {
	require.NoError(t, i18n.Init())
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, nil)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
	plan := &model.SubscriptionPlan{Title: "Text settlement", DurationUnit: model.SubscriptionDurationDay, DurationValue: 1, TotalAmount: 10000, QuotaResetPeriod: model.SubscriptionResetNever, Enabled: true}
	require.NoError(t, model.DB.Create(plan).Error)
	now := model.GetDBTimestamp()
	sub := &model.UserSubscription{UserId: fixture.user.Id, PlanId: plan.Id, AmountTotal: 10000, AmountUsed: 300, StartTime: now, EndTime: now + 3600, Status: "active"}
	require.NoError(t, model.DB.Create(sub).Error)
	t.Cleanup(func() {
		require.NoError(t, model.DB.Where("user_id = ?", fixture.user.Id).Delete(&model.SubscriptionPreConsumeRecord{}).Error)
		require.NoError(t, model.DB.Delete(sub).Error)
		require.NoError(t, model.DB.Delete(plan).Error)
		require.NoError(t, model.PurgeSubscriptionPlanCache())
	})
	require.NoError(t, model.UpdateUserSetting(fixture.user.Id, dto.UserSetting{BillingPreference: "subscription_only"}))
	fixture.channel.SetSetting(dto.ChannelSettings{NoChargeEmptyFailure: true})
	require.NoError(t, model.DB.Model(fixture.channel).Update("setting", fixture.channel.Setting).Error)
	const reply = `{"status":"incomplete","output":[],"usage":{"input_tokens":1000,"output_tokens":0}}`
	fixture.httpUpstream = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}
	recorder := fixture.relayText(t, types.RelayFormatOpenAIResponses, false)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, reply, recorder.Body.String())
	var reservation model.SubscriptionPreConsumeRecord
	require.NoError(t, model.DB.Where("user_id = ?", fixture.user.Id).Take(&reservation).Error)
	assert.EqualValues(t, 1000, reservation.PreConsumed)
	require.NoError(t, model.DB.First(sub, sub.Id).Error)
	assert.EqualValues(t, 300, sub.AmountUsed)
	assertResponsesWSAccounting(t, fixture, []int{0})
	assert.Zero(t, fixture.user.RequestCount)
}

// TEST_RESPONSES_SQL_DSN / TEST_RESPONSES_LOG_SQL_DSN optionally run these
// entry-point regressions against isolated real MySQL/PostgreSQL databases.
