package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"cpa-plugin-mistral-vibe/internal/mistral"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const pluginVersion = "0.1.10"

var (
	stateMutex  sync.RWMutex
	pluginState = pluginRuntime{config: mistral.DefaultConfig()}
)

type pluginRuntime struct {
	config  mistral.Config
	client  *http.Client
	catalog *mistral.Catalog
	logins  *mistral.LoginStore
}

type lifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

type registration struct {
	SchemaVersion uint32                 `json:"schema_version"`
	Metadata      pluginapi.Metadata     `json:"metadata"`
	Capabilities  registrationCapability `json:"capabilities"`
}

type registrationCapability struct {
	ModelRegistrar        bool                         `json:"model_registrar"`
	ModelProvider         bool                         `json:"model_provider"`
	AuthProvider          bool                         `json:"auth_provider"`
	Executor              bool                         `json:"executor"`
	ExecutorModelScope    pluginapi.ExecutorModelScope `json:"executor_model_scope"`
	ExecutorInputFormats  []string                     `json:"executor_input_formats,omitempty"`
	ExecutorOutputFormats []string                     `json:"executor_output_formats,omitempty"`
	ManagementAPI         bool                         `json:"management_api"`
	QuotaProvider         bool                         `json:"quota_provider"`
}

type identifierResponse struct {
	Identifier string `json:"identifier"`
}

type streamResponse struct {
	Headers http.Header                     `json:"headers,omitempty"`
	Chunks  []pluginapi.ExecutorStreamChunk `json:"chunks,omitempty"`
}

type managementRoutes struct {
	Routes []pluginapi.ManagementRoute `json:"routes,omitempty"`
}

func main() {}

func dispatch(method string, request request) (any, error) {
	switch method {
	case pluginabi.MethodQuotaIdentifier:
		return identifierResponse{Identifier: mistral.Provider}, nil
	case pluginabi.MethodQuotaDescribe:
		return mistral.DescribeQuota(), nil
	case pluginabi.MethodQuotaFetch:
		return handleQuotaFetch(request)
	case pluginabi.MethodQuotaReset:
		return pluginapi.QuotaResetResponse{Success: false, Message: "quota reset is not supported for Mistral Vibe"}, nil
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		return handleLifecycle(method, request)
	case pluginabi.MethodModelRegister:
		return pluginapi.ModelRegistrationResponse{Provider: mistral.Provider, Models: sdkModels(mistral.StaticModels(), currentConfig().ModelPrefix)}, nil
	case pluginabi.MethodModelStatic:
		return pluginapi.ModelResponse{Provider: mistral.Provider, Models: sdkModels(mistral.StaticModels(), currentConfig().ModelPrefix)}, nil
	case pluginabi.MethodModelForAuth:
		return handleModelsForAuth(request)
	case pluginabi.MethodAuthIdentifier, pluginabi.MethodExecutorIdentifier:
		return identifierResponse{Identifier: mistral.Provider}, nil
	case pluginabi.MethodAuthParse:
		return handleAuthParse(request)
	case pluginabi.MethodAuthLoginStart:
		return handleLoginStart(request)
	case pluginabi.MethodAuthLoginPoll:
		return handleLoginPoll(request)
	case pluginabi.MethodAuthRefresh:
		return handleAuthRefresh(request)
	case pluginabi.MethodExecutorExecute:
		return handleExecute(request)
	case pluginabi.MethodExecutorExecuteStream:
		return handleExecuteStream(request)
	case pluginabi.MethodManagementRegister:
		return managementRegistration(), nil
	case pluginabi.MethodManagementHandle:
		return handleManagement(request)
	case pluginabi.MethodPluginQuiesce, pluginabi.MethodPluginShutdown:
		return nil, nil
	default:
		return nil, pluginabi.NewError("unknown_method", "unknown method: "+method)
	}
}

func handleLifecycle(method string, request request) (any, error) {
	var lifecycle lifecycleRequest
	if err := request.Decode(&lifecycle); err != nil {
		return nil, err
	}
	config, err := mistral.ParseConfig(lifecycle.ConfigYAML)
	if err != nil {
		return nil, err
	}
	client, err := mistral.HTTPClient(config)
	if err != nil {
		return nil, err
	}
	stateMutex.Lock()
	pluginState.config = config
	pluginState.client = client
	if pluginState.catalog == nil {
		pluginState.catalog = &mistral.Catalog{}
	}
	if pluginState.logins == nil {
		pluginState.logins = mistral.NewLoginStore()
	}
	stateMutex.Unlock()
	return registrationResponse(), nil
}

