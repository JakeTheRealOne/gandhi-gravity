package daemon

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestAutoCompactionRecordsLedgerAndStateSummary(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: "SUMMARY", Provider: "openai", Usage: vault.Usage{InputTokens: 1000}}, // $0.001 at pricing Input 1/M... profile pricing Input 1 Output 2 => 1000*1/1e6 = $0.001
		{Text: "final answer", Provider: "openai"},
	}}
	agent, store, reg, _ := newTestAgent(t, AgentOptions{
		Chat: fake,
		Compaction: CompactionConfig{
			Mode: "auto", ThresholdPct: 50, ContextCeiling: 100, Model: "openai/test-model",
		},
	})
	if _, err := reg.Upsert(compactionTestProfile()); err != nil {
		t.Fatal(err)
	}
	convID := seedLongHistory(t, store)
	res, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if !res.Compacted || res.CostUSD != 0.001 || res.Usage.InputTokens != 1000 {
		t.Fatalf("res = %+v", res)
	}
	entries, err := store.ListLedgerEntries(convID)
	if err != nil {
		t.Fatal(err)
	}
	foundSummary := false
	for _, e := range entries {
		if e.Model == "openai/test-model" && e.InputTokens == 1000 {
			foundSummary = true
			if e.CostUSD != 0.001 || e.Provider != "openai" {
				t.Fatalf("summary ledger entry = %+v", e)
			}
		}
	}
	if !foundSummary {
		t.Fatalf("summary usage not in ledger: %+v", entries)
	}
	conv, err := store.GetConversation(convID)
	if err != nil {
		t.Fatal(err)
	}
	if conv.Summary != "SUMMARY" {
		t.Fatalf("state.summary = %q", conv.Summary)
	}
}

