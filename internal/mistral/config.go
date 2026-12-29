package mistral

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	Provider          = "mistral-vibe"
	DefaultBaseURL    = "https://api.mistral.ai/v1"
	DefaultConsoleURL = "https://console.mistral.ai"
)

type Config struct {
	Enabled               bool
	BaseURL               string
	ConsoleBaseURL        string
	Timeout               time.Duration
	EnableThinkingRewrite bool
	ProxyURL              string
	ModelPrefix           string
	UserAgent             string
	IncludeAPISurface     bool
	CallSource            string
}

func DefaultConfig() Config {
	return Config{
		Enabled:               true,
		BaseURL:               DefaultBaseURL,
		ConsoleBaseURL:        DefaultConsoleURL,
		Timeout:               120 * time.Second,
		EnableThinkingRewrite: true,
		CallSource:            "vibe_code",
	}
}

func ParseConfig(raw []byte) (Config, error) {
	config := DefaultConfig()
	if len(raw) == 0 {
		return config, nil
	}

	var root map[string]any
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return config, fmt.Errorf("parse plugin config: %w", err)
	}
	if plugins, ok := root["plugins"].(map[string]any); ok {
		if configs, ok := plugins["configs"].(map[string]any); ok {
			if value, ok := configs[Provider].(map[string]any); ok {
				root = value
			}
		}
	}

	if value, ok := boolValue(root, "enabled"); ok {
		config.Enabled = value
	}
	if value := stringValue(root, "base-url", "base_url"); value != "" {
		config.BaseURL = strings.TrimRight(value, "/")
	}
	if value := stringValue(root, "console-base-url", "console_base_url"); value != "" {
		config.ConsoleBaseURL = strings.TrimRight(value, "/")
	}
	if value, ok := intValue(root, "timeout-seconds", "timeout_seconds"); ok {
		if value <= 0 {
			return config, fmt.Errorf("timeout-seconds must be positive")
		}
		config.Timeout = time.Duration(value) * time.Second
	}
	if value, ok := boolValue(root, "enable-thinking-rewrite", "enable_thinking_rewrite"); ok {
		config.EnableThinkingRewrite = value
	}
	if value := stringValue(root, "proxy-url", "proxy_url"); value != "" {
		if _, err := url.Parse(value); err != nil {
			return config, fmt.Errorf("invalid proxy-url: %w", err)
		}
		config.ProxyURL = value
	}
	if value := stringValue(root, "model-prefix", "model_prefix"); value != "" {
		config.ModelPrefix = strings.Trim(value, "/")
	}
	if value := stringValue(root, "user-agent", "user_agent"); value != "" {
		config.UserAgent = value
	}
	if value, ok := boolValue(root, "include-api-surface", "include_api_surface"); ok {
		config.IncludeAPISurface = value
	}
	if value := stringValue(root, "call-source", "call_source"); value != "" {
		config.CallSource = value
	}

	if config.BaseURL == "" || config.ConsoleBaseURL == "" {
		return config, fmt.Errorf("base-url and console-base-url cannot be empty")
	}
	return config, nil
}

func HTTPClient(config Config) (*http.Client, error) {
	transport := &http.Transport{}
	if config.ProxyURL != "" {
		parsed, err := url.Parse(config.ProxyURL)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy-url: %w", err)
		}
		transport.Proxy = http.ProxyURL(parsed)
	}
	return &http.Client{Transport: transport, Timeout: config.Timeout}, nil
}

func boolValue(values map[string]any, names ...string) (bool, bool) {
	for _, name := range names {
		if value, ok := values[name].(bool); ok {
			return value, true
		}
	}
	return false, false
}

func stringValue(values map[string]any, names ...string) string {
	for _, name := range names {
		if value, ok := values[name].(string); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func intValue(values map[string]any, names ...string) (int, bool) {
	for _, name := range names {
		switch value := values[name].(type) {
		case int:
			return value, true
		case int64:
			return int(value), true
		case float64:
			return int(value), true
		}
	}
	return 0, false
}
