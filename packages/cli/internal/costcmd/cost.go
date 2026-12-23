// Package costcmd implements `gg cost` local PAYG usage reporting (FSD §3.1).
package costcmd

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

const usageText = `Usage: gg cost [--session <id> | --today | --month] [--json]

  --session <id>  Only entries for the given conversation ID.
  --today         Only entries since local midnight today.
  --month         Only entries since the first day of the current local month.
  --json          Emit JSON instead of a table.
  -h, --help      Show this help.

At most one of --session, --today, --month may be given.
`

type totals struct {
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	ReasoningTokens  int64   `json:"reasoningTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	CostUSD          float64 `json:"costUsd"`
	Entries          int     `json:"entries"`
}

type row struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	totals
}

type report struct {
	Filter          string `json:"filter"`
	Totals          totals `json:"totals"`
	ByProviderModel []row  `json:"byProviderModel"`
}

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	fs := flag.NewFlagSet("gg cost", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	var session string
	var today, month, jsonOut bool
	fs.StringVar(&session, "session", "", "")
	fs.BoolVar(&today, "today", false, "")
	fs.BoolVar(&month, "month", false, "")
	fs.BoolVar(&jsonOut, "json", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gg cost: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	session = strings.TrimSpace(session)
	modes := 0
	if session != "" {
		modes++
	}
	if today {
		modes++
	}
	if month {
		modes++
	}
	if modes > 1 {
		fmt.Fprintln(stderr, "gg cost: --session, --today, and --month are mutually exclusive")
		return 2
	}

	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg cost: %v\n", err)
		return 1
	}
	defer store.Close()

	entries, err := store.ListLedgerEntries(session)
	if err != nil {
		fmt.Fprintf(stderr, "gg cost: %v\n", err)
		return 1
	}

	filter := "all"
	if session != "" {
		filter = "session:" + session
	} else if today {
		filter = "today"
	} else if month {
		filter = "month"
	}

	now := time.Now()
	var since time.Time
	switch {
	case today:
		y, m, d := now.Date()
		since = time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	case month:
		y, m, _ := now.Date()
		since = time.Date(y, m, 1, 0, 0, 0, 0, now.Location())
	}

	rep := report{Filter: filter, ByProviderModel: []row{}}
	index := map[string]int{}
	for _, e := range entries {
		if !since.IsZero() && e.CreatedAt.Before(since) {
			continue
		}
		addTotals(&rep.Totals, e)
		key := e.Provider + "\x00" + e.Model
		i, ok := index[key]
		if !ok {
			i = len(rep.ByProviderModel)
			index[key] = i
			rep.ByProviderModel = append(rep.ByProviderModel, row{Provider: e.Provider, Model: e.Model})
		}
		addTotals(&rep.ByProviderModel[i].totals, e)
	}
	sort.Slice(rep.ByProviderModel, func(i, j int) bool {
		a, b := rep.ByProviderModel[i], rep.ByProviderModel[j]
		if a.CostUSD != b.CostUSD {
			return a.CostUSD > b.CostUSD
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		return a.Model < b.Model
	})

	if jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintf(stderr, "gg cost: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(stdout, "Filter: %s\n", rep.Filter)
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PROVIDER/MODEL\tINPUT\tOUTPUT\tREASONING\tCACHED\tCOST\tENTRIES")
	for _, r := range rep.ByProviderModel {
		writeRow(w, r.Provider+"/"+r.Model, r.totals)
	}
	writeRow(w, "TOTAL", rep.Totals)
	if err := w.Flush(); err != nil {
		fmt.Fprintf(stderr, "gg cost: %v\n", err)
		return 1
	}
	return 0
}

func addTotals(t *totals, e daemon.LedgerEntry) {
	t.InputTokens += e.InputTokens
	t.OutputTokens += e.OutputTokens
	t.ReasoningTokens += e.ReasoningTokens
	t.CacheReadTokens += e.CacheReadTokens
	t.CacheWriteTokens += e.CacheWriteTokens
	t.CostUSD += e.CostUSD
	t.Entries++
}

func writeRow(w io.Writer, name string, t totals) {
	fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%d\t$%.6f\t%d\n",
		name, t.InputTokens, t.OutputTokens, t.ReasoningTokens,
		t.CacheReadTokens+t.CacheWriteTokens, t.CostUSD, t.Entries)
}
