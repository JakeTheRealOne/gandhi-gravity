package daemon

import (
	"context"
	"fmt"
	"strings"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

// ModelSummarizer implements TurnSummarizer using a models.json profile
// (typically the user's configured compactionModel) and its vault key.
type ModelSummarizer struct {
	Vault           *vault.Vault
	Registry        *ModelRegistry
	ModelID         string
	MaxOutputTokens int // optional override; default uses the model profile
}

const summarizerSystemPrompt = "Summarize the following conversation transcript compactly. Preserve decisions, facts, file paths, commands, errors, and open tasks. Return only the summary text."

// SummaryResult is a generated summary plus the usage/model metadata needed
// to record its cost in the ledger.
type SummaryResult struct {
	Text            string
	Usage           vault.Usage
	Provider        string
	ModelID         string
	Pricing         PricingPer1M
	ReportedCostUSD *float64
}

func (m *ModelSummarizer) Summarize(ctx context.Context, entries []TranscriptEntry) (string, error) {
	res, err := m.SummarizeWithUsage(ctx, entries)
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

// SummarizeWithUsage is Summarize plus usage/provider/model metadata.
func (m *ModelSummarizer) SummarizeWithUsage(ctx context.Context, entries []TranscriptEntry) (SummaryResult, error) {
	if m == nil || m.Vault == nil || m.Registry == nil {
		return SummaryResult{}, fmt.Errorf("%w: summarizer vault/registry not configured", ErrInvalidInput)
	}
	return summarizeViaChat(ctx, m.Vault, m.Registry, m.ModelID, m.MaxOutputTokens, entries)
}

// ChatSummarizer is like ModelSummarizer but works with any ChatClient
// (including the one held by Agent) so auto-compaction and CLI compaction
// share one request mapping.
type ChatSummarizer struct {
	Chat            ChatClient
	Registry        *ModelRegistry
	ModelID         string
	MaxOutputTokens int
}

func (m *ChatSummarizer) Summarize(ctx context.Context, entries []TranscriptEntry) (string, error) {
	res, err := m.SummarizeWithUsage(ctx, entries)
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

// SummarizeWithUsage is Summarize plus usage/provider/model metadata.
func (m *ChatSummarizer) SummarizeWithUsage(ctx context.Context, entries []TranscriptEntry) (SummaryResult, error) {
	if m == nil || m.Chat == nil || m.Registry == nil {
		return SummaryResult{}, fmt.Errorf("%w: summarizer chat/registry not configured", ErrInvalidInput)
	}
	return summarizeViaChat(ctx, m.Chat, m.Registry, m.ModelID, m.MaxOutputTokens, entries)
}

func summarizeViaChat(ctx context.Context, chat ChatClient, registry *ModelRegistry, modelID string, maxOutOverride int, entries []TranscriptEntry) (SummaryResult, error) {
	if len(entries) == 0 {
		return SummaryResult{}, fmt.Errorf("%w: nothing to summarize", ErrInvalidInput)
	}
	profile, err := registry.Get(modelID)
	if err != nil {
		return SummaryResult{}, err
	}
	if profile.VaultKeyID == "" {
		return SummaryResult{}, fmt.Errorf("%w: summarizer model %q has no vault key", ErrInvalidInput, profile.ID)
	}
	var transcript strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&transcript, "[%d] %s: %s\n", e.Index, e.Role, e.Text)
	}
	maxOut := maxOutOverride
	if maxOut <= 0 {
		if profile.MaxOutputTokens > 0 && profile.MaxOutputTokens <= 2_000_000 {
			maxOut = int(profile.MaxOutputTokens)
		} else {
			maxOut = 1024
		}
	}
	req := vault.ChatRequest{
		Model: profile.ModelSlug,
		Messages: []vault.ChatMessage{
			{Role: "system", Content: summarizerSystemPrompt},
			{Role: "user", Content: transcript.String()},
		},
		MaxOutputTokens: maxOut,
		Temperature:     profile.Parameters.Temperature,
		TopP:            profile.Parameters.TopP,
		StopSequences:   profile.Parameters.StopSequences,
	}
	if profile.Thinking.Mode == "effort_level" && profile.Thinking.DefaultEffort != "" {
		req.ReasoningEffort = profile.Thinking.DefaultEffort
	}
	if profile.Thinking.Mode == "token_budget" && profile.Thinking.BudgetTokens > 0 {
		// Anthropic requires budget_tokens < max_tokens.
		if profile.Thinking.BudgetTokens < maxOut {
			req.ThinkingBudgetTokens = profile.Thinking.BudgetTokens
		}
	}
	resp, err := chat.Chat(ctx, profile.VaultKeyID, req)
	if err != nil {
		return SummaryResult{}, err
	}
	summary := strings.TrimSpace(resp.Text)
	if summary == "" {
		return SummaryResult{}, fmt.Errorf("%w: summarizer returned empty text", ErrInvalidInput)
	}
	provider := resp.Provider
	if provider == "" {
		provider = profile.ProviderAdapter
	}
	return SummaryResult{
		Text:            summary,
		Usage:           resp.Usage,
		Provider:        provider,
		ModelID:         profile.ID,
		Pricing:         profile.PricingPer1MTokensUSD,
		ReportedCostUSD: resp.ReportedCostUSD,
	}, nil
}
