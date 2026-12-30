package mistral

import (
	"bytes"
	"encoding/json"
	"strings"
)

var thinkingFields = []string{"reasoning_content", "reasoning", "reasoning_details"}

func ThinkingText(message map[string]any) string {
	for _, field := range []string{"reasoning_content", "reasoning"} {
		if value, ok := message[field].(string); ok && value != "" {
			return value
		}
	}
	details, ok := message["reasoning_details"].([]any)
	if !ok {
		return ""
	}
	var output bytes.Buffer
	for _, detail := range details {
		detailMap, ok := detail.(map[string]any)
		if !ok {
			continue
		}
		if value, ok := detailMap["text"].(string); ok && value != "" {
			output.WriteString(value)
			continue
		}
		if value, ok := detailMap["summary"].(string); ok {
			output.WriteString(value)
		}
	}
	return output.String()
}

func AsMistralMessage(message map[string]any) bool {
	found := false
	for _, field := range thinkingFields {
		if _, exists := message[field]; exists {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	thinking := ThinkingText(message)
	for _, field := range thinkingFields {
		delete(message, field)
	}
	if thinking == "" || message["role"] != "assistant" || message["prefix"] == true {
		return true
	}
	thinkingPart := map[string]any{"type": "thinking", "thinking": []any{map[string]any{"type": "text", "text": thinking}}}
	switch content := message["content"].(type) {
	case string:
		if content == "" {
			message["content"] = []any{thinkingPart}
		} else {
			message["content"] = []any{thinkingPart, map[string]any{"type": "text", "text": content}}
		}
	case []any:
		message["content"] = append([]any{thinkingPart}, content...)
	default:
		message["content"] = []any{thinkingPart}
	}
	return true
}

func RewriteRequestBody(body []byte) []byte {
	if !bytes.Contains(body, []byte("reasoning")) {
		return body
	}
	var request map[string]any
	if err := json.Unmarshal(body, &request); err != nil {
		return body
	}
	messages, ok := request["messages"].([]any)
	if !ok {
		return body
	}
	changed := false
	for _, item := range messages {
		message, ok := item.(map[string]any)
		if ok && AsMistralMessage(message) {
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

func RewriteCompletion(body []byte) []byte {
	var response map[string]any
	if err := json.Unmarshal(body, &response); err != nil {
		return body
	}
	choices, ok := response["choices"].([]any)
	if !ok {
		return body
	}
	changed := false
	for _, item := range choices {
		choice, ok := item.(map[string]any)
		if !ok {
			continue
		}
		message, ok := choice["message"].(map[string]any)
		if !ok {
			continue
		}
		if normalizeThinkingContent(message, "content", false) {
			changed = true
		}
	}
	if !changed {
		return body
	}
	output, err := json.Marshal(response)
	if err != nil {
		return body
	}
	return output
}

func RewriteStreamChunk(body []byte) []byte {
	var chunk map[string]any
	if err := json.Unmarshal(body, &chunk); err != nil {
		return body
	}
	choices, ok := chunk["choices"].([]any)
	if !ok {
		return body
	}
	changed := false
	for _, item := range choices {
		choice, ok := item.(map[string]any)
		if !ok {
			continue
		}
		delta, ok := choice["delta"].(map[string]any)
		if !ok {
			continue
		}
		if normalizeThinkingContent(delta, "content", true) {
			changed = true
		}
	}
	if !changed {
		return body
	}
	output, err := json.Marshal(chunk)
	if err != nil {
		return body
	}
	return output
}

// normalizeThinkingContent flattens Mistral Vibe's typed content-part arrays
// into the plain OpenAI shapes clients validate against. Thinking parts are
// extracted into reasoning_content; remaining text parts are concatenated
// into a single JSON string. An empty result deletes the field on streaming
// deltas (valid OpenAI SSE) and becomes null (with tool_calls) or "" on
// non-streaming messages, so "content" can never survive as an array.
func normalizeThinkingContent(target map[string]any, contentField string, streaming bool) bool {
	parts, ok := target[contentField].([]any)
	if !ok {
		return false
	}
	var thinking []string
	var joined strings.Builder
	for _, part := range parts {
		switch typed := part.(type) {
		case string:
			joined.WriteString(typed)
		case map[string]any:
			if typed["type"] == "thinking" {
				if nested, ok := typed["thinking"].([]any); ok {
					for _, nestedPart := range nested {
						if nestedMap, ok := nestedPart.(map[string]any); ok {
							if text, ok := nestedMap["text"].(string); ok {
								thinking = append(thinking, text)
							}
						}
					}
				}
				continue
			}
			if text, ok := typed["text"].(string); ok {
				joined.WriteString(text)
			}
		}
	}
	if len(thinking) > 0 {
		var reasoning strings.Builder
		for _, value := range thinking {
			reasoning.WriteString(value)
		}
		target["reasoning_content"] = reasoning.String()
	}
	text := joined.String()
	if text != "" {
		target[contentField] = text
		return true
	}
	delete(target, contentField)
	if !streaming {
		if _, hasToolCalls := target["tool_calls"]; hasToolCalls {
			target[contentField] = nil
		} else {
			target[contentField] = ""
		}
	}
	return true
}
