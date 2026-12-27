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
