package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicRequestBody struct {
	Model         string             `json:"model"`
	MaxTokens     int                `json:"max_tokens"`
	System        string             `json:"system,omitempty"`
	Messages      []anthropicMessage `json:"messages"`
	Temperature   *float64           `json:"temperature,omitempty"`
	TopP          *float64           `json:"top_p,omitempty"`
	StopSequences []string           `json:"stop_sequences,omitempty"`
	Thinking      *anthropicThinking `json:"thinking,omitempty"`
}

type anthropicResponseBody struct {
	Content []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Usage      struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// chatAnthropic implements the Anthropic Messages API wire format.
func chatAnthropic(ctx context.Context, client *http.Client, e entry, req ChatRequest) (ChatResponse, error) {
	if req.MaxOutputTokens <= 0 {
		return ChatResponse{}, fmt.Errorf("%w: maxOutputTokens is required for anthropic", ErrInvalidInput)
	}
	var systemParts []string
	body := anthropicRequestBody{
		Model:         req.Model,
		MaxTokens:     req.MaxOutputTokens,
		Temperature:   req.Temperature,
		TopP:          req.TopP,
		StopSequences: req.StopSequences,
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			systemParts = append(systemParts, m.Content)
		case "user", "assistant":
			body.Messages = append(body.Messages, anthropicMessage{Role: m.Role, Content: m.Content})
		}
	}
	if len(body.Messages) == 0 {
		return ChatResponse{}, fmt.Errorf("%w: anthropic requires a user or assistant message", ErrInvalidInput)
	}
	body.System = strings.Join(systemParts, "\n\n")
	if req.ThinkingBudgetTokens > 0 {
		body.Thinking = &anthropicThinking{Type: "enabled", BudgetTokens: req.ThinkingBudgetTokens}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("vault: encode provider request: %w", err)
	}
	endpoint := strings.TrimRight(e.BaseURL, "/") + "/messages"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return ChatResponse{}, fmt.Errorf("%w: invalid provider request", ErrInvalidInput)
	}
	if err := applyAuthHeaders(httpReq, e.Provider, e.Secret, e.CustomHeaders); err != nil {
		return ChatResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := client.Do(httpReq)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("vault: provider request failed: %s", sanitizeRequestError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ChatResponse{}, providerErrorFromResponse(e.Provider, resp)
	}
	var out anthropicResponseBody
	if err := decodeProviderJSON(resp.Body, &out); err != nil {
		return ChatResponse{}, err
	}
	var text, thinking strings.Builder
	for _, block := range out.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "thinking":
			thinking.WriteString(block.Thinking)
		}
	}
	return ChatResponse{
		Text:       text.String(),
		Reasoning:  thinking.String(),
		StopReason: out.StopReason,
		Usage: Usage{
			InputTokens:      max64(out.Usage.InputTokens, 0),
			OutputTokens:     max64(out.Usage.OutputTokens, 0),
			CacheReadTokens:  max64(out.Usage.CacheReadInputTokens, 0),
			CacheWriteTokens: max64(out.Usage.CacheCreationInputTokens, 0),
		},
	}, nil
}
