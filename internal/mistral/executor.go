package mistral

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type UpstreamError struct {
	Status     int
	RetryAfter time.Duration
	Body       string
}

func (err *UpstreamError) Error() string {
	if err.RetryAfter > 0 {
		return fmt.Sprintf("upstream HTTP %d: %s (retry after %s)", err.Status, truncate(err.Body, 200), err.RetryAfter)
	}
	return fmt.Sprintf("upstream HTTP %d: %s", err.Status, truncate(err.Body, 200))
}

type ExecutionRequest struct {
	Body    []byte
	Model   string
	Stream  bool
	Headers http.Header
}

type StreamChunk struct {
	Payload []byte
}

func ApplyCallSource(body []byte, value string) []byte {
	if len(body) == 0 || value == "" {
		return body
	}
	var request map[string]any
	if err := json.Unmarshal(body, &request); err != nil {
		return body
	}
	messages, ok := request["messages"].([]any)
	if !ok || len(messages) == 0 {
		return body
	}
	metadata, _ := request["metadata"].(map[string]any)
	if metadata == nil {
		metadata = make(map[string]any)
	}
	if existing, ok := metadata["call_source"].(string); ok && existing != "" {
		return body
	}
	metadata["call_source"] = value
	request["metadata"] = metadata
	output, err := json.Marshal(request)
	if err != nil {
		return body
	}
	return output
}

func setStream(body []byte, stream bool) []byte {
	var request map[string]any
	if err := json.Unmarshal(body, &request); err != nil {
		return body
	}
	request["stream"] = stream
	if stream {
		request["stream_options"] = map[string]any{"include_usage": true}
	}
	output, err := json.Marshal(request)
	if err != nil {
		return body
	}
	return output
}

func Execute(ctx context.Context, key string, config Config, client *http.Client, request ExecutionRequest) ([]byte, error) {
	body := request.Body
	if config.EnableThinkingRewrite {
		body = RewriteRequestBody(body)
	}
	body = SanitizeRequestExtras(body)
	body = ApplyCallSource(body, config.CallSource)
	body = setStream(body, false)
	upstream, err := newUpstreamRequest(ctx, key, config, request, body)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(upstream)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, upstreamError(response)
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if config.EnableThinkingRewrite {
		payload = RewriteCompletion(payload)
	}
	return payload, nil
}

func ExecuteStream(ctx context.Context, key string, config Config, client *http.Client, request ExecutionRequest) ([]StreamChunk, error) {
	body := request.Body
	if config.EnableThinkingRewrite {
		body = RewriteRequestBody(body)
	}
	body = SanitizeRequestExtras(body)
	body = ApplyCallSource(body, config.CallSource)
	body = setStream(body, true)
	upstream, err := newUpstreamRequest(ctx, key, config, request, body)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(upstream)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, upstreamError(response)
	}

	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var chunks []StreamChunk
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		if config.EnableThinkingRewrite {
			payload = string(RewriteStreamChunk([]byte(payload)))
		}
		chunks = append(chunks, StreamChunk{Payload: []byte(payload)})
	}
	if err := scanner.Err(); err != nil {
		return chunks, err
	}
	return chunks, nil
}

func newUpstreamRequest(ctx context.Context, key string, config Config, request ExecutionRequest, body []byte) (*http.Request, error) {
	if key == "" {
		return nil, fmt.Errorf("mistral-vibe auth has no API key")
	}
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, config.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	upstream.Header = SanitizeHeaders(request.Headers, HeaderOptions{Key: key, Stream: request.Stream, UserAgent: config.UserAgent})
	return upstream, nil
}

func upstreamError(response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	err := &UpstreamError{Status: response.StatusCode, Body: string(body)}
	if retryAfter := response.Header.Get("Retry-After"); retryAfter != "" {
		if seconds, parseErr := strconv.Atoi(retryAfter); parseErr == nil {
			err.RetryAfter = time.Duration(seconds) * time.Second
		} else if at, parseErr := http.ParseTime(retryAfter); parseErr == nil {
			err.RetryAfter = time.Until(at)
		}
	}
	return err
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
