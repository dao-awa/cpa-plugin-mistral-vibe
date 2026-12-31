package mistral

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const defaultSignInUserAgent = "mistral-client-python/Mistral-Vibe/3.1.3"

type StoredAuth struct {
	Type           string    `json:"type"`
	APIKey         string    `json:"api_key,omitempty"`
	Key            string    `json:"key,omitempty"`
	Label          string    `json:"label,omitempty"`
	Email          string    `json:"email,omitempty"`
	Plan           string    `json:"plan,omitempty"`
	BaseURL        string    `json:"base_url,omitempty"`
	ConsoleBaseURL string    `json:"console_base_url,omitempty"`
	KeyType        string    `json:"key_type,omitempty"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
}

func (auth StoredAuth) Credential() string {
	if strings.TrimSpace(auth.APIKey) != "" {
		return strings.TrimSpace(auth.APIKey)
	}
	return strings.TrimSpace(auth.Key)
}

func ParseStoredAuth(raw []byte) (StoredAuth, bool, error) {
	var auth StoredAuth
	if len(raw) == 0 {
		return auth, false, nil
	}
	if err := json.Unmarshal(raw, &auth); err != nil {
		return auth, false, fmt.Errorf("parse mistral-vibe auth: %w", err)
	}
	auth.Type = strings.TrimSpace(strings.ToLower(auth.Type))
	credential := auth.Credential()
	if auth.Type != Provider && !(auth.Type == "api" && strings.HasPrefix(credential, "mstr")) {
		return auth, false, nil
	}
	if credential == "" {
		return auth, true, fmt.Errorf("mistral-vibe auth is missing api_key")
	}
	if auth.Type == "api" && len(credential) != 45 {
		return auth, true, fmt.Errorf("static mstr Vibe API key must be 45 characters")
	}
	if auth.Type == Provider && auth.KeyType == "" {
		if strings.HasPrefix(credential, "mstr") {
			auth.KeyType = "vibe"
		} else {
			auth.KeyType = "unknown"
		}
	}
	if auth.BaseURL == "" {
		auth.BaseURL = DefaultBaseURL
	}
	if auth.ConsoleBaseURL == "" {
		auth.ConsoleBaseURL = DefaultConsoleURL
	}
	return auth, true, nil
}

func NormalizeStoredAuth(auth StoredAuth) (StoredAuth, error) {
	if auth.Credential() == "" {
		return StoredAuth{}, fmt.Errorf("api key is required")
	}
	normalized := auth
	normalized.Type = Provider
	if normalized.APIKey == "" {
		normalized.APIKey = normalized.Key
	}
	normalized.Key = ""
	if normalized.Label == "" {
		normalized.Label = "Mistral Vibe"
	}
	if normalized.Plan == "" {
		normalized.Plan = "INDIVIDUAL"
	}
	if normalized.KeyType == "" {
		normalized.KeyType = "vibe"
	}
	if normalized.BaseURL == "" {
		normalized.BaseURL = DefaultBaseURL
	}
	if normalized.ConsoleBaseURL == "" {
		normalized.ConsoleBaseURL = DefaultConsoleURL
	}
	return normalized, nil
}

func AuthID(auth StoredAuth) string {
	sum := sha256.Sum256([]byte(auth.Credential()))
	return hex.EncodeToString(sum[:8])
}

func ConsoleAPI(consoleBaseURL string) string {
	return strings.TrimRight(strings.TrimSuffix(strings.TrimRight(consoleBaseURL, "/"), "/api"), "/") + "/api"
}

func WhoamiURL(consoleBaseURL string) string {
	return ConsoleAPI(consoleBaseURL) + "/vibe/whoami"
}

type KeyInfo struct {
	Valid    bool   `json:"valid"`
	KeyType  string `json:"key_type,omitempty"`
	PlanType string `json:"plan_type,omitempty"`
	PlanName string `json:"plan_name,omitempty"`
	Status   int    `json:"status,omitempty"`
}

func IdentifyKey(ctx context.Context, key string, config Config, client *http.Client) (KeyInfo, error) {
	info := KeyInfo{KeyType: "unknown"}
	if key == "" {
		return info, fmt.Errorf("api key is required")
	}
	ctx, cancel := ControlCallTimeout(ctx)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, WhoamiURL(config.ConsoleBaseURL), nil)
	if err != nil {
		return info, err
	}
	request.Header = SanitizeHeaders(nil, HeaderOptions{Key: key, UserAgent: config.UserAgent})
	response, err := client.Do(request)
	if err != nil {
		return info, err
	}
	defer response.Body.Close()
	info.Status = response.StatusCode
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return info, fmt.Errorf("whoami failed with HTTP %d", response.StatusCode)
	}
	var payload struct {
		PlanType string `json:"plan_type"`
		PlanName string `json:"plan_name"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return info, err
	}
	info.Valid = true
	info.PlanType = payload.PlanType
	info.PlanName = payload.PlanName
	info.KeyType = "vibe"
	if payload.PlanType == "API" {
		info.KeyType = "api"
	}
	return info, nil
}

