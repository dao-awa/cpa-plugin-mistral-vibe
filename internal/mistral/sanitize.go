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
	// Normalize the nested messages array: map OpenAI-only roles
	// ("developer", "function") onto Mistral equivalents, rebuild OpenAI-only
	// content-part tags ("input_text", "output_text", "refusal",
	// "input_image") and over-decorated text parts into Mistral's shape, and
	// strip message-level extras — before the top-level allowlist pass.
	if normalizeRequestMessages(request) {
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

// mistralMessageFields is the strict allowlist of message-level keys on
// chat-completions messages accepted by Mistral Vibe's request models. Every
// other message-level key (OpenAI Responses / Anthropic artifacts such as
// "id", "status", "phase", "annotations", "refusal", "audio",
// "cache_control", and unknown future extras) is stripped so the strict
// models can never reject a request over them, while "role", "content",
// "tool_calls", "tool_call_id", "name" and "prefix" survive verbatim.
var mistralMessageFields = []string{
	"role",
	"content",
	"tool_calls",
	"tool_call_id",
	"name",
	"prefix",
}

// mistralContentPartTags lists content-part "type" tags that are valid for
// Mistral Vibe with a payload shape of their own; they are preserved
// verbatim instead of being rebuilt like the text family.
var mistralContentPartTags = []string{
	"thinking",
	"image_url",
	"document_url",
	"reference",
}

// normalizeRequestMessages normalizes the nested "messages" array so its
// roles, content parts, and message-level keys all match Mistral Vibe's
// discriminated-union schema. It reports whether anything changed. Missing,
// non-array, or non-object messages are left untouched.
func normalizeRequestMessages(request map[string]any) bool {
	messages, ok := request["messages"].([]any)
	if !ok {
		return false
	}
	changed := false
	for _, item := range messages {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if normalizeMessageRole(message) {
			changed = true
		}
		if normalizeMessageContent(message) {
			changed = true
		}
		if normalizeMessageExtras(message) {
			changed = true
		}
	}
	return changed
}

// normalizeMessageRole maps OpenAI-only message roles onto the Mistral Vibe
// equivalents: "developer" becomes "system" and legacy "function" becomes
// "tool". Mistral-native roles pass through untouched. It reports whether
// the role changed.
func normalizeMessageRole(message map[string]any) bool {
	role, ok := message["role"].(string)
	if !ok {
		return false
	}
	switch role {
	case "developer":
		message["role"] = "system"
		return true
	case "function":
		message["role"] = "tool"
		return true
	}
	return false
}

// normalizeMessageContent normalizes a message's "content" when it is an
// array of parts: every part is rebuilt into a clean Mistral shape, valid
// Mistral part tags are preserved verbatim, and parts that cannot map onto
// any Mistral tag are dropped so an invalid union tag can never reach the
// upstream. Plain-string or absent content is left untouched. It reports
// whether the content changed.
func normalizeMessageContent(message map[string]any) bool {
	parts, ok := message["content"].([]any)
	if !ok {
		return false
	}
	changed := false
	normalized := make([]any, 0, len(parts))
	for _, item := range parts {
		part, ok := item.(map[string]any)
		if !ok {
			normalized = append(normalized, item)
			continue
		}
		rebuilt, drop, partChanged := normalizeContentPart(part)
		if drop {
			changed = true
			continue
		}
		if partChanged {
			changed = true
		}
		normalized = append(normalized, rebuilt)
	}
	if !changed {
		return false
	}
	message["content"] = normalized
	return true
}

// normalizeContentPart maps one content part onto Mistral Vibe's schema and
// returns the part to send (nil when the part should be dropped), whether it
// should be dropped, and whether anything about it changed. OpenAI
// Responses-only tags ("input_text", "output_text", "refusal",
// "input_image") are rebuilt, over-decorated "text" parts are cleaned down
// to {"type","text"} (dropping extras such as "cache_control" and
// "annotations" that strict models reject), unknown tags carrying a "text"
// string are coerced to text, and unknown tags without one are dropped.
// Valid Mistral part tags (see mistralContentPartTags) are preserved
// verbatim — in particular the "thinking" parts produced by thinking.go.
func normalizeContentPart(part map[string]any) (rebuilt map[string]any, drop bool, changed bool) {
	tag, _ := part["type"].(string)
	switch tag {
	case "text":
		if len(part) == 2 {
			return part, false, false
		}
		text, _ := part["text"].(string)
		return map[string]any{"type": "text", "text": text}, false, true
	case "input_text", "output_text":
		text, _ := part["text"].(string)
		return map[string]any{"type": "text", "text": text}, false, true
	case "refusal":
		refusal, ok := part["refusal"].(string)
		if !ok {
			return nil, true, true
		}
		return map[string]any{"type": "text", "text": refusal}, false, true
	case "input_image":
		clean := map[string]any{"type": "image_url"}
		switch image := part["image_url"].(type) {
		case string:
			clean["image_url"] = image
		case map[string]any:
			clean["image_url"] = image
		default:
			return nil, true, true
		}
		return clean, false, true
	case "thinking", "image_url", "document_url", "reference":
		return part, false, false
	default:
		if text, ok := part["text"].(string); ok {
			return map[string]any{"type": "text", "text": text}, false, true
		}
		return nil, true, true
	}
}

// normalizeMessageExtras strips every message-level key outside
// mistralMessageFields (OpenAI Responses / Anthropic artifacts such as
// "id", "status", "phase", "annotations", "refusal", "audio", and
// "cache_control"), keeping role, content, tool_calls, tool_call_id, name,
// and prefix. It reports whether anything changed.
func normalizeMessageExtras(message map[string]any) bool {
	changed := false
	for field := range message {
		if !isMistralMessageField(field) {
			delete(message, field)
			changed = true
		}
	}
	return changed
}

// isMistralMessageField reports whether field is an accepted message-level
// key for a chat-completions message on Mistral Vibe.
func isMistralMessageField(field string) bool {
	for _, allowed := range mistralMessageFields {
		if field == allowed {
			return true
		}
	}
	return false
}
