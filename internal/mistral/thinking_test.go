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

func TestRewriteStreamChunkFlattensZCodeContentArray(t *testing.T) {
	// Exact ZCode failing chunk shapes: content arrives as an array of
	// typed parts and must leave as a plain JSON string.
	for _, tc := range []struct {
		name, input, wantContent, wantReasoning string
	}{
		{
			name:         "thinking-part plus text-part",
			input:        `{"choices":[{"delta":{"content":[{"type":"thinking","thinking":[{"type":"text","text":" Chinese."}]},{"type":"text","text":"你好！有什么"}],"index":0}}]}`,
			wantContent:   "你好！有什么",
			wantReasoning: " Chinese.",
		},
		{
			name:         "text-parts with existing reasoning_content",
			input:        `{"choices":[{"delta":{"content":[{"type":"text","text":"你好！有什么"}],"index":0,"reasoning_content":" Chinese."}}]}`,
			wantContent:   "你好！有什么",
			wantReasoning: " Chinese.",
		},
	} {
		output := RewriteStreamChunk([]byte(tc.input))
		var stream struct {
			Choices []struct {
				Delta map[string]any `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(output, &stream); err != nil {
			t.Fatalf("%s: unmarshal: %v", tc.name, err)
		}
		delta := stream.Choices[0].Delta
		if content, ok := delta["content"].(string); !ok || content != tc.wantContent {
			t.Errorf("%s: delta.content = %#v, want plain string %q", tc.name, delta["content"], tc.wantContent)
		}
		if delta["reasoning_content"] != tc.wantReasoning {
			t.Errorf("%s: delta.reasoning_content = %#v, want %q", tc.name, delta["reasoning_content"], tc.wantReasoning)
		}
	}
}

func TestRewriteStreamChunkThinkingOnlyOmitsContent(t *testing.T) {
	output := RewriteStreamChunk([]byte(`{"choices":[{"delta":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"reason only"}]}]}}]}`))
	var stream struct {
		Choices []struct {
			Delta map[string]any `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(output, &stream); err != nil {
		t.Fatal(err)
	}
	delta := stream.Choices[0].Delta
	if _, exists := delta["content"]; exists {
		t.Errorf("delta.content = %#v, want omitted (never an empty array)", delta["content"])
	}
	if delta["reasoning_content"] != "reason only" {
		t.Errorf("delta.reasoning_content = %#v", delta["reasoning_content"])
	}
}

func TestRewriteStreamChunkConcatenatesMultipleTextParts(t *testing.T) {
	output := RewriteStreamChunk([]byte(`{"choices":[{"delta":{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"},{"type":"text","text":"c"}]}}]}`))
	var stream struct {
		Choices []struct {
			Delta map[string]any `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(output, &stream); err != nil {
		t.Fatal(err)
	}
	if content, ok := stream.Choices[0].Delta["content"].(string); !ok || content != "abc" {
		t.Errorf("delta.content = %#v, want concatenated string %q", stream.Choices[0].Delta["content"], "abc")
	}
}

func TestRewriteCompletionFlattensMessageContentArray(t *testing.T) {
	output := RewriteCompletion([]byte(`{"choices":[{"message":{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"because"}]},{"type":"text","text":"answer"}]}}]}`))
	var response struct {
		Choices []struct {
			Message map[string]any `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(output, &response); err != nil {
		t.Fatal(err)
	}
	message := response.Choices[0].Message
	if content, ok := message["content"].(string); !ok || content != "answer" {
		t.Errorf("message.content = %#v, want plain string %q", message["content"], "answer")
	}
	if message["reasoning_content"] != "because" {
		t.Errorf("message.reasoning_content = %#v", message["reasoning_content"])
	}
}

func TestRewriteCompletionEmptyPartsBecomeString(t *testing.T) {
	// Non-streaming message whose parts carry no text: content must be ""
	// (or null with tool_calls), never an array.
	output := RewriteCompletion([]byte(`{"choices":[{"message":{"role":"assistant","content":[{"type":"text","text":""}]}}]}`))
	var response struct {
		Choices []struct {
			Message map[string]any `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(output, &response); err != nil {
		t.Fatal(err)
	}
	content, ok := response.Choices[0].Message["content"].(string)
	if !ok || content != "" {
		t.Errorf("message.content = %#v, want empty string", response.Choices[0].Message["content"])
	}
}
