package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func openTestRegistry(t *testing.T, dir string) *ModelRegistry {
	t.Helper()
	r, err := OpenModelRegistry(ModelRegistryOptions{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func validProfile(id string) ModelProfile {
	temp := 0.2
	topP := 0.95
	topK := 40
	return ModelProfile{
		ID:                   id,
		Label:                "Claude Sonnet 5.5",
		ProviderAdapter:      "openrouter",
		VaultKeyID:           "11111111-1111-4111-8111-111111111111",
		ModelSlug:            "anthropic/claude-sonnet-5.5",
		MaxHardwareContext:   1000000,
		EffectiveContextSize: 512000,
		MaxOutputTokens:      32768,
		Parameters: ModelParameters{
			Temperature:   &temp,
			TopP:          &topP,
			TopK:          &topK,
			StopSequences: []string{"END"},
		},
		Thinking: ThinkingConfig{
			Mode:             "token_budget",
			DefaultEffort:    "high",
			SupportedEfforts: []string{"low", "medium", "high", "max"},
			BudgetTokens:     16000,
		},
		Capabilities: ModelCapabilities{Tools: true, Vision: true, PromptCaching: true, StructuredOutputs: true},
		PricingPer1MTokensUSD: PricingPer1M{
			Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75,
		},
	}
}

func TestModelRegistryLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	r := openTestRegistry(t, dir)

	cfg, err := r.Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if !cfg.AutoRouter.Enabled || len(cfg.Models) != 0 || cfg.AutoRouter.Slots == nil {
		t.Fatalf("unexpected default config: %+v", cfg)
	}

	p1 := validProfile("openrouter/anthropic/claude-sonnet-5.5")
	saved, err := r.Upsert(p1)
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if saved.ID != p1.ID {
		t.Fatalf("saved = %+v", saved)
	}
	got, err := r.Get(p1.ID)
	if err != nil || got.Label != p1.Label || got.Thinking.BudgetTokens != 16000 ||
		got.PricingPer1MTokensUSD.Output != 15 {
		t.Fatalf("Get = %+v, %v", got, err)
	}

	// File on disk: 0600, valid JSON, no duplicate insert on update.
	raw, err := os.ReadFile(r.Path())
	if err != nil {
		t.Fatal(err)
	}
	var decoded ModelsConfig
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("models.json not JSON: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(r.Path())
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("models.json mode = %04o", info.Mode().Perm())
		}
	}

	p1.Label = "My Edited Claude"
	p1.Parameters.Temperature = nil
	if _, err := r.Upsert(p1); err != nil {
		t.Fatalf("Upsert update: %v", err)
	}
	list, err := r.List()
	if err != nil || len(list) != 1 || list[0].Label != "My Edited Claude" {
		t.Fatalf("List after update = %+v, %v", list, err)
	}

	// Reopen from a fresh registry instance sees user edits.
	r2 := openTestRegistry(t, dir)
	got, err = r2.Get(p1.ID)
	if err != nil || got.Label != "My Edited Claude" || got.Parameters.Temperature != nil {
		t.Fatalf("reopen Get = %+v, %v", got, err)
	}

	p2 := validProfile("openai/gpt-x")
	p2.ProviderAdapter = "openai"
	p2.VaultKeyID = ""
	p2.ModelSlug = "gpt-x"
	if _, err := r2.Upsert(p2); err != nil {
		t.Fatalf("Upsert p2: %v", err)
	}

	ar, err := r2.UpdateAutoRouter(AutoRouterConfig{
		Enabled:       true,
		Slots:         map[string]string{"fast": p1.ID, "coding": p2.ID, "reasoning": "", "localPrivate": ""},
		FallbackOrder: []string{"coding", "fast"},
	})
	if err != nil {
		t.Fatalf("UpdateAutoRouter: %v", err)
	}
	if ar.Slots["fast"] != p1.ID {
		t.Fatalf("router = %+v", ar)
	}
	cfg, err = r2.Load()
	if err != nil || cfg.AutoRouter.Slots["coding"] != p2.ID || len(cfg.AutoRouter.FallbackOrder) != 2 {
		t.Fatalf("router not persisted: %+v, %v", cfg.AutoRouter, err)
	}

	// Model referenced by router cannot be deleted.
	if err := r2.Delete(p1.ID); !errors.Is(err, ErrModelInUse) {
		t.Fatalf("delete in-use err = %v", err)
	}
	if _, err := r2.UpdateAutoRouter(AutoRouterConfig{
		Enabled: true, Slots: map[string]string{"fast": "", "coding": ""},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r2.Delete(p1.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := r2.Get(p1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted err = %v", err)
	}
	if err := r2.Delete(p1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice err = %v", err)
	}

	// Invalid router configs.
	badRouters := []AutoRouterConfig{
		{Slots: map[string]string{"bogus": p2.ID}},
		{Slots: map[string]string{"fast": "missing/model"}},
		{FallbackOrder: []string{"nope"}},
		{FallbackOrder: []string{"fast", "fast"}},
	}
	for i, bad := range badRouters {
		if _, err := r2.UpdateAutoRouter(bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("bad router %d err = %v", i, err)
		}
	}
}

func TestModelProfileValidation(t *testing.T) {
	r := openTestRegistry(t, t.TempDir())
	base := validProfile("openrouter/anthropic/claude-sonnet-5.5")
	nan := math.NaN()
	neg := -1
	bigTemp := 2.5
	hey := "hey"

	mutate := []struct {
		name string
		fn   func(p *ModelProfile)
	}{
		{"empty id", func(p *ModelProfile) { p.ID = "" }},
		{"id no slash", func(p *ModelProfile) { p.ID = "claude" }},
		{"id space", func(p *ModelProfile) { p.ID = "openrouter/ claude" }},
		{"empty label", func(p *ModelProfile) { p.Label = "" }},
		{"label control", func(p *ModelProfile) { p.Label = "bad\nlabel" }},
		{"unknown adapter", func(p *ModelProfile) { p.ProviderAdapter = "nope" }},
		{"bad key id", func(p *ModelProfile) { p.VaultKeyID = "not-a-uuid" }},
		{"empty slug", func(p *ModelProfile) { p.ModelSlug = "" }},
		{"effective > hardware", func(p *ModelProfile) { p.EffectiveContextSize = p.MaxHardwareContext + 1 }},
		{"negative context", func(p *ModelProfile) { p.MaxHardwareContext = -1 }},
		{"max output > context", func(p *ModelProfile) { p.MaxOutputTokens = p.EffectiveContextSize + 1 }},
		{"bad temperature", func(p *ModelProfile) { p.Parameters.Temperature = &bigTemp }},
		{"nan temperature", func(p *ModelProfile) { p.Parameters.Temperature = &nan }},
		{"negative topK", func(p *ModelProfile) { p.Parameters.TopK = &neg }},
		{"empty stop sequence", func(p *ModelProfile) { p.Parameters.StopSequences = []string{""} }},
		{"custom headers forbidden", func(p *ModelProfile) { p.Parameters.CustomHeaders = map[string]string{"Authorization": "secret"} }},
		{"bad thinking mode", func(p *ModelProfile) { p.Thinking.Mode = "magic" }},
		{"default effort not supported", func(p *ModelProfile) { p.Thinking.DefaultEffort = "xhigh" }},
		{"bad effort", func(p *ModelProfile) { p.Thinking.SupportedEfforts = []string{"turbo"} }},
		{"duplicate effort", func(p *ModelProfile) { p.Thinking.SupportedEfforts = []string{"low", "low"} }},
		{"token budget zero", func(p *ModelProfile) { p.Thinking.BudgetTokens = 0 }},
		{"negative price", func(p *ModelProfile) { p.PricingPer1MTokensUSD.Input = -1 }},
		{"nan price", func(p *ModelProfile) { p.PricingPer1MTokensUSD.Output = nan }},
	}
	for _, tc := range mutate {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.fn(&p)
			if _, err := r.Upsert(p); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("err = %v, want invalid input", err)
			}
		})
	}

	// Valid edge: off thinking with no budget; effort mode with default effort.
	p := base
	p.Thinking = ThinkingConfig{Mode: "off"}
	if _, err := r.Upsert(p); err != nil {
		t.Fatalf("off thinking: %v", err)
	}
	p.ID = "openrouter/other"
	p.Thinking = ThinkingConfig{Mode: "effort_level", DefaultEffort: "low", SupportedEfforts: []string{"low", "high"}}
	p.Parameters.Temperature = nil
	p.Parameters.TopK = nil
	p.Parameters.StopSequences = nil
	if _, err := r.Upsert(p); err != nil {
		t.Fatalf("effort thinking: %v", err)
	}
	_ = hey
}

func TestModelRegistryCorruptFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r := openTestRegistry(t, dir)
	cases := []struct {
		name string
		data string
		want error
	}{
		{"malformed", "{not json", ErrCorrupt},
		{"unknown field", `{"autoRouter":{"enabled":true,"slots":{},"bogus":1},"models":[]}`, ErrCorrupt},
		{"trailing data", `{"autoRouter":{"enabled":true,"slots":{}},"models":[]} {}`, ErrCorrupt},
		{"duplicate ids", `{"autoRouter":{"enabled":true,"slots":{}},"models":[` +
			mustJSON(validProfile("openrouter/a")) + `,` + mustJSON(validProfile("openrouter/a")) + `]}`, ErrInvalidInput},
		{"invalid profile", `{"autoRouter":{"enabled":true,"slots":{}},"models":[{"id":"bad"}]}`, ErrInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(r.Path(), []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Load(); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

type fakeCatalogLister struct {
	models    []vault.CatalogModel
	err       error
	calls     int
	lastKeyID string
}

func (f *fakeCatalogLister) ListCatalog(ctx context.Context, keyID string) ([]vault.CatalogModel, error) {
	f.calls++
	f.lastKeyID = keyID
	return f.models, f.err
}

func TestModelRegistrySyncCatalogPreservesOverrides(t *testing.T) {
	r := openTestRegistry(t, t.TempDir())
	keyID := "22222222-2222-4222-8222-222222222222"
	catalog := []vault.CatalogModel{
		{
			Slug: "anthropic/claude-sonnet-5.5", Label: "Claude", ContextLength: 1000000, MaxOutputTokens: 32768,
			InputPricePer1M: 3, OutputPricePer1M: 15, CacheReadPricePer1M: 0.3, CacheWritePricePer1M: 3.75,
			Tools: true, Vision: true, PromptCaching: true, StructuredOutputs: true,
		},
		{Slug: "openai/gpt-x", Label: "", ContextLength: 0},
	}
	lister := &fakeCatalogLister{models: catalog}
	added, err := r.SyncCatalog(context.Background(), lister, "OpenRouter", strings.ToUpper(keyID))
	if err != nil {
		t.Fatalf("SyncCatalog: %v", err)
	}
	if added != 2 || lister.calls != 1 || lister.lastKeyID != keyID {
		t.Fatalf("added=%d calls=%d key=%q", added, lister.calls, lister.lastKeyID)
	}
	list, err := r.List()
	if err != nil || len(list) != 2 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	var synced ModelProfile
	for _, p := range list {
		if p.ID == "openrouter/anthropic/claude-sonnet-5.5" {
			synced = p
		}
		if p.ModelSlug == "openai/gpt-x" && p.Label != "openai/gpt-x" {
			t.Fatalf("fallback label = %q", p.Label)
		}
	}
	if synced.ID == "" || synced.ProviderAdapter != "openrouter" || synced.VaultKeyID != keyID ||
		synced.MaxHardwareContext != 1000000 || synced.Thinking.Mode != "off" ||
		synced.PricingPer1MTokensUSD.Input != 3 || !synced.Capabilities.Vision {
		t.Fatalf("synced profile = %+v", synced)
	}

	// User edits a synced profile; re-sync must preserve it and add only new entries.
	synced.Label = "My Custom Label"
	synced.EffectiveContextSize = 128000
	synced.PricingPer1MTokensUSD.Input = 99
	if _, err := r.Upsert(synced); err != nil {
		t.Fatalf("override upsert: %v", err)
	}
	lister.models = append(append([]vault.CatalogModel{}, catalog...), vault.CatalogModel{Slug: "meta/new-model", Label: "Meta New"})
	added, err = r.SyncCatalog(context.Background(), lister, "openrouter", keyID)
	if err != nil {
		t.Fatalf("second SyncCatalog: %v", err)
	}
	if added != 1 {
		t.Fatalf("second sync added = %d, want 1", added)
	}
	got, err := r.Get("openrouter/anthropic/claude-sonnet-5.5")
	if err != nil {
		t.Fatal(err)
	}
	if got.Label != "My Custom Label" || got.EffectiveContextSize != 128000 || got.PricingPer1MTokensUSD.Input != 99 {
		t.Fatalf("user overrides lost: %+v", got)
	}
	if added, err = r.SyncCatalog(context.Background(), lister, "openrouter", keyID); err != nil || added != 0 {
		t.Fatalf("idempotent sync added=%d err=%v", added, err)
	}

	// Errors.
	if _, err := r.SyncCatalog(context.Background(), lister, "bogus", keyID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad adapter err = %v", err)
	}
	if _, err := r.SyncCatalog(context.Background(), lister, "openrouter", "bad-key"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad key err = %v", err)
	}
	listerErr := &fakeCatalogLister{err: errors.New("network down")}
	if _, err := r.SyncCatalog(context.Background(), listerErr, "openrouter", keyID); err == nil {
		t.Fatal("expected lister error")
	}
	badCatalog := &fakeCatalogLister{models: []vault.CatalogModel{{Slug: "bad slug", Label: "Bad"}}}
	if _, err := r.SyncCatalog(context.Background(), badCatalog, "openrouter", keyID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad catalog slug err = %v", err)
	}
}
