package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIChatRequestBody struct {
	Model           string              `json:"model"`
	Messages        []openAIChatMessage `json:"messages"`
	MaxTokens       int                 `json:"max_tokens,omitempty"`
	Temperature     *float64            `json:"temperature,omitempty"`
	TopP            *float64            `json:"top_p,omitempty"`
	Stop            []string            `json:"stop,omitempty"`
	ReasoningEffort string              `json:"reasoning_effort,omitempty"`
}

type openAIChatResponseBody struct {
	Choices []struct {
		Message struct {
			Content          json.RawMessage `json:"content"`
			Reasoning        string          `json:"reasoning"`
			ReasoningContent string          `json:"reasoning_content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens     int64 `json:"cached_tokens"`
			CacheWriteTokens int64 `json:"cache_write_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens int64 `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
		Cost *float64 `json:"cost"`
	} `json:"usage"`
}

// chatOpenAI implements the OpenAI Chat Completions wire format shared by
// OpenAI, OpenRouter, and OpenAI-compatible gateways/runtimes.
func chatOpenAI(ctx context.Context, client *http.Client, e entry, req ChatRequest) (ChatResponse, error) {
	body := openAIChatRequestBody{
		Model:           req.Model,
		Messages:        make([]openAIChatMessage, 0, len(req.Messages)),
		MaxTokens:       req.MaxOutputTokens,
		Temperature:     req.Temperature,
		TopP:            req.TopP,
		Stop:            req.StopSequences,
		ReasoningEffort: req.ReasoningEffort,
	}
	for _, m := range req.Messages {
		body.Messages = append(body.Messages, openAIChatMessage{Role: m.Role, Content: m.Content})
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("vault: encode provider request: %w", err)
	}
	endpoint := strings.TrimRight(e.BaseURL, "/") + "/chat/completions"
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
	var out openAIChatResponseBody
	if err := decodeProviderJSON(resp.Body, &out); err != nil {
		return ChatResponse{}, err
	}
	if len(out.Choices) == 0 {
		return ChatResponse{}, fmt.Errorf("%w: no choices returned", ErrInvalidProviderResponse)
	}
	choice := out.Choices[0]
	result := ChatResponse{
		Text:       parseOpenAIContent(choice.Message.Content),
		Reasoning:  firstNonEmpty(choice.Message.Reasoning, choice.Message.ReasoningContent),
		StopReason: choice.FinishReason,
	}
	if u := out.Usage; u != nil {
		normalized := Usage{
			OutputTokens: u.CompletionTokens,
		}
		if normalized.OutputTokens < 0 {
			normalized.OutputTokens = 0
		}
		var cached, cacheWrite int64
		if u.PromptTokensDetails != nil {
			cached = max64(u.PromptTokensDetails.CachedTokens, 0)
			cacheWrite = max64(u.PromptTokensDetails.CacheWriteTokens, 0)
		}
		totalPrompt := u.PromptTokens
		if totalPrompt < 0 {
			totalPrompt = 0
		}
		// OpenAI-style prompt_tokens includes cached/cache-write tokens.
		uncached := totalPrompt - cached - cacheWrite
		if uncached < 0 {
			uncached = 0
		}
		normalized.InputTokens = uncached
		normalized.CacheReadTokens = cached
		normalized.CacheWriteTokens = cacheWrite
		if u.CompletionTokensDetails != nil {
			normalized.ReasoningTokens = max64(u.CompletionTokensDetails.ReasoningTokens, 0)
		}
		result.Usage = normalized
		if u.Cost != nil && validCost(*u.Cost) {
			cost := *u.Cost
			result.ReportedCostUSD = &cost
		}
	}
	return result, nil
}

func parseOpenAIContent(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			if p.Text != "" {
				b.WriteString(p.Text)
			}
		}
		return b.String()
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func max64(v, floor int64) int64 {
	if v < floor {
		return floor
	}
	return v
}
