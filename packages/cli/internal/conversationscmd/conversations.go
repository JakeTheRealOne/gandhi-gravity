// Package conversationscmd implements `gg conversations` store management (FSD §2.1).
package conversationscmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const usageText = `Usage: gg conversations <list | clean | compact>

  list [--project <id>] [--all] [--limit <n>] [--json]
        List conversations from the unified local store (default limit 20).
        --all includes archived conversations.
  clean [--dry-run] [--json]
        Permanently delete archived conversations (active ones are never touched).
  compact <id> [--model <id>] [--json]
        Summarize the whole transcript into one summary entry.
  -h, --help
        Show this help.
`

const maxPageSize = 100

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch args[0] {
	case "list":
		return runList(args[1:], stdout, stderr)
	case "clean":
		return runClean(args[1:], stdout, stderr)
	case "compact":
		return runCompact(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return 0
	default:
		fmt.Fprintf(stderr, "gg conversations: unknown subcommand %q\n\n%s", args[0], usageText)
		return 2
	}
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "gg conversations: %v\n", err)
	return 1
}

type flagSet struct {
	*flag.FlagSet
	valueFlags map[string]bool
}

func newFlagSet(name string, stderr io.Writer, valueFlags map[string]bool) *flagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }
	return &flagSet{FlagSet: fs, valueFlags: valueFlags}
}

// parse allows flags before or after positional arguments (same as gg vault).
func (f *flagSet) parse(args []string) error {
	return f.FlagSet.Parse(reorderArgs(args, f.valueFlags))
}

func reorderArgs(args []string, valueFlags map[string]bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			name, _, hasEq := strings.Cut(strings.TrimLeft(a, "-"), "=")
			if !hasEq && valueFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, a)
	}
	return append(flags, positional...)
}

