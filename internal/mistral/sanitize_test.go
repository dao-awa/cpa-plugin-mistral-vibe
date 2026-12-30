package mistral

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func assertStripped(t *testing.T, body map[string]any, fields ...string) {
	t.Helper()
	for _, field := range fields {
		if _, ok := body[field]; ok {
			t.Errorf("field %q survived sanitize", field)
		}
	}
}

func TestSanitizeRequestExtrasStripsOpenAIOnlyFields(t *testing.T) {
	input := []byte(`{` +
		`"model":"mistral-large-latest",` +
		`"messages":[{"role":"user","content":"hello"}],` +
		`"store":false,"service_tier":"auto","prompt_cache_key":"cache-key",` +
		`"safety_identifier":"safety-id","verbosity":"low","logit_bias":{"50256":-100},` +
		`"logprobs":true,"top_logprobs":2,"user":"user-id",` +
		`"stream_options":{"include_usage":true},` +
		`"prediction":{"type":"content","content":"predicted"},` +
		`"audio":{"voice":"alloy","format":"wav"},"modalities":["text","audio"],` +
		`"web_search_options":{"user_location":{}}}`)
	output := SanitizeRequestExtras(input)
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("sanitize output is not JSON: %v", err)
	}
	assertStripped(t, body, "store", "service_tier", "prompt_cache_key", "safety_identifier",
		"verbosity", "logit_bias", "logprobs", "top_logprobs", "user", "stream_options",
		"prediction", "audio", "modalities", "web_search_options", "max_completion_tokens", "seed")
}

