package service

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAppendRelayTransportLogInfo_appends_websocket_lifecycle_fields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(nil)
	common.SetContextKey(ctx, constant.ContextKeyRelayTransport, "websocket")
	common.SetContextKey(ctx, constant.ContextKeyWebSocketUpstreamConnectMs, int64(12))
	common.SetContextKey(ctx, constant.ContextKeyWebSocketFirstEventMs, int64(23))
	common.SetContextKey(ctx, constant.ContextKeyWebSocketFirstOutputMs, int64(34))
	common.SetContextKey(ctx, constant.ContextKeyWebSocketCompleteMs, int64(45))
	common.SetContextKey(ctx, constant.ContextKeyWebSocketCloseReason, "upstream disconnected")
	other := model.NewLogOther()

	AppendRelayTransportLogInfo(ctx, other)

	require.Equal(t, map[string]interface{}{
		"transport":                     "websocket",
		"websocket_upstream_connect_ms": int64(12),
		"websocket_first_event_ms":      int64(23),
		"websocket_first_output_ms":     int64(34),
		"websocket_complete_ms":         int64(45),
		"websocket_close_reason":        "upstream disconnected",
	}, other.Snapshot())
}

func TestTurboCompressionLogIsPerRequest(t *testing.T) {
	ctx, _ := gin.CreateTestContext(nil)
	ctx.Request = &http.Request{Header: http.Header{}}
	ctx.Request.Header.Set("X-AI-Cove-Client", "turbo")
	for _, row := range []struct {
		value string
		count int
		zstd  bool
	}{
		{"v1/changed/20", 20, true},
		{"", 0, false},
		{"v1/kept", 0, true},
		{"v1/changed/0", 0, true},
		{"v1/changed/257", 257, false},
		{"v1/changed/0257", 0, false},
		{"v1/changed/-1", 0, false},
	} {
		common.SetTurboImageDecision(ctx, []string{row.value})
		ctx.Set(common.TurboWireZstdKey, row.zstd)
		other := model.NewLogOther()
		AppendRelayTransportLogInfo(ctx, other)
		data := other.Snapshot()
		if row.count > 0 {
			require.Equal(t, row.count, data["turbo_images_compressed"])
		} else {
			require.NotContains(t, data, "turbo_images_compressed")
		}
		if row.zstd {
			require.Equal(t, true, data["turbo_zstd"])
		} else {
			require.NotContains(t, data, "turbo_zstd")
		}
	}
}

func TestAppendRelayTransportLogInfoImagineSource(t *testing.T) {
	for _, source := range []string{"imagine", "unknown", ""} {
		t.Run(source, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(nil)
			ctx.Request = &http.Request{Header: http.Header{}}
			ctx.Request.Header.Set("X-AI-Cove-Client", source)
			other := model.NewLogOther()
			AppendRelayTransportLogInfo(ctx, other)
			if source == "imagine" {
				assert.Equal(t, "imagine", other.Snapshot()["client_source"])
			} else {
				assert.NotContains(t, other.Snapshot(), "client_source")
			}
		})
	}
}

func TestAppendRelayTransportLogInfo_appends_turbo_client_source(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(nil)
	ctx.Request = &http.Request{Header: http.Header{
		"X-Ai-Cove-Client":         []string{"turbo"},
		"X-Ai-Cove-Client-Version": []string{"mac/0.1.0-beta.4"},
	}}
	other := model.NewLogOther()

	AppendRelayTransportLogInfo(ctx, other)

	values := other.Snapshot()
	require.Equal(t, "turbo", values["client_source"])
	require.Equal(t, "mac/0.1.0-beta.4", values["client_version"])
}

