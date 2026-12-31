package mistral

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Model struct {
	ID        string
	Name      string
	Context   int64
	Output    int64
	Reasoning bool
	Image     bool
	ToolCall  bool
}

type modelSpec struct {
	ID        string
	Name      string
	Context   int64
	Output    int64
	Reasoning bool
	Image     bool
}

var staticModelSpecs = []modelSpec{
	{ID: "mistral-vibe-cli-latest", Name: "Mistral Vibe CLI (Medium 3.5)", Context: 262144, Output: 32768, Reasoning: true, Image: true},
	{ID: "mistral-vibe-cli-with-tools", Name: "Mistral Vibe CLI with Tools (Medium 3.5)", Context: 262144, Output: 32768, Reasoning: true},
	{ID: "mistral-vibe-cli-fast", Name: "Mistral Vibe CLI Fast", Context: 262144, Output: 32768},
	{ID: "mistral-medium-latest", Name: "Mistral Medium 3.5", Context: 262144, Output: 32768, Reasoning: true, Image: true},
	{ID: "mistral-large-4-0", Name: "Mistral Large 4", Context: 1048576, Output: 32768, Reasoning: true, Image: true},
	{ID: "zai-glm-5-3", Name: "GLM 5.3 (Mistral Hosted)", Context: 1048576, Output: 32768, Reasoning: true},
	{ID: "zai-glm-5-3-flash", Name: "GLM 5.3 Flash (Mistral Hosted)", Context: 1048576, Output: 32768, Reasoning: true, Image: true},
	{ID: "zai-glm-5-3-flash-vibe-free", Name: "GLM 5.3 Flash (Vibe Free)", Context: 262144, Output: 32768, Reasoning: true, Image: true},
	{ID: "deepseek-v4-1-flash-1017", Name: "DeepSeek V4.1 Flash (Mistral Hosted)", Context: 1048576, Output: 32768, Reasoning: true, Image: true},
}

var apiSurfacePattern = regexp.MustCompile(`^(?i:codestral|ministral|pixtral)(-|$)`)

func StaticModels() []Model {
	models := make([]Model, 0, len(staticModelSpecs))
	for _, spec := range staticModelSpecs {
		models = append(models, Model{ID: spec.ID, Name: spec.Name, Context: spec.Context, Output: spec.Output, Reasoning: spec.Reasoning, Image: spec.Image, ToolCall: true})
	}
	return models
}

func IsAPISurfaceModel(id string) bool {
	return apiSurfacePattern.MatchString(strings.TrimSpace(id))
}

type Catalog struct {
	mutex     sync.RWMutex
	expiresAt time.Time
	cacheKey  string
	models    []Model
}

type catalogPayload struct {
	Models []struct {
		ID               string   `json:"id"`
		Name             string   `json:"name"`
		Label            string   `json:"label"`
		Surface          string   `json:"surface"`
		MaxContextLength int64    `json:"max_context_length"`
		MaxOutputLength  int64    `json:"max_output_length"`
		Aliases          []string `json:"aliases"`
		Capabilities     struct {
			Reasoning       bool `json:"reasoning"`
			FunctionCalling bool `json:"function_calling"`
			Vision          bool `json:"vision"`
		} `json:"capabilities"`
	} `json:"models"`
}

type listPayload struct {
	Data []struct {
		ID               string   `json:"id"`
		Name             string   `json:"name"`
		BillingModelName string   `json:"billing_model_name"`
		Aliases          []string `json:"aliases"`
		MaxContextLength int64    `json:"max_context_length"`
		MaxOutputLength  int64    `json:"max_output_length"`
	} `json:"data"`
}

func (catalog *Catalog) Load(ctx context.Context, key string, config Config, client *http.Client) []Model {
	if client == nil {
		return StaticModels()
	}
	ctx, cancel := ControlCallTimeout(ctx)
	defer cancel()
	fingerprint := cacheKey(key, config.BaseURL)
	catalog.mutex.RLock()
	if catalog.cacheKey == fingerprint && time.Now().Before(catalog.expiresAt) && len(catalog.models) > 0 {
		models := cloneModels(catalog.models)
		catalog.mutex.RUnlock()
		return models
	}
	catalog.mutex.RUnlock()

	models := fetchModels(ctx, key, config, client)
	catalog.mutex.Lock()
	catalog.cacheKey = fingerprint
	catalog.models = cloneModels(models)
	catalog.expiresAt = time.Now().Add(10 * time.Minute)
	catalog.mutex.Unlock()
	return models
}

func (catalog *Catalog) Count() int {
	catalog.mutex.RLock()
	defer catalog.mutex.RUnlock()
	return len(catalog.models)
}

func fetchModels(ctx context.Context, key string, config Config, client *http.Client) []Model {
	if key != "" {
		if models, ok := fetchCatalog(ctx, key, config, client); ok {
			return mergeDynamic(models, false)
		}
		if models, ok := fetchList(ctx, key, config, client); ok {
			return mergeDynamic(models, true)
		}
	}
	return StaticModels()
}

