package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

func typeText(m Model, text string) Model {
	for _, r := range text {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = next.(Model)
	}
	return m
}

func pressKey(m Model, t tea.KeyType) (Model, tea.Cmd) {
	next, cmd := m.Update(tea.KeyMsg{Type: t})
	return next.(Model), cmd
}

func apply(m Model, msg tea.Msg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func newTestModel(t *testing.T, run func(context.Context, daemon.TurnInput) (daemon.TurnResult, error)) Model {
	t.Helper()
	return NewModel(Options{
		Cwd:     t.TempDir(),
		RunTurn: run,
		Control: NewControl("default"),
	})
}

func TestTUIInputTurnAndHistory(t *testing.T) {
	var gotPrompt, gotConv, gotModel string
	m := newTestModel(t, func(_ context.Context, in daemon.TurnInput) (daemon.TurnResult, error) {
		gotPrompt, gotConv, gotModel = in.Prompt, in.ConversationID, in.Model
		return daemon.TurnResult{ConversationID: "conv-1", Text: "answer text", ModelID: "openai/test", Auto: true, Attribution: "Auto -> openai/test", CostUSD: 0.001}, nil
	})
	m = typeText(m, "hello")
	if !strings.Contains(m.View(), "[default] > hello") {
		t.Fatalf("view=%q", m.View())
	}
	m, cmd := pressKey(m, tea.KeyEnter)
	if cmd == nil || !m.busy {
		t.Fatalf("expected busy turn cmd")
	}
	msg := cmd()
	m, _ = apply(m, msg)
	if m.busy || gotPrompt != "hello" || m.convID != "conv-1" {
		t.Fatalf("busy=%v prompt=%q conv=%q", m.busy, gotPrompt, m.convID)
	}
	_ = gotConv
	_ = gotModel
	view := m.View()
	if !strings.Contains(view, "> hello") || !strings.Contains(view, "Auto -> openai/test") || !strings.Contains(view, "answer text") {
		t.Fatalf("view after turn = %q", view)
	}
	// History recall.
	m, _ = pressKey(m, tea.KeyUp)
	if m.input != "hello" {
		t.Fatalf("history input=%q", m.input)
	}
	// Ctrl+O toggles trajectory.
	m, _ = pressKey(m, tea.KeyCtrlO)
	if m.trajectory {
		t.Fatal("trajectory should toggle off")
	}
	// Ctrl+C cancels when busy.
	m = typeText(m, "second")
	m, _ = pressKey(m, tea.KeyEnter)
	if !m.busy || m.cancel == nil {
		t.Fatal("expected busy second turn")
	}
	m, _ = pressKey(m, tea.KeyCtrlC)
	if m.busy != true {
		t.Fatal("cancelling should wait for turn done")
	}
	// Ctrl+D exits when input empty.
	m.input = ""
	m, cmd = pressKey(m, tea.KeyCtrlD)
	if cmd == nil || !m.quitting {
		t.Fatal("ctrl+d should quit")
	}
}

func TestTUISlashCommandsAndPlanMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conv, _ := store.CreateConversation(daemon.CreateConversationInput{Title: "Hi", Model: "auto"})
	reg, _ := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if _, err := reg.Upsert(daemon.ModelProfile{ID: "openai/test", Label: "T", ProviderAdapter: "openai", VaultKeyID: "11111111-1111-4111-8111-111111111111", ModelSlug: "m"}); err != nil {
		t.Fatal(err)
	}
	var modes []string
	m := NewModel(Options{
		Cwd: t.TempDir(), Store: store, Registry: reg, Control: NewControl("default"),
		SetMode: func(mode string) { modes = append(modes, mode) },
		RunTurn: func(_ context.Context, in daemon.TurnInput) (daemon.TurnResult, error) {
			return daemon.TurnResult{ConversationID: "conv-plan", Text: "plan result"}, nil
		},
	})
	// /help
	m = typeText(m, "/help")
	m, cmd := pressKey(m, tea.KeyEnter)
	if cmd != nil || !strings.Contains(m.View(), "/review") {
		t.Fatalf("help view=%q", m.View())
	}
	// /model sets session model.
	m = typeText(m, "/model openai/test")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.model != "openai/test" || !strings.Contains(m.View(), "session model: openai/test") {
		t.Fatalf("model=%q view=%q", m.model, m.View())
	}
	// /resume switches conversation.
	m = typeText(m, "/resume "+conv.ID)
	m, _ = pressKey(m, tea.KeyEnter)
	if m.convID != conv.ID || !strings.Contains(m.View(), "resumed conversation") {
		t.Fatalf("conv=%q view=%q", m.convID, m.View())
	}
	// /clear starts fresh conversation.
	m = typeText(m, "/clear")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.convID != "" || !strings.Contains(m.View(), "new conversation") {
		t.Fatalf("clear conv=%q view=%q", m.convID, m.View())
	}
	// Shift+Tab cycles mode.
	m, _ = pressKey(m, tea.KeyShiftTab)
	if m.mode != "accept-edits" || len(modes) != 1 || modes[0] != "accept-edits" {
		t.Fatalf("mode=%q modes=%v", m.mode, modes)
	}
	// /plan forces plan mode for the turn then restores.
	m = typeText(m, "/plan design it")
	m, cmd = pressKey(m, tea.KeyEnter)
	if cmd == nil || m.mode != "plan" || len(modes) < 2 || modes[len(modes)-1] != "plan" {
		t.Fatalf("plan start mode=%q modes=%v", m.mode, modes)
	}
	m, _ = apply(m, cmd())
	if m.mode != "accept-edits" || modes[len(modes)-1] != "accept-edits" {
		t.Fatalf("plan restore mode=%q modes=%v", m.mode, modes)
	}
	// /exit returns Quit.
	m = typeText(m, "/exit")
	m, cmd = pressKey(m, tea.KeyEnter)
	if cmd == nil || !m.quitting {
		t.Fatal("/exit should quit")
	}
}

