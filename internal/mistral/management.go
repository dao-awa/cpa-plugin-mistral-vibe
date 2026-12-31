package mistral

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type AccountStatus struct {
	Whoami       json.RawMessage `json:"whoami,omitempty"`
	Subscription json.RawMessage `json:"subscription,omitempty"`
	Budget       json.RawMessage `json:"budget,omitempty"`
}

func FetchAccount(ctx context.Context, key string, config Config, client *http.Client) (AccountStatus, error) {
	ctx, cancel := ControlCallTimeout(ctx)
	defer cancel()
	status := AccountStatus{}
	endpoints := []struct {
		name   string
		path   string
		target *json.RawMessage
	}{
		{name: "whoami", path: WhoamiURL(config.ConsoleBaseURL), target: &status.Whoami},
		{name: "subscription", path: config.BaseURL + "/billing/subscription", target: &status.Subscription},
		{name: "budget", path: config.BaseURL + "/billing/budget", target: &status.Budget},
	}
	for _, endpoint := range endpoints {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.path, nil)
		if err != nil {
			return status, err
		}
		request.Header = SanitizeHeaders(nil, HeaderOptions{Key: key, UserAgent: config.UserAgent})
		response, err := client.Do(request)
		if err != nil {
			return status, fmt.Errorf("%s request failed: %w", endpoint.name, err)
		}
		if response.StatusCode == http.StatusNotFound {
			_ = response.Body.Close()
			continue
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			_ = response.Body.Close()
			return status, fmt.Errorf("%s failed with HTTP %d", endpoint.name, response.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		if err != nil {
			_ = response.Body.Close()
			return status, err
		}
		_ = response.Body.Close()
		*endpoint.target = append(json.RawMessage(nil), body...)
	}
	return status, nil
}
