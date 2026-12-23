package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCLISettingsDefaultsAndParse(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "settings.json")
	f, err := OpenCLISettings(CLISettingsOptions{Path: missing})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Load()
	if err != nil {
		t.Fatalf("missing settings: %v", err)
	}
	if s.CompactionMode != "auto" || s.CompactionThresholdPct != 85 || s.MaxRuleBytes != 64<<10 || s.ContextCeiling != 0 || s.CompactionModel != "" {
		t.Fatalf("defaults = %+v", s)
	}

	// Sparse file with unrelated keys (trustedWorkspaces etc.) is accepted.
	path := filepath.Join(dir, "real.json")
	raw := `{"$schema":"x","trustedWorkspaces":["/a"],"contextCeiling":32768,"compactionMode":"ask","compactionThresholdPct":60,"compactionModel":"openai/fast","maxRuleBytes":2048}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _ = OpenCLISettings(CLISettingsOptions{Path: path})
	s, err = f.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.ContextCeiling != 32768 || s.CompactionMode != "ask" || s.CompactionThresholdPct != 60 ||
		s.CompactionModel != "openai/fast" || s.MaxRuleBytes != 2048 {
		t.Fatalf("loaded = %+v", s)
	}
	c := s.Compaction()
	if c.Mode != "ask" || c.ThresholdPct != 60 || c.Model != "openai/fast" || c.MaxRuleBytes != 2048 || c.ContextCeiling != 32768 {
		t.Fatalf("compaction = %+v", c)
	}
}

func TestCLISettingsValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"malformed", `{"compactionMode":`},
		{"wrong type", `{"compactionThresholdPct":"85"}`},
		{"bad mode", `{"compactionMode":"sometimes"}`},
		{"threshold low", `{"compactionThresholdPct":49}`},
		{"threshold high", `{"compactionThresholdPct":96}`},
		{"negative ceiling", `{"contextCeiling":-1}`},
		{"ceiling too large", `{"contextCeiling":10000001}`},
		{"negative rule bytes", `{"maxRuleBytes":-5}`},
		{"rule bytes too large", `{"maxRuleBytes":16777217}`},
		{"bad model id", `{"compactionModel":"bad model"}`},
	}
	dir := t.TempDir()
	for _, tc := range cases {
		path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
		if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		f, _ := OpenCLISettings(CLISettingsOptions{Path: path})
		if _, err := f.Load(); err == nil {
			t.Errorf("%s: expected error", tc.name)
		} else if errors.Is(err, ErrInvalidInput) == false && !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: unexpected error kind: %v", tc.name, err)
		}
	}
}

func TestCompactionConfigNormalize(t *testing.T) {
	c, err := (CompactionConfig{}).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if c != DefaultCompactionConfig() {
		t.Fatalf("zero config = %+v", c)
	}
	if _, err := (CompactionConfig{Mode: "bogus"}).Normalize(); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bogus mode err = %v", err)
	}
	if _, err := (CompactionConfig{ThresholdPct: 10}).Normalize(); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("threshold err = %v", err)
	}
}

func TestParseAutoCompact(t *testing.T) {
	ok := []struct {
		in        string
		mode      string
		threshold int
	}{
		{"85%", "auto", 85},
		{"50%", "auto", 50},
		{"95%", "auto", 95},
		{"ask", "ask", 85},
		{"OFF", "off", 85},
		{" ask ", "ask", 85},
	}
	for _, tc := range ok {
		mode, pct, err := ParseAutoCompact(tc.in)
		if err != nil || mode != tc.mode || pct != tc.threshold {
			t.Errorf("%q -> %q,%d,%v", tc.in, mode, pct, err)
		}
	}
	for _, bad := range []string{"", "49%", "96%", "85", "auto", "off!", "abc%"} {
		if _, _, err := ParseAutoCompact(bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q: expected invalid input error, got %v", bad, err)
		}
	}
}

func TestSpendCapsSettingsParseAndValidate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"spendCaps":{"perTurnUsd":1.5,"perSessionUsd":5,"dailyUsd":20.25},"trustedWorkspaces":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _ := OpenCLISettings(CLISettingsOptions{Path: path})
	s, err := f.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.SpendCaps.PerTurnUSD != 1.5 || s.SpendCaps.PerSessionUSD != 5 || s.SpendCaps.DailyUSD != 20.25 {
		t.Fatalf("spendCaps = %+v", s.SpendCaps)
	}
	// Missing spendCaps stays off (all zero).
	missing, _ := OpenCLISettings(CLISettingsOptions{Path: filepath.Join(dir, "none.json")})
	ms, err := missing.Load()
	if err != nil {
		t.Fatal(err)
	}
	if ms.SpendCaps != (SpendCaps{}) {
		t.Fatalf("default spendCaps = %+v", ms.SpendCaps)
	}
	cases := []struct {
		name string
		raw  string
		want error
	}{
		{"wrong type", `{"spendCaps":{"perTurnUsd":"1"}}`, ErrCorrupt},
		{"negative turn", `{"spendCaps":{"perTurnUsd":-1}}`, ErrInvalidInput},
		{"negative session", `{"spendCaps":{"perSessionUsd":-0.01}}`, ErrInvalidInput},
		{"daily too large", `{"spendCaps":{"dailyUsd":1000001}}`, ErrInvalidInput},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
		if err := os.WriteFile(p, []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		f, _ := OpenCLISettings(CLISettingsOptions{Path: p})
		if _, err := f.Load(); !errors.Is(err, tc.want) {
			t.Errorf("%s: err=%v want %v", tc.name, err, tc.want)
		}
	}
}

func TestLoadPinnedGlobalRules(t *testing.T) {
	dir := t.TempDir()
	rules, err := loadPinnedGlobalRules(dir, 1024)
	if err != nil || rules != "" {
		t.Fatalf("empty dir: %q %v", rules, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("alpha rule\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "GANDHI.md"), []byte("beta rule\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rules, err = loadPinnedGlobalRules(dir, 1024)
	if err != nil || rules != "alpha rule\n\nbeta rule" {
		t.Fatalf("rules = %q err=%v", rules, err)
	}
	// Truncation respects the byte budget and stays valid UTF-8.
	long := strings.Repeat("é", 200)
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "GANDHI.md")); err != nil {
		t.Fatal(err)
	}
	truncated, err := loadPinnedGlobalRules(dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(truncated) > 100 || !strings.Contains(truncated, "[global rules truncated") {
		t.Fatalf("truncated len=%d %q", len(truncated), truncated)
	}
	if !utf8.ValidString(truncated) {
		t.Fatal("truncated rules are not valid UTF-8")
	}
}

func TestCLISettingsExtendedKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	raw := `{"agentMode":"plan","toolPermission":"proceed-in-sandbox","artifactReviewPolicy":"ask","enableTerminalSandbox":true,"allowNonWorkspaceAccess":true,"shell":"pwsh","offlineMode":true,"model":"openai/fast","localMaxConcurrency":3,"orchestrator":{"planner":"openai/big","executor":"ollama/small"},"checkpoints":{"enabled":false,"maxCount":50,"retentionDays":7},"agentBlame":{"enabled":true,"gitNotes":true},"sandboxProxy":"http://127.0.0.1:8080"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _ := OpenCLISettings(CLISettingsOptions{Path: path})
	s, err := f.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.AgentMode != "plan" || s.ToolPermission != "proceed-in-sandbox" || !s.EnableTerminalSandbox ||
		!s.AllowNonWorkspace || s.Shell != "pwsh" || !s.OfflineMode || s.Model != "openai/fast" ||
		s.LocalMaxConcurrency != 3 || s.Orchestrator.Planner != "openai/big" || s.Orchestrator.Executor != "ollama/small" ||
		s.Checkpoints.CheckpointEnabled() || s.Checkpoints.MaxCount != 50 || s.Checkpoints.RetentionDays != 7 ||
		!s.AgentBlame.GitNotes || s.SandboxProxy != "http://127.0.0.1:8080" {
		t.Fatalf("loaded = %+v", s)
	}
	// Defaults: checkpoints/blame enabled when key absent.
	missing, _ := OpenCLISettings(CLISettingsOptions{Path: filepath.Join(dir, "missing.json")})
	ms, err := missing.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !ms.Checkpoints.CheckpointEnabled() || !(ms.AgentBlame.Enabled == nil || *ms.AgentBlame.Enabled) {
		t.Fatalf("defaults = %+v", ms)
	}
	cases := []struct{ name, raw string }{
		{"bad agentMode", `{"agentMode":"turbo"}`},
		{"bad toolPermission", `{"toolPermission":"yolo"}`},
		{"bad shell type", `{"shell":123}`},
		{"shell control", `{"shell":"pwsh\n"}`},
		{"model whitespace", `{"model":"bad model"}`},
		{"concurrency high", `{"localMaxConcurrency":33}`},
		{"concurrency low", `{"localMaxConcurrency":-1}`},
		{"checkpoint max", `{"checkpoints":{"maxCount":10001}}`},
		{"retention max", `{"checkpoints":{"retentionDays":3651}}`},
		{"planner whitespace", `{"orchestrator":{"planner":"a b"}}`},
		{"bad altScreenMode", `{"altScreenMode":"sometimes"}`},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".json")
		if err := os.WriteFile(p, []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		f, _ := OpenCLISettings(CLISettingsOptions{Path: p})
		if _, err := f.Load(); !errors.Is(err, ErrInvalidInput) && !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: err=%v", tc.name, err)
		}
	}
}

func TestPermissionEngineReadsCLISettingsGlobalPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cliDir := filepath.Join(home, ".gandhi-gravity", "cli")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliDir, "settings.json"), []byte(`{"permissions":{"allow":["command(echo hi)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Legacy config/settings.json is no longer the global rule source.
	cfgDir := filepath.Join(home, ".gandhi-gravity", "config")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(`{"permissions":{"deny":["command(echo hi)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	eng, err := NewPermissionEngine(t.TempDir(), PermissionEngineOptions{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := eng.Evaluate(PermissionRequest{Action: "command", Target: "echo hi"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Effect != PermissionAllow || d.Scope != "global" {
		t.Fatalf("decision = %+v", d)
	}
}
