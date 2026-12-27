package channel

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type bodyLimitTestAdaptor struct {
	Adaptor
	url string
}

func (a bodyLimitTestAdaptor) GetRequestURL(*relaycommon.RelayInfo) (string, error) {
	return a.url, nil
}
func (bodyLimitTestAdaptor) SetupRequestHeader(_ *gin.Context, h *http.Header, _ *relaycommon.RelayInfo) error {
	h.Set("Content-Type", "application/json")
	return nil
}

func TestUpstreamBodyLimitRejectsBeforeContact(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(up.Close)
	for _, tc := range []struct {
		name            string
		size            int
		setting         string
		unknown, reject bool
	}{
		{"limit disabled", 1048577, "{}", false, false},
		{"exactly one MiB", 1048576, `{"upstream_body_limit_mib":1}`, false, false},
		{"one byte over", 1048577, `{"upstream_body_limit_mib":1}`, false, true},
		{"unknown length over", 1048577, `{"upstream_body_limit_mib":1}`, true, true},
		{"unknown length fits", 1048576, `{"upstream_body_limit_mib":1}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.Store(0)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, IsStream: true}
			require.NoError(t, common.UnmarshalJsonStr(tc.setting, &info.ChannelSetting))
			var body io.Reader = strings.NewReader(strings.Repeat("x", tc.size))
			if tc.unknown {
				body = io.NopCloser(body)
			}
			resp, err := DoApiRequest(bodyLimitTestAdaptor{url: up.URL + "/v1/chat/completions"}, c, info, body)
			if tc.reject {
				var apiErr *types.NewAPIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, 413, apiErr.StatusCode)
				assert.Equal(t, "local", service.RelayErrorSource(apiErr))
				assert.Equal(t, "request_too_large", apiErr.ToClaudeError().Type)
				assert.True(t, types.IsSkipRetryError(apiErr))
				assert.Zero(t, calls.Load())
				assert.False(t, c.Writer.Written())
				return
			}
			require.NoError(t, err)
			resp.Body.Close()
			assert.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestUpstreamBodyLimitCompressionReminder(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	const chat = `{"messages":[{"role":"user","content":"hi"}]}`
	const responses = `{"input":[{"role":"user","content":"hi"}]}`
	for _, tc := range []struct {
		name, path, input, turnKind string
		size                        int
		remind, reject              bool
	}{
		{"just below 90 percent", "/v1/responses", responses, "", 943718, false, false},
		{"first byte at 90 percent", "/v1/responses", responses, "", 943719, true, false},
		{"chat near cap", "/v1/chat/completions", chat, "", 1048000, true, false},
		{"string input", "/v1/responses", `{"input":"hi"}`, "", 943719, true, false},
		{"compact uses the reserve", "/v1/responses", responses, "compaction", 1048576, false, false},
		{"remote compact endpoint", "/v1/responses/compact", responses, "", 1048576, false, false},
		{"remote compact trigger", "/v1/responses", `{"input":[{"type":"compaction_trigger"}]}`, "", 1048576, false, false},
		{"previous compact in history", "/v1/responses", `{"input":[{"type":"compaction","encrypted_content":"opaque"},{"role":"user","content":"hi"}]}`, "", 943719, true, false},
		{"no room for appended instruction", "/v1/chat/completions", chat, "", 1048575, false, true},
		{"compact cannot bypass cap", "/v1/responses", responses, "compaction", 1048577, false, true},
		{"embedding is unchanged", "/v1/embeddings", `{"input":"hi"}`, "", 1048576, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Pad a JSON string (not whitespace), so reserialization cannot shrink the fixture.
			base := strings.TrimSuffix(tc.input, "}") + `,"padding":"`
			body := base + strings.Repeat("x", tc.size-len(base)-2) + `"}`
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				wire, err := io.ReadAll(r.Body)
				if !assert.NoError(t, err) {
					return
				}
				assert.EqualValues(t, len(wire), r.ContentLength)
				assert.LessOrEqual(t, len(wire), 1048576)
				if tc.remind {
					assert.True(t, gjson.ValidBytes(wire))
					assert.Contains(t, gjson.GetBytes(wire, "messages").Raw+gjson.GetBytes(wire, "input").String(), "Request body ")
					assert.Contains(t, gjson.GetBytes(wire, "messages").Raw+gjson.GetBytes(wire, "input").String(), "MiB of 1 MiB limit")
					assert.Contains(t, string(wire[:min(160, len(wire))]), "hi")
				} else {
					assert.True(t, body == string(wire), "payload must be preserved byte for byte")
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(up.Close)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", tc.path, nil)
			if tc.turnKind != "" {
				c.Request.Header.Set("X-Codex-Turn-Metadata", `{"request_kind":"compaction"}`)
			}
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
			require.NoError(t, common.UnmarshalJsonStr(`{"upstream_body_limit_mib":1,"upstream_body_limit_action":"remind_compact"}`, &info.ChannelSetting))
			resp, err := DoApiRequest(bodyLimitTestAdaptor{url: up.URL + tc.path}, c, info, strings.NewReader(body))
			if tc.reject {
				var apiErr *types.NewAPIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, 413, apiErr.StatusCode)
				assert.Zero(t, calls.Load())
				return
			}
			require.NoError(t, err)
			resp.Body.Close()
			assert.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestUpstreamBodyLimitReminderUsesClientAgent(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	body := `{"input":[{"role":"user","content":"hi"}],"padding":"` + strings.Repeat("x", 943719-len(`{"input":[{"role":"user","content":"hi"}],"padding":""}`)) + `"}`
	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{"turbo", map[string]string{"X-AI-Cove-Client": "turbo"}, "compact in Turbo (run /compact)"},
		{"codex", map[string]string{"User-Agent": "codex_cli_rs/0.179.0", "Originator": "codex_cli_rs", "X-Codex-Turn-Metadata": `{"request_kind":"turn"}`}, "compact in Codex (run /compact)"},
		{"claude", map[string]string{"User-Agent": "claude-cli/2.0.0"}, "compact in Claude Code (run /compact)"},
		{"unknown", nil, "compact in the current client (use its context-compaction feature)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wire []byte
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var err error
				wire, err = io.ReadAll(r.Body)
				assert.NoError(t, err)
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(up.Close)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			for k, v := range tc.headers {
				c.Request.Header.Set(k, v)
			}
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
			require.NoError(t, common.UnmarshalJsonStr(`{"upstream_body_limit_mib":1,"upstream_body_limit_action":"remind_compact"}`, &info.ChannelSetting))
			resp, err := DoApiRequest(bodyLimitTestAdaptor{url: up.URL + "/v1/responses"}, c, info, strings.NewReader(body))
			require.NoError(t, err)
			resp.Body.Close()
			text := gjson.GetBytes(wire, "input").String()
			assert.Contains(t, text, "Request body 0.9 MiB of 1 MiB limit (90.0%, over 90% threshold)")
			assert.Contains(t, text, tc.want)
			if tc.name == "unknown" {
				assert.NotContains(t, text, "Codex")
			}
		})
	}
}

func TestUpstreamBodyLimitReminderForDeepSeek(t *testing.T) {
	require.NoError(t, i18n.Init())
	service.InitHttpClient()
	const responses = `{"input":[{"role":"user","content":"hi"}]}`
	const chat = `{"messages":[{"role":"user","content":"hi"}]}`
	for _, tc := range []struct {
		name, path, input, turnKind string
		size                        int
		remind, reject              bool
	}{
		{"responses near cap", "/v1/responses", responses, "", 943719, true, false},
		{"chat near cap", "/v1/chat/completions", chat, "", 1048000, true, false},
		{"below threshold", "/v1/responses", responses, "", 943718, false, false},
		{"compaction does not remind", "/v1/responses", responses, "compaction", 943719, false, false},
		{"compact endpoint does not remind", "/v1/responses/compact", responses, "", 943719, false, false},
		{"over cap still rejects", "/v1/responses", responses, "", 1048577, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := strings.TrimSuffix(tc.input, "}") + `,"padding":"`
			body := base + strings.Repeat("x", tc.size-len(base)-2) + `"}`
			var calls atomic.Int32
			var wire []byte
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var err error
				wire, err = io.ReadAll(r.Body)
				assert.NoError(t, err)
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(up.Close)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", tc.path, nil)
			if tc.turnKind != "" {
				c.Request.Header.Set("X-Codex-Turn-Metadata", `{"request_kind":"compaction"}`)
			}
			info := &relaycommon.RelayInfo{
				ChannelMeta:     &relaycommon.ChannelMeta{},
				OriginModelName: "deepseek-v4.1-flash",
			}
			info.UpstreamModelName = "deepseek-v4.1-flash"
			require.NoError(t, common.UnmarshalJsonStr(`{"upstream_body_limit_mib":1,"upstream_body_limit_action":"remind_compact"}`, &info.ChannelSetting))
			resp, err := DoApiRequest(bodyLimitTestAdaptor{url: up.URL + tc.path}, c, info, strings.NewReader(body))
			if tc.reject {
				var apiErr *types.NewAPIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, 413, apiErr.StatusCode)
				assert.Zero(t, calls.Load())
				return
			}
			require.NoError(t, err)
			resp.Body.Close()
			assert.EqualValues(t, 1, calls.Load())
			if tc.remind {
				assert.Contains(t, string(wire), "Request body ")
				assert.NotEqual(t, body, string(wire))
			} else {
				assert.Equal(t, body, string(wire))
			}
		})
	}
}