func registrationResponse() registration {
	return registration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name: mistral.Provider, Version: pluginVersion, Author: "cpa-plugin-mistral-vibe contributors",
			GitHubRepository: "https://github.com/dao-awa/cpa-plugin-mistral-vibe",
			ConfigFields: []pluginapi.ConfigField{
				{Name: "base-url", Type: pluginapi.ConfigFieldTypeString, Default: mistral.DefaultBaseURL, Description: "Mistral Chat Completions API base URL."},
				{Name: "console-base-url", Type: pluginapi.ConfigFieldTypeString, Default: mistral.DefaultConsoleURL, Description: "Mistral console base URL for Vibe sign-in and whoami."},
				{Name: "timeout-seconds", Type: pluginapi.ConfigFieldTypeInteger, Default: 120, Description: "Upstream request timeout in seconds."},
				{Name: "enable-thinking-rewrite", Type: pluginapi.ConfigFieldTypeBoolean, Default: true, Description: "Translate reasoning fields for Mistral and OpenAI-compatible clients."},
				{Name: "proxy-url", Type: pluginapi.ConfigFieldTypeString, Description: "Optional upstream proxy URL."},
				{Name: "model-prefix", Type: pluginapi.ConfigFieldTypeString, Description: "Optional host-facing model prefix."},
			},
		},
		Capabilities: registrationCapability{
			ModelRegistrar: true, ModelProvider: true, AuthProvider: true, Executor: true,
			ExecutorModelScope:   pluginapi.ExecutorModelScopeBoth,
			ExecutorInputFormats: []string{"chat-completions"}, ExecutorOutputFormats: []string{"chat-completions"},
			ManagementAPI: true,
			QuotaProvider: true,
		},
	}
}

func currentConfig() mistral.Config {
	stateMutex.RLock()
	defer stateMutex.RUnlock()
	return pluginState.config
}

func currentState() (mistral.Config, *http.Client, *mistral.Catalog, *mistral.LoginStore, error) {
	stateMutex.Lock()
	defer stateMutex.Unlock()
	if pluginState.client == nil {
		client, err := mistral.HTTPClient(pluginState.config)
		if err != nil {
			return pluginState.config, nil, nil, nil, err
		}
		pluginState.client = client
	}
	if pluginState.catalog == nil {
		pluginState.catalog = &mistral.Catalog{}
	}
	if pluginState.logins == nil {
		pluginState.logins = mistral.NewLoginStore()
	}
	return pluginState.config, pluginState.client, pluginState.catalog, pluginState.logins, nil
}

func sdkModels(models []mistral.Model, prefix string) []pluginapi.ModelInfo {
	output := make([]pluginapi.ModelInfo, 0, len(models))
	for _, model := range models {
		var thinking *pluginapi.ThinkingSupport
		if model.Reasoning {
			thinking = &pluginapi.ThinkingSupport{Min: 0, Max: 32768, ZeroAllowed: true, DynamicAllowed: true, Levels: []string{"low", "medium", "high"}}
		}
		inputModalities := []string{"text"}
		if model.Image {
			inputModalities = append(inputModalities, "image")
		}
		parameters := []string{"temperature", "max_tokens", "tools", "tool_choice", "response_format"}
		output = append(output, pluginapi.ModelInfo{
			ID: mistral.ModelWithPrefix(model.ID, prefix), Object: "model", OwnedBy: mistral.Provider,
			DisplayName: model.Name, Name: model.ID, ContextLength: model.Context, MaxCompletionTokens: model.Output,
			InputTokenLimit: model.Context, OutputTokenLimit: model.Output, SupportedGenerationMethods: []string{"chat"},
			SupportedParameters: parameters, SupportedInputModalities: inputModalities, SupportedOutputModalities: []string{"text"},
			Thinking: thinking, UserDefined: true,
		})
	}
	return output
}

