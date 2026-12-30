package mistral

import "encoding/json"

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
