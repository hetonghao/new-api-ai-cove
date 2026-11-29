package channel

import (
	"bytes"
	"io"
	"net/http"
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
	if req.ContentLength > 0 && info.BodyLimitEgress == nil && !shouldRemindCompact(c, info, promptField, req.ContentLength, limit) {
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
	if field == "" || info.ChannelSetting.UpstreamBodyLimitAction != dto.UpstreamBodyRemind || size < limit-limit/20 {
		return false
	}
	// A compaction call still carries the old history. Preserve its request and
	// allow it to consume the reserve, but never exempt it from the hard cap.
	if info.RelayMode == relayconstant.RelayModeResponsesCompact || relaycommon.IsDeepSeekReasoningRelay(info, info.UpstreamModelName) {
		return false
	}
	return gjson.Get(c.Request.Header.Get("X-Codex-Turn-Metadata"), "request_kind").Str != "compaction"
}

const compactReminder = "For this turn only, do not call tools. Briefly ask the user in their language to compact the conversation before continuing (in Codex, run /compact)."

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
	if shouldRemindCompact(c, info, promptField, size, limit) {
		var err error
		body, err = appendCompactReminder(body, promptField)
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

func appendCompactReminder(body []byte, promptField string) ([]byte, error) {
	meta := ojson.GetBytesNoCopy(body, "client_metadata.x-codex-turn-metadata")
	if gjson.Get(meta.String(), "request_kind").Str == "compaction" {
		return body, nil
	}
	field := ojson.GetBytesNoCopy(body, promptField)
	if (promptField == "input" || promptField == "query") && field.Type == ojson.String {
		if strings.HasSuffix(field.Str, compactReminder) {
			return body, nil
		}
		return sjson.SetBytes(body, promptField, field.Str+"\n\n"+compactReminder)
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
	if last.Get("role").Str == "user" && (last.Get("content").Str == compactReminder || last.Get("content.0.text").Str == compactReminder || last.Get("parts.0.text").Str == compactReminder) {
		return body, nil
	}
	message := map[string]any{"role": "user"}
	switch promptField {
	case "input":
		message["type"] = "message"
		message["content"] = []map[string]string{{"type": "input_text", "text": compactReminder}}
	case "contents":
		message["parts"] = []map[string]string{{"text": compactReminder}}
	default:
		message["content"] = compactReminder
	}
	raw, err := common.Marshal(message)
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(body, promptField+".-1", raw)
}
