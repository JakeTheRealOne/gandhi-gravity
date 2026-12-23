package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func seedLongHistory(t *testing.T, store *Store) string {
	t.Helper()
	conv, err := store.CreateConversation(CreateConversationInput{Title: "Long thread", Model: "openai/test-model"})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("detailed history text ", 60) // ~1260 runes ≈ 315 tokens
	if _, err := store.AppendTranscript(conv.ID, "user", long); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendTranscript(conv.ID, "assistant", "assistant reply "+long); err != nil {
		t.Fatal(err)
	}
	return conv.ID
}

func compactionTestProfile() ModelProfile {
	p := testAgentProfile("openai/test-model", "openai")
	p.PricingPer1MTokensUSD = PricingPer1M{Input: 1, Output: 2}
	return p
}

func TestAutoCompactionReplacesTranscriptAndKeepsPinnedRules(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: "COMPACT SUMMARY", Provider: "openai"},
		{Text: "final answer", Provider: "openai"},
	}}
	rulesDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(rulesDir, "AGENTS.md"), []byte("PINNED GLOBAL RULE"), 0o600); err != nil {
		t.Fatal(err)
	}
	agent, store, reg, _ := newTestAgent(t, AgentOptions{
		Chat:           fake,
		GlobalRulesDir: rulesDir,
		Compaction: CompactionConfig{
			Mode:           "auto",
			ThresholdPct:   50,
			ContextCeiling: 100,
			Model:          "openai/test-model",
		},
	})
	if _, err := reg.Upsert(compactionTestProfile()); err != nil {
		t.Fatal(err)
	}
	convID := seedLongHistory(t, store)
	orig, err := store.ReadTranscript(convID)
	if err != nil || len(orig) != 2 {
		t.Fatalf("seed transcript=%d err=%v", len(orig), err)
	}

	res, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if !res.Compacted || res.Text != "final answer" {
		t.Fatalf("result = %+v", res)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("requests = %d (want summary + normal)", len(fake.requests))
	}
	// Summarizer request carries the original transcript only, never pinned rules.
	if got := fake.requests[0].Messages[1].Content; !strings.Contains(got, "detailed history text") {
		t.Fatalf("summarizer transcript missing: %q", got[:80])
	}
	for _, m := range fake.requests[0].Messages {
		if strings.Contains(m.Content, "PINNED GLOBAL RULE") {
			t.Fatal("summarizer request should not include global rules")
		}
	}
	// Normal request: pinned rules injected fresh + summary + new prompt.
	req := fake.requests[1]
	if len(req.Messages) < 3 || req.Messages[0].Role != "system" || req.Messages[0].Content != "PINNED GLOBAL RULE" {
		t.Fatalf("normal request messages = %+v", req.Messages)
	}
	foundSummary := false
	for _, m := range req.Messages {
		if strings.Contains(m.Content, "COMPACT SUMMARY") {
			foundSummary = true
		}
	}
	if !foundSummary || req.Messages[len(req.Messages)-1].Content != "next" {
		t.Fatalf("normal request missing summary or prompt: %+v", req.Messages)
	}

	// Transcript is atomically replaced with summary then the new turn.
	entries, err := store.ReadTranscript(convID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("transcript = %+v", entries)
	}
	if entries[0].Role != "summary" || entries[0].Text != "COMPACT SUMMARY" ||
		entries[0].SummaryRange == nil || entries[0].SummaryRange.FromIndex != 0 || entries[0].SummaryRange.ToIndex != 1 {
		t.Fatalf("summary entry = %+v", entries[0])
	}
	if entries[1].Role != "user" || entries[1].Text != "next" || entries[2].Role != "assistant" || entries[2].Text != "final answer" {
		t.Fatalf("post-compaction turn = %+v", entries[1:])
	}
	// Compaction must not leak pinned rules into the stored transcript.
	for _, e := range entries {
		if strings.Contains(e.Text, "PINNED GLOBAL RULE") {
			t.Fatal("pinned rule was stored in transcript")
		}
	}
}

