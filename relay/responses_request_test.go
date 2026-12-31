package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel/deepseek"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOfficialOpenAIResponsesReplayItemIDs(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	previous := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })
	service.InitHttpClient()
	client := service.GetHttpClient()
	previousTransport := client.Transport
	t.Cleanup(func() { client.Transport = previousTransport })
	const input = `[{"type":"message","id":"item_legacy","role":"assistant","content":[{"type":"output_text","text":"ready"}],"vendor":9007199254740993},{"type":"message","id":"msg_existing","role":"assistant","content":[]},{"type":"function_call","id":"call_lookup","call_id":"call_lookup","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"call_lookup","output":"found"},{"type":"custom_tool_call","id":"call_patch","call_id":"call_patch","name":"apply_patch","input":"patch"},{"type":"custom_tool_call_output","id":"item_patch_result","call_id":"call_patch","output":"done"},{"type":"reasoning","id":"item_signed","encrypted_content":"opaque","summary":[]},{"type":"item_reference","id":"msg_server"}]`
	for _, tc := range []struct {
		name, endpoint, path                             string
		passthrough, globalPassthrough, override, repair bool
	}{
		{name: "official", endpoint: "https://api.openai.com", repair: true},
		{name: "channel passthrough", endpoint: "https://api.openai.com", passthrough: true, repair: true},
		{name: "global passthrough", endpoint: "https://api.openai.com", globalPassthrough: true, repair: true},
		{name: "official explicit port", endpoint: "https://API.OPENAI.COM:443", repair: true},
		{name: "parameter override", endpoint: "https://api.openai.com", override: true, repair: true},
		{name: "CPA", endpoint: "http://cpa-pro-1:8319"},
		{name: "other OpenAI compatible", endpoint: "https://api.openai.com.example"},
		{name: "other port", endpoint: "https://api.openai.com:8443"},
		{name: "compact", endpoint: "https://api.openai.com", path: "/v1/responses/compact"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings.PassThroughRequestEnabled = tc.globalPassthrough
			path := tc.path
			if path == "" {
				path = "/v1/responses"
			}
			raw := `{"model":"gpt-6-luna","input":` + input + `,"vendor_extension":9007199254740993}`
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, tc.endpoint)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-6-luna")
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.passthrough})
			if tc.override {
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"operations": []any{map[string]any{"path": "input.0.id", "mode": "set", "value": "item_override"}}})
			}
			var req dto.OpenAIResponsesRequest
			require.NoError(t, common.Unmarshal([]byte(raw), &req))
			info := relaycommon.GenRelayInfoResponses(c, &req)
			info.RequestURLPath = path
			adaptor, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
			require.Nil(t, apiErr)
			t.Cleanup(func() { require.NoError(t, closer.Close()) })
			var received []byte
			expectedID := "msg_item_legacy"
			if tc.override {
				expectedID = "msg_item_override"
			}
			client.Transport = responsesIDTransport(func(request *http.Request) (*http.Response, error) {
				var err error
				received, err = io.ReadAll(request.Body)
				if err != nil {
					return nil, err
				}
				status := http.StatusOK
				if tc.repair && gjson.GetBytes(received, "input.0.id").String() != expectedID {
					status = http.StatusBadRequest
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"output":[]}`))}, nil
			})
			result, err := adaptor.DoRequest(c, info, body)
			require.NoError(t, err)
			response := result.(*http.Response)
			t.Cleanup(func() { require.NoError(t, response.Body.Close()) })
			require.Equal(t, http.StatusOK, response.StatusCode)
			assert.JSONEq(t, input, string(req.Input), "client history must survive another channel attempt")
			if !tc.repair {
				assert.JSONEq(t, input, gjson.GetBytes(received, "input").Raw)
				return
			}
			assert.Equal(t, "msg_existing", gjson.GetBytes(received, "input.1.id").String())
			assert.Equal(t, "fc_call_lookup", gjson.GetBytes(received, "input.2.id").String())
			assert.Equal(t, "ctc_call_patch", gjson.GetBytes(received, "input.4.id").String())
			assert.Equal(t, "ctco_item_patch_result", gjson.GetBytes(received, "input.5.id").String())
			assert.Equal(t, "call_lookup", gjson.GetBytes(received, "input.2.call_id").String())
			assert.Equal(t, "call_lookup", gjson.GetBytes(received, "input.3.call_id").String())
			assert.Equal(t, "call_patch", gjson.GetBytes(received, "input.4.call_id").String())
			assert.Equal(t, "call_patch", gjson.GetBytes(received, "input.5.call_id").String())
			assert.Equal(t, "9007199254740993", gjson.GetBytes(received, "input.0.vendor").Raw)
			assert.JSONEq(t, gjson.Parse(input).Get("6").Raw, gjson.GetBytes(received, "input.6").Raw)
			assert.JSONEq(t, gjson.Parse(input).Get("7").Raw, gjson.GetBytes(received, "input.7").Raw)
			if tc.passthrough || tc.globalPassthrough {
				assert.Equal(t, "9007199254740993", gjson.GetBytes(received, "vendor_extension").Raw)
			}
			storage, err := common.GetBodyStorage(c)
			require.NoError(t, err)
			clientBody, err := storage.Bytes()
			require.NoError(t, err)
			assert.Equal(t, raw, string(clientBody))
		})
	}
}

type responsesIDTransport func(*http.Request) (*http.Response, error)

func (f responsesIDTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestOfficialOpenAIResponsesItemIDCollisions(t *testing.T) {
	const endpoint = "https://api.openai.com/v1/responses"
	message, err := relaycommon.NormalizeOfficialOpenAIResponsesItemIDs(endpoint, []byte(`{"input":[{"role":"assistant","id":"item_implicit","content":"ready"}]}`))
	require.NoError(t, err)
	assert.Equal(t, "msg_item_implicit", gjson.GetBytes(message, "input.0.id").String())
	for _, input := range []string{
		`[{"type":"message","id":"item_x"},{"type":"message","id":"msg_item_x"}]`,
		`[{"type":"message","id":"msg_item_x"},{"type":"message","id":"item_x"}]`,
		`[{"type":"function_call","id":"` + strings.Repeat("x", 64) + `","call_id":"call_original"},{"type":"message","id":"msg_valid"}]`,
	} {
		body := []byte(`{"input":` + input + `}`)
		first, err := relaycommon.NormalizeOfficialOpenAIResponsesItemIDs(endpoint, body)
		require.NoError(t, err)
		second, err := relaycommon.NormalizeOfficialOpenAIResponsesItemIDs(endpoint, body)
		require.NoError(t, err)
		again, err := relaycommon.NormalizeOfficialOpenAIResponsesItemIDs(endpoint, first)
		require.NoError(t, err)
		assert.Equal(t, string(first), string(second))
		assert.Equal(t, string(first), string(again))
		ids := map[string]bool{}
		for i, item := range gjson.GetBytes(first, "input").Array() {
			id := item.Get("id").String()
			assert.False(t, ids[id], "distinct history items must remain distinct")
			assert.LessOrEqual(t, len(id), 64)
			ids[id] = true
			original := gjson.Parse(input).Array()[i].Get("id").String()
			if strings.HasPrefix(original, "msg") {
				assert.Equal(t, original, id)
			}
		}
	}
	for _, body := range []string{
		`{"input":"hello"}`,
		`{"input":[{"type":"message","role":"user","content":"hello"}]}`,
		`{"input":[{"type":"message","id":"msg_valid"},{"type":"reasoning","id":"item_signed","encrypted_content":"opaque"}]}`,
		`{"previous_response_id":"resp_original","input":[{"type":"item_reference","id":"item_server"},{"type":"message","id":"item_server"}]}`,
	} {
		got, err := relaycommon.NormalizeOfficialOpenAIResponsesItemIDs(endpoint, []byte(body))
		require.NoError(t, err)
		assert.Equal(t, body, string(got))
	}
}

// 2026-09-21 11:22 生产 400 现场（call_00_GLi6SIHQhqISBhtuwGpG3282）：Codex 把
// <image_resize_notice> 这条 developer message 发在 view_image 的 call 与它自己的
// output 之间，zen 上游整轮回 "No tool output found for tool call ..."。那次的 dump 里
// sent 与 client 形状完全一致，说明规范化根本没跑到——它当时只挂在 DeepSeek adaptor
// 的 ConvertOpenAIResponsesRequest 上。
//
// 这里用**非 DeepSeek adaptor** 的渠道（type 1 OpenAI）承载 deepseek 模型，锁住这一层：
// 只要请求会打到 DeepSeek /responses 上游，出站 payload 就必须已经规范化。
func TestPrepareResponsesRequestNormalizesDeepSeekToolsForAnyAdaptor(t *testing.T) {
	for _, modelName := range []string{"deepseek-v4.1-flash", "gpt-4.1"} {
		t.Run(modelName, func(t *testing.T) {
			clientInput := deepSeekInterleavedNoticeInput(t)
			req := dto.OpenAIResponsesRequest{Model: modelName, Input: clientInput}

			gin.SetMode(gin.TestMode)
			c, _ := gin.CreateTestContext(nil)
			c.Set(string(constant.ContextKeyChannelType), constant.ChannelTypeOpenAI)
			c.Set(string(constant.ContextKeyChannelId), 1)
			c.Set(string(constant.ContextKeyChannelBaseUrl), "https://upstream.invalid")
			c.Set(string(constant.ContextKeyChannelKey), "sk-test")
			c.Set(string(constant.ContextKeyOriginalModel), modelName)

			info := &relaycommon.RelayInfo{
				RelayMode: relayconstant.RelayModeResponses,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeOpenAI,
					ChannelId:         1,
					ApiType:           constant.APITypeOpenAI,
					ChannelBaseUrl:    "https://upstream.invalid",
					UpstreamModelName: modelName,
				},
			}
			info.OriginModelName = modelName
			info.Request = &req

			_, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
			require.Nil(t, apiErr)
			defer closer.Close()

			out, err := io.ReadAll(body)
			require.NoError(t, err)

			var envelope struct {
				Input json.RawMessage `json:"input"`
			}
			require.NoError(t, json.Unmarshal(out, &envelope))
			if modelName != "deepseek-v4.1-flash" {
				require.JSONEq(t, string(clientInput), string(envelope.Input), "其他模型的历史不做 DeepSeek 重排")
				return
			}
			require.Equal(t, []string{
				"message",
				"function_call",
				"function_call",
				"function_call_output",
				"function_call_output",
				"message",
			}, deepSeekInputTypes(envelope.Input))
			require.Equal(t, "developer", gjson.GetBytes(envelope.Input, "5.role").String())

			// 客户端那一份仍然带着插队形状：client[] 诊断要继续反映“客户端发了什么”，
			// 只有 sent[] 才应该是规范化后的形状。
			require.Equal(t, 1, relaycommon.DeepSeekToolReasoningDiagnosticsOfInput(clientInput).Interleaved)
			require.Equal(t, 0, relaycommon.DeepSeekToolReasoningDiagnosticsOfInput(envelope.Input).Interleaved)
		})
	}
}

func deepSeekInterleavedNoticeInput(t *testing.T) json.RawMessage {
	t.Helper()
	imageOutput := []map[string]any{{"type": "input_image", "image_url": "data:image/png;base64,iVBORw0KGgo=", "detail": "high"}}
	raw, err := json.Marshal([]map[string]any{
		{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "看这两张图"}}},
		{"type": "function_call", "call_id": "call_00_GLi6SIHQhqISBhtuwGpG3282", "name": "view_image", "arguments": `{"path":"/tmp/a.png"}`},
		{"type": "message", "role": "developer", "content": []map[string]any{{"type": "input_text", "text": "<image_resize_notice>\nImage 1 of 1 was resized.\n</image_resize_notice>"}}},
		{"type": "function_call", "call_id": "call_01_0SUCSgUYWTDdcW0GlNmX3093", "name": "view_image", "arguments": `{"path":"/tmp/b.png"}`},
		{"type": "function_call_output", "call_id": "call_00_GLi6SIHQhqISBhtuwGpG3282", "output": imageOutput},
		{"type": "function_call_output", "call_id": "call_01_0SUCSgUYWTDdcW0GlNmX3093", "output": imageOutput},
	})
	require.NoError(t, err)
	return raw
}

func deepSeekInputTypes(input json.RawMessage) []string {
	items := gjson.ParseBytes(input).Array()
	types := make([]string, 0, len(items))
	for _, item := range items {
		types = append(types, item.Get("type").String())
	}
	return types
}

// 2026-09-25 生产工具轮：call A, call B, output A, resize notice, output B。
// 断言 AdvancedCustom 最终出站的完整 input，避免 adaptor 再次规范化掩盖一次处理的缺陷。
func TestPrepareResponsesRequestDeepSeekNoticeBetweenOutputs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings := model_setting.GetGlobalSettings()
	oldPassThrough := settings.PassThroughRequestEnabled
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() { settings.PassThroughRequestEnabled = oldPassThrough })

	items := map[string]map[string]any{
		"A":  {"type": "function_call", "call_id": "call_00_ReproA0001", "name": "noop", "arguments": "{}"},
		"B":  {"type": "function_call", "call_id": "call_01_ReproB0002", "name": "noop", "arguments": "{}"},
		"C":  {"type": "function_call", "call_id": "call_02_ReproC0003", "name": "noop", "arguments": "{}"},
		"OA": {"type": "function_call_output", "call_id": "call_00_ReproA0001", "output": []map[string]any{{"type": "input_image", "image_url": "data:image/png;base64,iVBORw0KGgo="}}},
		"OB": {"type": "function_call_output", "call_id": "call_01_ReproB0002", "output": "B"},
		"OC": {"type": "function_call_output", "call_id": "call_02_ReproC0003", "output": "C"},
		"N":  {"type": "message", "role": "developer", "content": []map[string]any{{"type": "input_text", "text": "<image_resize_notice>Image resized.</image_resize_notice>"}}},
		"M":  {"type": "message", "role": "developer", "content": []map[string]any{{"type": "input_text", "text": "Second notice."}}},
		"S":  {"type": "message", "role": "system", "content": "System notice"},
		"U":  {"type": "message", "role": "user", "content": "Continue"},
		"R":  {"type": "reasoning", "summary": []any{}, "content": []map[string]any{{"type": "reasoning_text", "text": "Inspect results"}}, "encrypted_content": "opaque-test-content"},
		"X":  {"type": "custom_tool_call", "call_id": "call_00_ReproX0001", "name": "custom", "input": "x"},
		"Y":  {"type": "custom_tool_call", "call_id": "call_01_ReproY0002", "name": "custom", "input": "y"},
		"OX": {"type": "custom_tool_call_output", "call_id": "call_00_ReproX0001", "output": "x result"},
		"OY": {"type": "custom_tool_call_output", "call_id": "call_01_ReproY0002", "output": "y result"},
	}
	for _, tc := range []struct {
		name  string
		input []string
		want  []string
	}{
		{"before_outputs", []string{"A", "B", "N", "OA", "OB"}, []string{"A", "B", "OA", "OB", "N"}},
		{"between_outputs", []string{"A", "B", "OA", "N", "OB"}, []string{"A", "B", "OA", "OB", "N"}},
		{"after_outputs", []string{"A", "B", "OA", "OB", "N"}, []string{"A", "B", "OA", "OB", "N"}},
		{"three_calls", []string{"A", "B", "C", "OA", "N", "OB", "OC"}, []string{"A", "B", "C", "OA", "OB", "OC", "N"}},
		{"multiple_notices", []string{"A", "B", "C", "OA", "N", "OB", "M", "OC"}, []string{"A", "B", "C", "OA", "OB", "OC", "N", "M"}},
		{"overlapping_pairs", []string{"A", "B", "OA", "C", "OB", "N", "OC"}, []string{"A", "B", "C", "OA", "OB", "OC", "N"}},
		{"later_call_extends_run", []string{"A", "N", "B", "OA", "C", "OB", "OC"}, []string{"A", "B", "C", "OA", "OB", "OC", "N"}},
		{"completed_pair_prefix", []string{"C", "OC", "A", "B", "OA", "N", "OB"}, []string{"C", "A", "B", "OC", "OA", "OB", "N"}},
		{"previous_turn_prefix", []string{"C", "OC", "U", "R", "A", "B", "OA", "N", "OB"}, []string{"C", "OC", "U", "R", "A", "B", "OA", "OB", "N"}},
		{"custom_tools", []string{"X", "Y", "OX", "N", "OY"}, []string{"X", "Y", "OX", "OY", "N"}},
		{"user_notice", []string{"A", "U", "B", "OA", "OB"}, []string{"A", "B", "OA", "OB", "U"}},
		{"system_keeps_existing_hoist", []string{"A", "S", "B", "OA", "OB"}, []string{"S", "A", "B", "OA", "OB"}},
		{"reasoning_and_notices", []string{"A", "N", "R", "B", "OA", "M", "OB"}, []string{"R", "A", "B", "OA", "OB", "N", "M"}},
		{"following_turn", []string{"A", "B", "OA", "N", "OB", "U", "C", "OC"}, []string{"A", "B", "OA", "OB", "N", "U", "C", "OC"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputItems, wantItems := make([]map[string]any, 0, len(tc.input)), make([]map[string]any, 0, len(tc.want))
			for _, key := range tc.input {
				inputItems = append(inputItems, items[key])
			}
			for _, key := range tc.want {
				wantItems = append(wantItems, items[key])
			}
			input, err := common.Marshal(inputItems)
			require.NoError(t, err)
			want, err := common.Marshal(wantItems)
			require.NoError(t, err)
			req := dto.OpenAIResponsesRequest{Model: "deepseek-v4.1-flash", Input: input, Tools: json.RawMessage(`[{"type":"function","name":"noop","parameters":{"type":"object","properties":{}}}]`)}
			c, _ := gin.CreateTestContext(nil)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Set(string(constant.ContextKeyChannelType), constant.ChannelTypeAdvancedCustom)
			c.Set(string(constant.ContextKeyChannelId), 56)
			c.Set(string(constant.ContextKeyChannelBaseUrl), "https://upstream.invalid")
			c.Set(string(constant.ContextKeyChannelKey), "test-only")
			c.Set(string(constant.ContextKeyOriginalModel), req.Model)
			c.Set(string(constant.ContextKeyChannelOtherSetting), dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{IncomingPath: "/v1/responses", UpstreamPath: "/v1/responses", Converter: "none"}}}})
			info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeResponses}
			info.OriginModelName, info.Request = req.Model, &req
			_, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
			require.Nil(t, apiErr)
			defer closer.Close()
			outbound, err := io.ReadAll(body)
			require.NoError(t, err)
			var envelope struct {
				Input json.RawMessage `json:"input"`
			}
			require.NoError(t, common.Unmarshal(outbound, &envelope))
			assert.JSONEq(t, string(want), string(envelope.Input), "preserve every item and its fields in the expected order")
			assert.Equal(t, string(input), string(req.Input), "do not mutate the client request")
			assert.Equal(t, string(envelope.Input), string(deepseek.NormalizeResponsesInput(envelope.Input)), "normalization must be idempotent")
			diagnostics := relaycommon.DeepSeekToolReasoningDiagnosticsOfInput(envelope.Input)
			assert.Zero(t, diagnostics.Interleaved)
			assert.Zero(t, diagnostics.UnpairedCalls)
			assert.Zero(t, diagnostics.OrphanOutputs)
			assert.Zero(t, diagnostics.ReasoningAfterMessage)
		})
	}
}

const deepSeekFallbackModel = "deepseek-v4.1-flash"

// 两类 DeepSeek 渠道互相 fallback 的端到端契约（2026-10-19 生产事故）：
//
//   - chat 类渠道（advanced_custom 把 /v1/responses 转成上游 /v1/chat/completions，如 #70）
//     返回给客户端的历史 reasoning item 只有 summary、content 为空、也没有 encrypted_content；
//   - 原生 responses 类渠道（如 #56）要求 thinking 模式回传 reasoning_text，遇到上面那种
//     item 直接 400 "The `reasoning_text` in the thinking mode must be passed back to the API."；
//   - 反过来，原生类渠道产出的 reasoning_text content part 在 chat 类渠道的请求转换里
//     会被原样塞进 messages content，上游 422 `unknown variant reasoning_text`。
//
// 两个方向的出站形状都必须在 PrepareResponsesRequest 链路里归一化，否则任何一侧异常时
// 都无法接续到另一侧。
func TestPrepareResponsesRequestDeepSeekCrossClassFallback(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	oldPassThrough := settings.PassThroughRequestEnabled
	settings.PassThroughRequestEnabled = false
	t.Cleanup(func() { settings.PassThroughRequestEnabled = oldPassThrough })

	turn := func(reasoning map[string]any) []map[string]any {
		return []map[string]any{
			deepSeekFallbackUserMessage("继续排查"),
			reasoning,
			deepSeekFallbackAssistantMessage("我来查一下"),
			deepSeekFallbackFunctionCall("call_00_cwBm5ITHjfMIIw3Drstn9324"),
			deepSeekFallbackFunctionOutput("call_00_cwBm5ITHjfMIIw3Drstn9324", "ok"),
		}
	}
	nextTurn := func(reasoning map[string]any) []map[string]any {
		return []map[string]any{
			deepSeekFallbackUserMessage("继续"),
			reasoning,
			deepSeekFallbackFunctionCall("call_01_xlz65RztUGxjV9glpllb7847"),
			deepSeekFallbackFunctionOutput("call_01_xlz65RztUGxjV9glpllb7847", "done"),
		}
	}

	tests := []struct {
		name        string
		shape       []map[string]any
		nativeTypes []string
	}{
		{
			name: "chat_class_history",
			shape: append(
				turn(deepSeekFallbackChatReasoning("chatcmpl-fallback-a_reasoning_0", "先看错误日志")),
				nextTurn(deepSeekFallbackChatReasoning("chatcmpl-fallback-b_reasoning_0", "再看渠道"))...,
			),
			nativeTypes: []string{
				"message", "message",
				"function_call", "function_call_output",
				"message", "function_call", "function_call_output",
			},
		},
		{
			name: "native_class_history",
			shape: append(
				turn(deepSeekFallbackNativeReasoning("rs_fallback_1", "先看错误日志")),
				nextTurn(deepSeekFallbackNativeReasoning("rs_fallback_2", "再看渠道"))...,
			),
			nativeTypes: []string{
				"message", "reasoning", "message",
				"function_call", "function_call_output",
				"message", "reasoning", "function_call", "function_call_output",
			},
		},
		{
			name: "mixed_history",
			shape: append(
				turn(deepSeekFallbackChatReasoning("chatcmpl-fallback-a_reasoning_0", "先看错误日志")),
				nextTurn(deepSeekFallbackNativeReasoning("rs_fallback_2", "再看渠道"))...,
			),
			nativeTypes: []string{
				"message", "message",
				"function_call", "function_call_output",
				"message", "reasoning", "function_call", "function_call_output",
			},
		},
	}

	chatRoles := []string{"user", "assistant", "tool", "user", "assistant", "tool"}

	for _, tc := range tests {
		inputRaw, err := common.Marshal(tc.shape)
		require.NoError(t, err)

		t.Run(tc.name+"/native_channel", func(t *testing.T) {
			outbound := prepareDeepSeekFallbackRequest(t, deepSeekFallbackNativeRoutes(), append(json.RawMessage(nil), inputRaw...))

			var envelope struct {
				Input json.RawMessage `json:"input"`
			}
			require.NoError(t, common.Unmarshal(outbound, &envelope))
			require.Equal(t, tc.nativeTypes, deepSeekInputTypes(envelope.Input))
			require.NotContains(t, string(envelope.Input), "summary_text",
				"chat 类渠道产生的 reasoning 摘要不得原样进入原生 responses 渠道")

			for _, item := range gjson.ParseBytes(envelope.Input).Array() {
				if item.Get("type").String() != "reasoning" {
					continue
				}
				hasReasoningText := false
				for _, part := range item.Get("content").Array() {
					if part.Get("type").String() == "reasoning_text" && strings.TrimSpace(part.Get("text").String()) != "" {
						hasReasoningText = true
					}
				}
				require.True(t, hasReasoningText || strings.TrimSpace(item.Get("encrypted_content").String()) != "",
					"原生渠道收到了不可回放的 reasoning item：%s", item.Raw)
			}

			diagnostics := relaycommon.DeepSeekToolReasoningDiagnosticsOfInput(envelope.Input)
			assert.Zero(t, diagnostics.ReasoningAfterMessage, diagnostics.String())
			assert.Zero(t, diagnostics.UnpairedCalls, diagnostics.String())
			assert.Zero(t, diagnostics.OrphanOutputs, diagnostics.String())
			assert.Zero(t, diagnostics.Interleaved, diagnostics.String())

			// 上游签发形态的 call_id（call_00_+24）必须改写成外部命名空间：另一个
			// 账号/类渠道签发的同形 id 会被原生上游要求回传 reasoning_text。
			require.NotContains(t, string(envelope.Input), "call_00_cwBm5ITHjfMIIw3Drstn9324")
			for _, item := range gjson.ParseBytes(envelope.Input).Array() {
				switch item.Get("type").String() {
				case "function_call", "function_call_output":
					require.True(t, strings.HasPrefix(item.Get("call_id").String(), "call_00_ET_"))
				}
			}
		})

		t.Run(tc.name+"/chat_channel", func(t *testing.T) {
			outbound := prepareDeepSeekFallbackRequest(t, deepSeekFallbackChatRoutes(), append(json.RawMessage(nil), inputRaw...))

			body := string(outbound)
			require.NotContains(t, body, "reasoning_text",
				"chat 渠道不能收到 reasoning_text content part（上游 422 unknown variant）")
			require.NotContains(t, body, "summary_text")
			require.NotContains(t, body, `"role":"reasoning"`)
			require.NotContains(t, body, `"reasoning_content"`, "DeepSeek fallback must not replay reasoning as assistant text")
			require.NotContains(t, body, "call_00_cwBm5ITHjfMIIw3Drstn9324",
				"chat 渠道同样只应看到改写后的可移植 call_id")
			require.Contains(t, body, "call_00_ET_")

			var chatRequest struct {
				Messages []dto.Message `json:"messages"`
			}
			require.NoError(t, common.Unmarshal(outbound, &chatRequest))
			roles := make([]string, 0, len(chatRequest.Messages))
			for _, message := range chatRequest.Messages {
				roles = append(roles, message.Role)
			}
			require.Equal(t, chatRoles, roles)
			for _, message := range chatRequest.Messages {
				if len(message.ToolCalls) > 0 {
					continue
				}
				switch message.Role {
				case "user", "system", "assistant":
					require.NotEmpty(t, strings.TrimSpace(message.StringContent()),
						"reasoning item 不得被转换成空的 %s 消息", message.Role)
				}
			}
		})
	}
}

func deepSeekFallbackChatReasoning(id, text string) map[string]any {
	// 现场形状来自 new-api 自己的 chat completions → responses 转换：
	// content 为空、没有 encrypted_content，只有 summary_text。
	return map[string]any{
		"type":    "reasoning",
		"id":      id,
		"status":  "completed",
		"role":    "",
		"content": nil,
		"summary": []map[string]any{{"type": "summary_text", "text": text}},
		"quality": "",
		"size":    "",
	}
}

func deepSeekFallbackNativeReasoning(id, text string) map[string]any {
	// 原生 responses 渠道返回、客户端原样重放的形状。
	return map[string]any{
		"type":              "reasoning",
		"id":                id,
		"summary":           []any{},
		"content":           []map[string]any{{"type": "reasoning_text", "text": text}},
		"encrypted_content": "opaque-" + id,
	}
}

func deepSeekFallbackUserMessage(text string) map[string]any {
	return map[string]any{
		"type":    "message",
		"role":    "user",
		"content": []map[string]any{{"type": "input_text", "text": text}},
	}
}

func deepSeekFallbackAssistantMessage(text string) map[string]any {
	return map[string]any{
		"type":    "message",
		"role":    "assistant",
		"content": []map[string]any{{"type": "output_text", "text": text}},
	}
}

func deepSeekFallbackFunctionCall(callID string) map[string]any {
	return map[string]any{
		"type":      "function_call",
		"call_id":   callID,
		"name":      "bash",
		"arguments": `{"command":"pwd"}`,
	}
}

func deepSeekFallbackFunctionOutput(callID, output string) map[string]any {
	return map[string]any{
		"type":    "function_call_output",
		"call_id": callID,
		"output":  output,
	}
}

func deepSeekFallbackNativeRoutes() []dto.AdvancedCustomRoute {
	return []dto.AdvancedCustomRoute{{
		IncomingPath: "/v1/responses",
		UpstreamPath: "/v1/responses",
		Converter:    "none",
	}}
}

func deepSeekFallbackChatRoutes() []dto.AdvancedCustomRoute {
	return []dto.AdvancedCustomRoute{{
		IncomingPath: "/v1/responses",
		UpstreamPath: "/v1/chat/completions",
		Converter:    "openai_responses_to_openai_chat_completions",
	}}
}

func prepareDeepSeekFallbackRequest(t *testing.T, routes []dto.AdvancedCustomRoute, input json.RawMessage) []byte {
	t.Helper()
	req := dto.OpenAIResponsesRequest{Model: deepSeekFallbackModel, Input: input}
	clientInput := string(req.Input)

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(string(constant.ContextKeyChannelType), constant.ChannelTypeAdvancedCustom)
	c.Set(string(constant.ContextKeyChannelId), 56)
	c.Set(string(constant.ContextKeyChannelBaseUrl), "https://upstream.invalid")
	c.Set(string(constant.ContextKeyChannelKey), "test-only")
	c.Set(string(constant.ContextKeyOriginalModel), req.Model)
	c.Set(string(constant.ContextKeyChannelOtherSetting), dto.ChannelOtherSettings{
		AdvancedCustom: &dto.AdvancedCustomConfig{Routes: routes},
	})

	info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeResponses}
	info.OriginModelName, info.Request = req.Model, &req

	_, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
	require.Nil(t, apiErr)
	defer closer.Close()
	outbound, err := io.ReadAll(body)
	require.NoError(t, err)
	require.Equal(t, clientInput, string(req.Input), "prepare 不允许改写客户端请求")
	return outbound
}

func TestPrepareResponsesRequestDeepSeekEffectiveReasoning(t *testing.T) {
	disableGlobalPassThrough(t)
	settings := model_setting.GetGlobalSettings()
	const input = `[{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"found"}]`
	for _, tc := range []struct {
		name, effort, override, endpoint         string
		passthrough, replaceInput, wantReasoning bool
		globalPassthrough                        bool
	}{
		{name: "override enables thinking", effort: "none", override: "high", wantReasoning: true},
		{name: "override disables thinking", effort: "high", override: "none"},
		{name: "override replaces history", effort: "high", override: "high", replaceInput: true, wantReasoning: true},
		{name: "no override", effort: "high", wantReasoning: true},
		{name: "thinking disabled", effort: "none"},
		{name: "third party endpoint", effort: "none", override: "high", endpoint: "https://other.example"},
		{name: "passthrough bypasses overrides and normalization", effort: "none", override: "high", passthrough: true},
		{name: "global passthrough bypasses normalization", effort: "high", globalPassthrough: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings.PassThroughRequestEnabled = tc.globalPassthrough
			endpoint := tc.endpoint
			if endpoint == "" {
				endpoint = "https://API.DEEPSEEK.COM:443/v1"
			}
			raw := `{"model":"deepseek-flash","reasoning":{"effort":"` + tc.effort + `"},"input":` + input + `}`
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "deepseek-flash")
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeDeepSeek)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, endpoint)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.passthrough})
			if tc.override != "" {
				ops := []any{map[string]any{"path": "reasoning.effort", "mode": "set", "value": tc.override}, map[string]any{"path": "vendor_extension", "mode": "set", "value": "preserved"}}
				if tc.replaceInput {
					var replacement any
					require.NoError(t, common.Unmarshal([]byte(input), &replacement))
					ops = append(ops, map[string]any{"path": "input", "mode": "set", "value": replacement})
				}
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"operations": ops})
			}
			var req dto.OpenAIResponsesRequest
			require.NoError(t, common.Unmarshal([]byte(raw), &req))
			info := relaycommon.GenRelayInfoResponses(c, &req)
			_, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
			require.Nil(t, apiErr)
			t.Cleanup(func() { require.NoError(t, closer.Close()) })
			wire, err := io.ReadAll(body)
			require.NoError(t, err)
			if tc.passthrough || tc.globalPassthrough {
				assert.JSONEq(t, raw, string(wire))
				return
			}
			wantEffort := tc.effort
			if tc.override != "" {
				wantEffort = tc.override
				assert.Equal(t, "preserved", gjson.GetBytes(wire, "vendor_extension").String())
			}
			assert.Equal(t, wantEffort, gjson.GetBytes(wire, "reasoning.effort").String())
			if tc.wantReasoning {
				assert.Equal(t, "reasoning", gjson.GetBytes(wire, "input.0.type").String())
				assert.Equal(t, " ", gjson.GetBytes(wire, "input.0.content.0.text").String())
				assert.Equal(t, "function_call", gjson.GetBytes(wire, "input.1.type").String())
			} else {
				assert.JSONEq(t, input, gjson.GetBytes(wire, "input").Raw)
			}
		})
	}
}

// finalizedEgressPlugin rejects a body whose first input item is reasoning,
// which only the DeepSeek finalizer adds to the test request.
const finalizedEgressPlugin = `export const meta = {apiVersion: 1, key: "rp-finalized-egress", name: "Finalized egress", version: "1.0.0", author: {name: "Test"}};
export function egress(ctx, req) {
  const input = req.body && req.body.input;
  if (Array.isArray(input) && input.length && input[0].type === "reasoning") {
    return {action: "reject", code: "finalized.seen", message: "Egress saw the finalized body"};
  }
  return {action: "continue"};
}`

func TestEgressCanRejectCompressionReminderBeforeSending(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	const pluginSource = `export const meta = {apiVersion:1,key:"rp-reminder",name:"Reminder",version:"1.0.0",author:{name:"Test"}};
export function egress(ctx,req) { return req.body.input.some(m => Array.isArray(m.content) && m.content.some(p => p.type === "input_text" && p.text.includes("Request body "))) ? {action:"reject",code:"compact.seen",message:"reminder seen"} : {action:"continue"}; }`
	p, err := jsplugin.DefaultRegistry.Register(pluginSource, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(p.Meta.Key) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: `[{"id":"rem","name":"Reminder","plugin":"rp-reminder","enabled":true,"global":true}]`}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})
	up := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("rejected request reached upstream") }))
	t.Cleanup(up.Close)
	for _, passthrough := range []bool{false, true} {
		raw := `{"model":"gpt-4o","input":[{"role":"user","content":"` + strings.Repeat("x", 1000000) + `"}]}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
		c.Request.Header.Set("Content-Type", "application/json")
		t.Cleanup(func() { common.CleanupBodyStorage(c) })
		common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-4o")
		common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, up.URL)
		common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamBodyLimitMiB: 1, UpstreamBodyLimitAction: dto.UpstreamBodyRemind, PassThroughBodyEnabled: passthrough})
		_, _, apiErr := requestplugin.Ingress(c, types.RelayFormatOpenAIResponses)
		require.Nil(t, apiErr)
		var req dto.OpenAIResponsesRequest
		require.NoError(t, common.UnmarshalJsonStr(raw, &req))
		info := relaycommon.GenRelayInfoResponses(c, &req)
		adaptor, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
		require.Nil(t, apiErr)
		if closer != nil {
			t.Cleanup(func() { _ = closer.Close() })
		}
		_, err := adaptor.DoRequest(c, info, body)
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, types.ErrorCodeRequestRejected, apiErr.GetErrorCode())
	}
}

