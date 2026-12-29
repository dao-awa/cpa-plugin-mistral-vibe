package mistral

import (
	"net/http"
	"testing"
)

func TestSanitizeHeaders(t *testing.T) {
	incoming := http.Header{}
	incoming.Set("Content-Type", "application/json")
	incoming.Set("Authorization", "Bearer client-key")
	incoming.Set("User-Agent", "leaky-client")
	incoming.Set("X-Stainless-OS", "Windows")
	incoming.Set("X-Session-ID", "session")

	headers := SanitizeHeaders(incoming, HeaderOptions{Key: "mstr_test", Stream: true, UserAgent: "configured-agent"})
	if headers.Get("Authorization") != "Bearer mstr_test" {
		t.Fatalf("authorization = %q", headers.Get("Authorization"))
	}
	if headers.Get("Accept") != "text/event-stream" || headers.Get("User-Agent") != "configured-agent" || headers.Get("X-Session-ID") != "session" {
		t.Fatalf("unexpected headers: %v", headers)
	}
	if headers.Get("X-Stainless-OS") != "" {
		t.Fatal("unsafe client header survived")
	}
}
