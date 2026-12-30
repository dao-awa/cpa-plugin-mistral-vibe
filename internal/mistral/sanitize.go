package mistral

import "encoding/json"

// openAIOnlyFields are top-level chat-completions request fields that OpenAI
// accepts but Mistral Vibe's strict request models (extra="forbid") reject
// with 422 "Extra inputs are not permitted" (observed upstream as
// 3051: store: Extra inputs are not permitted). CLIProxyAPI's
// Anthropic-to-OpenAI translation injects some of these (notably "store"),
// so every outbound request must be sanitized before it is sent.
var openAIOnlyFields = []string{
	"store",
	"service_tier",
	"prompt_cache_key",
	"safety_identifier",
	"verbosity",
	"logit_bias",
	"logprobs",
	"top_logprobs",
	"user",
	"stream_options",
	"prediction",
	"audio",
	"modalities",
	"web_search_options",
}

// SanitizeRequestExtras maps OpenAI-only request fields onto their Mistral
// equivalents and strips the fields Mistral Vibe rejects. Bodies that are not
// JSON objects are returned untouched.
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
	for _, field := range openAIOnlyFields {
		if _, ok := request[field]; ok {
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
