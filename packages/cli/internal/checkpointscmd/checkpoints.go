// Package checkpointscmd implements `gg checkpoints` (PRD-CAP-005).
package checkpointscmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

const usageText = `Usage: gg checkpoints <list | diff <id> | restore <id> [--code-only|--chat-only] | gc>

  list [--project <id>] [--conversation <id>] [--json]   List checkpoints for the workspace.
  diff <id>                                               Preview changes from the workspace to a checkpoint.
  restore <id> [--code-only|--chat-only] [--json]         Rewind code and/or chat to a checkpoint.
  gc [--json]                                             Prune checkpoints past retention limits.
  -h, --help                                              Show this help.
`

func Run(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	sub, rest := args[0], args[1:]
	for _, a := range rest {
		if a == "-h" || a == "--help" {
			fmt.Fprint(stdout, usageText)
			return 0
		}
	}
	switch sub {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return 0
	case "list":
		return runList(rest, cwd, stdout, stderr)
	case "diff":
		return runDiff(rest, cwd, stdout, stderr)
	case "restore":
		return runRestore(rest, cwd, stdout, stderr)
	case "gc":
		return runGC(rest, cwd, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "gg checkpoints: unknown subcommand %q\n\n%s", sub, usageText)
		return 2
	}
}

func openEngine(cwd string) (*daemon.Store, *daemon.CheckpointEngine, error) {
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		return nil, nil, err
	}
	opts := daemon.CheckpointEngineOptions{Store: store, Workspace: cwd}
	if f, ferr := daemon.OpenCLISettings(daemon.CLISettingsOptions{}); ferr == nil {
		if settings, lerr := f.Load(); lerr == nil && settings.Checkpoints.CheckpointEnabled() {
			opts.MaxCount = settings.Checkpoints.MaxCount
			opts.RetentionDays = settings.Checkpoints.RetentionDays
		}
	}
	eng, err := daemon.NewCheckpointEngine(opts)
	if err != nil {
		store.Close()
		return nil, nil, err
	}
	return store, eng, nil
}

func runList(args []string, cwd string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var project, conversation string
	var jsonOut bool
	fs.StringVar(&project, "project", "", "")
	fs.StringVar(&conversation, "conversation", "", "")
	fs.BoolVar(&jsonOut, "json", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "gg checkpoints: list takes no positional arguments (got %q)\n", fs.Arg(0))
		return 2
	}
	store, eng, err := openEngine(cwd)
	if err != nil {
		fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
		return 1
	}
	defer store.Close()
	list, err := eng.ListCheckpoints(daemon.CheckpointFilter{ProjectID: project, ConversationID: conversation})
	if err != nil {
		fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
		return 1
	}
	if jsonOut {
		data, err := json.MarshalIndent(list, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No checkpoints.")
		return 0
	}
	for _, cp := range list {
		conv := cp.ConversationID
		if conv == "" {
			conv = "-"
		}
		tree := cp.TreeSHA
		if len(tree) > 7 {
			tree = tree[:7]
		}
		fmt.Fprintf(stdout, "%s  %s  turn=%d  message=%d  conversation=%s  tree=%s\n",
			cp.ID, cp.CreatedAt.Format(time.RFC3339), cp.TurnIndex, cp.MessageIndex, conv, tree)
	}
	return 0
}

func runDiff(args []string, cwd string, stdout, stderr io.Writer) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "gg checkpoints: diff requires exactly one checkpoint id")
		return 2
	}
	store, eng, err := openEngine(cwd)
	if err != nil {
		fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
		return 1
	}
	defer store.Close()
	diff, err := eng.PreviewCheckpointDiff(context.Background(), args[0])
	if err != nil {
		fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
		return 1
	}
	if strings.TrimSpace(diff) == "" {
		fmt.Fprintln(stdout, "(no changes)")
		return 0
	}
	fmt.Fprint(stdout, diff)
	if !strings.HasSuffix(diff, "\n") {
		fmt.Fprintln(stdout)
	}
	return 0
}

func runRestore(args []string, cwd string, stdout, stderr io.Writer) int {
	var codeOnly, chatOnly, jsonOut bool
	pos := make([]string, 0, 1)
	for _, a := range args {
		switch a {
		case "--code-only":
			codeOnly = true
		case "--chat-only":
			chatOnly = true
		case "--json":
			jsonOut = true
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(stderr, "gg checkpoints: unknown flag %q\n", a)
				return 2
			}
			pos = append(pos, a)
		}
	}
	if codeOnly && chatOnly {
		fmt.Fprintln(stderr, "gg checkpoints: --code-only and --chat-only are mutually exclusive")
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(stderr, "gg checkpoints: restore requires exactly one checkpoint id")
		return 2
	}
	mode := daemon.RewindCodeAndChat
	switch {
	case codeOnly:
		mode = daemon.RewindCodeOnly
	case chatOnly:
		mode = daemon.RewindChatOnly
	}
	store, eng, err := openEngine(cwd)
	if err != nil {
		fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
		return 1
	}
	defer store.Close()
	res, err := eng.Rewind(context.Background(), pos[0], mode, nil)
	if err != nil {
		fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
		return 1
	}
	if jsonOut {
		data, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	fmt.Fprintf(stdout, "mode=%s checkpoint=%s codeChangedFiles=%d transcriptRemoved=%d\n",
		res.Mode, res.Checkpoint.ID, res.CodeChangedFiles, res.TranscriptRemoved)
	return 0
}

func runGC(args []string, cwd string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gc", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var jsonOut bool
	fs.BoolVar(&jsonOut, "json", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "gg checkpoints: gc takes no arguments (got %q)\n", fs.Arg(0))
		return 2
	}
	store, eng, err := openEngine(cwd)
	if err != nil {
		fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
		return 1
	}
	defer store.Close()
	pruned, err := eng.Prune(context.Background())
	if err != nil {
		fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
		return 1
	}
	if jsonOut {
		data, err := json.MarshalIndent(struct {
			Pruned int `json:"pruned"`
		}{Pruned: pruned}, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "gg checkpoints: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	fmt.Fprintf(stdout, "Pruned %d checkpoint(s).\n", pruned)
	return 0
}
