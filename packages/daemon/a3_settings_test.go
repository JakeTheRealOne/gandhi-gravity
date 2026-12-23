package daemon

import (
	"context"
	"errors"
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
