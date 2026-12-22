package vault

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListCatalogOpenRouterShape(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"data":[
			{"id":"openai/gpt-x","name":"","context_length":0},
			{"id":"anthropic/claude-sonnet-5.5","name":"Claude Sonnet 5.5","context_length":1000000,
			 "top_provider":{"context_length":1000000,"max_completion_tokens":32768},
			 "pricing":{"prompt":"0.000003","completion":"0.000015","input_cache_read":"0.0000003","input_cache_write":"0.00000375"},
			 "supported_parameters":["tools","response_format"],
			 "architecture":{"input_modalities":["text","image"]}}
		]}`)
	}))
	defer srv.Close()

	v := newPassphraseVault(t, t.TempDir())
	key, err := v.AddKey(AddKeyInput{Provider: "openrouter", Secret: "sk-or-catalog-123456", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	models, err := v.ListCatalog(context.Background(), key.KeyID)
	if err != nil {
		t.Fatalf("ListCatalog: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %+v", models)
	}
	// Sorted by slug: anthropic/... first.
	first := models[0]
	if first.Slug != "anthropic/claude-sonnet-5.5" || first.Label != "Claude Sonnet 5.5" ||
		first.ContextLength != 1000000 || first.MaxOutputTokens != 32768 {
		t.Fatalf("first = %+v", first)
	}
	if first.InputPricePer1M != 3 || first.OutputPricePer1M != 15 ||
		first.CacheReadPricePer1M != 0.3 || first.CacheWritePricePer1M != 3.75 {
		t.Fatalf("prices = %+v", first)
	}
	if !first.Tools || !first.Vision || !first.PromptCaching || !first.StructuredOutputs {
		t.Fatalf("capabilities = %+v", first)
	}
	second := models[1]
	if second.Slug != "openai/gpt-x" || second.Label != "openai/gpt-x" || second.ContextLength != 0 {
		t.Fatalf("second = %+v", second)
	}
	if gotAuth != "Bearer sk-or-catalog-123456" {
		t.Fatalf("auth = %q", gotAuth)
	}
}

func TestListCatalogAnthropicAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "sk-ant-catalog-123456" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"claude-sonnet-5.5","display_name":"Claude Sonnet 5.5"}]}`)
	}))
	defer srv.Close()
	v := newPassphraseVault(t, t.TempDir())
	ctx := context.Background()

	key, err := v.AddKey(AddKeyInput{Provider: "anthropic", Secret: "sk-ant-catalog-123456", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	models, err := v.ListCatalog(ctx, key.KeyID)
	if err != nil || len(models) != 1 || models[0].Slug != "claude-sonnet-5.5" || models[0].Label != "Claude Sonnet 5.5" {
		t.Fatalf("anthropic catalog = %+v, %v", models, err)
	}

	// Disabled key.
	if _, err := v.SetKeyEnabled(key.KeyID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := v.ListCatalog(ctx, key.KeyID); !errors.Is(err, ErrKeyDisabled) {
		t.Fatalf("disabled err = %v", err)
	}

	// Unsupported adapter.
	vertex, err := v.AddKey(AddKeyInput{Provider: "vertex-ai", Secret: "vertex-secret-123456"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.ListCatalog(ctx, vertex.KeyID); !errors.Is(err, ErrUnsupportedAdapter) {
		t.Fatalf("vertex err = %v", err)
	}

	// Provider error mapping.
	bad, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-bad-catalog-123456", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.ListCatalog(ctx, bad.KeyID)
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.StatusCode != 401 {
		t.Fatalf("bad catalog err = %#v", err)
	}
}