func TestSanitizeRequestExtrasPreservesMistralFields(t *testing.T) {
	input := []byte(`{` +
		`"model":"mistral-large-latest",` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}],` +
		`"temperature":0.7,"top_p":0.9,"max_tokens":128,"stream":false,` +
		`"stop":["\n"],"random_seed":7,"tools":[{"type":"function","function":{"name":"tool"}}],` +
		`"tool_choice":"auto","parallel_tool_calls":true,` +
		`"response_format":{"type":"json_object"},"presence_penalty":0.1,` +
		`"frequency_penalty":0.2,"n":1,"safe_prompt":true,` +
		`"metadata":{"call_source":"custom"},"reasoning_effort":"high",` +
		`"prompt_mode":"TEST","thinking":{"type":"enabled","budget_tokens":1024}}`)
	output := SanitizeRequestExtras(input)
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("sanitize output is not JSON: %v", err)
	}
	for _, field := range []string{"model", "messages", "temperature", "top_p", "max_tokens",
		"stream", "stop", "random_seed", "tools", "tool_choice", "parallel_tool_calls",
		"response_format", "presence_penalty", "frequency_penalty", "n", "safe_prompt",
		"metadata", "reasoning_effort", "prompt_mode", "thinking"} {
		if _, ok := body[field]; !ok {
			t.Errorf("field %q missing after sanitize", field)
		}
	}
	if metadata, ok := body["metadata"].(map[string]any); !ok || metadata["call_source"] != "custom" {
		t.Errorf("metadata.call_source not preserved: %v", body["metadata"])
	}
}

func TestSanitizeRequestExtrasMapsMaxCompletionTokens(t *testing.T) {
	output := SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"max_completion_tokens":123}`))
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := body["max_completion_tokens"]; ok {
		t.Error("max_completion_tokens survived mapping")
	}
	if body["max_tokens"] != float64(123) {
		t.Errorf("max_tokens = %v, want 123", body["max_tokens"])
	}

	output = SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"max_completion_tokens":9,"max_tokens":7}`))
	body = nil
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := body["max_completion_tokens"]; ok {
		t.Error("max_completion_tokens survived mapping when max_tokens present")
	}
	if body["max_tokens"] != float64(7) {
		t.Errorf("max_tokens = %v, want existing 7", body["max_tokens"])
	}
}

func TestSanitizeRequestExtrasMapsSeed(t *testing.T) {
	output := SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"seed":42}`))
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := body["seed"]; ok {
		t.Error("seed survived mapping")
	}
	if body["random_seed"] != float64(42) {
		t.Errorf("random_seed = %v, want 42", body["random_seed"])
	}

	output = SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"seed":9,"random_seed":7}`))
	body = nil
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := body["seed"]; ok {
		t.Error("seed survived mapping when random_seed present")
	}
	if body["random_seed"] != float64(7) {
		t.Errorf("random_seed = %v, want existing 7", body["random_seed"])
	}
}

func TestSanitizeRequestExtrasLeavesInvalidBodiesUntouched(t *testing.T) {
	for _, body := range [][]byte{nil, []byte(""), []byte("not json"), []byte(`[1,2,3]`), []byte(`"string"`)} {
		if output := SanitizeRequestExtras(body); string(output) != string(body) {
			t.Errorf("sanitize modified a non-object body: %q -> %q", body, output)
		}
	}
	clean := []byte(`{"model":"m","messages":[]}`)
	if output := SanitizeRequestExtras(clean); string(output) != string(clean) {
		t.Errorf("sanitize modified a clean body: %q -> %q", clean, output)
	}
}

func TestExecuteAndExecuteStreamSanitizeRequestPaths(t *testing.T) {
	var seen map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&seen)
		if seen["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer server.Close()

	config := DefaultConfig()
	config.BaseURL = server.URL
	body := []byte(`{` +
		`"model":"mistral-large-latest",` +
		`"messages":[{"role":"user","content":"hello"}],` +
		`"store":false,"service_tier":"auto","max_completion_tokens":42,"seed":3,` +
		`"stream_options":{"include_usage":false},` +
		`"reasoning_effort":"high","parallel_tool_calls":true,` +
		`"tools":[{"type":"function","function":{"name":"tool"}}],"tool_choice":"auto"}`)

	if _, err := Execute(context.Background(), dummyKey, config, server.Client(), ExecutionRequest{Body: body}); err != nil {
		t.Fatalf("execute err=%v", err)
	}
	assertStripped(t, seen, "store", "service_tier", "max_completion_tokens", "seed", "stream_options")
	if seen["max_tokens"] != float64(42) {
		t.Errorf("max_tokens = %v, want 42", seen["max_tokens"])
	}
	if seen["random_seed"] != float64(3) {
		t.Errorf("random_seed = %v, want 3", seen["random_seed"])
	}
	if seen["stream"] != false {
		t.Errorf("stream = %v, want false", seen["stream"])
	}
	if metadata, ok := seen["metadata"].(map[string]any); !ok || metadata["call_source"] != "vibe_code" {
		t.Errorf("metadata.call_source missing on Execute path: %v", seen["metadata"])
	}
	if seen["reasoning_effort"] != "high" || seen["parallel_tool_calls"] != true {
		t.Errorf("preserved fields lost on Execute request path: %v", seen)
	}
	if _, ok := seen["tool_choice"]; !ok {
		t.Error("tool_choice lost on Execute request path")
	}

	if _, err := ExecuteStream(context.Background(), dummyKey, config, server.Client(), ExecutionRequest{Body: body, Stream: true}); err != nil {
		t.Fatalf("execute stream err=%v", err)
	}
	assertStripped(t, seen, "store", "service_tier", "max_completion_tokens", "seed")
	if seen["stream"] != true {
		t.Errorf("stream = %v, want true", seen["stream"])
	}
	if options, ok := seen["stream_options"].(map[string]any); !ok || options["include_usage"] != true {
		t.Errorf("stream_options = %v, want include_usage true", seen["stream_options"])
	}
	if seen["max_tokens"] != float64(42) {
		t.Errorf("max_tokens = %v, want 42", seen["max_tokens"])
	}
	if metadata, ok := seen["metadata"].(map[string]any); !ok || metadata["call_source"] != "vibe_code" {
		t.Errorf("metadata.call_source missing on ExecuteStream path: %v", seen["metadata"])
	}
}