func TestTurboAgentWireIDs(t *testing.T) {
	ctx, _ := gin.CreateTestContext(nil)
	ctx.Request = &http.Request{Header: http.Header{}}
	ctx.Request.Header.Set("X-AI-Cove-Client", "turbo")
	for id, expected := range []string{
		"codex", "claude", "pi", "opencode", "mcode", "dsh", "agy", "grokbuild", "openclaw", "hermes",
		"kimi", "omp", "workbuddy", "zcode", "claude-desktop", "gemini", "copilot", "codebuddy", "qoder",
	} {
		ctx.Request.Header.Set("X-AI-Cove-Agent", strconv.Itoa(id))
		other := model.NewLogOther()
		AppendRelayTransportLogInfo(ctx, other)
		assert.Equal(t, expected, other.Snapshot()["client_agent"], "agent ID %d", id)
	}
	ctx.Request.Header.Add("X-AI-Cove-Client", "turbo")
	other := model.NewLogOther()
	AppendRelayTransportLogInfo(ctx, other)
	assert.NotContains(t, other.Snapshot(), "client_agent")
}

func TestRelayAgentMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, source, ua, originator, want string
		ids                                []string
	}{
		{"pi", "turbo", "claude-cli/2.0.0", "", "pi", []string{"2"}},
		{"missing", "turbo", "codex_cli_rs/1.2.3", "", "", nil},
		{"invalid", "turbo", "", "", "", []string{"19"}},
		{"leading zero", "turbo", "", "", "", []string{"01"}},
		{"signed", "turbo", "", "", "", []string{"+1"}},
		{"negative", "turbo", "", "", "", []string{"-1"}},
		{"extra whitespace", "turbo", "", "", "", []string{" 0"}},
		{"duplicate", "turbo", "", "", "", []string{"2", "2"}},
		{"combined", "turbo", "", "", "", []string{"1, 2"}},
		{"name", "turbo", "", "", "", []string{"codex"}},
		{"spoof", "", "", "", "", []string{"0"}},
		{"imagine", "imagine", "pi/1.2.3", "", "", []string{"0"}},
		{"direct codex", "", "codex_cli_rs/0.142.0-alpha.1 (Mac OS)", "", "codex", nil},
		{"originator", "", "", "codex_vscode", "codex", nil},
		{"official name", "", "", "Codex CLI", "codex", nil},
		{"fake codex", "", "", "Codex model", "", nil},
		{"direct pi", "", "pi-coding-agent/0.63.2", "", "pi", []string{"1"}},
		{"direct claude", "", "claude-cli/2.0.0 (external, cli)", "", "claude", nil},
		{"desktop electron", "", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Claude/20.3155.2 Chrome/156.0.8078.159 Electron/45.8.2 Safari/537.36 MSIX", "", "claude-desktop", nil},
		{"browser", "", "Mozilla/5.0 Claude/20.3155.2 Chrome/156.0.8078.159 Safari/537.36", "", "", nil},
		{"unrelated electron app", "", "Mozilla/5.0 Not-Claude/20.3155.2 Electron/45.8.2", "", "", nil},
		{"named desktop", "", "Claude Desktop/20.3155.2", "", "claude-desktop", nil},
		{"cherry mobile", "", "CherryStudioMobile/1.0", "", "cherry-studio-mobile", nil},
		{"image tool", "", "codex-imagegen-4k/1.0", "", "codex-imagegen-4k", nil},
		{"codex plus plus", "", "CodexPlusPlus/2.9.23", "", "codex-plus-plus", nil},
		{"orca fallback", "", "orca_desktop/0.180.0", "", "orca", nil},
		{"orca codex handshake", "", "orca_desktop/0.180.0 (Mac OS 27.3.0; arm64) unknown (orca_desktop; 0.0.0)", "", "codex", nil},
		{"t3 fallback", "", "T3 Code/0.1.18", "", "t3-code", nil},
		{"t3 codex handshake", "", "T3 Code/0.180.0 (Windows 10.0.26300; x86_64) unknown (T3 Code; 0.1.18)", "", "codex", nil},
		{"t3 explicit agent", "", "T3 Code/0.1.18 (claude-cli; 2.1.358)", "", "claude", nil},
		{"orca unrelated suffix", "", "orca_desktop/1.2.3 (orca_desktop; 0.0.0)", "", "orca", nil},
		{"t3 codex trailer", "", "T3 Code/0.180.0 (Mac OS 27.3.0; arm64) unknown (codex_exec; 0.180.0)", "", "codex", nil},
		{"wrapper originator", "", "orca_desktop/0.180.0", "codex_cli_rs", "codex", nil},
		{"wrapper unrelated text", "", "T3 Code/0.180.0 (codex model; 1.2.3)", "", "t3-code", nil},
		{"fake app", "", "sdk/1.2.3 (codex_exec; 0.180.0)", "", "", nil},
		{"old turbo wrapper", "turbo", "T3 Code/0.180.0 (codex_exec; 0.180.0)", "codex_cli_rs", "", nil},
		{"direct opencode", "", "OpenCode/1.1.24", "", "opencode", nil},
		{"not product", "", "sdk/1.2.3 pi/2.3.4", "", "", nil},
		{"not version", "", "pi/1.2.3extra", "", "", nil},
		{"model", "", "claude-sonnet/1.2.3", "", "", nil},
		{"generic", "", "OpenAI/JS 6.0.1", "", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(nil)
			ctx.Request = &http.Request{Header: http.Header{}}
			headers := ctx.Request.Header
			if tc.source != "" {
				headers.Set("X-AI-Cove-Client", tc.source)
			}
			headers.Set("User-Agent", tc.ua)
			headers.Set("Originator", tc.originator)
			for _, value := range tc.ids {
				headers.Add("X-AI-Cove-Agent", value)
			}
			other := model.NewLogOther()
			AppendRelayTransportLogInfo(ctx, other)
			fields := other.Snapshot()
			if tc.want == "" {
				assert.NotContains(t, fields, "client_agent")
			} else {
				assert.Equal(t, tc.want, fields["client_agent"])
			}
			if tc.ua != "" {
				assert.NotContains(t, other.JSONString(), tc.ua)
			}
		})
	}
}

func TestLogClientIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, ua        string
		headers         http.Header
		agent, language string
	}{
		{"python", "OpenAI/Python 2.54.0", nil, "", "python"},
		{"go", "Go-http-client/1.1", nil, "", "go"},
		{"node", "node", nil, "", "javascript"},
		{"js sdk", "OpenAICompatibleClient/JS 6.49.0", nil, "", "javascript"},
		{"explicit language before runtime", "node", http.Header{"X-Stainless-Lang": {"ts"}}, "", "typescript"},
		{"malformed sdk", "OpenAI/Python 2.54.0extra", nil, "", ""},
		{"httpx", "python-httpx/0.28.1", nil, "", "python"},
		{"urllib", "Python-urllib/3.9", nil, "", "python"},
		{"sdk language header", "custom-sdk/1.0", http.Header{"X-Stainless-Lang": {"ruby"}}, "", "ruby"},
		{"agent before SDK", "pi/1.2.3", http.Header{"X-Stainless-Lang": {"js"}}, "pi", ""},
		{"wrapper before SDK", "T3 Code/0.180.0", http.Header{"X-Stainless-Lang": {"js"}}, "t3-code", ""},
		{"codex turn", "T3 Code/0.180.0", http.Header{"X-Codex-Turn-Metadata": {`{"request_kind":"turn"}`}}, "codex", ""},
		{"unrelated header", "orca_desktop/0.180.0", http.Header{"X-Codex-Unrelated": {"1"}}, "orca", ""},
		{"unsupported", "curl/8.23.0", nil, "", ""},
		{"embedded text", "other/1.0 (OpenAI/Python 2.54.0)", nil, "", ""},
		{"unknown language", "", http.Header{"X-Stainless-Lang": {"../untrusted"}}, "", ""},
		{"multiple values", "node", http.Header{"X-Stainless-Lang": {"java", "go"}}, "", ""},
		{"multiple ua", "", http.Header{"User-Agent": {"node", "Go-http-client/1.1"}}, "", ""},
		{"imagine", "Python-urllib/3.9", http.Header{"X-Ai-Cove-Client": {"imagine"}}, "", ""},
		{"turbo", "OpenAI/Python 2.54.0", http.Header{"X-Ai-Cove-Client": {"turbo"}}, "", ""},
		{"invalid turbo", "node", http.Header{"X-Ai-Cove-Client": {"turbo"}, "X-Ai-Cove-Agent": {"99"}}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(nil)
			ctx.Request = &http.Request{Header: tc.headers.Clone()}
			if ctx.Request.Header == nil {
				ctx.Request.Header = make(http.Header)
			}
			if tc.ua != "" {
				ctx.Request.Header.Set("User-Agent", tc.ua)
			}
			other := model.NewLogOther()
			AppendRelayTransportLogInfo(ctx, other)
			want := map[string]any{}
			if source := ctx.GetHeader("X-AI-Cove-Client"); source != "" {
				want["client_source"] = source
			}
			if tc.agent != "" {
				want["client_agent"] = tc.agent
			}
			if tc.language != "" {
				want["sdk_language"] = tc.language
			}
			assert.Equal(t, want, other.Snapshot())
		})
	}
}

