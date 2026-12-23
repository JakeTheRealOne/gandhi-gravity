// Package blamecmd implements `gg blame <file> [--lines L1-L2] [--json]` (PRD-CAP-012 / FSD §3.1, §7.3).
package blamecmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

const usageText = `Usage: gg blame <file> [--lines L1-L2] [--json]

  Queries the Agent Blame provenance index for AI-authored hunks in <file>
  and prints prompt excerpt, model, turn, and reasoning digest.

  --lines L1-L2   Restrict output to hunks overlapping these current file lines (e.g. 10-25).
  --json          Machine-readable output.
`

func Run(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	var fileArg, linesRaw string
	asJSON := false
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help" || a == "help":
			fmt.Fprint(stdout, usageText)
			return 0
		case a == "--json":
			asJSON = true
		case a == "--lines":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "gg blame: --lines requires a range (L1-L2)")
				return 2
			}
			i++
			linesRaw = args[i]
		case strings.HasPrefix(a, "--lines="):
			linesRaw = strings.TrimPrefix(a, "--lines=")
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(stderr, "gg blame: unknown flag %q\n\n%s", a, usageText)
			return 2
		default:
			positional = append(positional, a)
		}
	}
	if len(positional) != 1 {
		fmt.Fprintln(stderr, "gg blame: exactly one <file> is required")
		return 2
	}
	fileArg = positional[0]
	startLine, endLine := 0, 0
	if strings.TrimSpace(linesRaw) != "" {
		var err error
		startLine, endLine, err = parseLineRange(linesRaw)
		if err != nil {
			fmt.Fprintf(stderr, "gg blame: %v\n", err)
			return 2
		}
	}
	if strings.TrimSpace(cwd) == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "gg blame: %v\n", err)
			return 1
		}
		cwd = wd
	}
	root, rel, resolved, err := daemon.CanonicalBlamePath(cwd, fileArg)
	if err != nil {
		fmt.Fprintf(stderr, "gg blame: %v\n", err)
		if errors.Is(err, daemon.ErrInvalidInput) {
			return 2
		}
		return 1
	}
	contentBytes, err := os.ReadFile(resolved)
	if err != nil {
		fmt.Fprintf(stderr, "gg blame: %v\n", err)
		return 1
	}
	prov, err := daemon.OpenProvenance(daemon.ProvenanceOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg blame: %v\n", err)
		return 1
	}
	defer prov.Close()
	records, err := prov.ListHunks(daemon.BlameFilter{RepoRoot: root, FilePath: rel})
	if err != nil {
		fmt.Fprintf(stderr, "gg blame: %v\n", err)
		return 1
	}
	located := daemon.LocateProvenance(records, string(contentBytes))
	var filtered []daemon.LocatedHunk
	for _, loc := range located {
		if startLine > 0 && (loc.CurrentLineEnd < startLine || loc.CurrentLineStart > endLine) {
			continue
		}
		filtered = append(filtered, loc)
	}
	if asJSON {
		if filtered == nil {
			filtered = []daemon.LocatedHunk{}
		}
		data, err := json.MarshalIndent(filtered, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "gg blame: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if len(filtered) == 0 {
		fmt.Fprintf(stdout, "No Agent Blame records for %s.\n", rel)
		return 0
	}
	for i, loc := range filtered {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		auto := ""
		if loc.RoutedViaAuto {
			auto = " auto=true"
		}
		effort := ""
		if loc.Effort != "" {
			effort = " effort=" + loc.Effort
		}
		fmt.Fprintf(stdout, "%s:%d-%d  model=%s provider=%s turn=%d%s%s\n",
			rel, loc.CurrentLineStart, loc.CurrentLineEnd, loc.ModelID, loc.ProviderID, loc.TurnIndex, effort, auto)
		fmt.Fprintf(stdout, "  prompt: %s\n", singleLine(loc.UserPromptExcerpt))
		if loc.ReasoningDigest != "" {
			fmt.Fprintf(stdout, "  reasoning: %s\n", singleLine(loc.ReasoningDigest))
		}
		fmt.Fprintf(stdout, "  conversation: %s hunk: %s\n", loc.ConversationID, loc.HunkID)
	}
	return 0
}

func parseLineRange(raw string) (int, int, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "L")
	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid line range %q (want L1-L2)", raw)
	}
	start, err1 := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(parts[0]), "L"))
	end, err2 := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(parts[1]), "L"))
	if err1 != nil || err2 != nil || start < 1 || end < start {
		return 0, 0, fmt.Errorf("invalid line range %q (want positive L1-L2 with L1 <= L2)", raw)
	}
	return start, end, nil
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