func NewVerifier() (string, error) {
	data := make([]byte, 48)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func ChallengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type LoginStart struct {
	ProcessID string
	SignInURL string
	PollURL   string
	ExpiresAt time.Time
	Verifier  string
}

type LoginStore struct {
	mutex  sync.Mutex
	logins map[string]LoginStart
}

func NewLoginStore() *LoginStore {
	return &LoginStore{logins: make(map[string]LoginStart)}
}

func (store *LoginStore) Save(state string, login LoginStart) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	store.logins[state] = login
}

func (store *LoginStore) Take(state string) (LoginStart, bool) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	login, exists := store.logins[state]
	delete(store.logins, state)
	return login, exists
}

func StartLogin(ctx context.Context, config Config, client *http.Client) (string, LoginStart, error) {
	ctx, cancel := ControlCallTimeout(ctx)
	defer cancel()
	verifier, err := NewVerifier()
	if err != nil {
		return "", LoginStart{}, err
	}
	body, _ := json.Marshal(map[string]string{
		"code_challenge":        ChallengeOf(verifier),
		"code_challenge_method": "S256",
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, ConsoleAPI(config.ConsoleBaseURL)+"/vibe/sign-in", bytes.NewReader(body))
	if err != nil {
		return "", LoginStart{}, err
	}
	request.Header = signInHeaders(config)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return "", LoginStart{}, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", LoginStart{}, fmt.Errorf("Mistral sign-in could not start (HTTP %d)", response.StatusCode)
	}
	var payload struct {
		ProcessID string    `json:"process_id"`
		SignInURL string    `json:"sign_in_url"`
		PollURL   string    `json:"poll_url"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return "", LoginStart{}, err
	}
	if payload.ProcessID == "" || payload.SignInURL == "" || payload.PollURL == "" {
		return "", LoginStart{}, fmt.Errorf("Mistral sign-in returned an unexpected payload")
	}
	state, err := NewVerifier()
	if err != nil {
		return "", LoginStart{}, err
	}
	if payload.ExpiresAt.IsZero() {
		payload.ExpiresAt = time.Now().Add(10 * time.Minute)
	}
	login := LoginStart{ProcessID: payload.ProcessID, SignInURL: payload.SignInURL, PollURL: payload.PollURL, ExpiresAt: payload.ExpiresAt, Verifier: verifier}
	return state, login, nil
}

func PollLogin(ctx context.Context, login LoginStart, config Config, client *http.Client) (string, string, error) {
	ctx, cancel := ControlCallTimeout(ctx)
	defer cancel()
	pollURL, err := url.QueryUnescape(login.PollURL)
	if err != nil {
		pollURL = login.PollURL
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, pollURL, nil)
	if err != nil {
		return "", "", err
	}
	request.Header = signInHeaders(config)
	response, err := client.Do(request)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusGone {
		return "", "expired", fmt.Errorf("Mistral sign-in expired")
	}
	if response.StatusCode == http.StatusTooManyRequests {
		return "", "pending", fmt.Errorf("Mistral sign-in poll is rate-limited")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", "error", fmt.Errorf("Mistral sign-in poll failed with HTTP %d", response.StatusCode)
	}
	var payload struct {
		Status        string `json:"status"`
		State         string `json:"state"`
		ExchangeToken string `json:"exchange_token"`
		APIKey        string `json:"api_key"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return "", "error", err
	}
	if payload.APIKey != "" {
		return payload.APIKey, "success", nil
	}
	status := strings.ToLower(strings.TrimSpace(payload.Status))
	if status == "" {
		status = strings.ToLower(strings.TrimSpace(payload.State))
	}
	if payload.ExchangeToken == "" {
		if status == "" || status == "pending" || status == "waiting" || status == "processing" {
			return "", "pending", nil
		}
		return "", "error", fmt.Errorf("Mistral sign-in poll returned status %q", status)
	}

	body, _ := json.Marshal(map[string]string{"exchange_token": payload.ExchangeToken, "code_verifier": login.Verifier})
	exchangeURL := ConsoleAPI(config.ConsoleBaseURL) + "/vibe/sign-in/" + url.PathEscape(login.ProcessID) + "/exchange"
	exchangeRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, exchangeURL, bytes.NewReader(body))
	if err != nil {
		return "", "error", err
	}
	exchangeRequest.Header = signInHeaders(config)
	exchangeRequest.Header.Set("Content-Type", "application/json")
	exchangeResponse, err := client.Do(exchangeRequest)
	if err != nil {
		return "", "error", err
	}
	defer exchangeResponse.Body.Close()
	if exchangeResponse.StatusCode < 200 || exchangeResponse.StatusCode >= 300 {
		return "", "error", fmt.Errorf("Mistral sign-in exchange failed with HTTP %d", exchangeResponse.StatusCode)
	}
	var exchange struct {
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(io.LimitReader(exchangeResponse.Body, 1<<20)).Decode(&exchange); err != nil {
		return "", "error", err
	}
	if exchange.APIKey == "" {
		return "", "error", fmt.Errorf("Mistral sign-in exchange returned no API key")
	}
	return exchange.APIKey, "success", nil
}

func signInHeaders(config Config) http.Header {
	headers := make(http.Header)
	headers.Set("Accept", "application/json")
	headers.Set("Connection", "close")
	userAgent := config.UserAgent
	if userAgent == "" {
		userAgent = defaultSignInUserAgent
	}
	headers.Set("User-Agent", userAgent)
	return headers
}
