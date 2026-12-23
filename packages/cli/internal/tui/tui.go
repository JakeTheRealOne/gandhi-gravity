// Package tui implements the interactive terminal UI (A7.3) built on Bubble Tea.
package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/diag"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/slashcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

// Control bridges the agent runtime (tool approvals, compaction asks, turn
// events) to the Bubble Tea program.
type Control struct {
	mu      sync.Mutex
	emitter func(tea.Msg)
	always  bool
	mode    string
}

func NewControl(initialMode string) *Control {
	if initialMode == "" {
		initialMode = "default"
	}
	return &Control{mode: initialMode}
}

func (c *Control) SetEmitter(f func(tea.Msg)) {
	c.mu.Lock()
	c.emitter = f
	c.mu.Unlock()
}
func (c *Control) emit(msg tea.Msg) {
	c.mu.Lock()
	f := c.emitter
	c.mu.Unlock()
	if f != nil {
		f(msg)
	}
}
func (c *Control) Mode() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mode
}
func (c *Control) SetMode(m string) {
	c.mu.Lock()
	c.mode = m
	c.mu.Unlock()
}
func (c *Control) SetAlwaysApprove(v bool) {
	c.mu.Lock()
	c.always = v
	c.mu.Unlock()
}

// ApprovalMsg asks the UI for a y/n/always decision.
type ApprovalMsg struct {
	Request  daemon.PermissionRequest
	Decision daemon.Decision
	Reply    chan bool
}

func (c *Control) Approver(ctx context.Context, req daemon.PermissionRequest, d daemon.Decision) (bool, error) {
	c.mu.Lock()
	always := c.always
	c.mu.Unlock()
	if always {
		return true, nil
	}
	reply := make(chan bool, 1)
	c.emit(ApprovalMsg{Request: req, Decision: d, Reply: reply})
	select {
	case ok := <-reply:
		return ok, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// CompactionAskMsg asks the UI for a compaction decision.
type CompactionAskMsg struct {
	Info  daemon.CompactionAskInfo
	Reply chan daemon.CompactionDecision
}

func (c *Control) CompactionAsker(ctx context.Context, info daemon.CompactionAskInfo) (daemon.CompactionDecision, error) {
	reply := make(chan daemon.CompactionDecision, 1)
	c.emit(CompactionAskMsg{Info: info, Reply: reply})
	select {
	case d := <-reply:
		return d, nil
	case <-ctx.Done():
		return daemon.CompactionDecision{}, ctx.Err()
	}
}

// EventMsg carries an agent turn event.
type EventMsg struct{ Event daemon.TurnEvent }

func (c *Control) OnEvent(ev daemon.TurnEvent) { c.emit(EventMsg{Event: ev}) }

// TurnDoneMsg is delivered when an async turn finishes.
type TurnDoneMsg struct {
	Result daemon.TurnResult
	Err    error
}

type InitialPromptMsg struct{ Text string }

// Options configures the TUI session.
type Options struct {
	Cwd             string
	Store           *daemon.Store
	Registry        *daemon.ModelRegistry
	RunTurn         func(ctx context.Context, in daemon.TurnInput) (daemon.TurnResult, error)
	Control         *Control
	Model           string
	Mode            string
	ConversationID  string
	InitialPrompt   string
	AltScreen       bool
	NoColor         bool
	KeybindingsPath string
	DraftsDir       string
	Input           io.Reader
	Output          io.Writer
	SetMode         func(mode string)
	ListCheckpoints func() ([]daemon.Checkpoint, error)
	Rewind          func(ctx context.Context, checkpointID, mode string) (string, error)
}

type Model struct {
	opts           Options
	input          string
	history        []string
	histIdx        int
	lines          []string
	busy           bool
	cancel         context.CancelFunc
	convID         string
	model          string
	mode           string
	pendingApprove *ApprovalMsg
	pendingAsk     *CompactionAskMsg
	askRange       bool
	viewMode       string
	conversations  []daemon.Conversation
	viewSel        int
	trajectory     bool
	quitting       bool
	planRestore    string
	pickerKind     string
	pickerItems    []string
	pickerLabels   []string
	pickedCheck    string
	color          bool
	colorLevel     int
	width          int
	convTitle      string
	keyExit        string
	keyCancel      string
	keyEscape      string
	keyEnter       string
	keyMode        string
	keyTraj        string
	keyAgentView   string
	keyRename      string
	keyDelete      string
	keyGroup       string
	projRenameID   string
	projDeleteID   string
	groupWorkspace bool
}

type rewindDoneMsg struct {
	text string
	err  error
}

func NewModel(opts Options) Model {
	m := Model{
		opts: opts, convID: opts.ConversationID, model: opts.Model, mode: opts.Mode,
		viewMode: "chat", trajectory: true,
		color:   !opts.NoColor && os.Getenv("NO_COLOR") == "",
		keyExit: "ctrl+d", keyCancel: "ctrl+c", keyEscape: "esc", keyEnter: "enter",
		keyMode: "shift+tab", keyTraj: "ctrl+o", keyAgentView: "alt+[",
		keyRename: "f2", keyDelete: "f4", keyGroup: "ctrl+f",
	}
	if m.mode == "" {
		m.mode = "default"
	}
	if opts.NoColor {
		m.colorLevel = 0
	}
	m.color = m.colorLevel > 0
	m.loadKeybindings()
	m.syncConvTitle()
	m.loadDraft()
	m.loadTranscript()
	return m
}

func (m *Model) draftPath() string {
	dir := m.opts.DraftsDir
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".gandhi-gravity", "cli", "drafts")
	}
	name := "new"
	if id := strings.TrimSpace(m.convID); id != "" {
		clean := true
		for _, r := range id {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				clean = false
				break
			}
		}
		if clean && len(id) <= 100 {
			name = id
		}
	}
	return filepath.Join(dir, name+".txt")
}