func TestPrepareResponsesRequestEgressReadsTheFinalizedBody(t *testing.T) {
	disableGlobalPassThrough(t)
	require.NoError(t, i18n.Init())
	plugin, err := jsplugin.DefaultRegistry.Register(finalizedEgressPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: `[{"id":"fe","name":"Finalized","plugin":"rp-finalized-egress","enabled":true,"global":true}]`}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})

	raw := `{"model":"deepseek-flash","reasoning":{"effort":"high"},"input":[{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"found"}]}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "deepseek-flash")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeDeepSeek)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://api.deepseek.com")
	common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{})
	_, _, apiErr := requestplugin.Ingress(c, types.RelayFormatOpenAIResponses)
	require.Nil(t, apiErr)
	var req dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal([]byte(raw), &req))
	info := relaycommon.GenRelayInfoResponses(c, &req)
	_, _, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
	if closer != nil {
		t.Cleanup(func() { _ = closer.Close() })
	}
	require.NotNil(t, apiErr, "egress must read the reasoning item the finalizer added")
	assert.Equal(t, types.ErrorCodeRequestRejected, apiErr.GetErrorCode())
}

func TestPrepareResponsesClaudeCacheBreakpoints(t *testing.T) {
	disableGlobalPassThrough(t)
	const marked = `[{"role":"developer","content":[{"type":"input_text","text":"rules","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"}}]},
	{"role":"user","content":"run"},{"type":"function_call","call_id":"fc","name":"read","arguments":"{}"},
	{"type":"function_call_output","call_id":"fc","output":[{"type":"input_text","text":"result","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`
	const plain = `[{"role":"user","content":"first"},{"role":"assistant","content":"ok"},{"role":"user","content":"again"}]`
	const five = `[{"role":"user","content":[{"type":"input_text","text":"a","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"input_text","text":"b","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"input_text","text":"c","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"input_text","text":"d","prompt_cache_breakpoint":{"mode":"explicit"}},{"type":"input_text","text":"e","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`
	native := constant.GetChannelBaseURL(constant.ChannelTypeAnthropic)
	for _, tc := range []struct {
		name, endpoint, input, extra string
		count                        int
		pass                         bool
	}{
		{"active boundary", native + "/", marked, `,"prompt_cache_options":{"mode":"explicit"}`, 2, false},
		{"no inferred writes", native, plain, `,"prompt_cache_key":"shared"`, 0, false},
		{"no extra boundary", native, marked, "", 2, false},
		{"limit", native, five, "", 4, false},
		{"custom endpoint", "https://other.example", marked, "", 0, false},
		{"passthrough", native, marked, "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"model":"claude-sonnet-4","input":` + tc.input + tc.extra + "}"
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude-sonnet-4")
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, tc.endpoint)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.pass})
			var req dto.OpenAIResponsesRequest
			require.NoError(t, common.Unmarshal([]byte(raw), &req))
			info := relaycommon.GenRelayInfoResponses(c, &req)
			_, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
			require.Nil(t, apiErr)
			defer closer.Close()
			wire, err := io.ReadAll(body)
			require.NoError(t, err)
			if tc.pass {
				assert.JSONEq(t, raw, string(wire))
				return
			}
			assert.False(t, gjson.GetBytes(wire, "cache_control").Exists())
			assert.NotContains(t, string(wire), "prompt_cache_")
			assert.Equal(t, tc.count, strings.Count(string(wire), `"cache_control"`))
			if tc.count == 2 {
				for _, path := range []string{"system.0", "messages.2.content.0"} {
					assert.JSONEq(t, `{"type":"ephemeral"}`, gjson.GetBytes(wire, path+".cache_control").Raw)
				}
				assert.False(t, gjson.GetBytes(wire, "messages.2.content.0.content.0.cache_control").Exists())
			}
		})
	}
}