func fetchCatalog(ctx context.Context, key string, config Config, client *http.Client) ([]Model, bool) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, config.BaseURL+"/model-catalog?surface=vibe-code", nil)
	if err != nil {
		return nil, false
	}
	request.Header = SanitizeHeaders(nil, HeaderOptions{Key: key, UserAgent: config.UserAgent})
	response, err := client.Do(request)
	if err != nil || response.StatusCode != http.StatusOK {
		if response != nil {
			_ = response.Body.Close()
		}
		return nil, false
	}
	defer response.Body.Close()
	var payload catalogPayload
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&payload); err != nil {
		return nil, false
	}
	models := make([]Model, 0, len(payload.Models))
	for _, entry := range payload.Models {
		if entry.ID == "" {
			continue
		}
		if !config.IncludeAPISurface && (IsAPISurfaceModel(entry.ID) || (entry.Surface != "" && !strings.Contains(strings.ToLower(entry.Surface), "vibe"))) {
			continue
		}
		name := entry.Label
		if name == "" {
			name = entry.Name
		}
		models = append(models, Model{
			ID: entry.ID, Name: name, Context: entry.MaxContextLength, Output: entry.MaxOutputLength,
			Reasoning: entry.Capabilities.Reasoning, Image: entry.Capabilities.Vision, ToolCall: entry.Capabilities.FunctionCalling,
		})
	}
	return models, len(models) > 0
}

func fetchList(ctx context.Context, key string, config Config, client *http.Client) ([]Model, bool) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, config.BaseURL+"/models", nil)
	if err != nil {
		return nil, false
	}
	request.Header = SanitizeHeaders(nil, HeaderOptions{Key: key, UserAgent: config.UserAgent})
	response, err := client.Do(request)
	if err != nil || response.StatusCode != http.StatusOK {
		if response != nil {
			_ = response.Body.Close()
		}
		return nil, false
	}
	defer response.Body.Close()
	var payload listPayload
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&payload); err != nil {
		return nil, false
	}
	models := make([]Model, 0, len(payload.Data))
	for _, entry := range payload.Data {
		models = append(models, Model{ID: entry.ID, Name: entry.Name, Context: entry.MaxContextLength, Output: entry.MaxOutputLength, ToolCall: true})
	}
	return models, len(models) > 0
}

func mergeDynamic(dynamic []Model, knownOnly bool) []Model {
	known := make(map[string]Model)
	for _, model := range StaticModels() {
		known[model.ID] = model
	}
	merged := make(map[string]Model)
	for id, model := range known {
		merged[id] = model
	}
	for _, entry := range dynamic {
		base, isKnown := known[entry.ID]
		if !isKnown {
			for _, candidate := range []string{entry.ID, entry.Name} {
				if value, ok := known[candidate]; ok {
					base, isKnown = value, true
					break
				}
			}
		}
		if knownOnly && !isKnown {
			continue
		}
		if !isKnown {
			base = Model{ID: entry.ID, Name: entry.Name, Context: entry.Context, Output: entry.Output, ToolCall: true}
			if base.Context == 0 {
				base.Context = 262144
			}
			if base.Output == 0 {
				base.Output = 32768
			}
		}
		if entry.Name != "" {
			base.Name = entry.Name
		}
		if entry.Context > 0 {
			base.Context = entry.Context
		}
		if entry.Output > 0 {
			base.Output = entry.Output
		}
		merged[entry.ID] = base
	}
	if len(merged) == 0 {
		return StaticModels()
	}
	for _, model := range StaticModels() {
		if strings.HasPrefix(model.ID, "mistral-vibe-cli-") {
			if _, exists := merged[model.ID]; !exists {
				merged[model.ID] = model
			}
		}
	}
	return sortModels(merged)
}

func sortModels(models map[string]Model) []Model {
	ids := make([]string, 0, len(models))
	for id := range models {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	output := make([]Model, 0, len(ids))
	for _, id := range ids {
		output = append(output, models[id])
	}
	return output
}

func cloneModels(models []Model) []Model {
	return append([]Model(nil), models...)
}

func cacheKey(key string, baseURL string) string {
	sum := sha256.Sum256([]byte(key + "\x00" + baseURL))
	return hex.EncodeToString(sum[:16])
}

func ModelWithPrefix(model string, prefix string) string {
	if prefix == "" {
		return model
	}
	return strings.Trim(prefix, "/") + "/" + strings.TrimPrefix(model, prefix+"/")
}

func NormalizeModelName(model string, prefix string) string {
	if prefix == "" {
		return model
	}
	prefix = strings.Trim(prefix, "/") + "/"
	return strings.TrimPrefix(model, prefix)
}

func FetchModelsForCheck(ctx context.Context, key string, config Config, client *http.Client) ([]string, error) {
	if key == "" {
		return nil, fmt.Errorf("api key is required")
	}
	ctx, cancel := ControlCallTimeout(ctx)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, config.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	request.Header = SanitizeHeaders(nil, HeaderOptions{Key: key, UserAgent: config.UserAgent})
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("models request failed with HTTP %d", response.StatusCode)
	}
	var payload listPayload
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(payload.Data))
	for _, model := range payload.Data {
		ids = append(ids, model.ID)
	}
	return ids, nil
}
