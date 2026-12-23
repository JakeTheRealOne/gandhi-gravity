package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func collectEvents() (AgentEventFunc, *[]TurnEvent) {
	var events []TurnEvent
	return func(ev TurnEvent) { events = append(events, ev) }, &events
}

func typesOf(events []TurnEvent) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Type
	}
	return out
}

func TestAgentEventPlainTurn(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{{Text: "hello", Provider: "openai", Usage: vault.Usage{InputTokens: 5, OutputTokens: 2}}}}
	cb, events := collectEvents()
	agent, _, _, _ := newTestAgent(t, AgentOptions{Chat: fake, OnEvent: cb})
	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/test-model"})
	if err != nil {
		t.Fatal(err)
	}
	got := typesOf(*events)
	want := []string{EventTurnStarted, EventModelCall, EventTurnFinished}
	if len(got) != len(want) {
		t.Fatalf("events = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v", got)
		}
	}
	mc := (*events)[1]
	if mc.ModelID != "openai/test-model" || mc.Provider != "openai" || mc.Iteration != 1 || mc.CostUSD == 0 || mc.Usage == nil || mc.Usage.InputTokens != 5 {
		t.Fatalf("model_call = %+v", mc)
	}
	fin := (*events)[2]
	if fin.ConversationID != res.ConversationID || fin.Text != "hello" || fin.Error != "" || fin.StopReason != res.StopReason {
		t.Fatalf("turn_finished = %+v", fin)
	}
	started := (*events)[0]
	if started.Type != EventTurnStarted {
		t.Fatalf("started = %+v", started)
	}
}

func TestAgentEventToolsAndCheckpoints(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "note.txt"), []byte("hello tool\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"path": "note.txt"})
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: "", Provider: "openai", ToolCalls: []vault.ToolCall{{ID: "c1", Name: "read_file", Arguments: args}}},
		{Text: "done", Provider: "openai"},
	}}
	eng, paths := newTestPermissionEngine(t, ws)
	writePermFile(t, paths.global, []string{"read_file(note.txt)"}, nil, nil)
	ex, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Shell: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	cpEngine, err := NewCheckpointEngine(CheckpointEngineOptions{Store: store, Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	cb, events := collectEvents()
	agent, _, _, _ := newTestAgent(t, AgentOptions{Store: store, Chat: fake, Tools: ex, Checkpoints: cpEngine, OnEvent: cb})
	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "read it", Model: "openai/test-model"})
	if err != nil {
		t.Fatal(err)
	}
	var sawCheckpoint, sawToolCall, sawToolResult bool
	for _, ev := range *events {
		switch ev.Type {
		case EventCheckpoint:
			sawCheckpoint = ev.CheckpointID != "" && ev.ConversationID == res.ConversationID
		case EventToolCall:
			sawToolCall = ev.ToolCallID == "c1" && ev.ToolName == "read_file" && len(ev.ToolArguments) > 0
		case EventToolResult:
			sawToolResult = ev.ToolCallID == "c1" && ev.ToolName == "read_file" && !ev.ToolIsError && ev.ToolOutput != ""
		}
	}
	if !sawCheckpoint || !sawToolCall || !sawToolResult {
		t.Fatalf("events = %+v (cp=%v call=%v result=%v)", *events, sawCheckpoint, sawToolCall, sawToolResult)
	}
	if (*events)[len(*events)-1].Type != EventTurnFinished || (*events)[len(*events)-1].Text != "done" {
		t.Fatalf("last event = %+v", (*events)[len(*events)-1])
	}
}

func TestAgentEventSpendWarningAndPause(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{{Text: "ok", Provider: "openai", Usage: vault.Usage{InputTokens: 850}}}}
	cb, events := collectEvents()
	agent, _, reg, _ := newTestAgent(t, AgentOptions{Chat: fake, OnEvent: cb, SpendCaps: SpendCaps{PerTurnUSD: 1.0}})
	if _, err := reg.Upsert(spendTestProfile()); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/test-model"}); err != nil {
		t.Fatal(err)
	}
	sawWarning := false
	for _, ev := range *events {
		if ev.Type == EventSpendWarning && ev.SpendWarning != nil && ev.SpendWarning.Scope == "perTurnUsd" {
			sawWarning = true
		}
	}
	if !sawWarning {
		t.Fatalf("no spend_warning event: %v", typesOf(*events))
	}

	// Pre-turn session pause emits paused then turn_finished with error.
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	reg2 := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	if _, err := reg2.Upsert(spendTestProfile()); err != nil {
		t.Fatal(err)
	}
	conv, _ := store.CreateConversation(CreateConversationInput{Title: "t", Model: "openai/test-model"})
	if _, err := store.RecordUsage(RecordUsageInput{ConversationID: conv.ID, Provider: "openai", Model: "openai/test-model", Usage: vault.Usage{InputTokens: 1500}, Pricing: PricingPer1M{Input: 1000}}); err != nil {
		t.Fatal(err)
	}
	cb2, events2 := collectEvents()
	agent2, _, _, _ := newTestAgent(t, AgentOptions{Store: store, Models: reg2, Chat: &fakeChat{}, OnEvent: cb2, SpendCaps: SpendCaps{PerSessionUSD: 1.0}})
	_, err := agent2.RunTurn(context.Background(), TurnInput{ConversationID: conv.ID, Prompt: "hi", Model: "openai/test-model"})
	if err == nil {
		t.Fatal("expected pause")
	}
	sawPaused := false
	for _, ev := range *events2 {
		if ev.Type == EventPaused && ev.Pause != nil && ev.Pause.Scope == "perSessionUsd" {
			sawPaused = true
		}
	}
	if !sawPaused || (*events2)[0].Type != EventTurnStarted || (*events2)[len(*events2)-1].Type != EventTurnFinished || (*events2)[len(*events2)-1].Error == "" {
		t.Fatalf("pause events = %+v", *events2)
	}
}