func disableGlobalPassThrough(t *testing.T) {
	t.Helper()
	settings := model_setting.GetGlobalSettings()
	previous := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = previous })
	settings.PassThroughRequestEnabled = false
}

func TestResponsesPromptCacheByDestination(t *testing.T) {
	disableGlobalPassThrough(t)
	const marked = `{"mode":"explicit"}`
	const input = `[{"role":"user","content":[{"type":"input_text","text":"prefix","prompt_cache_breakpoint":` + marked + `}]},
		{"type":"function_call_output","call_id":"c","output":[{"type":"input_text","text":"result","prompt_cache_breakpoint":` + marked + `}]},
		{"type":"function_call_output","call_id":"d","output":[{"prompt_cache_breakpoint":"customer data","id":9007199254740993}]},
		{"type":"message","role":"user","content":"tail","prompt_cache_\u0062reakpoint":` + marked + `}]`
	const old, current = "gpt-5.5", "gpt-5.6-sol"
	for _, tc := range []struct {
		name                                           string
		channel                                        int
		model, mapped, override, base, options, policy string
		drop, pass                                     bool
		reject                                         string
	}{
		{name: "old snapshot", model: "gpt-4o-2024-08-06", drop: true},
		{name: "short snapshot", model: "gpt-4-0613", drop: true},
		{name: "preview snapshot", model: "gpt-4-1106-preview", drop: true},
		{name: "mapped down", model: current, mapped: old, drop: true, policy: "safe"},
		{name: "mapped up", model: old, mapped: current},
		{name: "override wins", model: old, override: current},
		{name: "override drops", model: current, override: "gpt-5.4-mini", drop: true},
		{name: "unknown variant", model: "gpt-5.5-vendor"},
		{name: "future version", model: "gpt-5.10"},
		{name: "custom endpoint", model: old, base: "https://api.openai.com.example"},
		{name: "azure deployment", model: old, channel: constant.ChannelTypeAzure, base: "https://test.openai.azure.com"},
		{name: "OpenRouter", model: old, channel: constant.ChannelTypeOpenRouter},
		{name: "Codex", model: current, channel: constant.ChannelTypeCodex, drop: true},
		{name: "Codex custom upstream", model: old, channel: constant.ChannelTypeCodex, base: "https://compatible.example"},
		{name: "Codex passthrough", model: old, channel: constant.ChannelTypeCodex, pass: true},
		{name: "strict", model: old, policy: "strict", reject: "prompt_cache"},
		{name: "prewarm", model: current, channel: constant.ChannelTypeCodex, options: `{"prewarm":true}`, reject: "prewarm"},
		{name: "last prewarm true", model: old, options: `{"prewarm":false,"prewarm":true}`, reject: "prewarm"},
		{name: "last prewarm false", model: old, options: `{"prewarm":true,"prewarm":false}`, drop: true},
		{name: "unknown option stays upstream", model: old, options: `{"action":"future"}`},
		{name: "native prewarm", model: current, options: `{"prewarm":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel := tc.channel
			if channel == 0 {
				channel = constant.ChannelTypeOpenAI
			}
			base := tc.base
			if base == "" {
				base = constant.GetChannelBaseURL(channel)
			}
			options := tc.options
			if options == "" {
				options = marked
			}
			raw := `{"model":"` + tc.model + `","input":` + input + `,"prompt_cache_options":` + options + `,"prompt_cache_key":"group","prompt_cache_retention":"24h","tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"prompt_cache_breakpoint":{"type":"string"}}}}]}`
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			common.SetContextKey(c, constant.ContextKeyOriginalModel, tc.model)
			common.SetContextKey(c, constant.ContextKeyChannelType, channel)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, base)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.pass})
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{ToolLossPolicy: tc.policy})
			if tc.mapped != "" {
				c.Set("model_mapping", `{"`+tc.model+`":"`+tc.mapped+`"}`)
			}
			if tc.override != "" {
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"model": tc.override})
			}
			var req dto.OpenAIResponsesRequest
			require.NoError(t, common.Unmarshal([]byte(raw), &req))
			info := relaycommon.GenRelayInfoResponses(c, &req)
			_, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
			if tc.reject != "" {
				require.NotNil(t, apiErr)
				assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
				assert.ErrorContains(t, apiErr, tc.reject)
				assert.True(t, types.IsSkipRetryError(apiErr))
				assert.Nil(t, body)
				return
			}
			require.Nil(t, apiErr)
			defer closer.Close()
			wire, err := io.ReadAll(body)
			require.NoError(t, err)
			for _, path := range []string{"input.0.content.0.prompt_cache_breakpoint", "input.1.output.0.prompt_cache_breakpoint", "input.3.prompt_cache_breakpoint", "prompt_cache_options"} {
				assert.Equal(t, !tc.drop, gjson.GetBytes(wire, path).Exists(), path)
			}
			assert.Equal(t, tc.drop, len(info.ConversionDiagnostics()) > 0)
			assert.Equal(t, "group", gjson.GetBytes(wire, "prompt_cache_key").String())
			assert.Equal(t, "24h", gjson.GetBytes(wire, "prompt_cache_retention").String())
			assert.Equal(t, "string", gjson.GetBytes(wire, "tools.0.parameters.properties.prompt_cache_breakpoint.type").String())
			assert.Equal(t, `[{"prompt_cache_breakpoint":"customer data","id":9007199254740993}]`, gjson.GetBytes(wire, "input.2.output").Raw)
			assert.Equal(t, "result", gjson.GetBytes(wire, "input.1.output.0.text").String())
		})
	}
}