func handleModelsForAuth(request request) (any, error) {
	var input pluginapi.AuthModelRequest
	if err := request.Decode(&input); err != nil {
		return nil, err
	}
	auth, handled, err := mistral.ParseStoredAuth(input.StorageJSON)
	if err != nil || !handled {
		return pluginapi.ModelResponse{
			Provider: mistral.Provider,
			Models:   sdkModels(mistral.StaticModels(), currentConfig().ModelPrefix),
		}, nil
	}
	config, client, catalog, _, err := currentState()
	if err != nil {
		return nil, err
	}
	if auth.BaseURL != "" {
		config.BaseURL = auth.BaseURL
	}
	models := catalog.Load(request.Context(), auth.Credential(), config, client)
	if len(models) == 0 {
		models = mistral.StaticModels()
	}
	return pluginapi.ModelResponse{Provider: mistral.Provider, Models: sdkModels(models, config.ModelPrefix)}, nil
}

func handleAuthParse(request request) (any, error) {
	var input pluginapi.AuthParseRequest
	if err := request.Decode(&input); err != nil {
		return nil, err
	}
	auth, handled, err := mistral.ParseStoredAuth(input.RawJSON)
	if err != nil {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	if !handled {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	return pluginapi.AuthParseResponse{Handled: true, Auth: authData(auth, input.FileName, currentConfig())}, nil
}

func authData(auth mistral.StoredAuth, fileName string, config mistral.Config) pluginapi.AuthData {
	storage, _ := json.Marshal(auth)
	id := mistral.AuthID(auth)
	if fileName == "" {
		fileName = "mistral-vibe-" + id + ".json"
	}
	metadata := map[string]any{"type": mistral.Provider, "plan": auth.Plan, "key_type": auth.KeyType}
	return pluginapi.AuthData{
		Provider: mistral.Provider, ID: id, FileName: fileName, Label: auth.Label,
		Prefix: config.ModelPrefix, ProxyURL: config.ProxyURL, StorageJSON: storage,
		Metadata: metadata, Attributes: map[string]string{"provider": mistral.Provider, "key_type": auth.KeyType},
	}
}

func handleLoginStart(request request) (any, error) {
	var input pluginapi.AuthLoginStartRequest
	if err := request.Decode(&input); err != nil {
		return nil, err
	}
	config, client, _, logins, err := currentState()
	if err != nil {
		return nil, err
	}
	state, login, err := mistral.StartLogin(request.Context(), config, client)
	if err != nil {
		return nil, err
	}
	logins.Save(state, login)
	return pluginapi.AuthLoginStartResponse{
		Provider: mistral.Provider, URL: login.SignInURL, State: state, ExpiresAt: login.ExpiresAt,
		Metadata: map[string]any{"process_id": login.ProcessID},
	}, nil
}

func handleLoginPoll(request request) (any, error) {
	var input pluginapi.AuthLoginPollRequest
	if err := request.Decode(&input); err != nil {
		return nil, err
	}
	config, client, _, logins, err := currentState()
	if err != nil {
		return nil, err
	}
	login, exists := logins.Take(input.State)
	if !exists {
		return nil, pluginabi.NewError("invalid_state", "unknown or expired login state")
	}
	key, status, err := mistral.PollLogin(request.Context(), login, config, client)
	if err != nil && status != "pending" {
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: err.Error()}, nil
	}
	if status == "pending" {
		logins.Save(input.State, login)
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusPending, Message: "waiting for browser sign-in"}, nil
	}
	auth := mistral.StoredAuth{Type: mistral.Provider, APIKey: key, Label: "Mistral Vibe", Plan: "INDIVIDUAL", KeyType: "vibe"}
	auth, _ = mistral.NormalizeStoredAuth(auth)
	return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusSuccess, Auth: authData(auth, "", config)}, nil
}

func handleAuthRefresh(request request) (any, error) {
	var input pluginapi.AuthRefreshRequest
	if err := request.Decode(&input); err != nil {
		return nil, err
	}
	auth, handled, err := mistral.ParseStoredAuth(input.StorageJSON)
	if err != nil || !handled {
		return nil, pluginabi.NewError("invalid_auth", "auth is not mistral-vibe")
	}
	return pluginapi.AuthRefreshResponse{Auth: authData(auth, "", currentConfig())}, nil
}

func handleQuotaFetch(request request) (any, error) {
	var input pluginapi.QuotaFetchRequest
	if err := request.Decode(&input); err != nil {
		return nil, pluginabi.NewError("invalid_request", err.Error())
	}
	auth, handled, err := mistral.ParseStoredAuth(input.StorageJSON)
	if err != nil {
		return nil, pluginabi.NewError("invalid_auth", err.Error())
	}
	if !handled {
		return nil, pluginabi.NewError("invalid_auth", "auth is not mistral-vibe")
	}
	config, client, _, _, err := currentState()
	if err != nil {
		return nil, pluginabi.NewError("not_configured", err.Error())
	}
	return mistral.FetchQuota(request.Context(), auth, config, client)
}

