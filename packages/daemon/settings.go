package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Compaction defaults and bounds (PRD-MOD-003, FSD §5.2).
const (
	DefaultCompactionMode         = "auto"
	DefaultCompactionThresholdPct = 85
	MinCompactionThresholdPct     = 50
	MaxCompactionThresholdPct     = 95
	DefaultMaxRuleBytes           = 64 << 10
	MaxRuleBytesCap               = 16 << 20
	maxContextCeiling             = 10_000_000
)

// CompactionConfig is the user's context size & compaction policy. Zero
// values normalize to the documented defaults (auto at 85%, 64 KiB rules).
type CompactionConfig struct {
	ContextCeiling int64  `json:"contextCeiling"`
	Mode           string `json:"compactionMode"`
	ThresholdPct   int    `json:"compactionThresholdPct"`
	Model          string `json:"compactionModel"`
	MaxRuleBytes   int    `json:"maxRuleBytes"`
}

// DefaultCompactionConfig returns the documented defaults: auto compaction at
// 85%, no explicit ceiling (use the model profile), no dedicated model, 64 KiB
// pinned-rules budget.
func DefaultCompactionConfig() CompactionConfig {
	return CompactionConfig{
		Mode:         DefaultCompactionMode,
		ThresholdPct: DefaultCompactionThresholdPct,
		MaxRuleBytes: DefaultMaxRuleBytes,
	}
}

// Normalize fills zero values with defaults and validates ranges.
func (c CompactionConfig) Normalize() (CompactionConfig, error) {
	if c.Mode == "" {
		c.Mode = DefaultCompactionMode
	}
	if c.ThresholdPct == 0 {
		c.ThresholdPct = DefaultCompactionThresholdPct
	}
	if c.MaxRuleBytes == 0 {
		c.MaxRuleBytes = DefaultMaxRuleBytes
	}
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	c.Model = strings.TrimSpace(c.Model)
	if err := validateCompactionConfig(c); err != nil {
		return CompactionConfig{}, err
	}
	return c, nil
}

func validateCompactionConfig(c CompactionConfig) error {
	switch c.Mode {
	case "auto", "ask", "off":
	default:
		return fmt.Errorf("%w: compactionMode must be auto, ask, or off", ErrInvalidInput)
	}
	if c.ThresholdPct < MinCompactionThresholdPct || c.ThresholdPct > MaxCompactionThresholdPct {
		return fmt.Errorf("%w: compactionThresholdPct must be %d-%d", ErrInvalidInput, MinCompactionThresholdPct, MaxCompactionThresholdPct)
	}
	if c.ContextCeiling < 0 || c.ContextCeiling > maxContextCeiling {
		return fmt.Errorf("%w: contextCeiling must be 0-%d", ErrInvalidInput, maxContextCeiling)
	}
	if c.MaxRuleBytes < 1 || c.MaxRuleBytes > MaxRuleBytesCap {
		return fmt.Errorf("%w: maxRuleBytes must be 1-%d", ErrInvalidInput, MaxRuleBytesCap)
	}
	if c.Model != "" {
		if len(c.Model) > 200 || hasControlChars(c.Model) || strings.ContainsAny(c.Model, " \t\r\n") {
			return fmt.Errorf("%w: invalid compactionModel", ErrInvalidInput)
		}
	}
	return nil
}

// ParseAutoCompact parses a CLI/env compaction policy value: "<50-95>%",
// "ask", or "off".
func ParseAutoCompact(raw string) (mode string, thresholdPct int, err error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "ask", "off":
		return v, DefaultCompactionThresholdPct, nil
	}
	if strings.HasSuffix(v, "%") {
		n, convErr := strconv.Atoi(strings.TrimSuffix(v, "%"))
		if convErr == nil && n >= MinCompactionThresholdPct && n <= MaxCompactionThresholdPct {
			return "auto", n, nil
		}
	}
	return "", 0, fmt.Errorf("%w: auto-compact must be <50-95>%%, ask, or off", ErrInvalidInput)
}

// SpendCaps are the optional USD spend circuit breakers (PRD-OSS-005,
// FSD §5.2). Zero disables a cap; all caps are off by default.
type SpendCaps struct {
	PerTurnUSD    float64 `json:"perTurnUsd,omitempty"`
	PerSessionUSD float64 `json:"perSessionUsd,omitempty"`
	DailyUSD      float64 `json:"dailyUsd,omitempty"`
}

// SpendWarningPct is the percentage of an active cap at which a soft warning
// is emitted before the hard pause (PRD-OSS-005).
const SpendWarningPct = 80

const maxSpendCapUSD = 1_000_000

