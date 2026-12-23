package agentviewcmd

import (
	"os"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

type tickMsg time.Time

type launchedMsg struct{ err error }

type viewModel struct {
	store    *daemon.Store
	cwd      string
	needsYou bool
	search   string
	items    []item
	sel      int
	group    bool
	renameID string
	deleteID string
	input    string
	status   string
}

func newViewModel(store *daemon.Store, cwd string, needsYou bool, search string) viewModel {
	m := viewModel{store: store, cwd: cwd, needsYou: needsYou, search: strings.ToLower(strings.TrimSpace(search))}
	m.refresh()
	return m
}

func (m *viewModel) refresh() {
	out, err := m.store.ListConversations(daemon.ListConversationsInput{PageSize: 100})
	if err != nil {
		m.status = err.Error()
		return
	}
	var items []item
	for _, c := range out.Conversations {
		needs := false
		if entries, err := m.store.ReadTranscript(c.ID); err == nil && len(entries) > 0 {
			needs = entries[len(entries)-1].Role == "user"
		}
		if m.needsYou && !needs {
			continue
		}
		if m.search != "" && !strings.Contains(strings.ToLower(c.ID), m.search) &&
			!strings.Contains(strings.ToLower(c.Title), m.search) &&
			!strings.Contains(strings.ToLower(c.Model), m.search) {
			continue
		}
		items = append(items, item{ID: c.ID, Title: c.Title, Model: c.Model, UpdatedAt: c.UpdatedAt.Format(time.RFC3339), NeedsYou: needs})
	}
	m.items = items
	if m.sel >= len(m.items) {
		m.sel = len(m.items) - 1
	}
	if m.sel < 0 {
		m.sel = 0
	}
}

func (m viewModel) Init() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m viewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		if m.renameID == "" && m.deleteID == "" {
			m.refresh()
		}
		return m, tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
	case launchedMsg:
		if msg.err != nil {
			m.status = "launch failed: " + msg.err.Error()
		}
		m.refresh()
		return m, nil
	case tea.KeyMsg:
		key := msg.String()
		if m.renameID != "" {
			switch msg.Type {
			case tea.KeyEsc:
				m.renameID = ""
				m.input = ""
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
				if title != "" {
					if _, err := m.store.UpdateConversation(m.renameID, daemon.UpdateAnnotations{Title: &title}); err != nil {
						m.status = err.Error()
					}
				}
				m.renameID = ""
				m.refresh()
			}
			return m, nil
		}
		if m.deleteID != "" {
			if key == "y" || key == "Y" || key == "enter" {
				if err := m.store.DeleteConversation(m.deleteID); err != nil {
					m.status = err.Error()
				}
				m.deleteID = ""
				m.refresh()
			} else if key == "n" || key == "N" || key == "esc" {
				m.deleteID = ""
			}
			return m, nil
		}
		switch key {
		case "up", "k":
			if m.sel > 0 {
				m.sel--
			}
		case "down", "j":
			if m.sel < len(m.items)-1 {
				m.sel++
			}
		case "ctrl+f":
			m.group = !m.group
		case "f2":
			if m.sel < len(m.items) {
				m.renameID = m.items[m.sel].ID
				m.input = ""
			}
		case "f4":
			if m.sel < len(m.items) {
				m.deleteID = m.items[m.sel].ID
			}
		case "enter":
			if m.sel < len(m.items) {
				id := m.items[m.sel].ID
				exe, err := os.Executable()
				if err != nil {
					m.status = err.Error()
					return m, nil
				}
				cmd := exec.Command(exe, "-i", "", "--conversation", id)
				cmd.Dir = m.cwd
				cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
				return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return launchedMsg{err: err} })
			}
		case "esc", "q", "ctrl+c":
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m viewModel) View() string {
	var b strings.Builder
	b.WriteString("Agent View — Conversations (live)\n")
	if m.status != "" {
		b.WriteString("status: " + m.status + "\n")
	}
	if m.renameID != "" {
		b.WriteString("\nRename: " + m.input + "▌  (Enter save · Esc cancel)\n")
		return b.String()
	}
	if m.deleteID != "" {
		title := ""
		for _, it := range m.items {
			if it.ID == m.deleteID {
				title = it.Title
			}
		}
		b.WriteString("\nDelete conversation " + title + "? [y] yes  [n] cancel\n")
		return b.String()
	}
	b.WriteString("\n")
	if len(m.items) == 0 {
		b.WriteString("No conversations.\n")
	}
	lastGroup := "\x00"
	for i, it := range m.items {
		conv, _ := m.store.GetConversation(it.ID)
		if m.group {
			group := conv.ProjectID
			if group == "" {
				group = "(no project)"
			}
			if group != lastGroup {
				b.WriteString("▸ " + group + "\n")
				lastGroup = group
			}
		}
		mark := "  "
		if i == m.sel {
			mark = "> "
		}
		status := conv.RunState
		if it.NeedsYou {
			status += " needs-you"
		}
		b.WriteString(mark + it.ID + "  " + it.Title + "  [" + status + "]  " + it.UpdatedAt + "\n")
	}
	b.WriteString("\n↑/↓ Select · Enter Open in TUI · F2 Rename · F4 Delete · Ctrl+F Group · Esc Quit\n")
	return b.String()
}
