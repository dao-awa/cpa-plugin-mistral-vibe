package mistral

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExecuteAndStream(t *testing.T) {
	var lastBody map[string]any
	var lastAccept string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+dummyKey {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("X-Custom") != "" {
			t.Error("unsafe header survived")
		}
		_ = json.NewDecoder(r.Body).Decode(&lastBody)
		lastAccept = r.Header.Get("Accept")
		if lastBody["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"call\",\"function\":{\"name\":\"tool\",\"arguments\":\"{}\"}}]}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","choices":[{"message":{"role":"assistant","content":"answer"}}]}`))
	}))
	defer server.Close()

	config := DefaultConfig()
	config.BaseURL = server.URL
	body := []byte(`{"model":"mistral-medium-latest","messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"tool"}}]}`)

	nonStream, err := Execute(context.Background(), dummyKey, config, server.Client(), ExecutionRequest{Body: body})
	if err != nil || !strings.Contains(string(nonStream), `"id":"ok"`) {
		t.Fatalf("execute=%s err=%v", nonStream, err)
	}
	if lastBody["stream"] != false || lastBody["metadata"].(map[string]any)["call_source"] != "vibe_code" {
		t.Fatalf("body = %+v", lastBody)
	}

	chunks, err := ExecuteStream(context.Background(), dummyKey, config, server.Client(), ExecutionRequest{Body: body, Stream: true, Headers: http.Header{"X-Custom": []string{"unsafe"}}})
	if err != nil || len(chunks) != 2 || lastAccept != "text/event-stream" {
		t.Fatalf("chunks=%d accept=%q err=%v", len(chunks), lastAccept, err)
	}
	if !strings.Contains(string(chunks[1].Payload), "tool_calls") {
		t.Fatalf("tool chunk = %s", chunks[1].Payload)
	}
}

func TestExecutePropagates429(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"rate limited"}`))
	}))
	defer server.Close()
	config := DefaultConfig()
	config.BaseURL = server.URL
	_, err := Execute(context.Background(), dummyKey, config, server.Client(), ExecutionRequest{Body: []byte(`{"messages":[]}`)})
	upstreamErr, ok := err.(*UpstreamError)
	if !ok || upstreamErr.Status != http.StatusTooManyRequests || upstreamErr.RetryAfter.String() != "7s" {
		t.Fatalf("err=%#v", err)
	}
}

func TestExecuteStreamSurvivesBodyLongerThanTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		flusher.Flush()
		for i := 0; i < 3; i++ {
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"chunk-%d\"}}]}\n\n", i)
			flusher.Flush()
			time.Sleep(90 * time.Millisecond)
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		flusher.Flush()
	}))
	defer server.Close()
	config := DefaultConfig()
	config.BaseURL = server.URL
	config.Timeout = 100 * time.Millisecond
	client, err := HTTPClient(config)
	if err != nil {
		t.Fatalf("HTTPClient: %v", err)
	}
	chunks, err := ExecuteStream(context.Background(), dummyKey, config, client, ExecutionRequest{Body: []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`), Stream: true})
	if err != nil {
		t.Fatalf("ExecuteStream must survive SSE bodies longer than config.Timeout, got err=%v", err)
	}
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3", len(chunks))
	}
}

func TestExecuteStreamEnforcesResponseHeaderTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(250 * time.Millisecond)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()
	config := DefaultConfig()
	config.BaseURL = server.URL
	config.Timeout = 100 * time.Millisecond
	client, err := HTTPClient(config)
	if err != nil {
		t.Fatalf("HTTPClient: %v", err)
	}
	start := time.Now()
	_, err = ExecuteStream(context.Background(), dummyKey, config, client, ExecutionRequest{Body: []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`), Stream: true})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("want error when response headers take longer than the configured timeout")
	}
	if elapsed >= 220*time.Millisecond {
		t.Fatalf("header timeout fired too late: elapsed=%v", elapsed)
	}
}

func TestExecuteStreamRespectsContextCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	config := DefaultConfig()
	config.BaseURL = server.URL
	config.Timeout = 100 * time.Millisecond
	client, err := HTTPClient(config)
	if err != nil {
		t.Fatalf("HTTPClient: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(60 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err = ExecuteStream(ctx, dummyKey, config, client, ExecutionRequest{Body: []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`), Stream: true})
	elapsed := time.Since(start)
	if err == nil || !(errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "context canceled")) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if elapsed >= 220*time.Millisecond {
		t.Fatalf("context cancel surfaced too late: elapsed=%v", elapsed)
	}
}
