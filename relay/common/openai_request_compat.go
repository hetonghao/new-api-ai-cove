package common

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func IsOfficialOpenAIURL(rawURL, path string) bool {
	target, err := url.Parse(rawURL)
	return err == nil && (target.Scheme == "https" || target.Scheme == "wss") &&
		strings.EqualFold(target.Hostname(), "api.openai.com") &&
		(target.Port() == "" || target.Port() == "443") && target.Path == path
}

func NormalizeOfficialOpenAIChatRequest(rawURL string, info *RelayInfo, body []byte) ([]byte, error) {
	if !IsOfficialOpenAIURL(rawURL, "/v1/chat/completions") {
		return body, nil
	}
	model := gjson.GetBytes(body, "model").String()
	if info != nil && info.IsChannelTest && isOpenAIChatModelSnapshot(model, "gpt-6.3-astra") {
		updated, err := normalizeOpenAIChatTestTokenLimit(body)
		if err != nil {
			return nil, fmt.Errorf("normalize OpenAI Chat channel test token limit: %w", err)
		}
		return updated, nil
	}

	// https://developers.openai.com/api/docs/guides/latest-model#migration-quickstart
	functionCallingRequiresNoReasoning := isOpenAIChatModelSnapshot(model, "gpt-6-luna") || isOpenAIChatModelSnapshot(model, "gpt-6-sol")
	functions := gjson.GetBytes(body, "functions")
	if !functionCallingRequiresNoReasoning || (!gjson.GetBytes(body, `tools.#(type=="function")`).Exists() &&
		(!functions.IsArray() || len(functions.Array()) == 0)) {
		return body, nil
	}
	updated, err := sjson.SetBytes(body, "reasoning_effort", "none")
	if err != nil {
		return nil, fmt.Errorf("normalize OpenAI Chat function reasoning: %w", err)
	}
	info.SetReasoningEffort("none")
	return updated, nil
}

func normalizeOpenAIChatTestTokenLimit(body []byte) ([]byte, error) {
	legacyLimit := gjson.GetBytes(body, "max_tokens")
	if !legacyLimit.Exists() {
		return body, nil
	}
	if !gjson.GetBytes(body, "max_completion_tokens").Exists() {
		var err error
		body, err = sjson.SetRawBytes(body, "max_completion_tokens", []byte(legacyLimit.Raw))
		if err != nil {
			return nil, err
		}
	}
	return sjson.DeleteBytes(body, "max_tokens")
}

func isOpenAIChatModelSnapshot(model, base string) bool {
	if model == base {
		return true
	}
	snapshot, ok := strings.CutPrefix(model, base+"-")
	if !ok {
		return false
	}
	_, err := time.Parse(time.DateOnly, snapshot)
	return err == nil
}
