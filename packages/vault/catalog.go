package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const maxCatalogRespBody = 8 << 20

// CatalogModel is a provider-agnostic model discovery entry used to seed the
// editable models.json registry. Prices are USD per 1M tokens.
type CatalogModel struct {
	Slug                 string
	Label                string
	ContextLength        int64
	MaxOutputTokens      int64
	InputPricePer1M      float64
	OutputPricePer1M     float64
	CacheReadPricePer1M  float64
	CacheWritePricePer1M float64
	Tools                bool
	Vision               bool
	PromptCaching        bool
	StructuredOutputs    bool
}

type catalogPriceRaw struct {
	Prompt          json.RawMessage `json:"prompt"`
	Completion      json.RawMessage `json:"completion"`
	InputCacheRead  json.RawMessage `json:"input_cache_read"`
	InputCacheWrite json.RawMessage `json:"input_cache_write"`
}

type openAICatalogResponse struct {
	Data []struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		ContextLength int64  `json:"context_length"`
		TopProvider   *struct {
			ContextLength       int64 `json:"context_length"`
			MaxCompletionTokens int64 `json:"max_completion_tokens"`
		} `json:"top_provider"`
		Pricing             *catalogPriceRaw `json:"pricing"`
		SupportedParameters []string         `json:"supported_parameters"`
		Architecture        *struct {
			InputModalities []string `json:"input_modalities"`
		} `json:"architecture"`
	} `json:"data"`
}

// ListCatalog fetches the model catalog for the provider bound to keyID.
func (v *Vault) ListCatalog(ctx context.Context, keyID string) ([]CatalogModel, error) {
	e, err := v.entryFor(keyID)
	if err != nil {
		return nil, err
	}
	if !e.Enabled {
		return nil, ErrKeyDisabled
	}
	if !isOpenAICompatibleProvider(e.Provider) && e.Provider != "anthropic" {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedAdapter, e.Provider)
	}
	client := v.adapterHTTPClient()
	endpoint := strings.TrimRight(e.BaseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid provider request", ErrInvalidInput)
	}
	if err := applyAuthHeaders(req, e.Provider, e.Secret, e.CustomHeaders); err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vault: provider request failed: %s", sanitizeRequestError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerErrorFromResponse(e.Provider, resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogRespBody+1))
	if err != nil {
		return nil, fmt.Errorf("vault: read provider catalog: %w", err)
	}
	if int64(len(data)) > maxCatalogRespBody {
		return nil, fmt.Errorf("%w: catalog response too large", ErrInvalidProviderResponse)
	}
	if e.Provider == "anthropic" {
		return parseAnthropicCatalog(data)
	}
	return parseOpenAICatalog(data)
}

func parseOpenAICatalog(data []byte) ([]CatalogModel, error) {
	var out openAICatalogResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidProviderResponse, err)
	}
	models := make([]CatalogModel, 0, len(out.Data))
	for _, m := range out.Data {
		slug := strings.TrimSpace(m.ID)
		if slug == "" {
			continue
		}
		label := strings.TrimSpace(m.Name)
		if label == "" {
			label = slug
		}
		cm := CatalogModel{
			Slug:            slug,
			Label:           label,
			ContextLength:   m.ContextLength,
			MaxOutputTokens: 0,
		}
		if m.TopProvider != nil {
			if cm.ContextLength == 0 {
				cm.ContextLength = m.TopProvider.ContextLength
			}
			cm.MaxOutputTokens = m.TopProvider.MaxCompletionTokens
		}
		if m.Pricing != nil {
			hasCacheRead := false
			hasCacheWrite := false
			if f, ok := pricePer1M(m.Pricing.Prompt); ok {
				cm.InputPricePer1M = f
			}
			if f, ok := pricePer1M(m.Pricing.Completion); ok {
				cm.OutputPricePer1M = f
			}
			if f, ok := pricePer1M(m.Pricing.InputCacheRead); ok {
				cm.CacheReadPricePer1M = f
				hasCacheRead = true
			}
			if f, ok := pricePer1M(m.Pricing.InputCacheWrite); ok {
				cm.CacheWritePricePer1M = f
				hasCacheWrite = true
			}
			cm.PromptCaching = hasCacheRead || hasCacheWrite
		}
		for _, p := range m.SupportedParameters {
			switch p {
			case "tools":
				cm.Tools = true
			case "response_format", "structured_outputs":
				cm.StructuredOutputs = true
			}
		}
		if m.Architecture != nil {
			for _, mod := range m.Architecture.InputModalities {
				if mod == "image" {
					cm.Vision = true
				}
			}
		}
		models = append(models, cm)
	}
	sort.Slice(models, func(i, j int) bool { return models[i].Slug < models[j].Slug })
	return models, nil
}

func parseAnthropicCatalog(data []byte) ([]CatalogModel, error) {
	var out struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidProviderResponse, err)
	}
	models := make([]CatalogModel, 0, len(out.Data))
	for _, m := range out.Data {
		slug := strings.TrimSpace(m.ID)
		if slug == "" {
			continue
		}
		label := strings.TrimSpace(m.DisplayName)
		if label == "" {
			label = slug
		}
		models = append(models, CatalogModel{Slug: slug, Label: label})
	}
	sort.Slice(models, func(i, j int) bool { return models[i].Slug < models[j].Slug })
	return models, nil
}

// pricePer1M parses a string-or-number price that providers report per token
// and converts it to USD per 1M tokens.
func pricePer1M(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return 0, false
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return 0, false
		}
		f = parsed
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, false
	}
	return f * 1_000_000, true
}
