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

func assertKept(t *testing.T, body map[string]any, fields ...string) {
	t.Helper()
	for _, field := range fields {
		if _, ok := body[field]; !ok {
			t.Errorf("field %q missing after sanitize", field)
		}
	}
}

func TestSanitizeRequestExtrasStripsUnknownTopLevelFields(t *testing.T) {
	input := []byte(`{` +
		`"model":"mistral-large-latest",` +
		`"messages":[{"role":"user","content":"hello"}],` +
		`"store":false,"service_tier":"auto","prompt_cache_key":"cache-key",` +
		`"safety_identifier":"safety-id","verbosity":"low","logit_bias":{"50256":-100},` +
		`"logprobs":true,"top_logprobs":2,"user":"user-id",` +
		`"stream_options":{"include_usage":true},` +
		`"prediction":{"type":"content","content":"predicted"},` +
		`"audio":{"voice":"alloy","format":"wav"},"modalities":["text","audio"],` +
		`"web_search_options":{"user_location":{}},` +
		`"reasoning":{"effort":"high"},"cache_control":{"ephemeral":true},` +
		`"unknown_future_xyz":123,"max_completion_tokens":9,"seed":9}`)
	output := SanitizeRequestExtras(input)
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("sanitize output is not JSON: %v", err)
	}
	assertStripped(t, body, "store", "service_tier", "prompt_cache_key", "safety_identifier",
		"verbosity", "logit_bias", "logprobs", "top_logprobs", "user", "stream_options",
		"prediction", "audio", "modalities", "web_search_options", "reasoning", "cache_control",
		"unknown_future_xyz", "thinking", "enable_thinking", "max_completion_tokens", "seed")
	assertKept(t, body, "model", "messages", "max_tokens", "random_seed")
	if body["max_tokens"] != float64(9) || body["random_seed"] != float64(9) {
		t.Errorf("field mappings lost: max_tokens=%v random_seed=%v", body["max_tokens"], body["random_seed"])
	}
}

func TestSanitizeRequestExtrasStripsTopLevelThinking(t *testing.T) {
	for _, thinking := range []string{
		`{"type":"enabled","budget_tokens":1024}`,
		`{"type":"adaptive"}`,
		`{"type":"disabled"}`,
	} {
		output := SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"thinking":` + thinking + `}`))
		var body map[string]any
		if err := json.Unmarshal(output, &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		assertStripped(t, body, "thinking")
		assertKept(t, body, "model", "messages")
	}
}

func TestSanitizeRequestExtrasMapsTopLevelThinking(t *testing.T) {
	for _, thinking := range []string{`{"type":"enabled","budget_tokens":1024}`, `{"type":"adaptive"}`} {
		output := SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"thinking":` + thinking + `}`))
		var body map[string]any
		if err := json.Unmarshal(output, &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if body["reasoning_effort"] != "high" {
			t.Errorf("reasoning_effort = %v, want high (thinking %s)", body["reasoning_effort"], thinking)
		}
	}
	output := SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"thinking":{"type":"disabled"}}`))
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	assertStripped(t, body, "thinking", "reasoning_effort")
	output = SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"enable_thinking":true}`))
	body = nil
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	assertStripped(t, body, "enable_thinking")
	if body["reasoning_effort"] != "high" {
		t.Errorf("reasoning_effort = %v, want high (enable_thinking)", body["reasoning_effort"])
	}
	output = SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"thinking":{"type":"adaptive"},"reasoning_effort":"max"}`))
	body = nil
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	assertStripped(t, body, "thinking")
	if body["reasoning_effort"] != "max" {
		t.Errorf("reasoning_effort = %v, want caller value max", body["reasoning_effort"])
	}
}

func TestSanitizeRequestExtrasZCodeProbePayload(t *testing.T) {
	// Exact ZCode 4.2.1 connectivity-probe payload that triggered
	// upstream HTTP 400 code 3051 on zai-glm-5-3 / zai-glm-5-3-flash.
	input := []byte(`{` +
		`"model":"zai-glm-5-3-flash",` +
		`"messages":[{"role":"system","content":"You are ZCode connectivity probe."},{"role":"user","content":"hi"}],` +
		`"stream":true,"stream_options":{"include_usage":true},` +
		`"thinking":{"type":"disabled"},"enable_thinking":false,` +
		`"reasoning_effort":"none","reasoning":{"effort":"none"},` +
		`"max_completion_tokens":512}`)
	output := SanitizeRequestExtras(input)
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	assertStripped(t, body, "stream_options", "thinking", "enable_thinking",
		"reasoning", "max_completion_tokens", "reasoning_effort")
	assertKept(t, body, "model", "messages", "stream", "max_tokens")
	if body["max_tokens"] != float64(512) {
		t.Errorf("max_tokens = %v, want 512", body["max_tokens"])
	}
	if body["stream"] != true {
		t.Errorf("stream = %v, want true", body["stream"])
	}
}

func TestSanitizeRequestExtrasNormalizesReasoningEffortValues(t *testing.T) {
	cases := []struct {
		input string
		want  any // nil means deleted
	}{
		{`"none"`, nil},
		{`"minimal"`, nil},
		{`"off"`, nil},
		{`"disabled"`, nil},
		{`"false"`, nil},
		{`"0"`, nil},
		{`""`, nil},
		{`"bogus"`, nil},
		{`123`, nil},
		{`"low"`, "low"},
		{`"medium"`, "high"},
		{`"med"`, "high"},
		{`"high"`, "high"},
		{`"max"`, "max"},
		{`"xhigh"`, "max"},
		{`"very_high"`, "max"},
		{`"ultra"`, "max"},
		{`"persistent"`, "max"},
		{`" Low "`, "low"},
		{`"XHigh"`, "max"},
	}
	for _, tc := range cases {
		output := SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"reasoning_effort":` + tc.input + `}`))
		var body map[string]any
		if err := json.Unmarshal(output, &body); err != nil {
			t.Fatalf("unmarshal (%s): %v", tc.input, err)
		}
		if tc.want == nil {
			assertStripped(t, body, "reasoning_effort")
			continue
		}
		if body["reasoning_effort"] != tc.want {
			t.Errorf("reasoning_effort %s = %v, want %v", tc.input, body["reasoning_effort"], tc.want)
		}
	}
}