func TestChatPromptCachePreservesToolData(t *testing.T) {
	const toolData = `[{"prompt_cache_breakpoint":"application value","count":9007199254740993}]`
	const body = `{"model":"gpt-5.3-codex","messages":[
		{"role":"tool","tool_call_id":"c","content":` + toolData + `},
		{"role":"user","content":[{"type":"text","text":"question","prompt_cache_breakpoint":{"mode":"explicit","ttl":"12h"},"cache_control":{"type":"ephemeral"}}]}
	]}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI, RequestURLPath: c.Request.URL.Path,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeOpenAI,
			ChannelBaseUrl: constant.GetChannelBaseURL(constant.ChannelTypeOpenAI),
		},
	}
	wire, apiErr := finalizeTextRequest(c, info, &openai.Adaptor{}, []byte(body))
	require.Nil(t, apiErr)
	assert.Equal(t, toolData, gjson.GetBytes(wire, "messages.0.content").Raw)
	assert.JSONEq(t, `{"type":"text","text":"question","cache_control":{"type":"ephemeral"}}`, gjson.GetBytes(wire, "messages.1.content.0").Raw)

	// An unknown marker can depend on the root options. Keep the pair intact.
	extended := strings.Replace(body, `"ttl":"12h"`, `"vendor":true`, 1)
	extended = strings.Replace(extended, `"messages":`, `"prompt_cache_options":{"mode":"explicit"},"messages":`, 1)
	wire, apiErr = finalizeTextRequest(c, info, &openai.Adaptor{}, []byte(extended))
	require.Nil(t, apiErr)
	assert.Equal(t, extended, string(wire))
}

// Inspect the wire body through a private test proxy client. Stop at the
// transport boundary so these cases cannot run inference or settlement.
type cacheProbeTransport struct {
	body []byte
}

func (p *cacheProbeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	p.body = data
	return &http.Response{
		StatusCode: http.StatusBadRequest,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"invalid_request_error","message":"end of capture"}}`)),
	}, nil
}