// Validate checks the caps are finite and within [0, maxSpendCapUSD].
func (c SpendCaps) Validate() error {
	for _, v := range []struct {
		name string
		val  float64
	}{{"perTurnUsd", c.PerTurnUSD}, {"perSessionUsd", c.PerSessionUSD}, {"dailyUsd", c.DailyUSD}} {
		if math.IsNaN(v.val) || math.IsInf(v.val, 0) || v.val < 0 || v.val > maxSpendCapUSD {
			return fmt.Errorf("%w: spendCaps.%s must be 0-%d USD", ErrInvalidInput, v.name, maxSpendCapUSD)
		}
	}
	return nil
}

// OrchestratorSettings mirrors settings.json `orchestrator` (PRD-MOD-005; not
// executed yet, validated so the key is safely accepted).
type OrchestratorSettings struct {
	Planner  string `json:"planner,omitempty"`
	Executor string `json:"executor,omitempty"`
}

// CheckpointsSettings mirrors settings.json `checkpoints` (FSD §5.2).
type CheckpointsSettings struct {
	Enabled       *bool `json:"enabled,omitempty"`
	MaxCount      int   `json:"maxCount,omitempty"`
	RetentionDays int   `json:"retentionDays,omitempty"`
}

// CheckpointEnabled defaults to true when the key is absent.
func (c CheckpointsSettings) CheckpointEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// AgentBlameSettings mirrors settings.json `agentBlame` (FSD §5.2; backend not started).
type AgentBlameSettings struct {
	Enabled  *bool `json:"enabled,omitempty"`
	GitNotes bool  `json:"gitNotes,omitempty"`
}

// BlameEnabled defaults to true when the key is absent (FSD §5.1).
func (a AgentBlameSettings) BlameEnabled() bool {
	return a.Enabled == nil || *a.Enabled
}

// CLISettings holds the subset of ~/.gandhi-gravity/cli/settings.json the CLI
// consumes. Other keys are ignored when reading so the shared sparse settings
// file can hold unrelated fields (trustedWorkspaces, permissions, TUI keys).
type CLISettings struct {
	ContextCeiling         int64                `json:"contextCeiling,omitempty"`
	CompactionMode         string               `json:"compactionMode,omitempty"`
	CompactionThresholdPct int                  `json:"compactionThresholdPct,omitempty"`
	CompactionModel        string               `json:"compactionModel,omitempty"`
	MaxRuleBytes           int                  `json:"maxRuleBytes,omitempty"`
	SpendCaps              SpendCaps            `json:"spendCaps,omitempty"`
	AgentMode              string               `json:"agentMode,omitempty"`
	ToolPermission         string               `json:"toolPermission,omitempty"`
	ArtifactReviewPolicy   string               `json:"artifactReviewPolicy,omitempty"`
	EnableTerminalSandbox  bool                 `json:"enableTerminalSandbox,omitempty"`
	AllowNonWorkspace      bool                 `json:"allowNonWorkspaceAccess,omitempty"`
	Shell                  string               `json:"shell,omitempty"`
	OfflineMode            bool                 `json:"offlineMode,omitempty"`
	Model                  string               `json:"model,omitempty"`
	LocalMaxConcurrency    int                  `json:"localMaxConcurrency,omitempty"`
	Orchestrator           OrchestratorSettings `json:"orchestrator,omitempty"`
	Checkpoints            CheckpointsSettings  `json:"checkpoints,omitempty"`
	AgentBlame             AgentBlameSettings   `json:"agentBlame,omitempty"`
	SandboxProxy           string               `json:"sandboxProxy,omitempty"`
	AltScreenMode          string               `json:"altScreenMode,omitempty"`
}

