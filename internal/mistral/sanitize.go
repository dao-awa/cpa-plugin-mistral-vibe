package mistral

import (
	"encoding/json"
	"strings"
)

// mistralRequestFields is the strict allowlist of top-level chat-completions
// request fields accepted by Mistral Vibe's request models. Every other
// top-level field (OpenAI/Anthropic/CLIProxyAPI extras now or in the future,
// e.g. "thinking", "enable_thinking", "reasoning", "store", "service_tier",
// "cache_control", "unknown_future_field") is stripped so Mistral Vibe's
// strict models (extra="forbid") can never reject a request with
// 422 "Extra inputs are not permitted" (surfaced as 3051) again.
var mistralRequestFields = []string{
	"model",
	"messages",
	"stream",
	"temperature",
	"top_p",
	"max_tokens",
	"min_tokens",
	"stop",
	"random_seed",
	"presence_penalty",
	"frequency_penalty",
	"n",
	"tools",
	"tool_choice",
	"parallel_tool_calls",
	"response_format",
	"safe_prompt",
	"metadata",
	"reasoning_effort",
	"prompt_mode",
}

// SanitizeRequestExtras maps OpenAI-only request fields onto their Mistral
// equivalents, translates top-level "thinking" / "enable_thinking" into
// "reasoning_effort", and then strips every top-level field outside
// mistralRequestFields. Bodies that are not JSON objects are returned
// untouched.
func SanitizeRequestExtras(body []byte) []byte {
	var request map[string]any
	if err := json.Unmarshal(body, &request); err != nil {
		return body
	}
	changed := false
	// Map OpenAI's max_completion_tokens onto Mistral's max_tokens, then strip.
	if _, ok := request["max_completion_tokens"]; ok {
		if _, exists := request["max_tokens"]; !exists {
			request["max_tokens"] = request["max_completion_tokens"]
		}
		delete(request, "max_completion_tokens")
		changed = true
	}
	// Map OpenAI's seed onto Mistral's random_seed, then strip.
	if _, ok := request["seed"]; ok {
		if _, exists := request["random_seed"]; !exists {
			request["random_seed"] = request["seed"]
		}
		delete(request, "seed")
		changed = true
	}
	// Translate top-level thinking controls onto reasoning_effort. An explicit
	// reasoning_effort from the caller always wins; thinking "disabled" maps to
	// no reasoning_effort at all.
	if _, ok := request["reasoning_effort"]; !ok {
		switch {
		case thinkingRequestEnabled(request["thinking"]):
			request["reasoning_effort"] = "high"
			changed = true
		case request["enable_thinking"] == true:
			request["reasoning_effort"] = "high"
			changed = true
		}
	}
	// Seed a candidate reasoning_effort from OpenAI-style top-level
	// "reasoning": {"effort": "..."} when the caller did not send an explicit
	// reasoning_effort and the thinking controls did not set one either.
	if _, ok := request["reasoning_effort"]; !ok {
		if reasoning, ok := request["reasoning"].(map[string]any); ok {
			if effort, ok := reasoning["effort"]; ok {
				request["reasoning_effort"] = effort
			}
		}
	}
	// Normalize the reasoning_effort dialect onto Mistral Vibe's supported
	// values (["high","low","max"]). Unsupported or unrecognized values are
	// dropped entirely so Mistral Vibe can never reject the request with
	// 400 "reasoning_effort '...' is not supported for this model" (code 3051).
	if effort, ok := request["reasoning_effort"]; ok {
		if normalized, keep := normalizeReasoningEffort(effort); keep {
			request["reasoning_effort"] = normalized
		} else {
			delete(request, "reasoning_effort")
		}
		changed = true
	}
	// Strict allowlist pass: delete every top-level key Mistral Vibe does not
	// accept, including "thinking" and "enable_thinking" themselves.
	for field := range request {
		if !isMistralRequestField(field) {
			delete(request, field)
			changed = true
		}
	}
	if !changed {
		return body
	}
	output, err := json.Marshal(request)
	if err != nil {
		return body
	}
	return output
}

// thinkingRequestEnabled reports whether a top-level "thinking" value asks
// for reasoning. Only {"type":"enabled"} and {"type":"adaptive"} do; a missing,
// "disabled", or malformed value does not.
func thinkingRequestEnabled(value any) bool {
	thinking, ok := value.(map[string]any)
	if !ok {
		return false
	}
	switch thinking["type"] {
	case "enabled", "adaptive":
		return true
	}
	return false
}

// normalizeReasoningEffort maps a caller-supplied reasoning_effort value onto
// the dialect Mistral Vibe accepts. Mistral Vibe supports exactly
// "high", "low" and "max"; OpenAI-style clients send "medium", "minimal" or
// "none", and ZCode's connectivity probe sends "none". Values that ask for no
// reasoning at all, and any unrecognized value, are dropped (keep=false) so
// Mistral Vibe never rejects the request with 400 code 3051.
func normalizeReasoningEffort(value any) (string, bool) {
	effort, ok := value.(string)
	if !ok {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		return "low", true
	case "medium", "med":
		return "high", true
	case "high":
		return "high", true
	case "max", "xhigh", "very_high", "ultra", "persistent":
		return "max", true
	default:
		// "none", "minimal", "off", "disabled", "false", "0", "", and any
		// other unrecognized value: drop the field entirely.
		return "", false
	}
}

// isMistralRequestField reports whether field is an accepted top-level
// chat-completions request field for Mistral Vibe.
func isMistralRequestField(field string) bool {
	for _, allowed := range mistralRequestFields {
		if field == allowed {
			return true
		}
	}
	return false
}
