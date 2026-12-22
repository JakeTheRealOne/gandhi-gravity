package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const (
	modelsDirName        = ".gandhi-gravity/config"
	modelsFileName       = "models.json"
	maxChatStopSequences = 8
	maxChatStopLen       = 1024
)

var ErrModelInUse = errors.New("daemon: model is referenced by the auto router")

type ModelsConfig struct {
	AutoRouter AutoRouterConfig `json:"autoRouter"`
	Models     []ModelProfile   `json:"models"`
}

type AutoRouterConfig struct {
	Enabled       bool              `json:"enabled"`
	Slots         map[string]string `json:"slots"`
	FallbackOrder []string          `json:"fallbackOrder,omitempty"`
}

type ModelProfile struct {
	ID                    string            `json:"id"`
	Label                 string            `json:"label"`
	ProviderAdapter       string            `json:"providerAdapter"`
	VaultKeyID            string            `json:"vaultKeyId"`
	ModelSlug             string            `json:"modelSlug"`
	MaxHardwareContext    int64             `json:"maxHardwareContext"`
	EffectiveContextSize  int64             `json:"effectiveContextSize"`
	MaxOutputTokens       int64             `json:"maxOutputTokens"`
	Parameters            ModelParameters   `json:"parameters"`
	Thinking              ThinkingConfig    `json:"thinking"`
	Capabilities          ModelCapabilities `json:"capabilities"`
	PricingPer1MTokensUSD PricingPer1M      `json:"pricingPer1MTokensUsd"`
}

type ModelParameters struct {
	Temperature   *float64          `json:"temperature,omitempty"`
	TopP          *float64          `json:"topP,omitempty"`
	TopK          *int              `json:"topK,omitempty"`
	StopSequences []string          `json:"stopSequences,omitempty"`
	CustomHeaders map[string]string `json:"customHeaders,omitempty"`
}

type ThinkingConfig struct {
	Mode             string   `json:"mode,omitempty"`
	DefaultEffort    string   `json:"defaultEffort,omitempty"`
	SupportedEfforts []string `json:"supportedEfforts,omitempty"`
	BudgetTokens     int      `json:"budgetTokens,omitempty"`
}

type ModelCapabilities struct {
	Tools             bool `json:"tools"`
	Vision            bool `json:"vision"`
	PromptCaching     bool `json:"promptCaching"`
	StructuredOutputs bool `json:"structuredOutputs"`
}

type PricingPer1M struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
}

// CatalogLister fetches a provider model catalog (implemented by *vault.Vault).
type CatalogLister interface {
	ListCatalog(ctx context.Context, keyID string) ([]vault.CatalogModel, error)
}

type ModelRegistryOptions struct {
	Dir string
}

// ModelRegistry manages the shared editable ~/.gandhi-gravity/config/models.json.
type ModelRegistry struct {
	mu   sync.Mutex
	dir  string
	path string
}

func OpenModelRegistry(opts ModelRegistryOptions) (*ModelRegistry, error) {
	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("daemon: resolve home directory: %w", err)
		}
		dir = filepath.Join(home, filepath.FromSlash(modelsDirName))
	}
	return &ModelRegistry{dir: dir, path: filepath.Join(dir, modelsFileName)}, nil
}

func (r *ModelRegistry) Path() string { return r.path }

func defaultModelsConfig() ModelsConfig {
	return ModelsConfig{
		AutoRouter: AutoRouterConfig{Enabled: true, Slots: map[string]string{}},
		Models:     []ModelProfile{},
	}
}

func (r *ModelRegistry) Load() (ModelsConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loadLocked()
}