func TestToWebSocketURL_converts_supported_schemes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "http", input: "http://example.com/v1/responses?x=1", want: "ws://example.com/v1/responses?x=1"},
		{name: "https", input: "https://example.com/v1/responses", want: "wss://example.com/v1/responses"},
		{name: "ws", input: "ws://example.com/v1/responses", want: "ws://example.com/v1/responses"},
		{name: "wss", input: "wss://example.com/v1/responses", want: "wss://example.com/v1/responses"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := toWebSocketURL(test.input)
			require.NoError(t, err)
			require.Equal(t, test.want, got)
		})
	}
}

func TestToWebSocketURL_rejects_unsupported_scheme(t *testing.T) {
	t.Parallel()

	_, err := toWebSocketURL("ftp://example.com/v1/responses")
	require.ErrorContains(t, err, "unsupported websocket url scheme")
}

func TestNewTaskAPIRequestInheritsClientCancellation(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	requestContext, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(requestContext)

	upstream, err := newTaskAPIRequest(c, "https://provider.example/tasks", nil)
	require.NoError(t, err)
	cancel()

	require.ErrorIs(t, upstream.Context().Err(), context.Canceled)
}

func TestProcessHeaderOverride_ChannelTestSkipsPassthroughRules(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Empty(t, headers)
}