func handleExecute(request request) (any, error) {
	var input pluginapi.ExecutorRequest
	if err := request.Decode(&input); err != nil {
		return nil, err
	}
	auth, handled, err := mistral.ParseStoredAuth(input.StorageJSON)
	if err != nil || !handled {
		return nil, pluginabi.NewError("invalid_auth", "auth is not mistral-vibe")
	}
	config, client, _, _, err := currentState()
	if err != nil {
		return nil, err
	}
	body := input.Payload
	if len(body) == 0 {
		body = input.OriginalRequest
	}
	payload, err := mistral.Execute(request.Context(), auth.Credential(), config, client, mistral.ExecutionRequest{
		Body: body, Model: mistral.NormalizeModelName(input.Model, config.ModelPrefix), Stream: input.Stream, Headers: input.Headers,
	})
	if err != nil {
		return nil, upstreamPluginError(err)
	}
	return pluginapi.ExecutorResponse{Payload: payload}, nil
}

func handleExecuteStream(request request) (any, error) {
	var input pluginapi.ExecutorRequest
	if err := request.Decode(&input); err != nil {
		return nil, err
	}
	auth, handled, err := mistral.ParseStoredAuth(input.StorageJSON)
	if err != nil || !handled {
		return nil, pluginabi.NewError("invalid_auth", "auth is not mistral-vibe")
	}
	config, client, _, _, err := currentState()
	if err != nil {
		return nil, err
	}
	body := input.Payload
	if len(body) == 0 {
		body = input.OriginalRequest
	}
	chunks, err := mistral.ExecuteStream(request.Context(), auth.Credential(), config, client, mistral.ExecutionRequest{
		Body: body, Model: mistral.NormalizeModelName(input.Model, config.ModelPrefix), Stream: true, Headers: input.Headers,
	})
	if err != nil {
		return nil, upstreamPluginError(err)
	}
	response := streamResponse{Headers: http.Header{"Content-Type": []string{"text/event-stream"}, "Cache-Control": []string{"no-cache"}}}
	for _, chunk := range chunks {
		response.Chunks = append(response.Chunks, pluginapi.ExecutorStreamChunk{Payload: chunk.Payload})
	}
	return response, nil
}

func upstreamPluginError(err error) error {
	if upstream, ok := err.(*mistral.UpstreamError); ok {
		switch {
		case upstream.Status == http.StatusTooManyRequests:
			// A 429 is a transient per-model rate limit: cool only the model.
			return pluginabi.NewError(pluginabi.ErrorCodeTransientRateLimit, err.Error())
		case upstream.Status == http.StatusUnauthorized || upstream.Status == http.StatusForbidden:
			// 401/403 are auth failures: the credential needs a cooldown.
			return pluginabi.NewError(pluginabi.ErrorCodeForceCooldown, err.Error())
		case upstream.Status >= 500:
			// Server-side failures are transient infra errors: allow cooldown.
			return pluginabi.NewError(pluginabi.ErrorCodeForceCooldown, err.Error())
		case upstream.Status >= 400:
			// Other 4xx (400/404/405/413/415/422...) are caused by the request
			// itself. Report request_scoped so CLIProxyAPI returns the error to
			// the client immediately WITHOUT cooling down any auth account.
			return pluginabi.NewError(pluginabi.ErrorCodeRequestScoped, err.Error())
		}
		return pluginabi.NewError(pluginabi.ErrorCodeForceCooldown, err.Error())
	}
	return err
}

func managementRegistration() managementRoutes {
	return managementRoutes{Routes: []pluginapi.ManagementRoute{
		{Method: http.MethodGet, Path: "/status", Description: "Mistral Vibe plugin status."},
		{Method: http.MethodPost, Path: "/check-key", Description: "Validate a Vibe API key without logging it."},
		{Method: http.MethodPost, Path: "/import-key", Description: "Normalize a Vibe API key into a CLIProxyAPI auth file."},
		{Method: http.MethodPost, Path: "/account", Description: "Read whoami and billing metadata for a Vibe API key."},
	}}
}

