// Package tui implements the interactive terminal UI (A7.3) built on Bubble Tea.
package tui

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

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
}

type rewindDoneMsg struct {
	text string
	err  error
}

func NewModel(opts Options) Model {
	m := Model{
		opts: opts, convID: opts.ConversationID, model: opts.Model, mode: opts.Mode,
		viewMode: "chat", trajectory: true,
	}
	if m.mode == "" {
		m.mode = "default"
	}
	m.loadTranscript()
	return m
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

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
				m.lines = append(m.lines, msg.Result.Text)
			}
			badge := msg.Result.Attribution
			if badge == "" {
				badge = "Model -> " + msg.Result.ModelID
			}
			m.lines = append(m.lines, fmt.Sprintf("%s | in=%d out=%d cacheRead=%d | $%.6f",
				badge, msg.Result.Usage.InputTokens, msg.Result.Usage.OutputTokens, msg.Result.Usage.CacheReadTokens, msg.Result.CostUSD))
		}
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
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
		switch key {
		case "up", "k":
			if m.viewSel > 0 {
				m.viewSel--
			}
		case "down", "j":
			if m.viewSel < len(m.conversations)-1 {
				m.viewSel++
			}
		case "enter":
			if m.viewSel < len(m.conversations) {
				m.convID = m.conversations[m.viewSel].ID
				m.lines = nil
				m.loadTranscript()
				m.viewMode = "chat"
			}
		case "esc", "alt+[", "alt+]":
			m.viewMode = "chat"
		}
		return m, nil
	}
	switch key {
	case "ctrl+d":
		if m.input == "" {
			m.quitting = true
			return m, tea.Quit
		}
	case "ctrl+c":
		if m.busy && m.cancel != nil {
			m.cancel()
			m.lines = append(m.lines, "— cancelling turn —")
			return m, nil
		}
		m.input = ""
	case "esc":
		m.input = ""
	case "shift+tab":
		m.cycleMode()
	case "alt+[", "alt+]":
		m.openAgentView()
	case "ctrl+o":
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
	case "enter":
		text := strings.TrimSpace(m.input)
		if text == "" {
			return m, nil
		}
		if m.busy {
			m.lines = append(m.lines, "— turn in progress; wait or Ctrl+C to cancel —")
			return m, nil
		}
		m.input = ""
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

func (m *Model) openAgentView() {
	m.viewMode = "agentview"
	m.viewSel = 0
	m.conversations = nil
	if m.opts.Store != nil {
		if out, err := m.opts.Store.ListConversations(daemon.ListConversationsInput{PageSize: 20}); err == nil {
			m.conversations = out.Conversations
		}
	}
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
	m.busy = true
	m.lines = append(m.lines, "> "+prompt)
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	in := daemon.TurnInput{ConversationID: m.convID, Prompt: prompt, Model: m.model}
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
		args := string(ev.ToolArguments)
		if len(args) > 120 {
			args = args[:120] + "…"
		}
		return fmt.Sprintf("→ tool %s %s", ev.ToolName, args)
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

func (m Model) View() string {
	var b strings.Builder
	if m.viewMode == "agentview" {
		b.WriteString("Agent View — Conversations\n\n")
		if len(m.conversations) == 0 {
			b.WriteString("No conversations.\n")
		}
		for i, c := range m.conversations {
			prefix := "  "
			if i == m.viewSel {
				prefix = "> "
			}
			fmt.Fprintf(&b, "%s%s  %s  %s\n", prefix, c.ID, c.Title, c.UpdatedAt.Format(time.RFC3339))
		}
		b.WriteString("\n↑/↓ select · Enter open · Esc back\n")
		return b.String()
	}
	for _, line := range m.lines {
		b.WriteString(line + "\n")
	}
	if m.pendingApprove != nil {
		fmt.Fprintf(&b, "\nApproval required: %s(%s) — %s\n[y] approve  [n] deny  [A] always approve this session\n> %s", m.pendingApprove.Request.Action, m.pendingApprove.Request.Target, m.pendingApprove.Decision.Reason, m.input)
		return b.String()
	}
	if m.pendingAsk != nil {
		fmt.Fprintf(&b, "\nContext threshold reached (%d/%d tokens). [1] Compact Now  [2] Summarize Partial Range  [3] Continue Without Compacting\n> %s", m.pendingAsk.Info.EstimatedTokens, m.pendingAsk.Info.Ceiling, m.input)
		if m.askRange {
			fmt.Fprintf(&b, "  (enter FROM-TO, entries 0-%d)", m.pendingAsk.Info.EntryCount-1)
		}
		return b.String()
	}
	if m.busy {
		b.WriteString("\n… working (Ctrl+C to cancel)\n")
	}
	fmt.Fprintf(&b, "\n[%s] > %s\n", m.mode, m.input)
	b.WriteString("Enter send · Shift+Tab mode · Ctrl+O trajectory · Alt+[ agent view · Ctrl+D exit\n")
	return b.String()
}

// Run starts the Bubble Tea program for the given session options.
func Run(opts Options) error {
	m := NewModel(opts)
	var prog *tea.Program
	if opts.AltScreen {
		prog = tea.NewProgram(m, tea.WithAltScreen())
	} else {
		prog = tea.NewProgram(m)
	}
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
