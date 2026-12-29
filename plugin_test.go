package main

import (
	"encoding/json"
	"testing"

	"cpa-plugin-mistral-vibe/internal/mistral"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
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
		registration.Metadata.Version != "0.1.3" ||
		registration.Metadata.Author == "" ||
		registration.Metadata.GitHubRepository != "https://github.com/dao-awa/cpa-plugin-mistral-vibe" ||
		!registration.Capabilities.ModelRegistrar ||
		!registration.Capabilities.ModelProvider ||
		!registration.Capabilities.AuthProvider ||
		!registration.Capabilities.Executor ||
		!registration.Capabilities.ManagementAPI {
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