func TestCompactionAskDecisions(t *testing.T) {
	t.Run("continue", func(t *testing.T) {
		fake := &fakeChat{responses: []vault.ChatResponse{{Text: "final", Provider: "openai"}}}
		var got CompactionAskInfo
		called := 0
		agent, store, reg, _ := newTestAgent(t, AgentOptions{
			Chat: fake,
			Compaction: CompactionConfig{
				Mode: "ask", ThresholdPct: 50, ContextCeiling: 100, Model: "openai/test-model",
			},
			CompactionAsker: func(_ context.Context, info CompactionAskInfo) (CompactionDecision, error) {
				called++
				got = info
				return CompactionDecision{Action: CompactionActionContinue}, nil
			},
		})
		if _, err := reg.Upsert(compactionTestProfile()); err != nil {
			t.Fatal(err)
		}
		convID := seedLongHistory(t, store)
		res, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"})
		if err != nil || res.Compacted {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if called != 1 || got.EntryCount != 2 || got.ThresholdPct != 50 || got.Ceiling != 100 || got.EstimatedTokens == 0 {
			t.Fatalf("asker info = %+v called=%d", got, called)
		}
		if len(fake.requests) != 1 {
			t.Fatalf("provider requests = %d (want 1, no summary)", len(fake.requests))
		}
		entries, _ := store.ReadTranscript(convID)
		if len(entries) != 4 { // 2 seeded + user + assistant
			t.Fatalf("transcript len = %d", len(entries))
		}
	})

	t.Run("compact now", func(t *testing.T) {
		fake := &fakeChat{responses: []vault.ChatResponse{
			{Text: "ASK SUMMARY", Provider: "openai", Usage: vault.Usage{InputTokens: 500}},
			{Text: "final", Provider: "openai"},
		}}
		agent, store, reg, _ := newTestAgent(t, AgentOptions{
			Chat: fake,
			Compaction: CompactionConfig{
				Mode: "ask", ThresholdPct: 50, ContextCeiling: 100, Model: "openai/test-model",
			},
			CompactionAsker: func(context.Context, CompactionAskInfo) (CompactionDecision, error) {
				return CompactionDecision{Action: CompactionActionCompactNow}, nil
			},
		})
		if _, err := reg.Upsert(compactionTestProfile()); err != nil {
			t.Fatal(err)
		}
		convID := seedLongHistory(t, store)
		res, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"})
		if err != nil || !res.Compacted {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		entries, _ := store.ReadTranscript(convID)
		if len(entries) != 3 || entries[0].Role != "summary" || entries[0].Text != "ASK SUMMARY" ||
			entries[1].Role != "user" || entries[2].Role != "assistant" {
			t.Fatalf("transcript = %+v", entries)
		}
		conv, _ := store.GetConversation(convID)
		if conv.Summary != "ASK SUMMARY" {
			t.Fatalf("summary state = %q", conv.Summary)
		}
	})

	t.Run("summarize partial range", func(t *testing.T) {
		fake := &fakeChat{responses: []vault.ChatResponse{
			{Text: "PARTIAL SUMMARY", Provider: "openai"},
			{Text: "final", Provider: "openai"},
		}}
		agent, store, reg, _ := newTestAgent(t, AgentOptions{
			Chat: fake,
			Compaction: CompactionConfig{
				Mode: "ask", ThresholdPct: 50, ContextCeiling: 400, Model: "openai/test-model",
			},
			CompactionAsker: func(context.Context, CompactionAskInfo) (CompactionDecision, error) {
				return CompactionDecision{Action: CompactionActionSummarizePartial, FromIndex: 1, ToIndex: 2}, nil
			},
		})
		if _, err := reg.Upsert(compactionTestProfile()); err != nil {
			t.Fatal(err)
		}
		conv, err := store.CreateConversation(CreateConversationInput{Title: "partial", Model: "openai/test-model"})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range []struct{ role, text string }{
			{"user", "ENTRY0 " + strings.Repeat("early question text ", 30)},
			{"assistant", "ENTRY1 " + strings.Repeat("first answer text ", 30)},
			{"user", "ENTRY2 " + strings.Repeat("second question text ", 30)},
			{"assistant", "ENTRY3 " + strings.Repeat("second answer text ", 30)},
		} {
			if _, err := store.AppendTranscript(conv.ID, e.role, e.text); err != nil {
				t.Fatal(err)
			}
		}
		res, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: conv.ID, Prompt: "next", Model: "openai/test-model"})
		if err != nil || !res.Compacted {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if len(fake.requests) != 2 {
			t.Fatalf("provider requests = %d", len(fake.requests))
		}
		summaryReq := fake.requests[0].Messages[len(fake.requests[0].Messages)-1].Content
		if !strings.Contains(summaryReq, "ENTRY1") || !strings.Contains(summaryReq, "ENTRY2") {
			t.Fatalf("summary request missing ranged entries: %q", summaryReq[:80])
		}
		if strings.Contains(summaryReq, "ENTRY0") || strings.Contains(summaryReq, "ENTRY3") {
			t.Fatalf("summary request includes out-of-range entries")
		}
		entries, _ := store.ReadTranscript(conv.ID)
		if len(entries) != 5 {
			t.Fatalf("transcript len = %d: %+v", len(entries), entries)
		}
		if !strings.HasPrefix(entries[0].Text, "ENTRY0 ") || entries[1].Role != "summary" ||
			entries[1].Text != "PARTIAL SUMMARY" || entries[1].SummaryRange == nil ||
			entries[1].SummaryRange.FromIndex != 1 || entries[1].SummaryRange.ToIndex != 2 ||
			!strings.HasPrefix(entries[2].Text, "ENTRY3 ") || entries[3].Text != "next" || entries[4].Text != "final" {
			t.Fatalf("partial transcript = %+v", entries)
		}
		for i, e := range entries {
			if e.Index != i {
				t.Fatalf("index %d = %d", i, e.Index)
			}
		}
		convState, _ := store.GetConversation(conv.ID)
		if convState.Summary != "PARTIAL SUMMARY" {
			t.Fatalf("summary state = %q", convState.Summary)
		}
	})

	t.Run("invalid range and nil asker", func(t *testing.T) {
		fake := &fakeChat{responses: []vault.ChatResponse{{Text: "final", Provider: "openai"}}}
		agent, store, reg, _ := newTestAgent(t, AgentOptions{
			Chat: fake,
			Compaction: CompactionConfig{
				Mode: "ask", ThresholdPct: 50, ContextCeiling: 100, Model: "openai/test-model",
			},
			CompactionAsker: func(context.Context, CompactionAskInfo) (CompactionDecision, error) {
				return CompactionDecision{Action: CompactionActionSummarizePartial, FromIndex: 0, ToIndex: 9}, nil
			},
		})
		if _, err := reg.Upsert(compactionTestProfile()); err != nil {
			t.Fatal(err)
		}
		convID := seedLongHistory(t, store)
		_, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"})
		if !errors.Is(err, ErrInvalidInput) || len(fake.requests) != 0 {
			t.Fatalf("err=%v requests=%d", err, len(fake.requests))
		}
		entries, _ := store.ReadTranscript(convID)
		if len(entries) != 2 {
			t.Fatalf("transcript mutated: %+v", entries)
		}
		// Unexpected Asker error propagates unchanged.
		boom := errors.New("asker boom")
		agent.compactionAsker = func(context.Context, CompactionAskInfo) (CompactionDecision, error) {
			return CompactionDecision{}, boom
		}
		if _, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: convID, Prompt: "next", Model: "openai/test-model"}); !errors.Is(err, boom) {
			t.Fatalf("err=%v", err)
		}
	})
}