func TestExplicitCacheOnConvertedRequests(t *testing.T) {
	disableGlobalPassThrough(t)
	const chat = `{"model":"gpt-5.5","messages":[{"role":"user","content":[{"type":"text","text":"hello","prompt_cache_breakpoint":{"mode":"explicit"}}]}]}`
	const messages = `{"model":"gpt-5.6-sol","max_tokens":32,"messages":[{"role":"user","content":[{"type":"text","text":"hello","cache_control":{"type":"ephemeral"}}]}]}`
	settings := model_setting.GetGlobalSettings()
	saved := settings.ChatCompletionsToResponsesPolicy
	t.Cleanup(func() { settings.ChatCompletionsToResponsesPolicy = saved })
	channelSettings := dto.ChannelSettings{Proxy: "http://cache-probe.invalid:8080"}
	client, err := service.GetHttpClientWithProxySettings(channelSettings.Proxy, channelSettings)
	require.NoError(t, err)
	t.Cleanup(func() { service.InvalidateProxyClient(channelSettings.Proxy) })
	native := constant.GetChannelBaseURL(constant.ChannelTypeOpenAI)
	for _, tc := range []struct {
		name, endpoint, path, raw, model, override, field string
		keep                                              bool
	}{
		{"chat via responses", native, "/v1/chat/completions", chat, "gpt-5.5", "", "input", false},
		{"compatible proxy", "https://compatible.example", "/v1/chat/completions", chat, "gpt-5.5", "", "input", true},
		{"messages native", native, "/v1/messages", messages, "gpt-5.6-sol", "", "messages", true},
		{"messages late downgrade", native, "/v1/messages", messages, "gpt-5.6-sol", "gpt-5.5", "messages", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &cacheProbeTransport{}
			client.Transport = probe
			settings.ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
				Enabled: tc.field == "input", AllChannels: true, ModelPatterns: []string{".*"},
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.raw))
			c.Request.Header.Set("Content-Type", "application/json")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, tc.model)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, tc.endpoint)
			common.SetContextKey(c, constant.ContextKeyChannelSetting, channelSettings)
			if tc.override != "" {
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"model": tc.override})
			}
			var apiErr *types.NewAPIError
			if tc.path == "/v1/messages" {
				var req dto.ClaudeRequest
				require.NoError(t, common.Unmarshal([]byte(tc.raw), &req))
				apiErr = ClaudeHelper(c, relaycommon.GenRelayInfoClaude(c, &req))
			} else {
				var req dto.GeneralOpenAIRequest
				require.NoError(t, common.Unmarshal([]byte(tc.raw), &req))
				apiErr = TextHelper(c, relaycommon.GenRelayInfoOpenAI(c, &req))
			}
			require.ErrorContains(t, apiErr, "end of capture")
			if tc.override != "" {
				assert.Equal(t, tc.override, gjson.GetBytes(probe.body, "model").String())
			}
			assert.Equal(t, "hello", gjson.GetBytes(probe.body, tc.field+".0.content.0.text").String())
			assert.Equal(t, tc.keep, gjson.GetBytes(probe.body, tc.field+".0.content.0.prompt_cache_breakpoint").Exists())
		})
	}
}

