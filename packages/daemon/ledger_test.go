package daemon

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func approx(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-12 {
		t.Fatalf("got %.12f want %.12f", got, want)
	}
}

func TestComputeCostUSD(t *testing.T) {
	u := vault.Usage{
		InputTokens:      1000,
		OutputTokens:     500,
		ReasoningTokens:  50, // subset of output, not billed separately
		CacheReadTokens:  200,
		CacheWriteTokens: 100,
	}
	p := PricingPer1M{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75}
	// (1000*3 + 500*15 + 200*0.3 + 100*3.75) / 1e6 = 0.010935
	approx(t, ComputeCostUSD(u, p), 0.010935)
	approx(t, ComputeCostUSD(vault.Usage{}, p), 0)
}

func TestLedgerRecordAndConversationSummary(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := openTestStore(t, dir, clock)
	if _, err := os.Stat(filepath.Join(dir, ledgerFileName)); err != nil {
		t.Fatalf("cost_ledger.sqlite missing: %v", err)
	}
	conv, err := s.CreateConversation(CreateConversationInput{Title: "Budget"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateConversation(CreateConversationInput{Title: "Other"})
	if err != nil {
		t.Fatal(err)
	}

	pricing := PricingPer1M{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75}
	u1 := vault.Usage{InputTokens: 1000, OutputTokens: 500, ReasoningTokens: 50, CacheReadTokens: 200, CacheWriteTokens: 100}
	e1, err := s.RecordUsage(RecordUsageInput{
		ConversationID: conv.ID,
		Provider:       "openrouter",
		Model:          "openrouter/anthropic/claude-sonnet-5.5",
		Usage:          u1,
		Pricing:        pricing,
	})
	if err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}
	if e1.CostSource != costSourceEstimated || e1.CostUSD != 0.010935 || e1.ReportedCostUSD != nil ||
		e1.InputTokens != 1000 || e1.OutputTokens != 500 || e1.CacheReadTokens != 200 || e1.CacheWriteTokens != 100 ||
		e1.Provider != "openrouter" {
		t.Fatalf("unexpected entry: %+v", e1)
	}
	got, err := s.GetConversation(conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.InputTokens != 1000 || got.OutputTokens != 500 || got.CachedTokens != 300 {
		t.Fatalf("summary tokens = %+v", got)
	}
	approx(t, got.TotalUSD, 0.010935)

	// Provider-reported cost is diagnostic when local pricing is configured:
	// the local estimate remains authoritative for spend caps/summaries.
	reported := 0.5
	u2 := vault.Usage{InputTokens: 10, OutputTokens: 20}
	e2, err := s.RecordUsage(RecordUsageInput{
		ConversationID:  conv.ID,
		Provider:        "openai",
		Model:           "openai/gpt-x",
		Usage:           u2,
		Pricing:         pricing,
		ReportedCostUSD: &reported,
	})
	if err != nil {
		t.Fatalf("RecordUsage reported: %v", err)
	}
	approx(t, e2.CostUSD, 0.00033) // (10*3 + 20*15)/1e6
	if e2.CostSource != costSourceEstimated || e2.ReportedCostUSD == nil || *e2.ReportedCostUSD != 0.5 {
		t.Fatalf("diagnostic reported entry = %+v", e2)
	}
	got, _ = s.GetConversation(conv.ID)
	if got.InputTokens != 1010 || got.OutputTokens != 520 || got.CachedTokens != 300 {
		t.Fatalf("accumulated summary = %+v", got)
	}
	approx(t, got.TotalUSD, 0.011265)

	// When no local pricing is configured, reported cost is used.
	reportedZeroPricing := 0.75
	e3, err := s.RecordUsage(RecordUsageInput{
		ConversationID:  other.ID,
		Provider:        "ollama",
		Model:           "ollama/qwen3-coder:14b",
		Usage:           vault.Usage{InputTokens: 100, OutputTokens: 100},
		Pricing:         PricingPer1M{},
		ReportedCostUSD: &reportedZeroPricing,
	})
	if err != nil {
		t.Fatal(err)
	}
	if e3.CostSource != costSourceReported || e3.CostUSD != 0.75 || e3.ReportedCostUSD == nil || *e3.ReportedCostUSD != 0.75 {
		t.Fatalf("zero-pricing reported entry = %+v", e3)
	}

	// Second conversation (free local usage) + conversation-less usage.
	if _, err := s.RecordUsage(RecordUsageInput{
		ConversationID: other.ID,
		Provider:       "ollama",
		Model:          "ollama/qwen3-coder:14b",
		Usage:          vault.Usage{InputTokens: 100, OutputTokens: 100},
		Pricing:        PricingPer1M{},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordUsage(RecordUsageInput{
		Provider: "openai",
		Model:    "openai/gpt-x",
		Usage:    vault.Usage{InputTokens: 5, OutputTokens: 5},
		Pricing:  pricing,
	}); err != nil {
		t.Fatal(err)
	}

	entries, err := s.ListLedgerEntries(conv.ID)
	if err != nil || len(entries) != 2 || entries[0].ID != e1.ID || entries[1].ID != e2.ID {
		t.Fatalf("conv ledger = %+v, %v", entries, err)
	}
	all, err := s.ListLedgerEntries("")
	if err != nil || len(all) != 5 {
		t.Fatalf("all ledger len = %d, err=%v", len(all), err)
	}
	otherEntries, err := s.ListLedgerEntries(other.ID)
	if err != nil || len(otherEntries) != 2 || otherEntries[0].CostUSD != 0.75 || otherEntries[1].CostUSD != 0 {
		t.Fatalf("other ledger = %+v, %v", otherEntries, err)
	}

	// Persistence across reopen.
	s2 := openTestStore(t, dir, newClock())
	entries2, err := s2.ListLedgerEntries(conv.ID)
	if err != nil || len(entries2) != 2 || entries2[0].CostUSD != e1.CostUSD {
		t.Fatalf("reopen ledger = %+v, %v", entries2, err)
	}
	got2, err := s2.GetConversation(conv.ID)
	if err != nil || got2.InputTokens != 1010 || got2.CachedTokens != 300 {
		t.Fatalf("reopen summary = %+v, %v", got2, err)
	}
}

func TestLedgerValidation(t *testing.T) {
	s := openTestStore(t, t.TempDir(), newClock())
	conv, err := s.CreateConversation(CreateConversationInput{Title: "x"})
	if err != nil {
		t.Fatal(err)
	}
	good := RecordUsageInput{
		ConversationID: conv.ID,
		Provider:       "openai",
		Model:          "openai/gpt-x",
		Usage:          vault.Usage{InputTokens: 1, OutputTokens: 2},
		Pricing:        PricingPer1M{Input: 1, Output: 1},
	}
	cases := []struct {
		name string
		fn   func(in *RecordUsageInput)
		want error
	}{
		{"unknown conversation", func(in *RecordUsageInput) { in.ConversationID = "00000000-0000-4000-8000-000000000000" }, ErrNotFound},
		{"bad conversation id", func(in *RecordUsageInput) { in.ConversationID = "nope" }, ErrInvalidInput},
		{"empty provider", func(in *RecordUsageInput) { in.Provider = "" }, ErrInvalidInput},
		{"empty model", func(in *RecordUsageInput) { in.Model = "" }, ErrInvalidInput},
		{"negative input tokens", func(in *RecordUsageInput) { in.Usage.InputTokens = -1 }, ErrInvalidInput},
		{"negative output tokens", func(in *RecordUsageInput) { in.Usage.OutputTokens = -1 }, ErrInvalidInput},
		{"negative cache tokens", func(in *RecordUsageInput) { in.Usage.CacheReadTokens = -1 }, ErrInvalidInput},
		{"negative pricing", func(in *RecordUsageInput) { in.Pricing.Output = -1 }, ErrInvalidInput},
		{"nan pricing", func(in *RecordUsageInput) { in.Pricing.Input = math.NaN() }, ErrInvalidInput},
		{"absurd pricing", func(in *RecordUsageInput) { in.Pricing.Input = 1e308 }, ErrInvalidInput},
		{"cost overflow", func(in *RecordUsageInput) { in.Usage.InputTokens = maxTokensPerEntry; in.Pricing.Input = 500000 }, ErrInvalidInput},
		{"token count too large", func(in *RecordUsageInput) { in.Usage.InputTokens = maxTokensPerEntry + 1 }, ErrInvalidInput},
		{"negative reported", func(in *RecordUsageInput) { v := -0.1; in.ReportedCostUSD = &v }, ErrInvalidInput},
		{"absurd reported", func(in *RecordUsageInput) { v := 1e308; in.ReportedCostUSD = &v }, ErrInvalidInput},
		{"reported over cap", func(in *RecordUsageInput) { v := maxCostUSDPerEntry + 1; in.ReportedCostUSD = &v }, ErrInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := good
			tc.fn(&in)
			if _, err := s.RecordUsage(in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := s.ListLedgerEntries("not-a-uuid"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad filter id err = %v", err)
	}
	if entries, err := s.ListLedgerEntries("00000000-0000-4000-8000-000000000000"); err != nil || len(entries) != 0 {
		t.Fatalf("unknown conv ledger = %+v, %v", entries, err)
	}
}
