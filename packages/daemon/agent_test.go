package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

type fakeChat struct {
	mu        sync.Mutex
	keyIDs    []string
	requests  []vault.ChatRequest
	responses []vault.ChatResponse
	err       error
}

func (f *fakeChat) Chat(_ context.Context, keyID string, req vault.ChatRequest) (vault.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keyIDs = append(f.keyIDs, keyID)
	f.requests = append(f.requests, req)
	if f.err != nil {
		return vault.ChatResponse{}, f.err
	}
	if len(f.responses) == 0 {
		return vault.ChatResponse{Text: "done", Provider: "openai"}, nil
	}
	idx := len(f.requests) - 1
	if idx >= len(f.responses) {
		idx = len(f.responses) - 1
	}
	return f.responses[idx], nil
}

func testAgentProfile(id, adapter string) ModelProfile {
	p := validProfile(id)
	p.ProviderAdapter = adapter
	p.ModelSlug = "test-model"
	p.PricingPer1MTokensUSD = PricingPer1M{Input: 1, Output: 2, CacheRead: 0.5, CacheWrite: 0.25}
	return p
}

func newTestAgent(t *testing.T, opts AgentOptions) (*Agent, *Store, *ModelRegistry, *fakeChat) {
	t.Helper()
	if opts.Store == nil {
		opts.Store = openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	}
	if opts.Models == nil {
		opts.Models = openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
		if _, err := opts.Models.Upsert(testAgentProfile("openai/test-model", "openai")); err != nil {
			t.Fatal(err)
		}
	}
	if opts.Chat == nil {
		opts.Chat = &fakeChat{responses: []vault.ChatResponse{{Text: "default", Provider: "openai"}}}
	}
	if opts.GlobalRulesDir == "" {
		opts.GlobalRulesDir = t.TempDir()
	}
	agent, err := NewAgent(opts)
	if err != nil {
		t.Fatal(err)
	}
	fake, _ := opts.Chat.(*fakeChat)
	return agent, opts.Store, opts.Models, fake
}