func TestProcessHeaderOverride_ChannelTestSkipsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	_, ok := headers["x-upstream-trace"]
	require.False(t, ok)
}

func TestProcessHeaderOverride_NonTestKeepsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-upstream-trace"])
}

func TestProcessHeaderOverride_RuntimeOverrideIsFinalHeaderMap(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		IsChannelTest:             false,
		UseRuntimeHeadersOverride: true,
		RuntimeHeadersOverride: map[string]any{
			"x-static":  "runtime-value",
			"x-runtime": "runtime-only",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
				"X-Legacy": "legacy-only",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "runtime-value", headers["x-static"])
	require.Equal(t, "runtime-only", headers["x-runtime"])
	_, exists := headers["x-legacy"]
	require.False(t, exists)
}

func TestProcessHeaderOverride_PassthroughSkipsAcceptEncoding(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")
	ctx.Request.Header.Set("Accept-Encoding", "gzip")
	ctx.Request.Header.Set("X-AI-Cove-Agent", "0")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-trace-id"])

	require.NotContains(t, headers, "x-ai-cove-agent")
	_, hasAcceptEncoding := headers["accept-encoding"]
	require.False(t, hasAcceptEncoding)
}

func TestProcessHeaderOverride_PassHeadersTemplateSetsRuntimeHeaders(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("Originator", "Codex CLI")
	ctx.Request.Header.Set("Session_id", "sess-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		RequestHeaders: map[string]string{
			"Originator": "Codex CLI",
			"Session_id": "sess-123",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]any{
				"operations": []any{
					map[string]any{
						"mode":  "pass_headers",
						"value": []any{"Originator", "Session_id", "X-Codex-Beta-Features"},
					},
				},
			},
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
			},
		},
	}

	_, err := relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"gpt-4.1"}`), info)
	require.NoError(t, err)
	require.True(t, info.UseRuntimeHeadersOverride)
	require.Equal(t, "Codex CLI", info.RuntimeHeadersOverride["originator"])
	require.Equal(t, "sess-123", info.RuntimeHeadersOverride["session_id"])
	_, exists := info.RuntimeHeadersOverride["x-codex-beta-features"]
	require.False(t, exists)
	require.Equal(t, "legacy-value", info.RuntimeHeadersOverride["x-static"])

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "Codex CLI", headers["originator"])
	require.Equal(t, "sess-123", headers["session_id"])
	_, exists = headers["x-codex-beta-features"]
	require.False(t, exists)

	upstreamReq := httptest.NewRequest(http.MethodPost, "https://example.com/v1/responses", nil)
	applyHeaderOverrideToRequest(upstreamReq, headers)
	require.Equal(t, "Codex CLI", upstreamReq.Header.Get("Originator"))
	require.Equal(t, "sess-123", upstreamReq.Header.Get("Session_id"))
	require.Empty(t, upstreamReq.Header.Get("X-Codex-Beta-Features"))
}

func TestToWebSocketURL(t *testing.T) {
	for input, want := range map[string]string{
		"https://api.openai.com/v1/responses":             "wss://api.openai.com/v1/responses",
		"http://127.0.0.1:3000/v1/responses":              "ws://127.0.0.1:3000/v1/responses",
		"wss://chatgpt.com/backend-api/codex/responses":   "wss://chatgpt.com/backend-api/codex/responses",
		"ws://127.0.0.1:3000/backend-api/codex/responses": "ws://127.0.0.1:3000/backend-api/codex/responses",
	} {
		got, err := toWebSocketURL(input)
		require.NoError(t, err, input)
		assert.Equal(t, want, got, input)
	}
}