func TestCompactionModesAskAndOff(t *testing.T) {
	// Ask mode pauses cleanly without mutating transcript or calling the provider.
	fake := &fakeChat{responses: []vault.ChatResponse{{Text: "should not be called", Provider: "openai"}}}
	agent, store, _, _ := newTestAgent(t, AgentOptions{
		Chat: fake,
		Compaction: CompactionConfig{
			Mode:           "ask",
			ThresholdPct:   50,
			ContextCeiling: 100,
			Model:          "openai/test-model",
		},
	})
	convID := seedLongHistory(t, store)
	before, _ := store.ReadTranscript(convID)
	res, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"})
	if !errors.Is(err, ErrCompactionPause) || res.Compacted {
		t.Fatalf("ask: res=%+v err=%v", res, err)
	}
	if len(fake.requests) != 0 {
		t.Fatalf("ask mode called provider %d times", len(fake.requests))
	}
	after, _ := store.ReadTranscript(convID)
	if len(after) != len(before) || after[0].Text != before[0].Text {
		t.Fatal("ask mode mutated transcript")
	}

	// Off mode never auto-compacts even far above the threshold.
	fakeOff := &fakeChat{responses: []vault.ChatResponse{{Text: "proceeded", Provider: "openai"}}}
	agentOff, storeOff, _, _ := newTestAgent(t, AgentOptions{
		Chat: fakeOff,
		Compaction: CompactionConfig{
			Mode:           "off",
			ThresholdPct:   50,
			ContextCeiling: 100,
			Model:          "openai/test-model",
		},
	})
	convOff := seedLongHistory(t, storeOff)
	resOff, err := agentOff.RunTurn(context.Background(), TurnInput{ConversationID: convOff, Prompt: "next", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("off RunTurn: %v", err)
	}
	if resOff.Compacted || resOff.Text != "proceeded" || len(fakeOff.requests) != 1 {
		t.Fatalf("off result=%+v requests=%d", resOff, len(fakeOff.requests))
	}
	entries, _ := storeOff.ReadTranscript(convOff)
	if len(entries) != 4 || entries[0].Role != "user" {
		t.Fatalf("off transcript = %+v", entries)
	}
}

func TestAutoCompactionFailureLeavesTranscriptUntouched(t *testing.T) {
	fake := &fakeChat{err: errors.New("provider down")}
	agent, store, _, _ := newTestAgent(t, AgentOptions{
		Chat: fake,
		Compaction: CompactionConfig{
			Mode:           "auto",
			ThresholdPct:   50,
			ContextCeiling: 100,
			Model:          "openai/test-model",
		},
	})
	convID := seedLongHistory(t, store)
	before, _ := store.ReadTranscript(convID)
	_, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"})
	if !errors.Is(err, ErrCompactionFailed) || !strings.Contains(err.Error(), "provider down") {
		t.Fatalf("err = %v", err)
	}
	after, _ := store.ReadTranscript(convID)
	if len(after) != len(before) || after[0].Text != before[0].Text {
		t.Fatal("failed compaction mutated transcript")
	}
}

func TestCompactionModelResolutionErrors(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{{Text: "x", Provider: "openai"}}}
	agent, store, _, _ := newTestAgent(t, AgentOptions{
		Chat: fake,
		Compaction: CompactionConfig{
			Mode:           "auto",
			ThresholdPct:   50,
			ContextCeiling: 100,
			// no Model and no autoRouter.fast slot configured
		},
	})
	convID := seedLongHistory(t, store)
	_, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"})
	if !errors.Is(err, ErrCompactionFailed) || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("err = %v", err)
	}
	if len(fake.requests) != 0 {
		t.Fatal("provider called without compaction model")
	}
}

func TestEffectiveContextCeilingAndEstimate(t *testing.T) {
	profile := ModelProfile{EffectiveContextSize: 512000}
	if got := effectiveContextCeiling(profile, Conversation{}, CompactionConfig{}); got != 512000 {
		t.Fatalf("profile ceiling = %d", got)
	}
	if got := effectiveContextCeiling(profile, Conversation{}, CompactionConfig{ContextCeiling: 32768}); got != 32768 {
		t.Fatalf("config ceiling = %d", got)
	}
	if got := effectiveContextCeiling(profile, Conversation{ContextCeiling: 4096}, CompactionConfig{ContextCeiling: 32768}); got != 4096 {
		t.Fatalf("conversation ceiling should win = %d", got)
	}
	if got := effectiveContextCeiling(ModelProfile{MaxHardwareContext: 1000}, Conversation{}, CompactionConfig{}); got != 1000 {
		t.Fatalf("hardware fallback = %d", got)
	}
	if !thresholdReached(85, 100, 85) || thresholdReached(84, 100, 85) || thresholdReached(1000, 0, 85) {
		t.Fatal("threshold boundary wrong")
	}
	if EstimateTokens("") != 0 || EstimateTokens("abcd") != 1 || EstimateTokens("abcde") != 2 {
		t.Fatalf("estimate = %d %d %d", EstimateTokens(""), EstimateTokens("abcd"), EstimateTokens("abcde"))
	}
}
