package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestMergedCommandEnvOverlay(t *testing.T) {
	ex, err := NewToolExecutor(ToolExecutorOptions{
		Workspace: t.TempDir(),
		Permissions: func() *PermissionEngine {
			eng, _ := newTestPermissionEngine(t, t.TempDir())
			return eng
		}(),
		ChildEnv: map[string]string{"GG_LS_ADDRESS": "127.0.0.1:9", "GG_PROJECT_ID": "static"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithToolEnv(context.Background(), map[string]string{"GG_PROJECT_ID": "turn", "GG_CONVERSATION_ID": "conv-1"})
	env := ex.mergedCommandEnv(ctx)
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, want := range []string{"\nGG_LS_ADDRESS=127.0.0.1:9\n", "\nGG_PROJECT_ID=turn\n", "\nGG_CONVERSATION_ID=conv-1\n"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("env missing %q", want)
		}
	}
	if strings.Contains(joined, "\nGG_PROJECT_ID=static\n") {
		t.Fatalf("static value not overridden")
	}
}

func TestRunCommandInjectsPerTurnAndServerEnv(t *testing.T) {
	ws := t.TempDir()
	command := `printf '%s|%s|%s' "$GG_CONVERSATION_ID" "$GG_PROJECT_ID" "$GG_LS_ADDRESS"`
	if runtime.GOOS == "windows" {
		command = `Write-Output "$env:GG_CONVERSATION_ID|$env:GG_PROJECT_ID|$env:GG_LS_ADDRESS"`
	}
	args, _ := json.Marshal(map[string]string{"command": command})
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: "", Provider: "openai", ToolCalls: []vault.ToolCall{{ID: "c1", Name: "run_command", Arguments: args}}},
		{Text: "done", Provider: "openai"},
	}}
	agent, store, _, _ := newTestAgent(t, AgentOptions{Chat: fake})
	eng, paths := newTestPermissionEngine(t, ws)
	writePermFile(t, paths.global, []string{"command(*)"}, nil, nil)
	approveAll := func(context.Context, PermissionRequest, Decision) (bool, error) { return true, nil }
	ex, err := NewToolExecutor(ToolExecutorOptions{
		Workspace: ws, Permissions: eng, Shell: "auto", Approver: approveAll,
		ChildEnv: map[string]string{"GG_LS_ADDRESS": "127.0.0.1:9999"},
	})
	if err != nil {
		t.Fatal(err)
	}
	agent.tools = ex
	proj, err := store.CreateProject(CreateProjectInput{Name: "envproj"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := agent.RunTurn(context.Background(), TurnInput{ProjectID: proj.ID, Prompt: "probe env", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("requests=%d", len(fake.requests))
	}
	last := fake.requests[1].Messages[len(fake.requests[1].Messages)-1].Content
	want := res.ConversationID + "|" + proj.ID + "|127.0.0.1:9999"
	if !strings.Contains(last, want) {
		t.Fatalf("tool result missing injected env %q: %s", want, last[:min(len(last), 400)])
	}
}

func TestSandboxedRunCommandReceivesInjectedEnv(t *testing.T) {
	ws := t.TempDir()
	sb, err := NewSandbox(SandboxOptions{Workspace: ws, HomeDir: t.TempDir()})
	if errors.Is(err, ErrSandboxUnavailable) {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Close()
	eng, _ := newTestPermissionEngine(t, ws)
	approveAll := func(context.Context, PermissionRequest, Decision) (bool, error) { return true, nil }
	shellName, command := "sh", `echo $GG_LS_ADDRESS`
	if runtime.GOOS == "windows" {
		shellName, command = "cmd", `echo %GG_LS_ADDRESS%`
	}
	ex, err := NewToolExecutor(ToolExecutorOptions{
		Workspace: ws, Permissions: eng, Shell: shellName, Sandbox: sb, Approver: approveAll,
		ChildEnv: map[string]string{"GG_LS_ADDRESS": "127.0.0.1:7777"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithToolEnv(context.Background(), map[string]string{"GG_CONVERSATION_ID": "conv-sb", "GG_PROJECT_ID": "proj-sb"})
	args, _ := json.Marshal(map[string]string{"command": command})
	res := ex.Execute(ctx, ToolCall{ID: "1", Name: "run_command", Arguments: args})
	if res.IsError {
		t.Fatalf("sandboxed run_command error: %s", res.Output)
	}
	if !strings.Contains(res.Output, "127.0.0.1:7777") {
		t.Fatalf("sandboxed output missing env: %s", res.Output)
	}
}
