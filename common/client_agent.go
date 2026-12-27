package common

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Indexes are stable Turbo wire IDs, independent of the display order.
var turboAgentNames = [...]string{
	"codex", "claude", "pi", "opencode", "mcode", "dsh", "agy", "grokbuild", "openclaw", "hermes",
	"kimi", "omp", "workbuddy", "zcode", "claude-desktop", "gemini", "copilot", "codebuddy", "qoder",
}

var agentVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][a-zA-Z0-9.-]+)?(?:\s|$)`)

// RequestClientAgent returns display-only provenance. Caller-supplied headers
// must never be used for access control, model selection or pricing.
func RequestClientAgent(req *http.Request) string {
	if req == nil {
		return ""
	}
	if sources := req.Header.Values("X-AI-Cove-Client"); len(sources) > 0 {
		if len(sources) != 1 || sources[0] != "turbo" {
			return ""
		}
		values := req.Header.Values("X-AI-Cove-Agent")
		if len(values) != 1 {
			return ""
		}
		id, err := strconv.Atoi(values[0])
		if err != nil || id < 0 || id >= len(turboAgentNames) || strconv.Itoa(id) != values[0] {
			return ""
		}
		return turboAgentNames[id]
	}
	if len(req.Header.Values("User-Agent")) > 1 || len(req.Header.Values("Originator")) > 1 {
		return ""
	}
	originator := strings.ToLower(strings.TrimSpace(req.Header.Get("Originator")))
	if originator == "codex cli" || originator == "codex desktop" || (isOfficialCodexOriginator(originator) && !strings.Contains(originator, " ")) {
		return "codex"
	}
	product, version, ok := strings.Cut(strings.TrimSpace(req.UserAgent()), "/")
	if !ok || !agentVersion.MatchString(version) {
		return ""
	}
	product = strings.ToLower(product)
	if isOfficialCodexOriginator(product) && !strings.Contains(product, " ") {
		return "codex"
	}
	switch product {
	case "codex", "codex desktop", "codex cli":
		return "codex"
	case "claude-cli", "claude-code":
		return "claude"
	case "pi", "pi-coding-agent":
		return "pi"
	case "opencode", "openclaw", "workbuddy", "zcode":
		return product
	case "minimax-code":
		return "mcode"
	case "deepseek-harness":
		return "dsh"
	case "kimi-cli":
		return "kimi"
	case "gemini-cli":
		return "gemini"
	case "github-copilot-cli":
		return "copilot"
	case "hermes-agent":
		return "hermes"
	case "oh-my-pi":
		return "omp"
	default:
		return ""
	}
}
