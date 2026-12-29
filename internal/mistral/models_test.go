package mistral

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStaticModelsAndAPIFilter(t *testing.T) {
	models := StaticModels()
	if len(models) != 9 {
		t.Fatalf("models = %d, want 9", len(models))
	}
	if !IsAPISurfaceModel("codestral-latest") || IsAPISurfaceModel("mistral-large-4-0") {
		t.Fatal("API surface filter failed")
	}
}

func TestCatalogDynamicAndFallback(t *testing.T) {
	var requestPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/model-catalog" {
			_, _ = w.Write([]byte(`{"models":[{"id":"mistral-medium-latest","name":"Dynamic Medium","max_context_length":123456,"max_output_length":12345,"capabilities":{"reasoning":true,"function_calling":true,"vision":false},"surface":"vibe-code"},{"id":"codestral-latest","surface":"vibe-code"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"mistral-large-4-0","name":"Mistral Large 4","aliases":["large"]}]}`))
	}))
	defer server.Close()

	config := DefaultConfig()
	config.BaseURL = server.URL
	catalog := &Catalog{}
	models := catalog.Load(context.Background(), "key", config, server.Client())
	if requestPath != "/model-catalog" {
		t.Fatalf("request path = %q", requestPath)
	}
	if len(models) != len(StaticModels()) {
		t.Fatalf("models = %d, want %d", len(models), len(StaticModels()))
	}
	var dynamic Model
	for _, model := range models {
		if model.ID == "mistral-medium-latest" {
			dynamic = model
			break
		}
	}
	if dynamic.ID == "" || dynamic.Name != "Dynamic Medium" || dynamic.Context != 123456 || dynamic.Output != 12345 {
		t.Fatalf("unexpected dynamic model: %+v", dynamic)
	}
	if catalog.Count() != len(StaticModels()) {
		t.Fatalf("cache count = %d", catalog.Count())
	}

	fallback := fetchModels(context.Background(), "key", config, server.Client())
	if len(fallback) != len(StaticModels()) {
		t.Fatalf("fallback did not merge dynamic models: %d", len(fallback))
	}
}

func TestCatalogListKnownOnlyAndFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/model-catalog" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"unknown-model"},{"id":"mistral-large-4-0","aliases":["known"]}]}`))
	}))
	defer server.Close()
	config := DefaultConfig()
	config.BaseURL = server.URL
	models := fetchModels(context.Background(), "key", config, server.Client())
	if len(models) != len(StaticModels()) || models[0].ID != "deepseek-v4-1-flash-1017" {
		t.Fatalf("unexpected list models: %+v", models)
	}
}
