package main

import (
	"encoding/json"
	"testing"

	"cpa-plugin-mistral-vibe/internal/mistral"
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
		registration.Metadata.Version != "0.1.2" ||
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