func newAgentToolExecutor(t *testing.T, workspace string, allow []string, approver PermissionApprover) *ToolExecutor {
	t.Helper()
	eng, paths := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths.global, allow, nil, nil)
	ex, err := NewToolExecutor(ToolExecutorOptions{
		Workspace:   workspace,
		Permissions: eng,
		Approver:    approver,
		Shell:       "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	return ex
}

func TestAgentPlainTurn(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{{
		Text:       "hello",
		StopReason: "stop",
		Provider:   "openai",
		Usage:      vault.Usage{InputTokens: 100, OutputTokens: 20, CacheReadTokens: 10},
	}}}
	agent, store, _, _ := newTestAgent(t, AgentOptions{Chat: fake})

	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi there", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if res.Text != "hello" || res.Iterations != 1 || res.ModelID != "openai/test-model" ||
		res.Provider != "openai" || res.Auto || res.Attribution != "" || res.StopReason != "stop" {
		t.Fatalf("result = %+v", res)
	}
	wantCost := (100*1 + 20*2 + 10*0.5) / 1_000_000.0
	if math.Abs(res.CostUSD-wantCost) > 1e-12 {
		t.Fatalf("cost = %v, want %v", res.CostUSD, wantCost)
	}
	if len(res.Checkpoints) != 0 || len(res.ToolResults) != 0 {
		t.Fatalf("unexpected side data: %+v", res)
	}

	// Request shape from profile.
	if len(fake.keyIDs) != 1 || fake.keyIDs[0] != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("keyIDs = %v", fake.keyIDs)
	}
	req := fake.requests[0]
	if req.Model != "test-model" || req.MaxOutputTokens != 32768 || req.ThinkingBudgetTokens != 16000 ||
		req.Temperature == nil || *req.Temperature != 0.2 || len(req.Tools) != 0 {
		t.Fatalf("request = %+v", req)
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" || req.Messages[0].Content != "hi there" {
		t.Fatalf("messages = %+v", req.Messages)
	}

	conv, err := store.GetConversation(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if conv.Model != "openai/test-model" || conv.Title != "hi there" {
		t.Fatalf("conversation = %+v", conv)
	}
	entries, err := store.ReadTranscript(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Role != "user" || entries[0].Text != "hi there" ||
		entries[1].Role != "assistant" || entries[1].Text != "hello" {
		t.Fatalf("transcript = %+v", entries)
	}
	ledger, err := store.ListLedgerEntries(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ledger) != 1 || ledger[0].Model != "openai/test-model" || ledger[0].Provider != "openai" ||
		ledger[0].InputTokens != 100 || ledger[0].OutputTokens != 20 {
		t.Fatalf("ledger = %+v", ledger)
	}
	if math.Abs(conv.TotalUSD-wantCost) > 1e-12 || conv.InputTokens != 100 || conv.OutputTokens != 20 || conv.CachedTokens != 10 {
		t.Fatalf("conversation cost summary = %+v", conv)
	}
}

func TestAgentToolRoundTrip(t *testing.T) {
	ws := t.TempDir()
	writeWorkspaceFile(t, ws, "note.txt", "hello tool\n")
	ex := newAgentToolExecutor(t, ws, []string{"read_file(**)"}, nil)
	fake := &fakeChat{responses: []vault.ChatResponse{
		{
			Provider: "openai",
			Usage:    vault.Usage{InputTokens: 50, OutputTokens: 5},
			ToolCalls: []vault.ToolCall{{
				ID: "call_a", Name: "read_file", Arguments: json.RawMessage(`{"path":"note.txt"}`),
			}},
		},
		{
			Text:     "read it: hello tool",
			Provider: "openai",
			Usage:    vault.Usage{InputTokens: 70, OutputTokens: 10},
		},
	}}
	agent, store, _, _ := newTestAgent(t, AgentOptions{Chat: fake, Tools: ex})

	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "read note", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if res.Text != "read it: hello tool" || res.Iterations != 2 || len(res.ToolResults) != 1 {
		t.Fatalf("result = %+v", res)
	}
	tr := res.ToolResults[0]
	if tr.CallID != "call_a" || tr.Name != "read_file" || tr.IsError || tr.Denied || !strings.Contains(tr.Output, "hello tool") {
		t.Fatalf("tool result = %+v", tr)
	}
	if res.Usage.InputTokens != 120 || res.Usage.OutputTokens != 15 {
		t.Fatalf("aggregated usage = %+v", res.Usage)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("requests = %d", len(fake.requests))
	}
	if len(fake.requests[0].Tools) != 4 {
		t.Fatalf("tools advertised = %+v", fake.requests[0].Tools)
	}
	second := fake.requests[1].Messages
	if len(second) != 3 {
		t.Fatalf("second request messages = %+v", second)
	}
	if second[1].Role != "assistant" || len(second[1].ToolCalls) != 1 || second[1].ToolCalls[0].ID != "call_a" {
		t.Fatalf("assistant tool message = %+v", second[1])
	}
	if second[2].Role != "tool" || second[2].ToolCallID != "call_a" || !strings.Contains(second[2].Content, "hello tool") {
		t.Fatalf("tool result message = %+v", second[2])
	}
	// Persisted transcript: user, tool, assistant.
	entries, err := store.ReadTranscript(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || entries[0].Role != "user" || entries[1].Role != "tool" || entries[2].Role != "assistant" {
		t.Fatalf("transcript roles = %+v", entries)
	}
	if !strings.Contains(entries[1].Text, "tool result:") || !strings.Contains(entries[1].Text, "hello tool") {
		t.Fatalf("tool transcript = %q", entries[1].Text)
	}
	ledger, err := store.ListLedgerEntries(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ledger) != 2 {
		t.Fatalf("ledger entries = %d", len(ledger))
	}
	conv, err := store.GetConversation(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(conv.TotalUSD-res.CostUSD) > 1e-12 {
		t.Fatalf("conversation cost = %v, result cost = %v", conv.TotalUSD, res.CostUSD)
	}
}

func TestAgentDeniedTool(t *testing.T) {
	ws := t.TempDir()
	writeWorkspaceFile(t, ws, "note.txt", "secret-ish\n")
	// No allow rule: read_file defaults to Ask, and headless has no approver.
	ex := newAgentToolExecutor(t, ws, nil, nil)
	fake := &fakeChat{responses: []vault.ChatResponse{
		{
			Provider:  "openai",
			ToolCalls: []vault.ToolCall{{ID: "call_1", Name: "read_file", Arguments: json.RawMessage(`{"path":"note.txt"}`)}},
		},
		{Text: "could not read", Provider: "openai"},
	}}
	agent, store, _, _ := newTestAgent(t, AgentOptions{Chat: fake, Tools: ex})

	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "read", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if res.Text != "could not read" || len(res.ToolResults) != 1 || !res.ToolResults[0].Denied || !res.ToolResults[0].IsError {
		t.Fatalf("result = %+v", res)
	}
	if strings.Contains(res.ToolResults[0].Output, "secret-ish") {
		t.Fatalf("denied tool leaked file content: %q", res.ToolResults[0].Output)
	}
	toolMsg := fake.requests[1].Messages[len(fake.requests[1].Messages)-1]
	if toolMsg.Role != "tool" || !strings.Contains(toolMsg.Content, "approval required") {
		t.Fatalf("tool message = %+v", toolMsg)
	}
	entries, err := store.ReadTranscript(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || !strings.Contains(entries[1].Text, `"denied":true`) {
		t.Fatalf("transcript = %+v", entries)
	}
}

func TestAgentToolsUnavailable(t *testing.T) {
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Provider: "openai", ToolCalls: []vault.ToolCall{{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a"}`)}}},
	}}
	agent, store, _, _ := newTestAgent(t, AgentOptions{Chat: fake})
	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "read", Model: "openai/test-model"})
	if !errors.Is(err, ErrToolsUnavailable) {
		t.Fatalf("err = %v, want ErrToolsUnavailable", err)
	}
	if res.ConversationID == "" || res.Iterations != 1 {
		t.Fatalf("partial result = %+v", res)
	}
	entries, err := store.ReadTranscript(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Role != "user" {
		t.Fatalf("transcript = %+v", entries)
	}

	// Tools configured, but the model profile does not advertise tools.
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	noTools := testAgentProfile("openai/no-tools", "openai")
	noTools.Capabilities.Tools = false
	if _, err := reg.Upsert(noTools); err != nil {
		t.Fatal(err)
	}
	fake2 := &fakeChat{responses: []vault.ChatResponse{
		{Provider: "openai", ToolCalls: []vault.ToolCall{{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a"}`)}}},
	}}
	agent2, _, _, _ := newTestAgent(t, AgentOptions{
		Chat: fake2, Models: reg, Tools: newAgentToolExecutor(t, t.TempDir(), nil, nil),
	})
	if _, err := agent2.RunTurn(context.Background(), TurnInput{Prompt: "read", Model: "openai/no-tools"}); !errors.Is(err, ErrToolsUnavailable) {
		t.Fatalf("tools-disabled err = %v, want ErrToolsUnavailable", err)
	}
	if len(fake2.requests[0].Tools) != 0 {
		t.Fatalf("tools advertised despite profile tools=false: %+v", fake2.requests[0].Tools)
	}
}

func TestAgentMaxIterations(t *testing.T) {
	ws := t.TempDir()
	writeWorkspaceFile(t, ws, "note.txt", "x\n")
	ex := newAgentToolExecutor(t, ws, []string{"read_file(**)"}, nil)
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Provider: "openai", ToolCalls: []vault.ToolCall{{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"note.txt"}`)}}},
		{Provider: "openai", ToolCalls: []vault.ToolCall{{ID: "c2", Name: "read_file", Arguments: json.RawMessage(`{"path":"note.txt"}`)}}},
		{Text: "never reached", Provider: "openai"},
	}}
	agent, _, _, _ := newTestAgent(t, AgentOptions{Chat: fake, Tools: ex, MaxIterations: 2})
	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "loop", Model: "openai/test-model"})
	if !errors.Is(err, ErrMaxToolIterations) {
		t.Fatalf("err = %v, want ErrMaxToolIterations", err)
	}
	if res.Iterations != 2 || len(res.ToolResults) != 2 {
		t.Fatalf("result = %+v", res)
	}
}

func TestAgentAutoRouterAndOffline(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	for _, p := range []ModelProfile{
		testAgentProfile("openai/cloud", "openai"),
		testAgentProfile("ollama/local", "ollama"),
	} {
		if _, err := reg.Upsert(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := reg.UpdateAutoRouter(AutoRouterConfig{
		Enabled:       true,
		Slots:         map[string]string{"fast": "ollama/local", "coding": "openai/cloud"},
		FallbackOrder: []string{"coding"},
	}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: "routed", Provider: "openai"},
		{Text: "local answer", Provider: "ollama"},
		{Text: "should not run", Provider: "openai"},
	}}
	agent, _, _, _ := newTestAgent(t, AgentOptions{Chat: fake, Store: store, Models: reg})

	// Neutral long prompt: no heuristic signal, so routing falls back to fallbackOrder.
	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "The morning light moved slowly across the valley floor while two friends walked home and talked about their day."})
	if err != nil {
		t.Fatalf("auto turn: %v", err)
	}
	if !res.Auto || res.ModelID != "openai/cloud" || res.Attribution != "Auto -> openai/cloud" || res.Text != "routed" {
		t.Fatalf("auto result = %+v", res)
	}
	conv, err := store.GetConversation(res.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if conv.Model != "auto" {
		t.Fatalf("auto conversation model = %q", conv.Model)
	}

	if res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "ollama/local", Offline: true}); err != nil {
		t.Fatalf("offline local turn: %v", err)
	} else if res.Text != "local answer" || res.Provider != "ollama" || res.Auto {
		t.Fatalf("offline result = %+v", res)
	}

	before, err := store.ListConversations(ListConversationsInput{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/cloud", Offline: true}); !errors.Is(err, ErrOfflineBlocked) {
		t.Fatalf("offline cloud err = %v", err)
	}
	after, err := store.ListConversations(ListConversationsInput{})
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Conversations) != len(before.Conversations) {
		t.Fatal("offline rejection created a conversation")
	}

	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "orchestrator"}); !errors.Is(err, ErrUnsupportedModelRef) {
		t.Fatalf("orchestrator err = %v", err)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing model err = %v", err)
	}

	// No configured slots -> auto is rejected.
	if _, err := reg.UpdateAutoRouter(AutoRouterConfig{Enabled: true, Slots: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty auto err = %v", err)
	}
	if _, err := reg.UpdateAutoRouter(AutoRouterConfig{Enabled: false, Slots: map[string]string{"fast": "ollama/local"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("disabled auto err = %v", err)
	}
}

func TestAgentCheckpointsAndHistory(t *testing.T) {
	ws := t.TempDir()
	writeWorkspaceFile(t, ws, "code.txt", "v1\n")
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	cpEng := newTestCheckpointEngine(t, ws, store, nil)
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: "answer1", Provider: "openai", Usage: vault.Usage{InputTokens: 10, OutputTokens: 5}},
		{Text: "answer2", Provider: "openai", Usage: vault.Usage{InputTokens: 20, OutputTokens: 5}},
	}}
	agent, _, _, _ := newTestAgent(t, AgentOptions{
		Chat: fake, Store: store, Checkpoints: cpEng, SystemPrompt: "be nice",
	})

	res1, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "q1", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if len(res1.Checkpoints) != 1 {
		t.Fatalf("checkpoints = %v", res1.Checkpoints)
	}
	cp, err := cpEng.GetCheckpoint(res1.Checkpoints[0])
	if err != nil {
		t.Fatal(err)
	}
	if cp.ConversationID != res1.ConversationID || cp.MessageIndex != 0 || cp.TurnIndex != 0 {
		t.Fatalf("first checkpoint = %+v", cp)
	}

	res2, err := agent.RunTurn(context.Background(), TurnInput{ConversationID: res1.ConversationID, Prompt: "q2"})
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	if res2.ConversationID != res1.ConversationID || res2.Text != "answer2" {
		t.Fatalf("turn 2 result = %+v", res2)
	}
	cp2, err := cpEng.GetCheckpoint(res2.Checkpoints[0])
	if err != nil {
		t.Fatal(err)
	}
	if cp2.MessageIndex != 2 || cp2.TurnIndex != 1 {
		t.Fatalf("second turn checkpoint = %+v", cp2)
	}
	// Turn 2 history: system prompt, q1, answer1, q2 (in-memory tool entries skipped).
	req2 := fake.requests[1].Messages
	if len(req2) != 4 || req2[0].Role != "system" || req2[0].Content != "be nice" ||
		req2[1].Content != "q1" || req2[2].Content != "answer1" || req2[3].Content != "q2" {
		t.Fatalf("turn 2 messages = %+v", req2)
	}
}

func TestAgentPreToolCheckpoint(t *testing.T) {
	ws := t.TempDir()
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	cpEng := newTestCheckpointEngine(t, ws, store, nil)
	ex := newAgentToolExecutor(t, ws, []string{"write_file(**)"}, nil)
	fake := &fakeChat{responses: []vault.ChatResponse{
		{
			Provider: "openai",
			ToolCalls: []vault.ToolCall{{
				ID: "w1", Name: "write_file", Arguments: json.RawMessage(`{"path":"out.txt","content":"data"}`),
			}},
		},
		{Text: "wrote it", Provider: "openai"},
	}}
	agent, _, _, _ := newTestAgent(t, AgentOptions{Chat: fake, Store: store, Tools: ex, Checkpoints: cpEng})

	res, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "write out.txt", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if len(res.ToolResults) != 1 || res.ToolResults[0].IsError {
		t.Fatalf("tool result = %+v", res.ToolResults)
	}
	if len(res.Checkpoints) != 2 {
		t.Fatalf("checkpoints = %v", res.Checkpoints)
	}
	first, err := cpEng.GetCheckpoint(res.Checkpoints[0])
	if err != nil {
		t.Fatal(err)
	}
	second, err := cpEng.GetCheckpoint(res.Checkpoints[1])
	if err != nil {
		t.Fatal(err)
	}
	if first.MessageIndex != 0 || second.MessageIndex != 1 || second.TurnIndex != 0 {
		t.Fatalf("checkpoint indices: first=%+v second=%+v", first, second)
	}
	if got := readWorkspaceFile(t, ws, "out.txt"); got != "data" {
		t.Fatalf("out.txt = %q", got)
	}
	all, err := cpEng.ListCheckpoints(CheckpointFilter{ConversationID: res.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("listed checkpoints = %+v", all)
	}
}

type fakeInspectorChat struct {
	fakeChat
	meta    vault.KeyMetadata
	metaErr error
}

func (f *fakeInspectorChat) GetKey(string) (vault.KeyMetadata, error) {
	return f.meta, f.metaErr
}

func TestAgentOfflineLoopbackEnforcement(t *testing.T) {
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	for _, p := range []ModelProfile{
		testAgentProfile("ollama/local", "ollama"),
	} {
		if _, err := reg.Upsert(p); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name    string
		meta    vault.KeyMetadata
		blocked bool
	}{
		{"default local", vault.KeyMetadata{Provider: "ollama", BaseURL: "http://127.0.0.1:11434/v1"}, false},
		{"localhost ipv6", vault.KeyMetadata{Provider: "ollama", BaseURL: "http://[::1]:11434/v1"}, false},
		{"remote base url", vault.KeyMetadata{Provider: "ollama", BaseURL: "https://example.com/v1"}, true},
		{"provider mismatch", vault.KeyMetadata{Provider: "openai", BaseURL: "http://127.0.0.1:1/v1"}, true},
		{"https localhost", vault.KeyMetadata{Provider: "lmstudio", BaseURL: "https://localhost:1234/v1"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat := &fakeInspectorChat{
				fakeChat: fakeChat{responses: []vault.ChatResponse{{Text: "ok", Provider: "ollama"}}},
				meta:     tc.meta,
			}
			agent, _, _, _ := newTestAgent(t, AgentOptions{Chat: chat, Models: reg})
			_, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "ollama/local", Offline: true})
			if tc.blocked {
				if !errors.Is(err, ErrOfflineBlocked) {
					t.Fatalf("err = %v, want ErrOfflineBlocked", err)
				}
				if len(chat.requests) != 0 {
					t.Fatal("offline-blocked turn contacted chat client")
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
	for raw, want := range map[string]bool{
		"http://localhost:1":    true,
		"http://127.0.0.2:1":    true,
		"http://[::1]:1":        true,
		"http://localhost.evil": false,
		"http://10.0.0.1:1":     false,
		"ftp://127.0.0.1":       false,
		"not a url":             false,
	} {
		if got := isLoopbackURL(raw); got != want {
			t.Errorf("isLoopbackURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestAgentErrorsAndValidation(t *testing.T) {
	fake := &fakeChat{}
	agent, store, reg, _ := newTestAgent(t, AgentOptions{Chat: fake})

	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "   \n", Model: "openai/test-model"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("blank prompt err = %v", err)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/test-model", ConversationID: "missing"}); !errors.Is(err, ErrInvalidInput) && !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing conversation err = %v", err)
	}

	// Model without a vault key.
	noKey := testAgentProfile("openai/no-key", "openai")
	noKey.VaultKeyID = ""
	if _, err := reg.Upsert(noKey); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/no-key"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("no-key err = %v", err)
	}

	// Chat transport error propagates.
	chatErr := errors.New("provider down")
	fake.err = chatErr
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/test-model"}); !errors.Is(err, chatErr) {
		t.Fatalf("chat error = %v", err)
	}
	fake.err = nil

	// Empty final response.
	fake.responses = []vault.ChatResponse{{Text: "   ", Provider: "openai"}}
	if _, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "hi", Model: "openai/test-model"}); !errors.Is(err, ErrEmptyModelResponse) {
		t.Fatalf("empty response err = %v", err)
	}

	// NewAgent validation.
	if _, err := NewAgent(AgentOptions{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty opts err = %v", err)
	}
	if _, err := NewAgent(AgentOptions{Store: store, Models: reg, Chat: fake, MaxIterations: -1}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad iterations err = %v", err)
	}

	// Title derivation.
	if got := titleFromPrompt("  hello\nworld"); got != "hello" {
		t.Fatalf("title = %q", got)
	}
	if got := titleFromPrompt("\x00\t\n"); got != "Untitled" {
		t.Fatalf("blank title = %q", got)
	}
	if got := titleFromPrompt(strings.Repeat("a", 200)); len([]rune(got)) != agentTitleMaxRunes {
		t.Fatalf("long title len = %d", len([]rune(got)))
	}

	// No secret-like content in any transcript file.
	root := store.DataDir()
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(path, ".jsonl") {
			raw, _ := os.ReadFile(path)
			if strings.Contains(string(raw), "search-secret-value") {
				t.Errorf("transcript %s leaked secret", path)
			}
		}
		return nil
	})
}
