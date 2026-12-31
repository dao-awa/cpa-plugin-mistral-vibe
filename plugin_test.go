package main

import (
	"encoding/json"
	"testing"

	"cpa-plugin-mistral-vibe/internal/mistral"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"

	"context"
	"errors"
	"net/http"
	"net/http/httptest"
)

const dummyKey = "mstr_test_dummy_key_00000000000000000000000000"

func TestRegistrationAndAuthParse(t *testing.T) {
	registrationAny, err := dispatch("plugin.register", request{raw: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	registration, ok := registrationAny.(registration)
	if !ok ||
		registration.Metadata.Name != mistral.Provider ||
		registration.Metadata.Version != "0.1.10" ||
		registration.Metadata.Author == "" ||
		registration.Metadata.GitHubRepository != "https://github.com/dao-awa/cpa-plugin-mistral-vibe" ||
		!registration.Capabilities.ModelRegistrar ||
		!registration.Capabilities.ModelProvider ||
		!registration.Capabilities.AuthProvider ||
		!registration.Capabilities.Executor ||
		!registration.Capabilities.ManagementAPI ||
		!registration.Capabilities.QuotaProvider {
		t.Fatalf("registration = %+v", registrationAny)
	}

	authJSON := []byte(`{"type":"mistral-vibe","api_key":"` + dummyKey + `","label":"Account 1","plan":"INDIVIDUAL"}`)
	authRequest, err := json.Marshal(pluginapi.AuthParseRequest{RawJSON: authJSON, FileName: "mistral-vibe-1.json"})
	if err != nil {
		t.Fatal(err)
	}
	authAny, err := dispatch("auth.parse", request{raw: authRequest})
	if err != nil {
		t.Fatal(err)
	}
	response, ok := authAny.(pluginapi.AuthParseResponse)
	if !ok || !response.Handled || response.Auth.Provider != mistral.Provider {
		t.Fatalf("auth response = %+v", authAny)
	}
	var storage mistral.StoredAuth
	if err := json.Unmarshal(response.Auth.StorageJSON, &storage); err != nil || storage.Credential() != dummyKey {
		t.Fatalf("storage=%s err=%v", response.Auth.StorageJSON, err)
	}
}

func TestModelStaticAndForAuth(t *testing.T) {
	staticAny, err := dispatch(pluginabi.MethodModelStatic, request{raw: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	static, ok := staticAny.(pluginapi.ModelResponse)
	if !ok || static.Provider != mistral.Provider || len(static.Models) == 0 {
		t.Fatalf("model.static = %+v", staticAny)
	}

	authJSON, err := json.Marshal(mistral.StoredAuth{Type: mistral.Provider, APIKey: dummyKey, Label: "Account 1", Plan: "INDIVIDUAL"})
	if err != nil {
		t.Fatal(err)
	}
	forAuthRequest, err := json.Marshal(pluginapi.AuthModelRequest{StorageJSON: authJSON})
	if err != nil {
		t.Fatal(err)
	}
	forAuthAny, err := dispatch(pluginabi.MethodModelForAuth, request{raw: forAuthRequest})
	if err != nil {
		t.Fatal(err)
	}
	forAuth, ok := forAuthAny.(pluginapi.ModelResponse)
	if !ok || forAuth.Provider != mistral.Provider || len(forAuth.Models) < 9 {
		t.Fatalf("model.for_auth = %+v", forAuthAny)
	}
	var sawDeepSeek bool
	for _, model := range forAuth.Models {
		if model.ID == "deepseek-v4-1-flash-1017" {
			sawDeepSeek = true
		}
	}
	if !sawDeepSeek {
		t.Fatalf("model.for_auth missing deepseek-v4-1-flash-1017: %+v", forAuth.Models)
	}

	foreignRequest, err := json.Marshal(pluginapi.AuthModelRequest{StorageJSON: []byte(`{"type":"other","api_key":"x"}`)})
	if err != nil {
		t.Fatal(err)
	}
	foreignAny, err := dispatch(pluginabi.MethodModelForAuth, request{raw: foreignRequest})
	if err != nil {
		t.Fatal(err)
	}
	foreign, ok := foreignAny.(pluginapi.ModelResponse)
	if !ok || foreign.Provider != mistral.Provider || len(foreign.Models) == 0 {
		t.Fatalf("model.for_auth foreign = %+v", foreignAny)
	}
}

func TestManagementRouting(t *testing.T) {
	for _, path := range []string{
		"/v0/management/status",
		"/v8/management/plugin-routes/cpa-plugin-mistral-vibe/status",
		"/v0/management/plugin-routes/cpa-plugin-mistral-vibe/status",
		"status",
	} {
		managementRequest, err := json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: path})
		if err != nil {
			t.Fatal(err)
		}
		managementAny, err := dispatch(pluginabi.MethodManagementHandle, request{raw: managementRequest})
		if err != nil {
			t.Fatal(err)
		}
		if response, ok := managementAny.(pluginapi.ManagementResponse); !ok || response.StatusCode != 200 {
			t.Fatalf("path %q status response = %+v", path, managementAny)
		}
	}

	badRequest, err := json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: "/v0/management/does-not-exist"})
	if err != nil {
		t.Fatal(err)
	}
	badAny, err := dispatch(pluginabi.MethodManagementHandle, request{raw: badRequest})
	if err != nil {
		t.Fatal(err)
	}
	if response, ok := badAny.(pluginapi.ManagementResponse); !ok || response.StatusCode != 404 {
		t.Fatalf("unknown route = %+v", badAny)
	}
}

