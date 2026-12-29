package mistral

import (
	"testing"
	"time"
)

func TestParseConfig(t *testing.T) {
	config, err := ParseConfig([]byte("plugins:\n  configs:\n    mistral-vibe:\n      enabled: true\n      base-url: https://example.test/v1/\n      timeout-seconds: 30\n      enable-thinking-rewrite: false\n      model-prefix: vibe\n"))
	if err != nil {
		t.Fatal(err)
	}
	if config.BaseURL != "https://example.test/v1" || config.Timeout != 30*time.Second || config.EnableThinkingRewrite || config.ModelPrefix != "vibe" {
		t.Fatalf("unexpected config: %+v", config)
	}
}

func TestParseConfigRejectsInvalidTimeout(t *testing.T) {
	if _, err := ParseConfig([]byte("timeout-seconds: 0")); err == nil {
		t.Fatal("expected error")
	}
}
