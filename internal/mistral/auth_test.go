package mistral

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const dummyKey = "mstr_test_dummy_key_00000000000000000000000000"

func TestParseStoredAuthStaticAndMissing(t *testing.T) {
	auth, handled, err := ParseStoredAuth([]byte(`{"type":"mistral-vibe","api_key":"` + dummyKey + `","label":"Account 1","plan":"INDIVIDUAL"}`))
	if !handled || err != nil || auth.Credential() != dummyKey {
		t.Fatalf("auth=%+v handled=%v err=%v", auth, handled, err)
	}
	if _, handled, err := ParseStoredAuth([]byte(`{"type":"openai","api_key":"sk-test"}`)); handled || err != nil {
		t.Fatalf("unrelated auth handled=%v err=%v", handled, err)
	}
	if _, handled, err := ParseStoredAuth([]byte(`{"type":"mistral-vibe"}`)); !handled || err == nil {
		t.Fatalf("missing key handled=%v err=%v", handled, err)
	}
}

func TestAuthRefreshSafety(t *testing.T) {
	raw := []byte(`{"type":"mistral-vibe","api_key":"` + dummyKey + `","label":"Account 1"}`)
	auth, handled, err := ParseStoredAuth(raw)
	if !handled || err != nil {
		t.Fatal(err)
	}
	normalized, err := NormalizeStoredAuth(auth)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.Credential() != dummyKey || normalized.Key != "" || normalized.Type != Provider {
		t.Fatalf("refresh mutated auth: %+v", normalized)
	}
}

func TestPKCEAndMockSignIn(t *testing.T) {
	verifier, err := NewVerifier()
	if err != nil {
		t.Fatal(err)
	}
	if challenge := ChallengeOf(verifier); len(challenge) < 40 || strings.ContainsAny(challenge, "+/=") {
		t.Fatalf("challenge = %q", challenge)
	}

	pollCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/vibe/sign-in":
			if r.Header.Get("User-Agent") != defaultSignInUserAgent {
				t.Errorf("sign-in user agent = %q", r.Header.Get("User-Agent"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"process_id": "process", "sign_in_url": "https://login.test", "poll_url": "/api/vibe/sign-in/process/poll"})
		case "/api/vibe/sign-in/process/poll":
			pollCount++
			if pollCount == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "pending"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"exchange_token": "exchange-token"})
		case "/api/vibe/sign-in/process/exchange":
			var payload map[string]string
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if payload["code_verifier"] != verifier || payload["exchange_token"] != "exchange-token" {
				t.Errorf("exchange payload = %+v", payload)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"api_key": dummyKey})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()

	config := DefaultConfig()
	config.ConsoleBaseURL = server.URL
	login := LoginStart{ProcessID: "process", PollURL: server.URL + "/api/vibe/sign-in/process/poll", Verifier: verifier}
	_, status, err := PollLogin(context.Background(), login, config, server.Client())
	if err != nil || status != "pending" {
		t.Fatalf("pending status=%q err=%v", status, err)
	}
	key, status, err := PollLogin(context.Background(), login, config, server.Client())
	if err != nil || status != "success" || key != dummyKey {
		t.Fatalf("success key=%q status=%q err=%v", key, status, err)
	}
}