func TestQuotaDispatch(t *testing.T) {
	identifierAny, err := dispatch("quota.identifier", request{raw: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	identifier, ok := identifierAny.(identifierResponse)
	if !ok || identifier.Identifier != mistral.Provider {
		t.Fatalf("identifier = %+v", identifierAny)
	}

	describeAny, err := dispatch("quota.describe", request{raw: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	describe, ok := describeAny.(pluginapi.QuotaDescribeResponse)
	if !ok || describe.DisplayName != "Mistral Vibe" || describe.SupportsReset ||
		len(describe.SupportedProviders) != 1 || describe.SupportedProviders[0] != mistral.Provider {
		t.Fatalf("describe = %+v", describeAny)
	}

	resetAny, err := dispatch("quota.reset", request{raw: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	reset, ok := resetAny.(pluginapi.QuotaResetResponse)
	if !ok || reset.Success {
		t.Fatalf("reset = %+v", resetAny)
	}

	fetchRaw, err := json.Marshal(pluginapi.QuotaFetchRequest{StorageJSON: []byte(`{"type":"mistral-vibe","api_key":""}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dispatch("quota.fetch", request{raw: fetchRaw}); err == nil {
		t.Fatal("expected error for empty credential, got nil")
	}

	foreignRaw, err := json.Marshal(pluginapi.QuotaFetchRequest{StorageJSON: []byte(`{"type":"codex","api_key":"dummy"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dispatch("quota.fetch", request{raw: foreignRaw}); err == nil {
		t.Fatal("expected error for non mistral-vibe auth, got nil")
	}
}
func TestUpstreamPluginErrorCodes(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusBadRequest, pluginabi.ErrorCodeRequestScoped},
		{http.StatusNotFound, pluginabi.ErrorCodeRequestScoped},
		{http.StatusMethodNotAllowed, pluginabi.ErrorCodeRequestScoped},
		{http.StatusRequestEntityTooLarge, pluginabi.ErrorCodeRequestScoped},
		{http.StatusUnsupportedMediaType, pluginabi.ErrorCodeRequestScoped},
		{http.StatusUnprocessableEntity, pluginabi.ErrorCodeRequestScoped},
		{http.StatusTooManyRequests, pluginabi.ErrorCodeTransientRateLimit},
		{http.StatusUnauthorized, pluginabi.ErrorCodeForceCooldown},
		{http.StatusForbidden, pluginabi.ErrorCodeForceCooldown},
		{http.StatusInternalServerError, pluginabi.ErrorCodeForceCooldown},
		{http.StatusBadGateway, pluginabi.ErrorCodeForceCooldown},
		{http.StatusServiceUnavailable, pluginabi.ErrorCodeForceCooldown},
	}
	for _, tc := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"object":"error","message":"boom"}`))
		}))
		config := mistral.DefaultConfig()
		config.BaseURL = server.URL
		_, err := mistral.Execute(context.Background(), "test-key", config, server.Client(), mistral.ExecutionRequest{Body: []byte(`{"model":"m","messages":[]}`)})
		server.Close()
		if err == nil {
			t.Fatalf("status %d: expected upstream error", tc.status)
		}
		wrapped := upstreamPluginError(err)
		var pluginErr *pluginabi.Error
		if !errors.As(wrapped, &pluginErr) {
			t.Fatalf("status %d: upstreamPluginError returned %T, want *pluginabi.Error", tc.status, wrapped)
		}
		if pluginErr.Code != tc.want {
			t.Errorf("status %d: code = %q, want %q", tc.status, pluginErr.Code, tc.want)
		}
	}
}
