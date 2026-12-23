package costcmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func runCost(args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	code := Run(args, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func setupStore(t *testing.T) *daemon.Store {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	return s
}

func TestCostEmpty(t *testing.T) {
	s := setupStore(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCost()
	if code != 0 || !strings.Contains(out, "TOTAL") || !strings.Contains(out, "$0.000000") {
		t.Fatalf("empty human exit=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runCost("--json")
	if code != 0 {
		t.Fatalf("empty json exit=%d err=%q", code, errOut)
	}
	var rep report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if rep.Filter != "all" || rep.Totals.Entries != 0 || rep.ByProviderModel == nil || len(rep.ByProviderModel) != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestCostAggregatesFiltersAndExports(t *testing.T) {
	s := setupStore(t)
	convA, err := s.CreateConversation(daemon.CreateConversationInput{Title: "a"})
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	convB, err := s.CreateConversation(daemon.CreateConversationInput{Title: "b"})
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}

	record := func(convID, provider, model string, u vault.Usage, p daemon.PricingPer1M) {
		t.Helper()
		if _, err := s.RecordUsage(daemon.RecordUsageInput{
			ConversationID: convID,
			Provider:       provider,
			Model:          model,
			Usage:          u,
			Pricing:        p,
		}); err != nil {
			t.Fatalf("RecordUsage: %v", err)
		}
	}
	// Expensive entry (openai/gpt-b) and cheaper entry (anthropic/claude-a).
	record(convA.ID, "openai", "gpt-b", vault.Usage{InputTokens: 100, OutputTokens: 50, ReasoningTokens: 10, CacheReadTokens: 20, CacheWriteTokens: 5}, daemon.PricingPer1M{Input: 10, Output: 20, CacheRead: 1, CacheWrite: 2})
	record(convA.ID, "anthropic", "claude-a", vault.Usage{InputTokens: 10, OutputTokens: 5}, daemon.PricingPer1M{Input: 1, Output: 2})
	record(convB.ID, "openai", "gpt-b", vault.Usage{InputTokens: 1, OutputTokens: 1}, daemon.PricingPer1M{Input: 10, Output: 20})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Human output: sorted by cost desc, JSON not requested.
	code, out, errOut := runCost()
	if code != 0 {
		t.Fatalf("human exit=%d err=%q", code, errOut)
	}
	if !strings.Contains(out, "openai/gpt-b") || !strings.Contains(out, "anthropic/claude-a") {
		t.Fatalf("human missing rows: %q", out)
	}
	if strings.Index(out, "openai/gpt-b") > strings.Index(out, "anthropic/claude-a") {
		t.Fatalf("rows not sorted by cost desc: %q", out)
	}
	if !strings.Contains(out, "TOTAL") || !strings.Contains(out, "$0.002080") {
		t.Fatalf("unexpected TOTAL row: %q", out)
	}
	var totalLine string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "TOTAL") {
			totalLine = line
		}
	}
	if got := strings.Join(strings.Fields(totalLine), " "); got != "TOTAL 111 56 10 25 $0.002080 3" {
		t.Fatalf("unexpected TOTAL row: %q", totalLine)
	}

	// JSON: totals, aggregation, and deterministic order.
	code, out, errOut = runCost("--json")
	if code != 0 {
		t.Fatalf("json exit=%d err=%q", code, errOut)
	}
	var rep report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if rep.Filter != "all" || rep.Totals.Entries != 3 || rep.Totals.InputTokens != 111 || rep.Totals.OutputTokens != 56 ||
		rep.Totals.ReasoningTokens != 10 || rep.Totals.CacheReadTokens != 20 || rep.Totals.CacheWriteTokens != 5 {
		t.Fatalf("unexpected totals: %+v", rep.Totals)
	}
	if len(rep.ByProviderModel) != 2 {
		t.Fatalf("want 2 rows, got %+v", rep.ByProviderModel)
	}
	first, second := rep.ByProviderModel[0], rep.ByProviderModel[1]
	if first.Provider != "openai" || first.Model != "gpt-b" || first.Entries != 2 || first.InputTokens != 101 {
		t.Fatalf("unexpected first row: %+v", first)
	}
	if second.Provider != "anthropic" || second.Model != "claude-a" || second.Entries != 1 {
		t.Fatalf("unexpected second row: %+v", second)
	}

	// Session filter includes only convA.
	code, out, errOut = runCost("--session", convA.ID, "--json")
	if code != 0 {
		t.Fatalf("session exit=%d err=%q", code, errOut)
	}
	rep = report{}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if rep.Filter != "session:"+convA.ID || rep.Totals.Entries != 2 || len(rep.ByProviderModel) != 2 {
		t.Fatalf("unexpected session report: %+v", rep)
	}

	// Freshly recorded entries fall in today and this month.
	for _, args := range [][]string{{"--today", "--json"}, {"--month", "--json"}} {
		code, out, errOut = runCost(args...)
		if code != 0 {
			t.Fatalf("%v exit=%d err=%q", args, code, errOut)
		}
		rep = report{}
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("json: %v\n%s", err, out)
		}
		if rep.Totals.Entries != 3 {
			t.Fatalf("%v: want 3 entries, got %+v", args, rep.Totals)
		}
	}
}

func TestCostFlagErrorsAndHelp(t *testing.T) {
	cases := [][]string{
		{"--today", "--month"},
		{"--session", "abc", "--today"},
		{"--session", "abc", "--month"},
		{"--session", "abc", "--today", "--month"},
		{"--bogus"},
		{"extra"},
	}
	for _, args := range cases {
		code, _, _ := runCost(args...)
		if code != 2 {
			t.Fatalf("%v: want exit 2, got %d", args, code)
		}
	}

	for _, flagArg := range []string{"-h", "--help"} {
		code, out, errOut := runCost(flagArg)
		if code != 0 || !strings.Contains(out, "Usage: gg cost") || errOut != "" {
			t.Fatalf("%s exit=%d out=%q err=%q", flagArg, code, out, errOut)
		}
	}
}
