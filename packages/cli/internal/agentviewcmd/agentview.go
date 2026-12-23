// Package agentviewcmd implements `gg agentview [--needs-you] [search] [--json]` (FSD §3.1).
package agentviewcmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

const usageText = `Usage: gg agentview [search] [--needs-you] [--json]

  Lists conversations from the unified local store (most recent first).

  search        Filter by conversation id, title, or model (case-insensitive).
  --needs-you   Only conversations whose latest transcript entry is a user prompt.
  --json        Machine-readable output.
  --plain       Force the headless table even in a terminal (default in a TTY is the full-screen Agent View).
`

type item struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Model     string `json:"model"`
	UpdatedAt string `json:"updatedAt"`
	NeedsYou  bool   `json:"needsYou"`
}

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	needsYou := false
	asJSON := false
	plain := false
	var searchParts []string
	for _, a := range args {
		switch a {
		case "-h", "--help", "help":
			fmt.Fprint(stdout, usageText)
			return 0
		case "--needs-you":
			needsYou = true
		case "--json":
			asJSON = true
		case "--plain":
			plain = true
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(stderr, "gg agentview: unknown flag %q\n\n%s", a, usageText)
				return 2
			}
			searchParts = append(searchParts, a)
		}
	}
	search := strings.ToLower(strings.TrimSpace(strings.Join(searchParts, " ")))
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg agentview: %v\n", err)
		return 1
	}
	defer store.Close()
	out, err := store.ListConversations(daemon.ListConversationsInput{PageSize: 100})
	if err != nil {
		fmt.Fprintf(stderr, "gg agentview: %v\n", err)
		return 1
	}
	var items []item
	for _, c := range out.Conversations {
		needs := false
		if entries, err := store.ReadTranscript(c.ID); err == nil && len(entries) > 0 {
			needs = entries[len(entries)-1].Role == "user"
		}
		if needsYou && !needs {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(c.ID), search) &&
			!strings.Contains(strings.ToLower(c.Title), search) &&
			!strings.Contains(strings.ToLower(c.Model), search) {
			continue
		}
		items = append(items, item{
			ID: c.ID, Title: c.Title, Model: c.Model,
			UpdatedAt: c.UpdatedAt.Format(time.RFC3339), NeedsYou: needs,
		})
	}
	if !plain && !asJSON && isTTY(stdin, stdout) {
		cwd, _ := os.Getwd()
		vm := newViewModel(store, cwd, needsYou, search)
		p := tea.NewProgram(vm, tea.WithAltScreen())
		if _, err := p.Run(); err != nil {
			fmt.Fprintf(stderr, "gg agentview: %v\n", err)
			return 1
		}
		return 0
	}
	if asJSON {
		if items == nil {
			items = []item{}
		}
		data, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "gg agentview: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if len(items) == 0 {
		fmt.Fprintln(stdout, "No conversations.")
		return 0
	}
	for _, it := range items {
		mark := " "
		if it.NeedsYou {
			mark = "!"
		}
		fmt.Fprintf(stdout, "%s %s  %-40s  %-22s  %s\n", mark, it.ID, it.Title, it.Model, it.UpdatedAt)
	}
	return 0
}

func isTTY(stdin io.Reader, stdout io.Writer) bool {
	inF, ok1 := stdin.(*os.File)
	outF, ok2 := stdout.(*os.File)
	if !ok1 || !ok2 {
		return false
	}
	return term.IsTerminal(int(inF.Fd())) && term.IsTerminal(int(outF.Fd()))
}
