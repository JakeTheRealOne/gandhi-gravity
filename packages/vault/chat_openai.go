package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type openAIFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIFunctionCall `json:"function"`
}

type openAIChatMessage struct {
	Role       string           `json:"role"`
	Content    *string          `json:"content"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAITool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters,omitempty"`
	} `json:"function"`
}

type openAIChatRequestBody struct {
	Model           string              `json:"model"`
	Messages        []openAIChatMessage `json:"messages"`
	MaxTokens       int                 `json:"max_tokens,omitempty"`
	Temperature     *float64            `json:"temperature,omitempty"`
	TopP            *float64            `json:"top_p,omitempty"`
	Stop            []string            `json:"stop,omitempty"`
	ReasoningEffort string              `json:"reasoning_effort,omitempty"`
	Tools           []openAITool        `json:"tools,omitempty"`
}

type openAIChatResponseBody struct {
	Choices []struct {
		Message struct {
			Content          json.RawMessage `json:"content"`
			Reasoning        string          `json:"reasoning"`
			ReasoningContent string          `json:"reasoning_content"`
			ToolCalls        []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string          `json:"name"`
					Arguments json.RawMessage `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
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
		om := openAIChatMessage{Role: m.Role, ToolCallID: m.ToolCallID}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			content := m.Content
			om.Content = &content
		}
		for _, tc := range m.ToolCalls {
			om.ToolCalls = append(om.ToolCalls, openAIToolCall{
				ID:       tc.ID,
				Type:     "function",
				Function: openAIFunctionCall{Name: tc.Name, Arguments: string(tc.Arguments)},
			})
		}
		body.Messages = append(body.Messages, om)
	}
	for _, t := range req.Tools {
		var ot openAITool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.Parameters
		body.Tools = append(body.Tools, ot)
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

	resp, err := doChatRequest(ctx, client, httpReq)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("vault: provider request failed: %s", sanitizeRequestError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ChatResponse{}, providerErrorFromResponse(e, resp)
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
		Provider:   e.Provider,
	}
	if len(choice.Message.ToolCalls) > maxToolCallsPerMsg {
		return ChatResponse{}, fmt.Errorf("%w: too many tool calls", ErrInvalidProviderResponse)
	}
	for i, tc := range choice.Message.ToolCalls {
		name := strings.TrimSpace(tc.Function.Name)
		if validateToolName(name) != nil {
			return ChatResponse{}, fmt.Errorf("%w: invalid tool call name", ErrInvalidProviderResponse)
		}
		args, err := parseOpenAIToolArguments(tc.Function.Arguments)
		if err != nil {
			return ChatResponse{}, err
		}
		id := strings.TrimSpace(tc.ID)
		if id == "" {
			id = fmt.Sprintf("call_%d", i+1)
		} else if validateToolCallID(id) != nil {
			return ChatResponse{}, fmt.Errorf("%w: invalid tool call id", ErrInvalidProviderResponse)
		}
		result.ToolCalls = append(result.ToolCalls, ToolCall{ID: id, Name: name, Arguments: args})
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

// parseOpenAIToolArguments accepts the OpenAI stringified JSON arguments (or an
// inline object from compatible gateways) and returns a validated JSON object.
func parseOpenAIToolArguments(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return json.RawMessage("{}"), nil
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		trimmed = bytes.TrimSpace([]byte(s))
		if len(trimmed) == 0 {
			return json.RawMessage("{}"), nil
		}
	}
	if trimmed[0] != '{' || len(trimmed) > maxToolArgsLen || !json.Valid(trimmed) {
		return nil, fmt.Errorf("%w: invalid tool arguments", ErrInvalidProviderResponse)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("%w: invalid tool arguments", ErrInvalidProviderResponse)
	}
	compact, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid tool arguments", ErrInvalidProviderResponse)
	}
	return json.RawMessage(compact), nil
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