func TestSanitizeRequestExtrasSeedsReasoningEffortFromReasoningObject(t *testing.T) {
	output := SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"reasoning":{"effort":"xhigh"}}`))
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	assertStripped(t, body, "reasoning")
	if body["reasoning_effort"] != "max" {
		t.Errorf("reasoning_effort = %v, want max (seeded from reasoning.effort=xhigh)", body["reasoning_effort"])
	}

	output = SanitizeRequestExtras([]byte(`{"model":"m","messages":[],"reasoning":{"effort":"none"}}`))
	body = nil
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	assertStripped(t, body, "reasoning", "reasoning_effort")
}

func TestSanitizeRequestExtrasPreservesMistralFields(t *testing.T) {
	input := []byte(`{` +
		`"model":"mistral-large-latest",` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}],` +
		`"temperature":0.7,"top_p":0.9,"max_tokens":128,"min_tokens":8,"stream":false,` +
		`"stop":["\n"],"random_seed":7,"tools":[{"type":"function","function":{"name":"tool"}}],` +
		`"tool_choice":"auto","parallel_tool_calls":true,` +
		`"response_format":{"type":"json_object"},"presence_penalty":0.1,` +
		`"frequency_penalty":0.2,"n":1,"safe_prompt":true,` +
		`"metadata":{"call_source":"custom"},"reasoning_effort":"high",` +
		`"prompt_mode":"TEST"}`)
	output := SanitizeRequestExtras(input)
	var body map[string]any
	if err := json.Unmarshal(output, &body); err != nil {
		t.Fatalf("sanitize output is not JSON: %v", err)
	}
	assertKept(t, body, "model", "messages", "temperature", "top_p", "max_tokens", "min_tokens",
		"stream", "stop", "random_seed", "tools", "tool_choice", "parallel_tool_calls",
		"response_format", "presence_penalty", "frequency_penalty", "n", "safe_prompt",
		"metadata", "reasoning_effort", "prompt_mode")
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
		`"thinking":{"type":"enabled","budget_tokens":2048},"enable_thinking":true,` +
		`"unknown_future_xyz":123,` +
		`"reasoning_effort":"high","parallel_tool_calls":true,` +
		`"tools":[{"type":"function","function":{"name":"tool"}}],"tool_choice":"auto"}`)

	if _, err := Execute(context.Background(), dummyKey, config, server.Client(), ExecutionRequest{Body: body}); err != nil {
		t.Fatalf("execute err=%v", err)
	}
	assertStripped(t, seen, "store", "service_tier", "max_completion_tokens", "seed", "stream_options",
		"thinking", "enable_thinking", "unknown_future_xyz")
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
	assertStripped(t, seen, "store", "service_tier", "max_completion_tokens", "seed",
		"thinking", "enable_thinking", "unknown_future_xyz")
	if seen["stream"] != true {
		t.Errorf("stream = %v, want true", seen["stream"])
	}
	if options, ok := seen["stream_options"].(map[string]any); !ok || options["include_usage"] != true {
		t.Errorf("stream_options = %v, want include_usage true (re-added by setStream)", seen["stream_options"])
	}
	if seen["max_tokens"] != float64(42) {
		t.Errorf("max_tokens = %v, want 42", seen["max_tokens"])
	}
	if metadata, ok := seen["metadata"].(map[string]any); !ok || metadata["call_source"] != "vibe_code" {
		t.Errorf("metadata.call_source missing on ExecuteStream path: %v", seen["metadata"])
	}
	if seen["reasoning_effort"] != "high" {
		t.Errorf("reasoning_effort = %v, want high on ExecuteStream path", seen["reasoning_effort"])
	}
}