func TestTUIApprovalsCompactionAndAgentView(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c1, _ := store.CreateConversation(daemon.CreateConversationInput{Title: "First", Model: "auto"})
	if _, err := store.CreateConversation(daemon.CreateConversationInput{Title: "Second", Model: "auto"}); err != nil {
		t.Fatal(err)
	}
	ctrl := NewControl("default")
	inbox := make(chan tea.Msg, 4)
	ctrl.SetEmitter(func(msg tea.Msg) { inbox <- msg })
	m := NewModel(Options{Cwd: t.TempDir(), Store: store, Control: ctrl})
	// Approval request round-trip.
	result := make(chan bool, 1)
	go func() {
		ok, _ := ctrl.Approver(context.Background(), daemon.PermissionRequest{Action: "write_file", Target: "x"}, daemon.Decision{Reason: "no rule"})
		result <- ok
	}()
	msg := <-inbox
	m, _ = apply(m, msg)
	if !strings.Contains(m.View(), "Approval required") || m.pendingApprove == nil {
		t.Fatalf("approval view=%q", m.View())
	}
	m, _ = apply(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	select {
	case ok := <-result:
		if !ok {
			t.Fatal("approval should be true")
		}
	case <-time.After(time.Second):
		t.Fatal("approval reply timeout")
	}
	if m.pendingApprove != nil {
		t.Fatal("approval should be cleared")
	}
	// Compaction ask: compact now.
	decCh := make(chan daemon.CompactionDecision, 1)
	go func() {
		d, _ := ctrl.CompactionAsker(context.Background(), daemon.CompactionAskInfo{EstimatedTokens: 90, Ceiling: 100, ThresholdPct: 85, EntryCount: 3})
		decCh <- d
	}()
	msg = <-inbox
	m, _ = apply(m, msg)
	if !strings.Contains(m.View(), "Compact Now") {
		t.Fatalf("ask view=%q", m.View())
	}
	m, _ = apply(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	if d := <-decCh; d.Action != daemon.CompactionActionCompactNow {
		t.Fatalf("decision = %+v", d)
	}
	// Compaction ask: partial range requires second input.
	go func() {
		d, _ := ctrl.CompactionAsker(context.Background(), daemon.CompactionAskInfo{EstimatedTokens: 90, Ceiling: 100, ThresholdPct: 85, EntryCount: 4})
		decCh <- d
	}()
	msg = <-inbox
	m, _ = apply(m, msg)
	m, _ = apply(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	if !m.askRange {
		t.Fatal("expected range input")
	}
	m = typeText(m, "0-2")
	m, _ = pressKey(m, tea.KeyEnter)
	if d := <-decCh; d.Action != daemon.CompactionActionSummarizePartial || d.FromIndex != 0 || d.ToIndex != 2 {
		t.Fatalf("partial decision = %+v", d)
	}
	// Event rendering.
	m, _ = apply(m, EventMsg{Event: daemon.TurnEvent{Type: daemon.EventToolCall, ToolName: "read_file", ToolArguments: []byte(`{"path":"a"}`)}})
	m, _ = apply(m, EventMsg{Event: daemon.TurnEvent{Type: daemon.EventCheckpoint, CheckpointID: "abcdef123456", TurnIndex: 1}})
	view := m.View()
	if !strings.Contains(view, "→ tool read_file") || !strings.Contains(view, "↺ checkpoint abcdef12") {
		t.Fatalf("event view=%q", view)
	}
	// Agent view toggle, navigate, open conversation.
	m, _ = apply(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("["), Alt: true})
	if m.viewMode != "agentview" || !strings.Contains(m.View(), "Agent View") || len(m.conversations) != 2 {
		t.Fatalf("agent view mode=%q view=%q", m.viewMode, m.View())
	}
	m, _ = pressKey(m, tea.KeyDown)
	m, _ = pressKey(m, tea.KeyEnter)
	if m.viewMode != "chat" || m.convID == "" {
		t.Fatalf("switched conv=%q a=%q", m.convID, c1.ID)
	}
}

func TestTUIPickersAndRewind(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	conv, _ := store.CreateConversation(daemon.CreateConversationInput{Title: "Pick me", Model: "auto"})
	reg, _ := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if _, err := reg.Upsert(daemon.ModelProfile{ID: "openai/test", Label: "T", ProviderAdapter: "openai", VaultKeyID: "11111111-1111-4111-8111-111111111111", ModelSlug: "m"}); err != nil {
		t.Fatal(err)
	}
	rewound := ""
	m := NewModel(Options{
		Cwd: t.TempDir(), Store: store, Registry: reg, Control: NewControl("default"),
		ListCheckpoints: func() ([]daemon.Checkpoint, error) {
			return []daemon.Checkpoint{{ID: "cp-1", TurnIndex: 2, CreatedAt: time.Now()}}, nil
		},
		Rewind: func(_ context.Context, id, mode string) (string, error) {
			rewound = id + ":" + mode
			return "Rewind complete", nil
		},
	})
	// /model picker
	m = typeText(m, "/model")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.pickerKind != "model" || !strings.Contains(m.View(), "[1] auto (Auto router)") || !strings.Contains(m.View(), "[2] openai/test") {
		t.Fatalf("model picker kind=%q view=%q", m.pickerKind, m.View())
	}
	m = typeText(m, "2")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.model != "openai/test" || m.pickerKind != "" {
		t.Fatalf("model=%q picker=%q", m.model, m.pickerKind)
	}
	// /resume picker
	m = typeText(m, "/resume")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.pickerKind != "resume" || !strings.Contains(m.View(), "Pick me") {
		t.Fatalf("resume picker kind=%q view=%q", m.pickerKind, m.View())
	}
	m = typeText(m, "1")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.convID != conv.ID {
		t.Fatalf("resumed conv=%q", m.convID)
	}
	// /rewind picker: select checkpoint then summarize_tail.
	m = typeText(m, "/rewind")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.pickerKind != "rewind" || !strings.Contains(m.View(), "cp-1") {
		t.Fatalf("rewind picker kind=%q view=%q", m.pickerKind, m.View())
	}
	m = typeText(m, "1")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.pickerKind != "rewind-action" || !strings.Contains(m.View(), "Summarize from here to latest") {
		t.Fatalf("rewind action kind=%q view=%q", m.pickerKind, m.View())
	}
	m = typeText(m, "4")
	m, cmd := pressKey(m, tea.KeyEnter)
	if cmd == nil || !m.busy {
		t.Fatal("expected rewind cmd")
	}
	m, _ = apply(m, cmd())
	if m.busy || rewound != "cp-1:summarize_tail" || !strings.Contains(m.View(), "Rewind complete") {
		t.Fatalf("rewound=%q busy=%v view=%q", rewound, m.busy, m.View())
	}
	// Invalid picker number and Esc cancel.
	m = typeText(m, "/model")
	m, _ = pressKey(m, tea.KeyEnter)
	m = typeText(m, "9")
	m, _ = pressKey(m, tea.KeyEnter)
	if m.pickerKind != "model" || !strings.Contains(m.View(), "invalid selection") {
		t.Fatalf("invalid selection view=%q", m.View())
	}
	m, _ = pressKey(m, tea.KeyEsc)
	if m.pickerKind != "" {
		t.Fatalf("esc picker=%q", m.pickerKind)
	}
}
