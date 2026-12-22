package channel

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ContentLength comes from the final outbound reader, not the client's header.
func prepareUpstreamBody(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request, adaptor Adaptor) error {
	limit := info.ChannelSetting.UpstreamBodyLimitBytes()
	if limit == 0 {
		return nil
	}
	if req.Body == nil || req.Body == http.NoBody {
		_, err := ApplyUpstreamBodyLimit(c, info, nil, "")
		return err
	}
	if req.ContentLength > limit {
		req.Body.Close()
		return service.UpstreamBodyLimitError(c, info.ChannelSetting.UpstreamBodyLimitMiB)
	}
	var promptField string
	if adaptor != nil && info.ChannelSetting.UpstreamBodyLimitAction == dto.UpstreamBodyRemind {
		promptField = compactPromptField(req, adaptor)
	}
	if req.ContentLength > 0 && info.BodyLimitEgress == nil && !shouldRemindAnyCompact(c, info, promptField, req.ContentLength, limit) {
		return nil
	}
	// Unknown-length readers (including chunked multipart) must be measured
	// before opening a connection. Read at most one byte beyond the cap.
	body, err := io.ReadAll(io.LimitReader(req.Body, limit+1))
	req.Body.Close()
	if err != nil {
		return err
	}
	body, err = ApplyUpstreamBodyLimit(c, info, body, promptField)
	if err != nil {
		return err
	}
	req.ContentLength = int64(len(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.Body, _ = req.GetBody()
	if len(body) == 0 {
		req.Body = http.NoBody
	}
	return nil
}

// Only recognized conversational wire formats can carry a user-visible reminder.
// An empty field still enforces the hard cap (files, tasks, signed/opaque bodies).
func compactPromptField(req *http.Request, adaptor Adaptor) string {
	// A provider plugin may already have hashed a payload for signing.
	if _, signed := adaptor.(RequestSigner); signed {
		return ""
	}
	for _, name := range []string{"Content-MD5", "Digest", "Content-Digest"} {
		if req.Header.Get(name) != "" {
			return ""
		}
	}
	if encoding := req.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return ""
	}
	kind, _, _ := strings.Cut(strings.ToLower(req.Header.Get("Content-Type")), ";")
	kind = strings.TrimSpace(kind)
	if kind != "" && kind != "application/json" && !strings.HasSuffix(kind, "+json") {
		return ""
	}
	path := strings.TrimSuffix(req.URL.Path, "/")
	switch {
	case strings.HasSuffix(path, "/responses"):
		return "input"
	case strings.HasSuffix(path, "/chat-messages"):
		return "query"
	case strings.HasSuffix(path, "/chat/completions"), strings.HasSuffix(path, "/messages"), strings.HasSuffix(path, "/api/chat"):
		return "messages"
	case strings.HasSuffix(path, ":generateContent"), strings.HasSuffix(path, ":streamGenerateContent"):
		return "contents"
	}
	return ""
}

func shouldRemindCompact(c *gin.Context, info *relaycommon.RelayInfo, field string, size, limit int64) bool {
	if field == "" || info.ChannelSetting.UpstreamBodyLimitAction != dto.UpstreamBodyRemind || size < compactReminderThreshold(limit) {
		return false
	}
	// A compaction call still carries the old history. Preserve its request and
	// allow it to consume the reserve, but never exempt it from the hard cap.
	if info.RelayMode == relayconstant.RelayModeResponsesCompact || relaycommon.IsDeepSeekReasoningRelay(info, info.UpstreamModelName) {
		return false
	}
	return gjson.Get(c.Request.Header.Get("X-Codex-Turn-Metadata"), "request_kind").Str != "compaction"
}

// shouldRemindDeepSeekCompact is the DeepSeek-specific equivalent of
// shouldRemindCompact. DeepSeek keeps its dedicated request normalization and
// history path, so the generic reminder path above still excludes it; this
// branch only appends a trailing user message after that path has finished.
func shouldRemindDeepSeekCompact(c *gin.Context, info *relaycommon.RelayInfo, field string, size, limit int64) bool {
	if !relaycommon.IsDeepSeekReasoningRelay(info, info.UpstreamModelName) {
		return false
	}
	if field == "" || info.ChannelSetting.UpstreamBodyLimitAction != dto.UpstreamBodyRemind || size < compactReminderThreshold(limit) {
		return false
	}
	if info.RelayMode == relayconstant.RelayModeResponsesCompact {
		return false
	}
	return gjson.Get(c.Request.Header.Get("X-Codex-Turn-Metadata"), "request_kind").Str != "compaction"
}

func shouldRemindAnyCompact(c *gin.Context, info *relaycommon.RelayInfo, field string, size, limit int64) bool {
	return shouldRemindCompact(c, info, field, size, limit) || shouldRemindDeepSeekCompact(c, info, field, size, limit)
}

const (
	compactReminderPrefix           = "Request body "
	compactReminderThresholdPercent = 90
)

func compactReminderThreshold(limit int64) int64 {
	return limit - limit*(100-compactReminderThresholdPercent)/100
}

func compactMiB(bytes int64) string {
	value := strconv.FormatFloat(float64(bytes)/float64(1<<20), 'f', 2, 64)
	value = strings.TrimRight(value, "0")
	return strings.TrimRight(value, ".")
}

func compactAgent(c *gin.Context) (string, string) {
	var req *http.Request
	if c != nil {
		req = c.Request
	}
	if req == nil {
		return "the current client", "use its context-compaction feature"
	}
	ua := strings.ToLower(strings.TrimSpace(req.UserAgent()))
	switch {
	case common.IsCodexClientRequest(req) || strings.Contains(ua, "codex") || req.Header.Get("X-Codex-Turn-Metadata") != "":
		return "Codex", "run /compact"
	case strings.Contains(ua, "claude"):
		return "Claude Code", "run /compact"
	case strings.EqualFold(strings.TrimSpace(req.Header.Get("X-AI-Cove-Client")), "turbo"):
		return "Turbo", "run /compact"
	default:
		return "the current client", "use its context-compaction feature"
	}
}

func compactReminder(c *gin.Context, size, limit int64) string {
	agent, hint := compactAgent(c)
	percent := float64(size) * 100 / float64(limit)
	return fmt.Sprintf("Request body %s MiB of %s MiB limit (%.1f%%, over %d%% threshold). No tools. Briefly ask the user in their language to compact in %s (%s) and state these numbers.",
		compactMiB(size), compactMiB(limit), percent, compactReminderThresholdPercent, agent, hint)
}

func isCompactReminderText(text string) bool {
	text = strings.TrimSpace(text)
	return strings.HasPrefix(text, compactReminderPrefix) && strings.Contains(text, " MiB of ")
}

// ApplyUpstreamBodyLimit checks a finished payload before the transport or SDK
// signs it. It never changes the input buffer, including on a retry.
func ApplyUpstreamBodyLimit(c *gin.Context, info *relaycommon.RelayInfo, body []byte, promptField string) ([]byte, error) {
	if info == nil || info.ChannelMeta == nil || info.ChannelSetting.UpstreamBodyLimitMiB == 0 {
		return body, nil
	}
	limit := info.ChannelSetting.UpstreamBodyLimitBytes()
	size := int64(len(body))
	if size > limit {
		return nil, service.UpstreamBodyLimitError(c, info.ChannelSetting.UpstreamBodyLimitMiB)
	}
	if shouldRemindAnyCompact(c, info, promptField, size, limit) {
		var err error
		body, err = appendCompactReminder(c, body, promptField, size, limit)
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > limit {
			return nil, service.UpstreamBodyLimitError(c, info.ChannelSetting.UpstreamBodyLimitMiB)
		}
	}
	if observe := info.BodyLimitEgress; observe != nil {
		info.BodyLimitEgress = nil
		if apiErr := observe(body); apiErr != nil {
			return nil, apiErr
		}
	}
	return body, nil
}

func appendCompactReminder(c *gin.Context, body []byte, promptField string, size, limit int64) ([]byte, error) {
	meta := ojson.GetBytesNoCopy(body, "client_metadata.x-codex-turn-metadata")
	if gjson.Get(meta.String(), "request_kind").Str == "compaction" {
		return body, nil
	}
	reminder := compactReminder(c, size, limit)
	field := ojson.GetBytesNoCopy(body, promptField)
	if (promptField == "input" || promptField == "query") && field.Type == ojson.String {
		if isCompactReminderText(field.Str) {
			return body, nil
		}
		if idx := strings.LastIndex(field.Str, "\n\n"+compactReminderPrefix); idx >= 0 && isCompactReminderText(field.Str[idx+2:]) {
			return body, nil
		}
		return sjson.SetBytes(body, promptField, field.Str+"\n\n"+reminder)
	}
	if !field.IsArray() {
		return body, nil
	}
	var last ojson.Result
	field.ForEach(func(_, item ojson.Result) bool { last = item; return true })
	if promptField == "input" && last.Get("type").Str == "compaction_trigger" {
		return body, nil
	}
	// Stacked gateways can apply the same policy to the same turn.
	if last.Get("role").Str == "user" && (isCompactReminderText(last.Get("content").Str) || isCompactReminderText(last.Get("content.0.text").Str) || isCompactReminderText(last.Get("parts.0.text").Str)) {
		return body, nil
	}
	message := map[string]any{"role": "user"}
	switch promptField {
	case "input":
		message["type"] = "message"
		message["content"] = []map[string]string{{"type": "input_text", "text": reminder}}
	case "contents":
		message["parts"] = []map[string]string{{"text": reminder}}
	default:
		message["content"] = reminder
	}
	raw, err := common.Marshal(message)
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(body, promptField+".-1", raw)
}
