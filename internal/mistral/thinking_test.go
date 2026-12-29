package mistral

import (
	"encoding/json"
	"testing"
)

func TestRewriteRequestBody(t *testing.T) {
	body := []byte(`{"messages":[{"role":"assistant","content":"answer","reasoning_content":"because"},{"role":"user","content":"hello"}]}`)
	output := RewriteRequestBody(body)
	var request struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(output, &request); err != nil {
		t.Fatal(err)
	}
	first := request.Messages[0]
	if _, exists := first["reasoning_content"]; exists {
		t.Fatal("reasoning field survived")
	}
	parts, ok := first["content"].([]any)
	if !ok || len(parts) != 2 || parts[0].(map[string]any)["type"] != "thinking" {
		t.Fatalf("content = %+v", first["content"])
	}
	if _, exists := request.Messages[1]["content"]; !exists || request.Messages[1]["content"] != "hello" {
		t.Fatalf("user message changed: %+v", request.Messages[1])
	}
}

func TestRewriteCompletionAndStreamChunk(t *testing.T) {
	completion := RewriteCompletion([]byte(`{"choices":[{"message":{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"because"}]},{"type":"text","text":"answer"}]}}]}`))
	var response struct {
		Choices []struct {
			Message map[string]any `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(completion, &response); err != nil {
		t.Fatal(err)
	}
	if response.Choices[0].Message["reasoning_content"] != "because" || response.Choices[0].Message["content"] == nil {
		t.Fatalf("completion = %s", completion)
	}

	chunk := RewriteStreamChunk([]byte(`{"choices":[{"delta":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"part-1"}]},{"type":"text","text":"answer"}]}}]}`))
	var stream struct {
		Choices []struct {
			Delta map[string]any `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(chunk, &stream); err != nil {
		t.Fatal(err)
	}
	if stream.Choices[0].Delta["reasoning_content"] != "part-1" {
		t.Fatalf("chunk = %s", chunk)
	}
}
