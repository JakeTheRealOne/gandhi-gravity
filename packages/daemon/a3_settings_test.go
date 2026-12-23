package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestAgentEffortAndThinkingBudgetOverrides(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: "one", Provider: "openai"},
		{Text: "two", Provider: "openai"},
		{Text: "three", Provider: "openai"},
	}}
	agent, _, reg, _ := newTestAgent(t, AgentOptions{Chat: fake})
	p := testAgentProfile("openai/think", "openai")
	p.MaxOutputTokens = 4096
	p.Thinking = ThinkingConfig{Mode: "token_budget", BudgetTokens: 1000}
	if _, err := reg.Upsert(p); err != nil {
		t.Fatal(err)
	}
	budget := 500
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "a", Model: "openai/think", ReasoningEffort: "high", ThinkingBudgetTokens: &budget}); err != nil {
		t.Fatal(err)
	}
	if req := fake.requests[0]; req.ReasoningEffort != "high" || req.ThinkingBudgetTokens != 500 {
		t.Fatalf("req effort=%q budget=%d", req.ReasoningEffort, req.ThinkingBudgetTokens)
	}
	// 0 disables thinking and clears effort.
	zero := 0
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "b", Model: "openai/think", ReasoningEffort: "high", ThinkingBudgetTokens: &zero}); err != nil {
		t.Fatal(err)
	}
	if req := fake.requests[1]; req.ReasoningEffort != "" || req.ThinkingBudgetTokens != 0 {
		t.Fatalf("zero override req effort=%q budget=%d", req.ReasoningEffort, req.ThinkingBudgetTokens)
	}
	// Without overrides the profile's token budget is used.
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "c", Model: "openai/think"}); err != nil {
		t.Fatal(err)
	}
	if req := fake.requests[2]; req.ThinkingBudgetTokens != 1000 {
		t.Fatalf("default budget=%d", req.ThinkingBudgetTokens)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "d", Model: "openai/think", ReasoningEffort: "extreme"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad effort err=%v", err)
	}
	tooBig := 4096
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "e", Model: "openai/think", ThinkingBudgetTokens: &tooBig}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("big budget err=%v", err)
	}
	neg := -1
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "f", Model: "openai/think", ThinkingBudgetTokens: &neg}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("neg budget err=%v", err)
	}
}

func TestToolExecutorPlanOnlyBlocksMutatingTools(t *testing.T) {
	ws := t.TempDir()
	eng, _ := newTestPermissionEngine(t, ws)
	ex, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, PlanOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"write_file", "edit_file", "run_command"} {
		res := ex.Execute(context.Background(), ToolCall{ID: "1", Name: name, Arguments: []byte(`{"path":"x.txt","content":"y","command":"echo hi"}`)})
		if !res.IsError || !res.Denied {
			t.Fatalf("%s result = %+v", name, res)
		}
	}
}

func TestExtraWorkspaceRootsPermissionAndTools(t *testing.T) {
	ws := t.TempDir()
	extra := t.TempDir()
	if err := os.MkdirAll(filepath.Join(extra, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extra, "src", "a.txt"), []byte("extra-content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eng, paths := newTestPermissionEngineWithRoots(t, ws, []string{extra})
	writePermFile(t, paths.global, []string{"read_file(src/**)", "command(echo ok)"}, nil, nil)
	d, err := eng.Evaluate(PermissionRequest{Action: "read_file", Target: filepath.Join(extra, "src", "a.txt")})
	if err != nil {
		t.Fatal(err)
	}
	if d.Effect != PermissionAllow {
		t.Fatalf("extra root relative rule decision = %+v", d)
	}
	ex, err := NewToolExecutor(ToolExecutorOptions{
		Workspace: ws, Permissions: eng, ExtraWorkspaceRoots: []string{extra}, Shell: "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	res := ex.Execute(context.Background(), ToolCall{ID: "1", Name: "read_file", Arguments: []byte(`{"path":` + quoteJSON(filepath.Join(extra, "src", "a.txt")) + `}`)})
	if res.IsError || !strings.Contains(res.Output, "extra-content") {
		t.Fatalf("read extra file result = %+v", res)
	}
	// run_command cwd may target the mounted root (unsandboxed).
	cmdRes := ex.Execute(context.Background(), ToolCall{ID: "2", Name: "run_command", Arguments: []byte(`{"command":"echo ok","cwd":` + quoteJSON(extra) + `}`)})
	if cmdRes.IsError || !strings.Contains(cmdRes.Output, "ok") {
		t.Fatalf("command in extra root result = %+v", cmdRes)
	}
}

func newTestPermissionEngineWithRoots(t *testing.T, workspace string, extra []string) (*PermissionEngine, permPaths) {
	t.Helper()
	dir := t.TempDir()
	paths := permPaths{
		admin:   filepath.Join(dir, "admin_settings.json"),
		shared:  filepath.Join(dir, "shared-settings.json"),
		project: filepath.Join(dir, "project-settings.json"),
		global:  filepath.Join(dir, "global-settings.json"),
	}
	eng, err := NewPermissionEngine(workspace, PermissionEngineOptions{
		AdminSettingsPath:   paths.admin,
		SharedSettingsPath:  paths.shared,
		ProjectSettingsPath: paths.project,
		GlobalSettingsPath:  paths.global,
		ExtraWorkspaceRoots: extra,
	})
	if err != nil {
		t.Fatal(err)
	}
	return eng, paths
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestToolExecutorWorkspaceBoundary(t *testing.T) {
	ws := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "o.txt")
	if err := os.WriteFile(outsideFile, []byte("outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eng, _ := newTestPermissionEngine(t, ws)
	approveAll := func(context.Context, PermissionRequest, Decision) (bool, error) { return true, nil }
	ex, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Approver: approveAll})
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"path": outsideFile})
	res := ex.Execute(context.Background(), ToolCall{ID: "1", Name: "read_file", Arguments: args})
	if !res.IsError || !strings.Contains(res.Output, "outside the workspace") {
		t.Fatalf("outside read without flag = %+v", res)
	}
	allowEx, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Approver: approveAll, AllowNonWorkspace: true})
	if err != nil {
		t.Fatal(err)
	}
	res = allowEx.Execute(context.Background(), ToolCall{ID: "2", Name: "read_file", Arguments: args})
	if res.IsError || !strings.Contains(res.Output, "outside") {
		t.Fatalf("outside read with flag = %+v", res)
	}
	// --add-dir mounted root still allowed with flag false.
	extra := t.TempDir()
	extraFile := filepath.Join(extra, "e.txt")
	if err := os.WriteFile(extraFile, []byte("extra\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mountEx, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Approver: approveAll, ExtraWorkspaceRoots: []string{extra}})
	if err != nil {
		t.Fatal(err)
	}
	eargs, _ := json.Marshal(map[string]any{"path": extraFile})
	if res := mountEx.Execute(context.Background(), ToolCall{ID: "3", Name: "read_file", Arguments: eargs}); res.IsError {
		t.Fatalf("extra root read = %+v", res)
	}
}
