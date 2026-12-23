package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

// spendTestProfile prices 1M input tokens at $1000, so 1000 input tokens cost $1.
func spendTestProfile() ModelProfile {
	p := testAgentProfile("openai/test-model", "openai")
	p.PricingPer1MTokensUSD = PricingPer1M{Input: 1000}
	return p
}

func TestNewAgentRejectsInvalidSpendCaps(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	_, err := NewAgent(AgentOptions{
		Store:     store,
		Models:    reg,
		Chat:      &fakeChat{},
		SpendCaps: SpendCaps{PerTurnUSD: -1},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("err=%v", err)
	}
}

func TestSpendCapPerTurnPausesBeforeTools(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{{
		Text:      "",
		Provider:  "openai",
		Usage:     vault.Usage{InputTokens: 1000}, // $1.00
		ToolCalls: []vault.ToolCall{{ID: "c1", Name: "write_file", Arguments: []byte(`{"path":"x","content":"y"}`)}},
	}}}
	agent, store, reg, _ := newTestAgent(t, AgentOptions{
		Chat:      fake,
		SpendCaps: SpendCaps{PerTurnUSD: 0.5},
	})
	if _, err := reg.Upsert(spendTestProfile()); err != nil {
		t.Fatal(err)
	}
	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "write x", Model: "openai/test-model"})
	if !errors.Is(err, ErrSpendCapPaused) {
		t.Fatalf("err=%v", err)
	}
	var pause *SpendCapPauseError
	if !errors.As(err, &pause) || pause.Scope != "perTurnUsd" || pause.CapUSD != 0.5 || pause.SpentUSD != 1 {
		t.Fatalf("pause=%+v", pause)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("provider calls=%d (want 1)", len(fake.requests))
	}
	if res.CostUSD != 1 || len(res.ToolResults) != 0 {
		t.Fatalf("res=%+v", res)
	}
	entries, err := store.ReadTranscript(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Role != "user" {
		t.Fatalf("transcript=%+v (want only user prompt, tools not executed)", entries)
	}
}

func TestSpendCapSessionPausesAndResumes(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	if _, err := reg.Upsert(spendTestProfile()); err != nil {
		t.Fatal(err)
	}
	conv, err := store.CreateConversation(CreateConversationInput{Title: "thread", Model: "openai/test-model"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordUsage(RecordUsageInput{
		ConversationID: conv.ID, Provider: "openai", Model: "openai/test-model",
		Usage: vault.Usage{InputTokens: 1500}, Pricing: PricingPer1M{Input: 1000},
	}); err != nil {
		t.Fatal(err)
	}

	fake := &fakeChat{responses: []vault.ChatResponse{{Text: "ok", Provider: "openai"}}}
	agent, _, _, _ := newTestAgent(t, AgentOptions{
		Store: store, Models: reg, Chat: fake,
		SpendCaps: SpendCaps{PerSessionUSD: 1.0},
	})
	_, err = agent.RunTurn(context.Background(), TurnInput{ConversationID: conv.ID, Prompt: "hello", Model: "openai/test-model"})
	if !errors.Is(err, ErrSpendCapPaused) {
		t.Fatalf("err=%v", err)
	}
	var pause *SpendCapPauseError
	if !errors.As(err, &pause) || pause.Scope != "perSessionUsd" || pause.CapUSD != 1.0 || pause.SpentUSD != 1.5 {
		t.Fatalf("pause=%+v", pause)
	}
	if len(fake.requests) != 0 {
		t.Fatalf("provider called %d times while paused", len(fake.requests))
	}
	entries, _ := store.ReadTranscript(conv.ID)
	if len(entries) != 0 {
		t.Fatalf("paused turn mutated transcript: %+v", entries)
	}

	// Resuming with a raised cap lets the same conversation continue.
	resume, _, _, _ := newTestAgent(t, AgentOptions{
		Store: store, Models: reg, Chat: fake,
		SpendCaps: SpendCaps{PerSessionUSD: 2.0},
	})
	res, err := resume.RunTurn(context.Background(), TurnInput{ConversationID: conv.ID, Prompt: "hello", Model: "openai/test-model"})
	if err != nil || res.Text != "ok" {
		t.Fatalf("resume res=%+v err=%v", res, err)
	}
}

func TestSpendCapDailyRolling24h(t *testing.T) {
	clock := newClock()
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), clock)
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	if _, err := reg.Upsert(spendTestProfile()); err != nil {
		t.Fatal(err)
	}
	oldConv, err := store.CreateConversation(CreateConversationInput{Title: "old", Model: "openai/test-model"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordUsage(RecordUsageInput{
		ConversationID: oldConv.ID, Provider: "openai", Model: "openai/test-model",
		Usage: vault.Usage{InputTokens: 1000}, Pricing: PricingPer1M{Input: 1000},
	}); err != nil {
		t.Fatal(err)
	}
	// Move 25h ahead: the old entry falls outside the rolling 24h window.
	clock.mu.Lock()
	clock.t = clock.t.Add(25 * time.Hour)
	clock.mu.Unlock()

	fake := &fakeChat{responses: []vault.ChatResponse{{Text: "fresh", Provider: "openai"}}}
	agent, _, _, _ := newTestAgent(t, AgentOptions{
		Store: store, Models: reg, Chat: fake,
		SpendCaps: SpendCaps{DailyUSD: 0.5},
	})
	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/test-model"})
	if err != nil || res.Text != "fresh" {
		t.Fatalf("old daily spend should not count: res=%+v err=%v", res, err)
	}

	// A fresh entry inside the window pauses a new conversation before the provider call.
	if _, err := store.RecordUsage(RecordUsageInput{
		ConversationID: res.ConversationID, Provider: "openai", Model: "openai/test-model",
		Usage: vault.Usage{InputTokens: 1000}, Pricing: PricingPer1M{Input: 1000},
	}); err != nil {
		t.Fatal(err)
	}
	before := len(fake.requests)
	_, err = agent.RunTurn(context.Background(), TurnInput{Prompt: "hi again", Model: "openai/test-model"})
	var pause *SpendCapPauseError
	if !errors.Is(err, ErrSpendCapPaused) || !errors.As(err, &pause) || pause.Scope != "dailyUsd" || pause.SpentUSD != 1 {
		t.Fatalf("err=%v pause=%+v", err, pause)
	}
	if len(fake.requests) != before {
		t.Fatalf("provider called while daily cap reached")
	}
}

func TestSpendWarningAt80Percent(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{{
		Text: "ok", Provider: "openai", Usage: vault.Usage{InputTokens: 850}, // $0.85 of $1.00 cap
	}}}
	agent, _, reg, _ := newTestAgent(t, AgentOptions{
		Chat:      fake,
		SpendCaps: SpendCaps{PerTurnUSD: 1.0},
	})
	if _, err := reg.Upsert(spendTestProfile()); err != nil {
		t.Fatal(err)
	}
	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/test-model"})
	if err != nil || res.Text != "ok" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(res.SpendWarnings) != 1 {
		t.Fatalf("warnings=%+v", res.SpendWarnings)
	}
	w := res.SpendWarnings[0]
	if w.Scope != "perTurnUsd" || w.CapUSD != 1.0 || w.SpentUSD != 0.85 {
		t.Fatalf("warning=%+v", w)
	}
}