func handleManagement(request request) (any, error) {
	var input pluginapi.ManagementRequest
	if err := request.Decode(&input); err != nil {
		return nil, err
	}
	path := strings.TrimSpace(strings.Trim(input.Path, "/"))
	if index := strings.LastIndex(path, "/"); index >= 0 {
		path = path[index+1:]
	}
	switch path {
	case "status":
		config := currentConfig()
		_, _, catalog, _, _ := currentState()
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": []string{"application/json"}},
			Body: marshalBody(map[string]any{
				"plugin": mistral.Provider, "version": pluginVersion, "enabled": config.Enabled,
				"base_url": config.BaseURL, "console_base_url": config.ConsoleBaseURL,
				"timeout_seconds": int(config.Timeout.Seconds()), "thinking_rewrite": config.EnableThinkingRewrite,
				"cached_models": catalog.Count(), "model_prefix": config.ModelPrefix,
			}),
		}, nil
	case "check-key":
		return handleCheckKey(input.Body)
	case "import-key":
		return handleImportKey(input.Body)
	case "account":
		return handleAccount(input.Body)
	default:
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusNotFound, Headers: http.Header{"Content-Type": []string{"application/json"}},
			Body: marshalBody(map[string]any{"error": "route not found"}),
		}, nil
	}
}

func handleCheckKey(body []byte) (any, error) {
	var input struct {
		APIKey string `json:"api_key"`
		Key    string `json:"key"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		return managementError(http.StatusBadRequest, "invalid JSON body"), nil
	}
	key := strings.TrimSpace(input.APIKey)
	if key == "" {
		key = strings.TrimSpace(input.Key)
	}
	config, client, _, _, err := currentState()
	if err != nil {
		return nil, err
	}
	info, err := mistral.IdentifyKey(context.Background(), key, config, client)
	if err != nil {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": []string{"application/json"}},
			Body: marshalBody(map[string]any{"valid": false, "error": err.Error()}),
		}, nil
	}
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": []string{"application/json"}},
		Body: marshalBody(info),
	}, nil
}

func handleImportKey(body []byte) (any, error) {
	var input struct {
		APIKey string `json:"api_key"`
		Key    string `json:"key"`
		Label  string `json:"label"`
		Plan   string `json:"plan"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		return managementError(http.StatusBadRequest, "invalid JSON body"), nil
	}
	auth := mistral.StoredAuth{Type: mistral.Provider, APIKey: strings.TrimSpace(input.APIKey), Key: strings.TrimSpace(input.Key), Label: input.Label, Plan: input.Plan}
	auth, err := mistral.NormalizeStoredAuth(auth)
	if err != nil {
		return managementError(http.StatusBadRequest, err.Error()), nil
	}
	storage, _ := json.MarshalIndent(auth, "", "  ")
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": []string{"application/json"}},
		Body: marshalBody(map[string]any{
			"file_name": "mistral-vibe-" + mistral.AuthID(auth) + ".json",
			"auth_file": string(storage),
		}),
	}, nil
}

func handleAccount(body []byte) (any, error) {
	var input struct {
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		return managementError(http.StatusBadRequest, "invalid JSON body"), nil
	}
	config, client, _, _, err := currentState()
	if err != nil {
		return nil, err
	}
	account, err := mistral.FetchAccount(context.Background(), strings.TrimSpace(input.APIKey), config, client)
	if err != nil {
		return managementError(http.StatusBadGateway, err.Error()), nil
	}
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK, Headers: http.Header{"Content-Type": []string{"application/json"}},
		Body: marshalBody(account),
	}, nil
}

func managementError(status int, message string) pluginapi.ManagementResponse {
	return pluginapi.ManagementResponse{
		StatusCode: status, Headers: http.Header{"Content-Type": []string{"application/json"}},
		Body: marshalBody(map[string]any{"error": message}),
	}
}

func marshalBody(value any) []byte {
	body, err := json.Marshal(value)
	if err != nil {
		return []byte(`{"error":"response encoding failed"}`)
	}
	return body
}

func initializeRuntime() error {
	config := mistral.DefaultConfig()
	client, err := mistral.HTTPClient(config)
	if err != nil {
		return err
	}
	stateMutex.Lock()
	pluginState = pluginRuntime{config: config, client: client, catalog: &mistral.Catalog{}, logins: mistral.NewLoginStore()}
	stateMutex.Unlock()
	return nil
}

func init() {
	_ = initializeRuntime()
}
