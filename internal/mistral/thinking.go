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
		if normalizeThinkingContent(message, "content") {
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
		if normalizeThinkingContent(delta, "content") {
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

func normalizeThinkingContent(target map[string]any, contentField string) bool {
	if value, ok := target["reasoning_content"].(string); ok {
		_ = value
		return false
	}
	parts, ok := target[contentField].([]any)
	if !ok {
		return false
	}
	var thinking []string
	var other []any
	for _, part := range parts {
		partMap, ok := part.(map[string]any)
		if ok && partMap["type"] == "thinking" {
			if nested, ok := partMap["thinking"].([]any); ok {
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
		other = append(other, part)
	}
	if len(thinking) == 0 {
		return false
	}
	var text strings.Builder
	for _, value := range thinking {
		text.WriteString(value)
	}
	target["reasoning_content"] = text.String()
	if len(other) == 0 {
		delete(target, contentField)
	} else {
		target[contentField] = other
	}
	return true
}
