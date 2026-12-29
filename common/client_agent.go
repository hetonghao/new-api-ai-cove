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

var (
	agentVersion    = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][a-zA-Z0-9.-]+)?(?:\s|$)`)
	shortVersion    = regexp.MustCompile(`^[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:\s|$)`)
	claudeDesktopUA = regexp.MustCompile(`^mozilla/5\.0 (?:.* )?claude/\d+\.\d+\.\d+ (?:.* )?electron/\d+\.`)
	agentTrailer    = regexp.MustCompile(` \(([^();]+); (\d+\.\d+\.\d+(?:[-+][a-z0-9.-]+)?)\)$`)
	codexPlatform   = regexp.MustCompile(`^[^ ]+ \([^();]+; [^();]+\) [^()]+$`)
)

// RequestClientIdentity returns at most one display-only identifier. Never use
// caller-supplied provenance for access control, routing or billing.
func RequestClientIdentity(req *http.Request) (agent, sdkLanguage string) {
	if req == nil {
		return "", ""
	}
	if sources := req.Header.Values("X-AI-Cove-Client"); len(sources) > 0 {
		if len(sources) != 1 || sources[0] != "turbo" {
			return "", ""
		}
		// A managed client must supply its own ID, even if the UA looks familiar.
		values := req.Header.Values("X-AI-Cove-Agent")
		if len(values) != 1 {
			return "", ""
		}
		id, err := strconv.Atoi(values[0])
		if err != nil || id < 0 || id >= len(turboAgentNames) || strconv.Itoa(id) != values[0] {
			return "", ""
		}
		return turboAgentNames[id], ""
	}
	if len(req.Header.Values("User-Agent")) > 1 || len(req.Header.Values("Originator")) > 1 {
		return "", ""
	}
	ua := strings.ToLower(strings.TrimSpace(req.UserAgent()))
	originator := strings.ToLower(strings.TrimSpace(req.Header.Get("Originator")))
	if isCodexAgent(originator) {
		return "codex", ""
	}
	if claudeDesktopUA.MatchString(ua) {
		return "claude-desktop", ""
	}
	product, version, _ := strings.Cut(ua, "/")
	switch {
	case product == "cherrystudiomobile" && shortVersion.MatchString(version):
		return "cherry-studio-mobile", ""
	case product == "codex-imagegen-4k" && shortVersion.MatchString(version):
		return "codex-imagegen-4k", ""
	case agentVersion.MatchString(version):
		switch product {
		case "orca_desktop", "t3 code", "codexplusplus":
			return wrapperAgent(req, product, version, originator), ""
		default:
			if name := agentName(product); name != "" {
				return name, ""
			}
		}
	}
	return "", requestSDKLanguage(req.Header, ua)
}

func isCodexAgent(name string) bool {
	return name == "codex" || name == "codex cli" || name == "codex desktop" ||
		(!strings.Contains(name, " ") && isOfficialCodexOriginator(name))
}

func agentName(product string) string {
	if isCodexAgent(product) {
		return "codex"
	}
	switch product {
	case "claude-cli", "claude-code":
		return "claude"
	case "claude-desktop", "claude desktop":
		return "claude-desktop"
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

func wrapperAgent(req *http.Request, product, version, originator string) string {
	if name := agentName(originator); name != "" {
		return name
	}
	if trailer := agentTrailer.FindStringSubmatch(version); trailer != nil {
		if name := agentName(trailer[1]); name != "" {
			return name
		}
		// Codex app-server uses the host's clientInfo for both the product
		// and trailer. Match the full two-version handshake, never the host alone.
		if trailer[1] == product && codexPlatform.MatchString(strings.TrimSuffix(version, trailer[0])) &&
			(product == "t3 code" || product == "orca_desktop" && trailer[2] == "0.0.0") {
			return "codex"
		}
	}
	for _, key := range []string{"X-Codex-Turn-Metadata", "X-Codex-Turn-State", "X-Codex-Beta-Features"} {
		if values := req.Header.Values(key); len(values) == 1 && strings.TrimSpace(values[0]) != "" {
			return "codex"
		}
	}
	switch product {
	case "orca_desktop":
		return "orca"
	case "t3 code":
		return "t3-code"
	default:
		return "codex-plus-plus"
	}
}

func requestSDKLanguage(headers http.Header, ua string) string {
	if values := headers.Values("X-Stainless-Lang"); len(values) != 0 {
		if len(values) != 1 {
			return ""
		}
		return sdkLanguageName(strings.ToLower(strings.TrimSpace(values[0])))
	}
	if ua == "node" {
		return "javascript"
	}
	product, version, _ := strings.Cut(ua, "/")
	switch product {
	case "openai", "openaicompatibleclient", "anthropic":
		lang, sdkVersion, ok := strings.Cut(version, " ")
		if ok && agentVersion.MatchString(sdkVersion) {
			return sdkLanguageName(lang)
		}
	case "python-httpx", "python-urllib", "python-requests":
		if shortVersion.MatchString(version) {
			return "python"
		}
	case "go-http-client":
		if shortVersion.MatchString(version) {
			return "go"
		}
	case "node", "node-fetch", "axios":
		if agentVersion.MatchString(version) {
			return "javascript"
		}
	}
	return ""
}

func sdkLanguageName(name string) string {
	switch name {
	case "js", "javascript":
		return "javascript"
	case "ts", "typescript":
		return "typescript"
	case "python", "go", "java", "ruby", "php", "kotlin", "swift", "rust":
		return name
	case "c#", "csharp", "dotnet":
		return "dotnet"
	default:
		return ""
	}
}