func runList(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("gg conversations list", stderr, map[string]bool{"project": true, "limit": true})
	var project string
	var all, jsonOut bool
	var limit int
	fs.StringVar(&project, "project", "", "")
	fs.BoolVar(&all, "all", false, "")
	fs.IntVar(&limit, "limit", 20, "")
	fs.BoolVar(&jsonOut, "json", false, "")
	if err := fs.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gg conversations: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if limit <= 0 {
		fmt.Fprintln(stderr, "gg conversations: --limit must be > 0")
		return 2
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	defer store.Close()
	convs, err := collectConversations(store, daemon.ListConversationsInput{
		ProjectID:       project,
		IncludeArchived: all,
	}, limit)
	if err != nil {
		return fail(stderr, err)
	}
	if jsonOut {
		items := make([]conversationJSON, 0, len(convs))
		for _, c := range convs {
			items = append(items, toJSON(c))
		}
		data, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tTITLE\tMODEL\tUPDATED\tARCHIVED\tTAGS")
	for _, c := range convs {
		archived := ""
		if c.Archived {
			archived = "archived"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			c.ID, c.Title, c.Model, c.UpdatedAt.Format(time.RFC3339), archived, strings.Join(c.Tags, ","))
	}
	_ = w.Flush()
	return 0
}

type conversationJSON struct {
	ID        string   `json:"id"`
	ProjectID string   `json:"projectId,omitempty"`
	Title     string   `json:"title"`
	Model     string   `json:"model"`
	UpdatedAt string   `json:"updatedAt"`
	Archived  bool     `json:"archived"`
	Tags      []string `json:"tags"`
}

func toJSON(c daemon.Conversation) conversationJSON {
	tags := c.Tags
	if tags == nil {
		tags = []string{}
	}
	return conversationJSON{
		ID:        c.ID,
		ProjectID: c.ProjectID,
		Title:     c.Title,
		Model:     c.Model,
		UpdatedAt: c.UpdatedAt.Format(time.RFC3339),
		Archived:  c.Archived,
		Tags:      tags,
	}
}

func collectConversations(store *daemon.Store, in daemon.ListConversationsInput, limit int) ([]daemon.Conversation, error) {
	out := make([]daemon.Conversation, 0)
	for {
		size := maxPageSize
		if limit > 0 && limit-len(out) < size {
			size = limit - len(out)
		}
		if size <= 0 {
			break
		}
		in.PageSize = int32(size)
		page, err := store.ListConversations(in)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Conversations...)
		if page.NextPageToken == "" || (limit > 0 && len(out) >= limit) {
			break
		}
		in.PageToken = page.NextPageToken
	}
	return out, nil
}

func runClean(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("gg conversations clean", stderr, nil)
	var dryRun, jsonOut bool
	fs.BoolVar(&dryRun, "dry-run", false, "")
	fs.BoolVar(&jsonOut, "json", false, "")
	if err := fs.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gg conversations: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	defer store.Close()
	all, err := collectConversations(store, daemon.ListConversationsInput{IncludeArchived: true}, 0)
	if err != nil {
		return fail(stderr, err)
	}
	deleted := make([]string, 0)
	for _, c := range all {
		if !c.Archived {
			continue
		}
		if !dryRun {
			if err := store.DeleteConversation(c.ID); err != nil {
				return fail(stderr, err)
			}
		}
		deleted = append(deleted, c.ID)
	}
	if jsonOut {
		data, err := json.MarshalIndent(struct {
			DryRun  bool     `json:"dryRun"`
			Deleted []string `json:"deleted"`
		}{DryRun: dryRun, Deleted: deleted}, "", "  ")
		if err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if len(deleted) == 0 {
		fmt.Fprintln(stdout, "No archived conversations.")
		return 0
	}
	if dryRun {
		for _, id := range deleted {
			fmt.Fprintf(stdout, "would delete: %s\n", id)
		}
		fmt.Fprintf(stdout, "would delete %d archived conversation(s).\n", len(deleted))
		return 0
	}
	for _, id := range deleted {
		fmt.Fprintf(stdout, "deleted: %s\n", id)
	}
	fmt.Fprintf(stdout, "deleted %d archived conversation(s).\n", len(deleted))
	return 0
}

func runCompact(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("gg conversations compact", stderr, map[string]bool{"model": true})
	var modelID string
	var jsonOut bool
	fs.StringVar(&modelID, "model", "", "")
	fs.BoolVar(&jsonOut, "json", false, "")
	if err := fs.parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "gg conversations: compact requires exactly one conversation id")
		fmt.Fprint(stderr, usageText)
		return 2
	}
	id := fs.Arg(0)

	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	defer store.Close()
	entries, err := store.ReadTranscript(id)
	if err != nil {
		return fail(stderr, err)
	}
	if len(entries) == 0 {
		return fail(stderr, fmt.Errorf("conversation %s has no transcript entries to compact", id))
	}

	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		cfg, err := reg.Load()
		if err != nil {
			return fail(stderr, err)
		}
		modelID = strings.TrimSpace(cfg.AutoRouter.Slots["fast"])
		if modelID == "" {
			return fail(stderr, errors.New("no model selected: pass --model <profile-id> or configure the autoRouter.fast slot in models.json"))
		}
	}
	v, err := vault.New(vault.Options{})
	if err != nil {
		return fail(stderr, err)
	}
	if err := v.Unlock(nil); err != nil {
		return fail(stderr, err)
	}
	summarizer := &daemon.ModelSummarizer{Vault: v, Registry: reg, ModelID: modelID}
	result, err := summarizer.SummarizeWithUsage(context.Background(), entries)
	if err != nil {
		return fail(stderr, err)
	}
	if _, err := store.RecordUsage(daemon.RecordUsageInput{
		ConversationID:  id,
		Provider:        result.Provider,
		Model:           result.ModelID,
		Usage:           result.Usage,
		Pricing:         result.Pricing,
		ReportedCostUSD: result.ReportedCostUSD,
	}); err != nil {
		return fail(stderr, err)
	}
	entry := daemon.TranscriptEntry{
		Index:        0,
		Role:         "summary",
		Text:         result.Text,
		CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		SummaryRange: &daemon.SummaryRange{FromIndex: 0, ToIndex: len(entries) - 1},
	}
	if err := store.ReplaceTranscript(id, []daemon.TranscriptEntry{entry}); err != nil {
		return fail(stderr, err)
	}
	if err := store.UpdateConversationSummary(id, result.Text); err != nil {
		return fail(stderr, err)
	}
	if jsonOut {
		data, err := json.MarshalIndent(entry, "", "  ")
		if err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	fmt.Fprintln(stdout, entry.Text)
	return 0
}