func TestTaskLogRetainsOnlySDKLanguage(t *testing.T) {
	ctx, _ := gin.CreateTestContext(nil)
	ctx.Request = &http.Request{Header: http.Header{"User-Agent": {"OpenAI/Python 2.54.0"}}}
	snapshot := TaskExecutionSnapshotFromContext(ctx)
	require.NotNil(t, snapshot)
	data, err := common.Marshal(snapshot)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "OpenAI/Python")
	task := new(model.Task)
	require.NoError(t, common.Unmarshal(data, &task.PrivateData.Execution))
	log := model.NewLogOther()
	appendTaskLogInfo(task, log)
	assert.Equal(t, map[string]any{"sdk_language": "python"}, log.Snapshot())
}

func TestWebSocketAndTaskAgentMetadata(t *testing.T) {
	ctx, _ := gin.CreateTestContext(nil)
	ctx.Request = &http.Request{Header: http.Header{}}
	ctx.Request.Header.Set("X-AI-Cove-Client", "turbo")
	ctx.Request.Header.Set("X-AI-Cove-Client-Version", "mac/2.4.2")
	ctx.Request.Header.Set("X-AI-Cove-Agent", "0")
	common.SetContextKey(ctx, constant.ContextKeyRelayTransport, "websocket")
	ctx.Set(common.TurboWireZstdKey, true)
	other := model.NewLogOther()
	AppendRelayTransportLogInfo(ctx, other)
	require.Equal(t, map[string]any{"client_source": "turbo", "client_version": "mac/2.4.2", "client_agent": "codex", "turbo_zstd": true, "transport": "websocket"}, other.Snapshot())
	for _, source := range []string{"turbo", "direct"} {
		if source == "direct" {
			ctx.Request.Header.Del("X-AI-Cove-Client")
			ctx.Request.Header.Set("User-Agent", "pi/1.2.3")
		}
		snapshot := TaskExecutionSnapshotFromContext(ctx)
		require.NotNil(t, snapshot)
		data, err := common.Marshal(snapshot)
		require.NoError(t, err)
		ctx.Request.Header.Set("X-AI-Cove-Agent", "18")
		task := new(model.Task)
		require.NoError(t, common.Unmarshal(data, &task.PrivateData.Execution))
		log := model.NewLogOther()
		appendTaskLogInfo(task, log)
		if source == "turbo" {
			assert.Equal(t, map[string]any{"client_source": "turbo", "client_version": "mac/2.4.2", "client_agent": "codex"}, log.Snapshot())
		} else {
			assert.Equal(t, map[string]any{"client_agent": "pi"}, log.Snapshot())
		}
	}
}