func (m *Model) loadDraft() {
	if m.input != "" {
		return
	}
	path := m.draftPath()
	if path == "" {
		return
	}
	if raw, err := os.ReadFile(path); err == nil {
		if len(raw) > 16<<10 {
			raw = raw[:16<<10]
		}
		m.input = string(raw)
	}
}

func (m *Model) saveDraft() {
	path := m.draftPath()
	if path == "" {
		return
	}
	if m.input == "" {
		_ = os.Remove(path)
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".draft-*")
	if err != nil {
		return
	}
	name := tmp.Name()
	defer os.Remove(name)
	_ = tmp.Chmod(0o600)
	_, _ = tmp.WriteString(m.input)
	_ = tmp.Close()
	_ = os.Rename(name, path)
}

func (m *Model) syncConvTitle() {
	m.convTitle = ""
	if m.opts.Store != nil && strings.TrimSpace(m.convID) != "" {
		if c, err := m.opts.Store.GetConversation(m.convID); err == nil {
			m.convTitle = c.Title
		}
	}
}

// loadKeybindings reads ~/.gandhi-gravity/cli/keybindings.json
// ({"bindings":{"cli.exit":"ctrl+d",...}}); invalid/missing files fall back to defaults.
func (m *Model) loadKeybindings() {
	path := m.opts.KeybindingsPath
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		path = filepath.Join(home, ".gandhi-gravity", "cli", "keybindings.json")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc struct {
		Bindings map[string]string `json:"bindings"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		_ = os.Rename(path, fmt.Sprintf("%s.corrupted.%d", path, time.Now().Unix()))
		return
	}
	if len(doc.Bindings) == 0 {
		return
	}
	used := map[string]string{}
	set := func(dst *string, keys ...string) {
		for _, k := range keys {
			v := strings.ToLower(strings.TrimSpace(doc.Bindings[k]))
			if v == "" {
				continue
			}
			if owner, exists := used[v]; exists && owner != k {
				continue // conflicting duplicate binding: keep the first action
			}
			used[v] = k
			*dst = v
			return
		}
	}
	set(&m.keyExit, "cli.exit", "exit")
	set(&m.keyCancel, "cli.cancel", "cancel")
	set(&m.keyEscape, "cli.escape", "escape")
	set(&m.keyEnter, "cli.enter", "send")
	set(&m.keyMode, "mode.cycle", "nextMode")
	set(&m.keyTraj, "trajectory", "toggleTrajectory")
	set(&m.keyAgentView, "agentView", "agent.view")
	set(&m.keyRename, "resume.rename", "rename")
	set(&m.keyDelete, "resume.delete", "delete")
	set(&m.keyGroup, "resume.group", "group")
}

func (m *Model) loadTranscript() {
	if m.opts.Store == nil || strings.TrimSpace(m.convID) == "" {
		return
	}
	entries, err := m.opts.Store.ReadTranscript(m.convID)
	if err != nil {
		return
	}
	start := 0
	if len(entries) > 12 {
		start = len(entries) - 12
	}
	m.lines = append(m.lines, fmt.Sprintf("— resumed conversation %s —", m.convID))
	for _, e := range entries[start:] {
		m.lines = append(m.lines, fmt.Sprintf("[%s] %s", e.Role, singleLine(e.Text)))
	}
}

func singleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Join(strings.Fields(s), " ")
}

func (m Model) Init() tea.Cmd {
	if strings.TrimSpace(m.opts.InitialPrompt) != "" {
		text := m.opts.InitialPrompt
		return func() tea.Msg { return InitialPromptMsg{Text: text} }
	}
	return nil
}

const maxTUILines = 2000

func detectColorLevel(getenv func(string) string) int {
	if getenv("NO_COLOR") != "" {
		return 0
	}
	term := strings.ToLower(getenv("TERM"))
	if term == "dumb" {
		return 0
	}
	colorterm := strings.ToLower(getenv("COLORTERM"))
	if colorterm == "truecolor" || colorterm == "24bit" || getenv("WT_SESSION") != "" {
		return 3
	}
	if strings.Contains(term, "256color") {
		return 2
	}
	if strings.Contains(term, "color") || strings.Contains(term, "xterm") || term == "screen" || term == "tmux" {
		return 2
	}
	return 1
}

// sanitizeTerminal strips ESC/C0/C1 control sequences and normalizes tabs so
// untrusted model/tool/provider output cannot inject terminal escapes.
func sanitizeTerminal(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 0x1b, r == 0x7f:
			continue
		case r == '\r':
			continue
		case r == '\t':
			b.WriteString("  ")
		case r == '\n':
			b.WriteByte('\n')
		case r < 0x20, r >= 0x80 && r <= 0x9f:
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func truncateDisplay(s string, width int) string {
	if width <= 0 {
		return s
	}
	if runewidth.StringWidth(s) <= width {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := runewidth.RuneWidth(r)
		if used+w > width-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.safeUpdate(msg)
	if mm, ok := next.(Model); ok {
		if mm.input != m.input {
			mm.saveDraft()
		}
		if mm.quitting {
			mm.shutdown()
		}
		if len(mm.lines) > maxTUILines {
			mm.lines = append([]string(nil), mm.lines[len(mm.lines)-maxTUILines:]...)
		}
		next = mm
	}
	return next, cmd
}

func (m Model) safeUpdate(msg tea.Msg) (next tea.Model, cmd tea.Cmd) {
	defer func() {
		if r := recover(); r != nil {
			diag.LogCrash("tui.update", r)
			m.lines = append(m.lines, fmt.Sprintf("error: TUI recovered from panic: %v", r))
			next, cmd = m, nil
		}
	}()
	return m.rawUpdate(msg)
}

func (m *Model) shutdown() {
	m.saveDraft()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.pendingApprove != nil {
		select {
		case m.pendingApprove.Reply <- false:
		default:
		}
		m.pendingApprove = nil
	}
	if m.pendingAsk != nil {
		select {
		case m.pendingAsk.Reply <- daemon.CompactionDecision{Action: daemon.CompactionActionContinue}:
		default:
		}
		m.pendingAsk = nil
	}
}

func (m Model) View() (out string) {
	defer func() {
		if r := recover(); r != nil {
			diag.LogCrash("tui.view", r)
			out = fmt.Sprintf("Gandhi Gravity — TUI error: %v\n", r)
		}
	}()
	return m.rawView()
}

func (m Model) rawUpdate(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case InitialPromptMsg:
		return m.submit(msg.Text)
	case rewindDoneMsg:
		m.busy = false
		m.lines = nil
		m.loadTranscript()
		if msg.err != nil {
			m.lines = append(m.lines, "error: "+msg.err.Error())
		} else if msg.text != "" {
			m.lines = append(m.lines, msg.text)
		}
		return m, nil
	case EventMsg:
		m.handleEvent(msg.Event)
		return m, nil
	case ApprovalMsg:
		mm := msg
		m.pendingApprove = &mm
		return m, nil
	case CompactionAskMsg:
		mm := msg
		m.pendingAsk = &mm
		m.askRange = false
		m.input = ""
		return m, nil
	case TurnDoneMsg:
		m.busy = false
		m.cancel = nil
		if msg.Result.ConversationID != "" {
			m.convID = msg.Result.ConversationID
			m.syncConvTitle()
		}
		if m.planRestore != "" {
			restore := m.planRestore
			m.planRestore = ""
			m.applyMode(restore)
		}
		if msg.Err != nil {
			m.lines = append(m.lines, "error: "+msg.Err.Error())
		} else {
			if msg.Result.Text != "" {
				m.lines = append(m.lines, renderMarkdown(msg.Result.Text, m.width)...)
			}
			badge := msg.Result.Attribution
			if badge == "" {
				badge = "Model -> " + msg.Result.ModelID
			}
			m.lines = append(m.lines, fmt.Sprintf("%s | in=%d out=%d cacheRead=%d | $%.6f",
				badge, msg.Result.Usage.InputTokens, msg.Result.Usage.OutputTokens, msg.Result.Usage.CacheReadTokens, msg.Result.CostUSD))
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == m.keyExit && m.input == "" {
		m.quitting = true
		m.shutdown()
		return m, tea.Quit
	}
	if m.pendingApprove != nil {
		p := m.pendingApprove
		switch key {
		case "y", "Y", "enter":
			m.pendingApprove = nil
			p.Reply <- true
		case "n", "N", "esc", "ctrl+c":
			m.pendingApprove = nil
			p.Reply <- false
		case "A":
			m.pendingApprove = nil
			m.opts.Control.SetAlwaysApprove(true)
			p.Reply <- true
			m.lines = append(m.lines, "— approvals set to always for this session —")
		}
		return m, nil
	}
	if m.pendingAsk != nil {
		p := m.pendingAsk
		if m.askRange {
			switch msg.Type {
			case tea.KeyEnter:
				text := strings.TrimSpace(m.input)
				m.input = ""
				parts := strings.FieldsFunc(text, func(r rune) bool { return r == '-' || r == ',' || r == ' ' })
				if len(parts) != 2 {
					m.lines = append(m.lines, "invalid range (use FROM-TO, e.g. 0-3)")
					return m, nil
				}
				var from, to int
				if _, err := fmt.Sscanf(parts[0]+" "+parts[1], "%d %d", &from, &to); err != nil || from < 0 || to < from || to >= p.Info.EntryCount {
					m.lines = append(m.lines, fmt.Sprintf("invalid range (0-%d)", p.Info.EntryCount-1))
					return m, nil
				}
				m.pendingAsk = nil
				m.askRange = false
				p.Reply <- daemon.CompactionDecision{Action: daemon.CompactionActionSummarizePartial, FromIndex: from, ToIndex: to}
				return m, nil
			case tea.KeyBackspace:
				if m.input != "" {
					m.input = m.input[:len(m.input)-1]
				}
				return m, nil
			case tea.KeyRunes:
				m.input += string(msg.Runes)
				return m, nil
			}
			return m, nil
		}
		switch key {
		case "1":
			m.pendingAsk = nil
			p.Reply <- daemon.CompactionDecision{Action: daemon.CompactionActionCompactNow}
		case "2":
			m.askRange = true
			m.input = ""
		case "3", "esc":
			m.pendingAsk = nil
			p.Reply <- daemon.CompactionDecision{Action: daemon.CompactionActionContinue}
		}
		return m, nil
	}
	if m.pickerKind != "" {
		return m.handlePickerKey(msg)
	}
	if m.viewMode == "agentview" {
		if m.projRenameID != "" {
			switch msg.Type {
			case tea.KeyEsc:
				m.projRenameID = ""
				m.input = ""
				m.lines = append(m.lines, "— rename cancelled —")
			case tea.KeyBackspace:
				if m.input != "" {
					r := []rune(m.input)
					m.input = string(r[:len(r)-1])
				}
			case tea.KeyRunes:
				m.input += string(msg.Runes)
			case tea.KeySpace:
				m.input += " "
			case tea.KeyEnter:
				title := strings.TrimSpace(m.input)
				m.input = ""
				id := m.projRenameID
				m.projRenameID = ""
				if title != "" && m.opts.Store != nil {
					if _, err := m.opts.Store.UpdateConversation(id, daemon.UpdateAnnotations{Title: &title}); err != nil {
						m.lines = append(m.lines, "error: "+err.Error())
					} else {
						m.lines = append(m.lines, "— renamed conversation to "+title+" —")
					}
				}
				m.reloadAgentView()
			}
			return m, nil
		}
		if m.projDeleteID != "" {
			switch {
			case key == "y" || key == "Y" || key == "enter":
				id := m.projDeleteID
				m.projDeleteID = ""
				if m.opts.Store != nil {
					if err := m.opts.Store.DeleteConversation(id); err != nil {
						m.lines = append(m.lines, "error: "+err.Error())
					} else {
						m.lines = append(m.lines, "— deleted conversation —")
					}
				}
				m.reloadAgentView()
				if m.convID == id {
					m.convID = ""
					m.convTitle = ""
				}
			default:
				m.projDeleteID = ""
				m.lines = append(m.lines, "— delete cancelled —")
			}
			return m, nil
		}
		switch key {
		case "up", "k":
			if m.viewSel > 0 {
				m.viewSel--
			}
		case "down", "j":
			if m.viewSel < len(m.conversations)-1 {
				m.viewSel++
			}
		case m.keyGroup:
			m.groupWorkspace = !m.groupWorkspace
		case m.keyRename:
			if m.viewSel < len(m.conversations) {
				m.projRenameID = m.conversations[m.viewSel].ID
				m.input = ""
			}
		case m.keyDelete:
			if m.viewSel < len(m.conversations) {
				m.projDeleteID = m.conversations[m.viewSel].ID
			}
		case "enter":
			if m.viewSel < len(m.conversations) {
				m.convID = m.conversations[m.viewSel].ID
				m.lines = nil
				m.syncConvTitle()
				m.loadTranscript()
				m.viewMode = "chat"
			}
		case "esc", m.keyAgentView, "alt+]":
			m.viewMode = "chat"
		}
		return m, nil
	}
	switch key {
	case m.keyExit:
		if m.input == "" {
			m.quitting = true
			return m, tea.Quit
		}
	case m.keyCancel:
		if m.busy && m.cancel != nil {
			m.cancel()
			m.lines = append(m.lines, "— cancelling turn —")
			return m, nil
		}
		m.input = ""
	case m.keyEscape:
		m.input = ""
	case m.keyMode:
		m.cycleMode()
	case m.keyAgentView, "alt+]":
		m.openAgentView()
	case m.keyTraj:
		m.trajectory = !m.trajectory
	case "up":
		if len(m.history) > 0 {
			if m.histIdx == 0 || m.histIdx > len(m.history) {
				m.histIdx = len(m.history) - 1
			} else if m.histIdx > 0 {
				m.histIdx--
			}
			m.input = m.history[m.histIdx]
		}
	case "down":
		if m.histIdx < len(m.history)-1 {
			m.histIdx++
			m.input = m.history[m.histIdx]
		} else {
			m.histIdx = len(m.history)
			m.input = ""
		}
	case m.keyEnter:
		text := strings.TrimSpace(m.input)
		if text == "" {
			return m, nil
		}
		if m.busy {
			m.lines = append(m.lines, "— turn in progress; wait or Ctrl+C to cancel —")
			return m, nil
		}
		m.input = ""
		m.saveDraft()
		m.history = append(m.history, text)
		m.histIdx = len(m.history)
		return m.submit(text)
	case "backspace", "ctrl+h":
		if m.input != "" {
			r := []rune(m.input)
			m.input = string(r[:len(r)-1])
		}
	case "ctrl+u":
		m.input = ""
	case "space":
		m.input += " "
	default:
		if msg.Type == tea.KeyRunes {
			m.input += string(msg.Runes)
		}
	}
	return m, nil
}

func (m *Model) applyMode(next string) {
	m.mode = next
	if m.opts.SetMode != nil {
		m.opts.SetMode(next)
	}
	if m.opts.Control != nil {
		m.opts.Control.SetMode(next)
	}
}

func (m *Model) cycleMode() {
	order := []string{"default", "accept-edits", "auto", "plan"}
	next := "default"
	for i, mo := range order {
		if mo == m.mode {
			next = order[(i+1)%len(order)]
			break
		}
	}
	m.applyMode(next)
	m.lines = append(m.lines, "— mode: "+next+" —")
}

func (m *Model) reloadAgentView() {
	if m.opts.Store == nil {
		return
	}
	if out, err := m.opts.Store.ListConversations(daemon.ListConversationsInput{PageSize: 20}); err == nil {
		m.conversations = out.Conversations
		if m.viewSel >= len(m.conversations) {
			m.viewSel = len(m.conversations) - 1
			if m.viewSel < 0 {
				m.viewSel = 0
			}
		}
	}
}

func (m *Model) openAgentView() {
	m.viewMode = "agentview"
	m.viewSel = 0
	m.pendingApprove = nil
	m.pickerKind = ""
	m.reloadAgentView()
}

func (m Model) submit(text string) (tea.Model, tea.Cmd) {
	if strings.HasPrefix(text, "/") {
		if name, args, ok := slashcmd.Parse(text); ok {
			switch name {
			case "exit":
				m.quitting = true
				return m, tea.Quit
			case "clear":
				m.lines = nil
				m.convID = ""
				m.convTitle = ""
				m.lines = append(m.lines, "— new conversation —")
				return m, nil
			case "model":
				if len(args) == 0 && m.opts.Registry != nil {
					cfg, err := m.opts.Registry.Load()
					if err != nil {
						m.lines = append(m.lines, "error: "+err.Error())
						return m, nil
					}
					items := []string{"auto"}
					labels := []string{"auto (Auto router)"}
					for _, p := range cfg.Models {
						items = append(items, p.ID)
						labels = append(labels, p.ID)
					}
					m.startPicker("model", "Select session model:", items, labels)
					return m, nil
				}
				if len(args) >= 2 && args[0] != "router" && m.opts.Registry != nil {
					if _, err := m.opts.Registry.Get(args[0]); err != nil {
						m.lines = append(m.lines, "error: "+err.Error())
						return m, nil
					}
					return m.startTurnWithModel(strings.Join(args[1:], " "), args[0])
				}
				if len(args) == 1 && args[0] != "router" && m.opts.Registry != nil {
					if _, err := m.opts.Registry.Get(args[0]); err != nil {
						m.lines = append(m.lines, "error: "+err.Error())
						return m, nil
					}
					m.model = args[0]
					m.lines = append(m.lines, "— session model: "+m.model+" —")
					return m, nil
				}
			case "resume":
				if len(args) == 0 && m.opts.Store != nil {
					out, err := m.opts.Store.ListConversations(daemon.ListConversationsInput{PageSize: 20})
					if err != nil {
						m.lines = append(m.lines, "error: "+err.Error())
						return m, nil
					}
					if len(out.Conversations) == 0 {
						m.lines = append(m.lines, "No conversations to resume.")
						return m, nil
					}
					items, labels := make([]string, len(out.Conversations)), make([]string, len(out.Conversations))
					for i, c := range out.Conversations {
						items[i] = c.ID
						labels[i] = c.Title + " (" + c.Model + ")"
					}
					m.startPicker("resume", "Resume conversation:", items, labels)
					return m, nil
				}
				if len(args) == 1 {
					if m.opts.Store != nil {
						if c, err := m.opts.Store.GetConversation(args[0]); err == nil {
							m.convID = c.ID
							m.lines = nil
							m.loadTranscript()
							return m, nil
						} else {
							m.lines = append(m.lines, "error: "+err.Error())
							return m, nil
						}
					}
				}
			case "rewind":
				if len(args) == 0 && m.opts.ListCheckpoints != nil {
					cps, err := m.opts.ListCheckpoints()
					if err != nil {
						m.lines = append(m.lines, "error: "+err.Error())
						return m, nil
					}
					if len(cps) == 0 {
						m.lines = append(m.lines, "No checkpoints available.")
						return m, nil
					}
					if len(cps) > 15 {
						cps = cps[:15]
					}
					items, labels := make([]string, len(cps)), make([]string, len(cps))
					for i, cp := range cps {
						items[i] = cp.ID
						labels[i] = fmt.Sprintf("%s  turn=%d  %s", cp.ID, cp.TurnIndex, cp.CreatedAt.Format(time.RFC3339))
					}
					m.startPicker("rewind", "Select checkpoint:", items, labels)
					return m, nil
				}
			case "plan":
				if len(args) == 0 {
					m.lines = append(m.lines, "error: /plan requires a task description")
					return m, nil
				}
				text = strings.Join(args, " ")
				if m.planRestore == "" {
					m.planRestore = m.mode
					m.applyMode("plan")
				}
				return m.startTurn(text)
			}
			var out, errBuf bytes.Buffer
			env := slashcmd.Env{
				Cwd: m.opts.Cwd, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errBuf,
				Store: m.opts.Store, Registry: m.opts.Registry, ConversationID: m.convID,
			}
			code, handled := slashcmd.Dispatch(context.Background(), env, text)
			if handled {
				if s := strings.TrimRight(out.String(), "\n"); s != "" {
					m.lines = append(m.lines, strings.Split(s, "\n")...)
				}
				if s := strings.TrimRight(errBuf.String(), "\n"); s != "" {
					m.lines = append(m.lines, strings.Split(s, "\n")...)
				}
				if code != 0 {
					// error text already captured from stderr
					_ = code
				}
				return m, nil
			}
		}
	}
	return m.startTurn(text)
}

func (m Model) startTurn(prompt string) (tea.Model, tea.Cmd) {
	return m.startTurnWithModel(prompt, "")
}

func (m Model) startTurnWithModel(prompt, modelOverride string) (tea.Model, tea.Cmd) {
	m.busy = true
	m.lines = append(m.lines, "> "+prompt)
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	model := m.model
	if modelOverride != "" {
		model = modelOverride
	}
	in := daemon.TurnInput{ConversationID: m.convID, Prompt: prompt, Model: model}
	run := m.opts.RunTurn
	return m, func() tea.Msg {
		if run == nil {
			return TurnDoneMsg{Err: fmt.Errorf("tui: no turn runner configured")}
		}
		res, err := run(ctx, in)
		return TurnDoneMsg{Result: res, Err: err}
	}
}

func (m *Model) handleEvent(ev daemon.TurnEvent) {
	if !m.trajectory {
		if ev.Type == daemon.EventPaused || ev.Type == daemon.EventSpendWarning {
			m.lines = append(m.lines, "⚠ "+eventLine(ev))
		}
		return
	}
	switch ev.Type {
	case daemon.EventTurnStarted, daemon.EventTurnFinished:
	case daemon.EventPaused:
		if ev.Pause != nil {
			m.lines = append(m.lines, fmt.Sprintf("⏸ paused: %s ($%.4f of $%.4f)", ev.Pause.Scope, ev.Pause.SpentUSD, ev.Pause.CapUSD))
		}
	default:
		if line := eventLine(ev); line != "" {
			m.lines = append(m.lines, line)
		}
	}
}

func eventLine(ev daemon.TurnEvent) string {
	switch ev.Type {
	case daemon.EventModelCall:
		in, out := int64(0), int64(0)
		if ev.Usage != nil {
			in, out = ev.Usage.InputTokens, ev.Usage.OutputTokens
		}
		return fmt.Sprintf("· model call #%d in=%d out=%d $%.6f", ev.Iteration, in, out, ev.CostUSD)
	case daemon.EventToolCall:
		args := truncateDisplay(sanitizeTerminal(string(ev.ToolArguments)), 120)
		return fmt.Sprintf("→ tool %s %s", sanitizeTerminal(ev.ToolName), args)
	case daemon.EventToolResult:
		status := "ok"
		if ev.ToolDenied {
			status = "denied"
		} else if ev.ToolIsError {
			status = "error"
		}
		return fmt.Sprintf("← %s %s", ev.ToolName, status)
	case daemon.EventCheckpoint:
		id := ev.CheckpointID
		if len(id) > 8 {
			id = id[:8]
		}
		return fmt.Sprintf("↺ checkpoint %s (turn %d)", id, ev.TurnIndex)
	case daemon.EventCompacted:
		return "⇣ context compacted"
	case daemon.EventSpendWarning:
		if ev.SpendWarning != nil {
			return fmt.Sprintf("⚠ spend warning: %s $%.4f of $%.4f", ev.SpendWarning.Scope, ev.SpendWarning.SpentUSD, ev.SpendWarning.CapUSD)
		}
	}
	return ""
}

const (
	ansiReset   = "\x1b[0m"
	ansiAccent  = "\x1b[38;2;47;113;227m"
	ansiFg      = "\x1b[38;2;255;255;255m"
	ansiMuted   = "\x1b[38;2;161;161;170m"
	ansiBorder  = "\x1b[38;2;35;35;41m"
	ansiSuccess = "\x1b[38;2;34;197;94m"
	ansiWarning = "\x1b[38;2;245;158;11m"
	ansiError   = "\x1b[38;2;255;84;73m"
	ansiViolet  = "\x1b[38;2;124;92;255m"
	ansiBgAlt   = "\x1b[48;2;20;20;23m"
	ansiBgSel   = "\x1b[48;2;28;28;33m"
)

var basicColors = map[string]string{
	ansiAccent: "\x1b[34m", ansiFg: "\x1b[37m", ansiMuted: "\x1b[90m", ansiBorder: "\x1b[90m",
	ansiSuccess: "\x1b[32m", ansiWarning: "\x1b[33m", ansiError: "\x1b[31m", ansiViolet: "\x1b[35m",
	ansiBgAlt: "", ansiBgSel: "\x1b[44m",
}
var color256 = map[string]string{
	ansiAccent: "\x1b[38;5;69m", ansiFg: "\x1b[38;5;255m", ansiMuted: "\x1b[38;5;247m", ansiBorder: "\x1b[38;5;236m",
	ansiSuccess: "\x1b[38;5;41m", ansiWarning: "\x1b[38;5;214m", ansiError: "\x1b[38;5;203m", ansiViolet: "\x1b[38;5;99m",
	ansiBgAlt: "\x1b[48;5;234m", ansiBgSel: "\x1b[48;5;236m",
}

func (m Model) paint(code, text string) string {
	text = sanitizeTerminal(text)
	if m.colorLevel <= 0 || code == "" {
		return text
	}
	if m.colorLevel == 3 {
		return code + text + ansiReset
	}
	if m.colorLevel == 2 {
		if c, ok := color256[code]; ok && c != "" {
			return c + text + ansiReset
		}
	}
	if c, ok := basicColors[code]; ok && c != "" {
		return c + text + ansiReset
	}
	return text
}

func (m Model) divider() string {
	w := m.width
	if w <= 0 {
		w = 64
	}
	if w > 100 {
		w = 100
	}
	return m.paint(ansiBorder, strings.Repeat("─", w))
}

func (m Model) styleLine(line string) string {
	line = truncateDisplay(sanitizeTerminal(line), m.width)
	if !m.color {
		return line
	}
	switch {
	case strings.HasPrefix(line, "> "):
		return ansiAccent + line + ansiReset
	case strings.HasPrefix(line, "error:"):
		return ansiError + line + ansiReset
	case strings.HasPrefix(line, "⚠") || strings.HasPrefix(line, "⏸"):
		return ansiWarning + line + ansiReset
	case strings.HasPrefix(line, "↺") || strings.HasPrefix(line, "⇣"):
		return ansiViolet + line + ansiReset
	case strings.HasPrefix(line, "  │") || strings.HasPrefix(line, "  ┌") || strings.HasPrefix(line, "  └"):
		return ansiMuted + line + ansiReset
	case strings.HasPrefix(line, "→") || strings.HasPrefix(line, "←") || strings.HasPrefix(line, "·") || strings.HasPrefix(line, "—") || strings.HasPrefix(line, "[role]") || strings.HasPrefix(line, "["):
		return ansiMuted + line + ansiReset
	case strings.Contains(line, "| $"):
		return ansiMuted + line + ansiReset
	}
	return ansiFg + line + ansiReset
}

func (m Model) headerLine() string {
	title := m.convTitle
	if title == "" {
		title = "New Conversation"
	}
	model := m.model
	if model == "" {
		model = "auto"
	}
	line := fmt.Sprintf(" Gandhi Gravity   %s   ·   %s   ·   %s ", sanitizeTerminal(title), sanitizeTerminal(model), m.mode)
	line = truncateDisplay(line, m.width)
	if m.color {
		code := ansiBgAlt + ansiFg
		if m.colorLevel == 2 {
			code = color256[ansiBgAlt] + color256[ansiFg]
		} else if m.colorLevel == 1 {
			code = "\x1b[47;30m"
		}
		return code + line + ansiReset
	}
	return line
}

func (m Model) cardBox(title string, lines []string) string {
	width := m.width
	if width <= 0 || width > 84 {
		width = 76
	}
	if width < 12 {
		width = 12
	}
	var b strings.Builder
	border := strings.Repeat("─", width-2)
	b.WriteString(m.paint(ansiAccent, "╭─ "+title+" "+strings.Repeat("─", max(0, width-4-len(title)))) + "\n")
	for _, l := range lines {
		b.WriteString(m.paint(ansiAccent, "│ ") + truncateDisplay(sanitizeTerminal(l), m.width) + "\n")
	}
	b.WriteString(m.paint(ansiAccent, "╰"+border+"╯"))
	return b.String()
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (m Model) rawView() string {
	if m.viewMode == "agentview" {
		var b strings.Builder
		b.WriteString(m.paint(ansiAccent, "◈ Agent View") + "  " + m.paint(ansiMuted, "Conversations") + "\n")
		b.WriteString(m.divider() + "\n")
		if len(m.conversations) == 0 {
			b.WriteString(m.paint(ansiMuted, "No conversations yet.") + "\n")
		}
		if m.projRenameID != "" {
			b.WriteString("\n" + m.paint(ansiAccent, "Rename: ") + m.input + "▌  (Enter save · Esc cancel)\n")
			return b.String()
		}
		if m.projDeleteID != "" {
			title := ""
			for _, c := range m.conversations {
				if c.ID == m.projDeleteID {
					title = c.Title
				}
			}
			b.WriteString("\n" + m.paint(ansiError, "Delete conversation ") + sanitizeTerminal(title) + "? [y] yes  [n] cancel\n")
			return b.String()
		}
		lastGroup := "\x00"
		for i, c := range m.conversations {
			if m.groupWorkspace {
				group := c.ProjectID
				if group == "" {
					group = "(no project)"
				}
				if group != lastGroup {
					b.WriteString(m.paint(ansiViolet, "  ▸ "+sanitizeTerminal(group)) + "\n")
					lastGroup = group
				}
			}
			prefix := "  "
			line := fmt.Sprintf("%s%s  %s  %s  %s", prefix, c.ID, c.Title, c.Model, c.UpdatedAt.Format(time.RFC3339))
			line = truncateDisplay(sanitizeTerminal(line), m.width)
			if i == m.viewSel {
				line = truncateDisplay(fmt.Sprintf("▸ %s  %s  %s  %s", sanitizeTerminal(c.ID), sanitizeTerminal(c.Title), sanitizeTerminal(c.Model), c.UpdatedAt.Format(time.RFC3339)), m.width)
				if m.color {
					sel := ansiBgSel + ansiAccent
					if m.colorLevel == 2 {
						sel = color256[ansiBgSel] + color256[ansiAccent]
					} else if m.colorLevel == 1 {
						sel = "\x1b[44;97m"
					}
					b.WriteString(sel + line + ansiReset + "\n")
				} else {
					b.WriteString(line + "\n")
				}
				continue
			}
			b.WriteString(m.paint(ansiFg, line) + "\n")
		}
		b.WriteString("\n" + m.paint(ansiMuted, truncateDisplay("↑/↓ Select · Enter Open · F2 Rename · F4 Delete · Ctrl+F Group · Esc Back", m.width)) + "\n")
		return b.String()
	}
	var b strings.Builder
	b.WriteString(m.headerLine() + "\n")
	b.WriteString(m.divider() + "\n")
	if len(m.lines) == 0 && m.pendingApprove == nil && m.pendingAsk == nil && m.pickerKind == "" {
		b.WriteString("\n")
		b.WriteString(m.paint(ansiAccent, "  ◆ GANDHI GRAVITY") + "\n")
		b.WriteString(m.paint(ansiMuted, "  Ask anything, @ to mention, / for actions") + "\n")
		b.WriteString(m.paint(ansiMuted, "  /help lists slash commands · /exit or Ctrl+D quits") + "\n\n")
	}
	for _, line := range m.lines {
		b.WriteString(m.styleLine(line) + "\n")
	}
	if m.pendingApprove != nil {
		body := []string{
			fmt.Sprintf("%s(%s)", m.pendingApprove.Request.Action, m.pendingApprove.Request.Target),
			m.paint(ansiMuted, m.pendingApprove.Decision.Reason),
			"",
			m.paint(ansiSuccess, "[y]") + " Approve once   " + m.paint(ansiError, "[n]") + " Deny   " + m.paint(ansiAccent, "[A]") + " Always approve this session",
		}
		b.WriteString("\n" + m.cardBox("Approval required", body) + "\n")
		return b.String()
	}
	if m.pendingAsk != nil {
		prompt := fmt.Sprintf("Context threshold reached (%d/%d estimated tokens, threshold %d%%).", m.pendingAsk.Info.EstimatedTokens, m.pendingAsk.Info.Ceiling, m.pendingAsk.Info.ThresholdPct)
		method := m.paint(ansiAccent, "[1]") + " Compact Now   " + m.paint(ansiAccent, "[2]") + " Summarize Partial Range   " + m.paint(ansiAccent, "[3]") + " Continue Without Compacting"
		if m.askRange {
			method = fmt.Sprintf("Summarize entries FROM-TO (0-%d): %s", m.pendingAsk.Info.EntryCount-1, m.input)
		}
		b.WriteString("\n" + m.cardBox("Compaction", []string{prompt, method}) + "\n")
		return b.String()
	}
	if m.busy {
		b.WriteString("\n" + truncateDisplay(m.paint(ansiWarning, "  … working  ")+"(Ctrl+C to cancel)", m.width) + "\n")
	}
	// Composer card
	composer := fmt.Sprintf("[%s] > %s▌", m.mode, m.input)
	borderW := 58
	if m.width > 0 {
		borderW = m.width - 2
		if borderW > 58 {
			borderW = 58
		}
		if borderW < 4 {
			borderW = 4
		}
	}
	if m.color {
		b.WriteString("\n" + m.paint(ansiBorder, "╭"+strings.Repeat("─", borderW)) + "\n")
		b.WriteString(m.paint(ansiAccent, "│ ") + m.paint(ansiFg, truncateDisplay(composer, m.width)) + "\n")
		b.WriteString(m.paint(ansiBorder, "╰"+strings.Repeat("─", borderW)) + "\n")
	} else {
		b.WriteString("\n" + truncateDisplay(composer, m.width) + "\n")
	}
	footer := "Shift+Tab Mode · Ctrl+O Trajectory · Alt+[ Agent View · Ctrl+D Exit · /help"
	b.WriteString(m.paint(ansiMuted, truncateDisplay(footer, m.width)) + "\n")
	return b.String()
}

// Run starts the Bubble Tea program for the given session options.
func Run(opts Options) error {
	m := NewModel(opts)
	var teaOpts []tea.ProgramOption
	if opts.AltScreen {
		teaOpts = append(teaOpts, tea.WithAltScreen())
	}
	if opts.Input != nil {
		teaOpts = append(teaOpts, tea.WithInput(opts.Input))
	}
	if opts.Output != nil {
		teaOpts = append(teaOpts, tea.WithOutput(opts.Output))
	}
	prog := tea.NewProgram(m, teaOpts...)
	if opts.Control != nil {
		opts.Control.SetEmitter(prog.Send)
	}
	_, err := prog.Run()
	return err
}

func (m *Model) startPicker(kind, prompt string, items, labels []string) {
	m.pickerKind = kind
	m.pickerItems = items
	m.pickerLabels = labels
	m.input = ""
	m.lines = append(m.lines, "— "+prompt+" —")
	for i, lbl := range labels {
		m.lines = append(m.lines, fmt.Sprintf("  [%d] %s", i+1, lbl))
	}
	m.lines = append(m.lines, "  Enter number or Esc to cancel.")
}

func (m Model) handlePickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.pickerKind = ""
		m.input = ""
		m.lines = append(m.lines, "— cancelled —")
	case tea.KeyBackspace:
		if m.input != "" {
			r := []rune(m.input)
			m.input = string(r[:len(r)-1])
		}
	case tea.KeyRunes:
		m.input += string(msg.Runes)
	case tea.KeySpace:
		m.input += " "
	case tea.KeyEnter:
		n, err := strconv.Atoi(strings.TrimSpace(m.input))
		if err != nil || n < 1 || n > len(m.pickerItems) {
			m.lines = append(m.lines, fmt.Sprintf("invalid selection (1-%d)", len(m.pickerItems)))
			m.input = ""
			return m, nil
		}
		sel := m.pickerItems[n-1]
		kind := m.pickerKind
		m.pickerKind = ""
		m.input = ""
		switch kind {
		case "model":
			m.model = sel
			m.lines = append(m.lines, "— session model: "+m.model+" —")
		case "resume":
			if m.opts.Store != nil {
				if _, err := m.opts.Store.GetConversation(sel); err == nil {
					m.convID = sel
					m.lines = nil
					m.loadTranscript()
				}
			}
		case "rewind":
			if m.opts.Rewind == nil {
				m.lines = append(m.lines, "error: rewind not available")
				return m, nil
			}
			m.pickedCheck = sel
			modes := []string{"code_and_chat", "code_only", "chat_only", "summarize_tail", "summarize_prefix"}
			labels := []string{
				"1. Restore code & conversation", "2. Restore code only", "3. Restore conversation only",
				"4. Summarize from here to latest", "5. Summarize start up to here",
			}
			m.startPicker("rewind-action", "Select rewind mode:", modes, labels)
		case "rewind-action":
			if m.opts.Rewind == nil {
				return m, nil
			}
			id, mode := m.pickedCheck, sel
			rewind := m.opts.Rewind
			m.busy = true
			return m, func() tea.Msg {
				res, err := rewind(context.Background(), id, mode)
				return rewindDoneMsg{text: res, err: err}
			}
		}
	}
	return m, nil
}