func (r *ModelRegistry) loadLocked() (ModelsConfig, error) {
	data, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return defaultModelsConfig(), nil
	}
	if err != nil {
		return ModelsConfig{}, fmt.Errorf("daemon: read models.json: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var cfg ModelsConfig
	if err := dec.Decode(&cfg); err != nil {
		return ModelsConfig{}, fmt.Errorf("%w: models.json: %v", ErrCorrupt, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return ModelsConfig{}, fmt.Errorf("%w: models.json has trailing data", ErrCorrupt)
	}
	normalizeConfig(&cfg)
	if err := validateConfig(&cfg); err != nil {
		return ModelsConfig{}, fmt.Errorf("models.json: %w", err)
	}
	return cfg, nil
}

// Save atomically validates and writes models.json (0600).
// shortcut: concurrent models.json edits are last-writer-wins across processes; add a lock file if parallel CLI/daemon edits become common.
func (r *ModelRegistry) Save(cfg ModelsConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.saveLocked(cfg)
}

func (r *ModelRegistry) saveLocked(cfg ModelsConfig) error {
	normalizeConfig(&cfg)
	if err := validateConfig(&cfg); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return fmt.Errorf("daemon: create config directory: %w", err)
	}
	tmp, err := os.CreateTemp(r.dir, ".models.json.tmp-*")
	if err != nil {
		return fmt.Errorf("daemon: create temp models.json: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("daemon: protect temp models.json: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("daemon: write models.json: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("daemon: sync models.json: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, r.path); err != nil {
		return fmt.Errorf("daemon: replace models.json: %w", err)
	}
	return nil
}

func (r *ModelRegistry) List() ([]ModelProfile, error) {
	cfg, err := r.Load()
	if err != nil {
		return nil, err
	}
	out := make([]ModelProfile, len(cfg.Models))
	copy(out, cfg.Models)
	return out, nil
}

func (r *ModelRegistry) Get(id string) (ModelProfile, error) {
	id = strings.TrimSpace(id)
	cfg, err := r.Load()
	if err != nil {
		return ModelProfile{}, err
	}
	for _, p := range cfg.Models {
		if p.ID == id {
			return p, nil
		}
	}
	return ModelProfile{}, ErrNotFound
}

func (r *ModelRegistry) Upsert(p ModelProfile) (ModelProfile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cfg, err := r.loadLocked()
	if err != nil {
		return ModelProfile{}, err
	}
	normalizeProfile(&p)
	if err := validateProfile(p); err != nil {
		return ModelProfile{}, err
	}
	replaced := false
	for i := range cfg.Models {
		if cfg.Models[i].ID == p.ID {
			cfg.Models[i] = p
			replaced = true
			break
		}
	}
	if !replaced {
		cfg.Models = append(cfg.Models, p)
	}
	if err := r.saveLocked(cfg); err != nil {
		return ModelProfile{}, err
	}
	return p, nil
}

func (r *ModelRegistry) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	cfg, err := r.loadLocked()
	if err != nil {
		return err
	}
	idx := -1
	for i, p := range cfg.Models {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrNotFound
	}
	for slot, modelID := range cfg.AutoRouter.Slots {
		if strings.TrimSpace(modelID) == id {
			return fmt.Errorf("%w: slot %q", ErrModelInUse, slot)
		}
	}
	cfg.Models = append(cfg.Models[:idx], cfg.Models[idx+1:]...)
	return r.saveLocked(cfg)
}

func (r *ModelRegistry) UpdateAutoRouter(ar AutoRouterConfig) (AutoRouterConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cfg, err := r.loadLocked()
	if err != nil {
		return AutoRouterConfig{}, err
	}
	normalizeAutoRouter(&ar)
	if err := validateAutoRouter(ar, cfg.Models); err != nil {
		return AutoRouterConfig{}, err
	}
	cfg.AutoRouter = ar
	if err := r.saveLocked(cfg); err != nil {
		return AutoRouterConfig{}, err
	}
	return ar, nil
}

// SyncCatalog discovers provider models and adds unseen profiles as
// <providerAdapter>/<slug>. Existing profiles are never overwritten so user
// edits survive every re-sync.
func (r *ModelRegistry) SyncCatalog(ctx context.Context, lister CatalogLister, providerAdapter, vaultKeyID string) (int, error) {
	adapter := strings.ToLower(strings.TrimSpace(providerAdapter))
	keyID := strings.ToLower(strings.TrimSpace(vaultKeyID))
	if !knownProviderSet()[adapter] {
		return 0, fmt.Errorf("%w: unknown providerAdapter %q", ErrInvalidInput, providerAdapter)
	}
	if _, err := normalizeID(keyID, "vault key"); err != nil {
		return 0, err
	}
	catalog, err := lister.ListCatalog(ctx, keyID)
	if err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cfg, err := r.loadLocked()
	if err != nil {
		return 0, err
	}
	existing := make(map[string]struct{}, len(cfg.Models))
	for _, p := range cfg.Models {
		existing[p.ID] = struct{}{}
	}
	added := 0
	for _, cm := range catalog {
		slug := strings.TrimSpace(cm.Slug)
		if slug == "" {
			continue
		}
		id := adapter + "/" + slug
		if _, ok := existing[id]; ok {
			continue
		}
		label := strings.TrimSpace(cm.Label)
		if label == "" {
			label = slug
		}
		p := ModelProfile{
			ID:                   id,
			Label:                label,
			ProviderAdapter:      adapter,
			VaultKeyID:           keyID,
			ModelSlug:            slug,
			MaxHardwareContext:   cm.ContextLength,
			EffectiveContextSize: cm.ContextLength,
			MaxOutputTokens:      cm.MaxOutputTokens,
			Thinking:             ThinkingConfig{Mode: "off"},
			Capabilities: ModelCapabilities{
				Tools:             cm.Tools,
				Vision:            cm.Vision,
				PromptCaching:     cm.PromptCaching,
				StructuredOutputs: cm.StructuredOutputs,
			},
			PricingPer1MTokensUSD: PricingPer1M{
				Input:      cm.InputPricePer1M,
				Output:     cm.OutputPricePer1M,
				CacheRead:  cm.CacheReadPricePer1M,
				CacheWrite: cm.CacheWritePricePer1M,
			},
		}
		normalizeProfile(&p)
		if err := validateProfile(p); err != nil {
			return 0, fmt.Errorf("catalog model %q: %w", id, err)
		}
		cfg.Models = append(cfg.Models, p)
		existing[id] = struct{}{}
		added++
	}
	if added == 0 {
		return 0, nil
	}
	if err := r.saveLocked(cfg); err != nil {
		return 0, err
	}
	return added, nil
}

func normalizeConfig(cfg *ModelsConfig) {
	if cfg.Models == nil {
		cfg.Models = []ModelProfile{}
	}
	normalizeAutoRouter(&cfg.AutoRouter)
	for i := range cfg.Models {
		normalizeProfile(&cfg.Models[i])
	}
}

func normalizeAutoRouter(ar *AutoRouterConfig) {
	if ar.Slots == nil {
		ar.Slots = map[string]string{}
	}
	for k, v := range ar.Slots {
		ar.Slots[k] = strings.TrimSpace(v)
	}
	for i := range ar.FallbackOrder {
		ar.FallbackOrder[i] = strings.TrimSpace(ar.FallbackOrder[i])
	}
}

func normalizeProfile(p *ModelProfile) {
	p.ID = strings.TrimSpace(p.ID)
	p.Label = strings.TrimSpace(p.Label)
	p.ProviderAdapter = strings.ToLower(strings.TrimSpace(p.ProviderAdapter))
	p.VaultKeyID = strings.ToLower(strings.TrimSpace(p.VaultKeyID))
	p.ModelSlug = strings.TrimSpace(p.ModelSlug)
	p.Thinking.Mode = strings.ToLower(strings.TrimSpace(p.Thinking.Mode))
	p.Thinking.DefaultEffort = strings.ToLower(strings.TrimSpace(p.Thinking.DefaultEffort))
	for i := range p.Thinking.SupportedEfforts {
		p.Thinking.SupportedEfforts[i] = strings.ToLower(strings.TrimSpace(p.Thinking.SupportedEfforts[i]))
	}
	if len(p.Parameters.CustomHeaders) == 0 {
		p.Parameters.CustomHeaders = nil
	}
}

func validateConfig(cfg *ModelsConfig) error {
	ids := make(map[string]struct{}, len(cfg.Models))
	for _, p := range cfg.Models {
		if err := validateProfile(p); err != nil {
			return err
		}
		if _, dup := ids[p.ID]; dup {
			return fmt.Errorf("%w: duplicate model id %q", ErrInvalidInput, p.ID)
		}
		ids[p.ID] = struct{}{}
	}
	return validateAutoRouter(cfg.AutoRouter, cfg.Models)
}

var allowedEfforts = map[string]bool{
	"minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true,
}

var routerSlotNames = map[string]bool{
	"fast": true, "coding": true, "reasoning": true, "localPrivate": true,
}

func knownProviderSet() map[string]bool {
	set := make(map[string]bool)
	for _, p := range vault.KnownProviders() {
		set[p] = true
	}
	return set
}

func validateProfile(p ModelProfile) error {
	if p.ID == "" || len(p.ID) > 300 || !utf8.ValidString(p.ID) || hasControlChars(p.ID) ||
		strings.ContainsAny(p.ID, " \t") || !strings.Contains(p.ID, "/") {
		return fmt.Errorf("%w: invalid model id %q", ErrInvalidInput, p.ID)
	}
	if p.Label == "" || len(p.Label) > maxLabelLen || !utf8.ValidString(p.Label) || hasControlChars(p.Label) {
		return fmt.Errorf("%w: invalid model label for %q", ErrInvalidInput, p.ID)
	}
	if !knownProviderSet()[p.ProviderAdapter] {
		return fmt.Errorf("%w: unknown providerAdapter %q", ErrInvalidInput, p.ProviderAdapter)
	}
	if p.VaultKeyID != "" {
		if _, err := normalizeID(p.VaultKeyID, "vault key"); err != nil {
			return fmt.Errorf("%w: invalid vaultKeyId for %q", ErrInvalidInput, p.ID)
		}
	}
	if p.ModelSlug == "" || len(p.ModelSlug) > maxModelLen || !utf8.ValidString(p.ModelSlug) ||
		hasControlChars(p.ModelSlug) || strings.ContainsAny(p.ModelSlug, " \t") {
		return fmt.Errorf("%w: invalid modelSlug for %q", ErrInvalidInput, p.ID)
	}
	if p.MaxHardwareContext < 0 || p.MaxHardwareContext > maxModelCtx ||
		p.EffectiveContextSize < 0 || p.EffectiveContextSize > maxModelCtx ||
		(p.MaxHardwareContext > 0 && p.EffectiveContextSize > p.MaxHardwareContext) {
		return fmt.Errorf("%w: invalid context sizes for %q", ErrInvalidInput, p.ID)
	}
	if p.MaxOutputTokens < 0 || p.MaxOutputTokens > 2_000_000 ||
		(p.EffectiveContextSize > 0 && p.MaxOutputTokens > p.EffectiveContextSize) {
		return fmt.Errorf("%w: invalid maxOutputTokens for %q", ErrInvalidInput, p.ID)
	}
	params := p.Parameters
	if params.Temperature != nil && (!validFloat(*params.Temperature) || *params.Temperature < 0 || *params.Temperature > 2) {
		return fmt.Errorf("%w: invalid temperature for %q", ErrInvalidInput, p.ID)
	}
	if params.TopP != nil && (!validFloat(*params.TopP) || *params.TopP < 0 || *params.TopP > 1) {
		return fmt.Errorf("%w: invalid topP for %q", ErrInvalidInput, p.ID)
	}
	if params.TopK != nil && *params.TopK < 0 {
		return fmt.Errorf("%w: invalid topK for %q", ErrInvalidInput, p.ID)
	}
	if len(params.StopSequences) > maxChatStopSequences {
		return fmt.Errorf("%w: too many stop sequences for %q", ErrInvalidInput, p.ID)
	}
	for _, s := range params.StopSequences {
		if s == "" || len(s) > maxChatStopLen || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return fmt.Errorf("%w: invalid stop sequence for %q", ErrInvalidInput, p.ID)
		}
	}
	// Secrets (including custom auth headers) belong in the encrypted vault,
	// never plaintext in models.json.
	if len(params.CustomHeaders) > 0 {
		return fmt.Errorf("%w: customHeaders must stay empty; store headers on the vault key", ErrInvalidInput)
	}
	switch p.Thinking.Mode {
	case "", "off", "effort_level", "token_budget":
	default:
		return fmt.Errorf("%w: invalid thinking mode for %q", ErrInvalidInput, p.ID)
	}
	seenEfforts := map[string]bool{}
	for _, e := range p.Thinking.SupportedEfforts {
		if !allowedEfforts[e] {
			return fmt.Errorf("%w: invalid supported effort %q for %q", ErrInvalidInput, e, p.ID)
		}
		if seenEfforts[e] {
			return fmt.Errorf("%w: duplicate supported effort %q for %q", ErrInvalidInput, e, p.ID)
		}
		seenEfforts[e] = true
	}
	if p.Thinking.DefaultEffort != "" {
		if !allowedEfforts[p.Thinking.DefaultEffort] {
			return fmt.Errorf("%w: invalid defaultEffort for %q", ErrInvalidInput, p.ID)
		}
		if !seenEfforts[p.Thinking.DefaultEffort] {
			return fmt.Errorf("%w: defaultEffort must be in supportedEfforts for %q", ErrInvalidInput, p.ID)
		}
	}
	if p.Thinking.BudgetTokens < 0 || p.Thinking.BudgetTokens > 1_000_000 ||
		(p.Thinking.Mode == "token_budget" && p.Thinking.BudgetTokens <= 0) {
		return fmt.Errorf("%w: invalid thinking budget for %q", ErrInvalidInput, p.ID)
	}
	pr := p.PricingPer1MTokensUSD
	if !validFloat(pr.Input) || pr.Input < 0 || !validFloat(pr.Output) || pr.Output < 0 ||
		!validFloat(pr.CacheRead) || pr.CacheRead < 0 || !validFloat(pr.CacheWrite) || pr.CacheWrite < 0 {
		return fmt.Errorf("%w: invalid pricing for %q", ErrInvalidInput, p.ID)
	}
	return nil
}

func validateAutoRouter(ar AutoRouterConfig, models []ModelProfile) error {
	ids := make(map[string]struct{}, len(models))
	for _, p := range models {
		ids[p.ID] = struct{}{}
	}
	for slot, modelID := range ar.Slots {
		if !routerSlotNames[slot] {
			return fmt.Errorf("%w: unknown auto router slot %q", ErrInvalidInput, slot)
		}
		if modelID == "" {
			continue
		}
		if _, ok := ids[modelID]; !ok {
			return fmt.Errorf("%w: auto router slot %q references unknown model %q", ErrInvalidInput, slot, modelID)
		}
	}
	seen := map[string]bool{}
	for _, slot := range ar.FallbackOrder {
		if !routerSlotNames[slot] {
			return fmt.Errorf("%w: unknown fallback slot %q", ErrInvalidInput, slot)
		}
		if seen[slot] {
			return fmt.Errorf("%w: duplicate fallback slot %q", ErrInvalidInput, slot)
		}
		seen[slot] = true
	}
	return nil
}

func validFloat(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}