// Validate checks settings values that are consumed (or reserved) by the CLI.
func (s CLISettings) Validate() error {
	if err := s.SpendCaps.Validate(); err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(s.AgentMode)) {
	case "", "default", "accept-edits", "auto", "plan":
	default:
		return fmt.Errorf("%w: agentMode must be default, accept-edits, auto, or plan", ErrInvalidInput)
	}
	switch strings.ToLower(strings.TrimSpace(s.ToolPermission)) {
	case "", "request-review", "proceed-in-sandbox", "always-proceed", "strict":
	default:
		return fmt.Errorf("%w: toolPermission must be request-review, proceed-in-sandbox, always-proceed, or strict", ErrInvalidInput)
	}
	for _, f := range []struct {
		name string
		val  string
		lim  int
	}{
		{"shell", s.Shell, 512}, {"model", s.Model, 200}, {"artifactReviewPolicy", s.ArtifactReviewPolicy, 100},
		{"sandboxProxy", s.SandboxProxy, 2048}, {"orchestrator.planner", s.Orchestrator.Planner, 200},
		{"orchestrator.executor", s.Orchestrator.Executor, 200},
	} {
		if len(f.val) > f.lim || hasControlChars(f.val) {
			return fmt.Errorf("%w: invalid %s", ErrInvalidInput, f.name)
		}
	}
	if s.Model != "" && strings.ContainsAny(s.Model, " \t\r\n") {
		return fmt.Errorf("%w: invalid model", ErrInvalidInput)
	}
	for _, v := range []string{s.Orchestrator.Planner, s.Orchestrator.Executor} {
		if v != "" && strings.ContainsAny(v, " \t\r\n") {
			return fmt.Errorf("%w: invalid orchestrator model", ErrInvalidInput)
		}
	}
	if s.LocalMaxConcurrency < 0 || s.LocalMaxConcurrency > 32 {
		return fmt.Errorf("%w: localMaxConcurrency must be 0-32", ErrInvalidInput)
	}
	if s.Checkpoints.MaxCount < 0 || s.Checkpoints.MaxCount > 10000 {
		return fmt.Errorf("%w: checkpoints.maxCount must be 0-10000", ErrInvalidInput)
	}
	if s.Checkpoints.RetentionDays < 0 || s.Checkpoints.RetentionDays > 3650 {
		return fmt.Errorf("%w: checkpoints.retentionDays must be 0-3650", ErrInvalidInput)
	}
	switch strings.ToLower(strings.TrimSpace(s.AltScreenMode)) {
	case "", "auto", "always", "never", "on", "off":
	default:
		return fmt.Errorf("%w: altScreenMode must be auto, always, never, on, or off", ErrInvalidInput)
	}
	return nil
}

func (s CLISettings) Compaction() CompactionConfig {
	return CompactionConfig{
		ContextCeiling: s.ContextCeiling,
		Mode:           s.CompactionMode,
		ThresholdPct:   s.CompactionThresholdPct,
		Model:          s.CompactionModel,
		MaxRuleBytes:   s.MaxRuleBytes,
	}
}

// CLISettingsFile reads (never writes) the CLI settings file.
type CLISettingsFile struct {
	path string
}

type CLISettingsOptions struct {
	Path string // default ~/.gandhi-gravity/cli/settings.json
}

func OpenCLISettings(opts CLISettingsOptions) (*CLISettingsFile, error) {
	path := strings.TrimSpace(opts.Path)
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("daemon: resolve home directory: %w", err)
		}
		path = filepath.Join(home, ".gandhi-gravity", "cli", "settings.json")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("daemon: resolve settings path: %w", err)
	}
	return &CLISettingsFile{path: abs}, nil
}

func (f *CLISettingsFile) Path() string { return f.path }

// Load returns validated compaction settings. A missing file yields defaults;
// malformed JSON or invalid values return an error.
func (f *CLISettingsFile) Load() (CLISettings, error) {
	s := CLISettings{
		CompactionMode:         DefaultCompactionMode,
		CompactionThresholdPct: DefaultCompactionThresholdPct,
		MaxRuleBytes:           DefaultMaxRuleBytes,
	}
	raw, err := os.ReadFile(f.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return CLISettings{}, fmt.Errorf("daemon: read settings: %w", err)
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return CLISettings{}, fmt.Errorf("%w: settings.json: %v", ErrCorrupt, err)
	}
	cfg, err := s.Compaction().Normalize()
	if err != nil {
		return CLISettings{}, err
	}
	s.ContextCeiling = cfg.ContextCeiling
	s.CompactionMode = cfg.Mode
	s.CompactionThresholdPct = cfg.ThresholdPct
	s.CompactionModel = cfg.Model
	s.MaxRuleBytes = cfg.MaxRuleBytes
	if err := s.Validate(); err != nil {
		return CLISettings{}, err
	}
	return s, nil
}

// loadPinnedGlobalRules reads ~/.gandhi-gravity/config/AGENTS.md and
// GANDHI.md, concatenated in that order and capped to maxBytes on a rune
// boundary. truncate reports whether the budget was exceeded.
func loadPinnedGlobalRules(dir string, maxBytes int) (string, error) {
	if strings.TrimSpace(dir) == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("daemon: resolve home directory: %w", err)
		}
		dir = filepath.Join(home, ".gandhi-gravity", "config")
	}
	var parts []string
	for _, name := range []string{"AGENTS.md", "GANDHI.md"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return "", fmt.Errorf("daemon: read global rules %s: %w", name, err)
		}
		if text := strings.TrimSpace(string(raw)); text != "" {
			parts = append(parts, text)
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	rules := strings.Join(parts, "\n\n")
	return truncateRules(rules, maxBytes), nil
}

func truncateRules(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const marker = "\n[global rules truncated at maxRuleBytes]"
	if maxBytes <= len(marker) {
		return s[:maxBytes]
	}
	cut := maxBytes - len(marker)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + marker
}
