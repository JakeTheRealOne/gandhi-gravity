package daemon

import (
	"path/filepath"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestAutoRouterClassifiesTurnContext(t *testing.T) {
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	for _, p := range []ModelProfile{
		testAgentProfile("openai/fast", "openai"),
		testAgentProfile("openai/coding", "openai"),
		testAgentProfile("openai/reasoning", "openai"),
		testAgentProfile("ollama/local", "ollama"),
	} {
		if _, err := reg.Upsert(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := reg.UpdateAutoRouter(AutoRouterConfig{
		Enabled: true,
		Slots: map[string]string{
			"fast": "openai/fast", "coding": "openai/coding",
			"reasoning": "openai/reasoning", "localPrivate": "ollama/local",
		},
	}); err != nil {
		t.Fatal(err)
	}
	agent, _, _, _ := newTestAgent(t, AgentOptions{
		Models: reg,
		Chat:   &fakeChat{responses: []vault.ChatResponse{{Text: "ok", Provider: "openai"}}},
	})
	cases := []struct {
		name   string
		prompt string
		ctx    AutoRouteContext
		want   string
	}{
		{"slash review", "/review --fix", AutoRouteContext{}, "openai/reasoning"},
		{"slash security review", "/security-review", AutoRouteContext{}, "openai/reasoning"},
		{"slash utility", "/help", AutoRouteContext{}, "openai/fast"},
		{"slash diff", "/diff", AutoRouteContext{}, "openai/coding"},
		{"diff presence", "Explain this change", AutoRouteContext{HasDiff: true}, "openai/coding"},
		{"stack trace presence", "what happened here", AutoRouteContext{HasStackTrace: true}, "openai/reasoning"},
		{"tool history", "Continue", AutoRouteContext{HasToolHistory: true}, "openai/coding"},
		{"long context tokens", "Explain the tradeoffs involved in this migration", AutoRouteContext{EstimatedTokens: autoLongContextTokens + 1}, "openai/reasoning"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, auto, err := agent.resolveModelWithContext("auto", tc.prompt, false, tc.ctx)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if !auto || p.ID != tc.want {
				t.Fatalf("profile=%q auto=%v want %q", p.ID, auto, tc.want)
			}
		})
	}
}

func TestBuildAutoRouteContext(t *testing.T) {
	history := []TranscriptEntry{
		{Index: 0, Role: "user", Text: "run tests"},
		{Index: 1, Role: "tool", Text: `{"stdout":"diff --git a/x.go b/x.go"}`},
		{Index: 2, Role: "assistant", Text: "panic: nil pointer"},
	}
	ctx := buildAutoRouteContext("/security-review --stack", history)
	if ctx.SlashCommand != "security-review" {
		t.Fatalf("slash = %q", ctx.SlashCommand)
	}
	if !ctx.HasToolHistory || !ctx.HasDiff || !ctx.HasStackTrace {
		t.Fatalf("signals = %+v", ctx)
	}
	if ctx.EstimatedTokens < EstimateTokens("/security-review --stack")+3*4 {
		t.Fatalf("tokens = %d", ctx.EstimatedTokens)
	}
	// A slash-like token that is not a command prefix is not treated as a command.
	if c := buildAutoRouteContext("  /", nil); c.SlashCommand != "" {
		t.Fatalf("slash = %q", c.SlashCommand)
	}
}

func TestAutoRouterDelegatesToOpenRouterAutoProfile(t *testing.T) {
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	p := testAgentProfile("openrouter/auto", "openrouter")
	p.ModelSlug = "openrouter/auto"
	if _, err := reg.Upsert(p); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.UpdateAutoRouter(AutoRouterConfig{
		Enabled: true,
		Slots:   map[string]string{"coding": "openrouter/auto"},
	}); err != nil {
		t.Fatal(err)
	}
	agent, _, _, _ := newTestAgent(t, AgentOptions{
		Models: reg,
		Chat:   &fakeChat{responses: []vault.ChatResponse{{Text: "ok", Provider: "openrouter"}}},
	})
	picked, auto, err := agent.resolveModelWithContext("auto", "Fix the bug in handler.go", false, AutoRouteContext{})
	if err != nil {
		t.Fatal(err)
	}
	if !auto || picked.ID != "openrouter/auto" || picked.ModelSlug != "openrouter/auto" {
		t.Fatalf("picked=%+v auto=%v", picked, auto)
	}
}