func TestResponsesPromptCacheUsesResolvedChatRoute(t *testing.T) {
	disableGlobalPassThrough(t)
	const raw = `{"model":"gpt-5.4","input":[{"role":"user","content":[{"type":"input_text","text":"question","prompt_cache_breakpoint":{"mode":"explicit"}}]}]}`
	for _, tc := range []struct {
		base, route string
		keep        bool
	}{
		{"https://compatible.example", "https://api.openai.com/v1/chat/completions", false},
		{"https://api.openai.com", "https://compatible.example/v1/chat/completions", true},
	} {
		t.Run(tc.route, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(raw))
			var req dto.OpenAIResponsesRequest
			require.NoError(t, common.Unmarshal([]byte(raw), &req))
			common.SetContextKey(c, constant.ContextKeyOriginalModel, req.Model)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAdvancedCustom)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, tc.base)
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
				IncomingPath: "/v1/responses", UpstreamPath: tc.route, Converter: relayconvert.ConverterOpenAIResponsesToOpenAIChat,
			}}}})
			info := relaycommon.GenRelayInfoResponses(c, &req)
			_, body, closer, _, apiErr := PrepareResponsesRequest(c, info, &req)
			require.Nil(t, apiErr)
			defer closer.Close()
			wire, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.Equal(t, "question", gjson.GetBytes(wire, "messages.0.content.0.text").String())
			assert.Equal(t, tc.keep, gjson.GetBytes(wire, "messages.0.content.0.prompt_cache_breakpoint").Exists())
		})
	}
}
