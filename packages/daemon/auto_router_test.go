package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestAutoRouterClassifiesPromptSlots(t *testing.T) {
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
			"fast":         "openai/fast",
			"coding":       "openai/coding",
			"reasoning":    "openai/reasoning",
			"localPrivate": "ollama/local",
		},
		FallbackOrder: []string{"fast", "coding", "reasoning", "localPrivate"},
	}); err != nil {
		t.Fatal(err)
	}
	agent, _, _, _ := newTestAgent(t, AgentOptions{
		Models: reg,
		Chat:   &fakeChat{responses: []vault.ChatResponse{{Text: "ok", Provider: "openai"}}},
	})

	cases := []struct {
		name    string
		prompt  string
		offline bool
		want    string
	}{
		{"reasoning why", "Why does this goroutine deadlock?", false, "openai/reasoning"},
		{"reasoning architecture", "Review the architecture and design for the new sync layer", false, "openai/reasoning"},
		{"reasoning stack trace", "The panic shows a stack trace in the worker pool, find the root cause", false, "openai/reasoning"},
		{"coding path", "Fix the bug in internal/server/handler.go", false, "openai/coding"},
		{"coding fence", "Update this snippet:\n```go\nfunc main() {}\n```", false, "openai/coding"},
		{"coding keyword", "Please refactor the parser and add a unit test", false, "openai/coding"},
		{"fast short", "Say hi", false, "openai/fast"},
		{"fast greeting long", "hello could you please keep this answer brief", false, "openai/fast"},
		{"offline prefers local", "Why does this goroutine deadlock?", true, "ollama/local"},
		{"offline local overrides short", "hi", true, "ollama/local"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, auto, err := agent.resolveModel("auto", tc.prompt, tc.offline)
			if err != nil {
				t.Fatalf("resolveModel: %v", err)
			}
			if !auto || p.ID != tc.want {
				t.Fatalf("profile = %q auto=%v, want %q", p.ID, auto, tc.want)
			}
		})
	}
}

func TestAutoRouterOfflineAndFallback(t *testing.T) {
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	for _, p := range []ModelProfile{
		testAgentProfile("openai/cloud", "openai"),
		testAgentProfile("lmstudio/local", "lmstudio"),
	} {
		if _, err := reg.Upsert(p); err != nil {
			t.Fatal(err)
		}
	}
	agent, _, _, _ := newTestAgent(t, AgentOptions{
		Models: reg,
		Chat:   &fakeChat{responses: []vault.ChatResponse{{Text: "ok", Provider: "openai"}}},
	})

	// Offline with no localPrivate slot but another local slot configured.
	if _, err := reg.UpdateAutoRouter(AutoRouterConfig{
		Enabled: true,
		Slots:   map[string]string{"fast": "openai/cloud", "coding": "lmstudio/local"},
	}); err != nil {
		t.Fatal(err)
	}
	p, _, err := agent.resolveModel("auto", "Why?", true)
	if err != nil {
		t.Fatalf("offline fallback resolve: %v", err)
	}
	if p.ID != "lmstudio/local" {
		t.Fatalf("offline profile = %q, want lmstudio/local", p.ID)
	}

	// Empty chosen slot falls through to legacy fallback order.
	if _, err := reg.UpdateAutoRouter(AutoRouterConfig{
		Enabled:       true,
		Slots:         map[string]string{"coding": "openai/cloud"},
		FallbackOrder: []string{"coding"},
	}); err != nil {
		t.Fatal(err)
	}
	p, auto, err := agent.resolveModel("auto", "Why does this deadlock?", false)
	if err != nil {
		t.Fatalf("empty slot resolve: %v", err)
	}
	if !auto || p.ID != "openai/cloud" {
		t.Fatalf("empty slot profile = %q auto=%v, want openai/cloud", p.ID, auto)
	}

	// No local slot at all: offline selection falls back to the cloud profile
	// and RunTurn still rejects it before creating a conversation.
	if _, err := reg.UpdateAutoRouter(AutoRouterConfig{
		Enabled: true,
		Slots:   map[string]string{"fast": "openai/cloud"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Offline: true}); !errors.Is(err, ErrOfflineBlocked) {
		t.Fatalf("offline all-cloud err = %v, want ErrOfflineBlocked", err)
	}
}
