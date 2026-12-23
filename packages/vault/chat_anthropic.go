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
	Content any    `json:"content"`
}

type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type anthropicToolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type anthropicToolResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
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
	Tools         []anthropicTool    `json:"tools,omitempty"`
}

type anthropicResponseBody struct {
	Content []struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		Thinking string          `json:"thinking"`
		ID       string          `json:"id"`
		Name     string          `json:"name"`
		Input    json.RawMessage `json:"input"`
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
	for i := 0; i < len(req.Messages); i++ {
		m := req.Messages[i]
		switch m.Role {
		case "system":
			systemParts = append(systemParts, m.Content)
		case "user":
			body.Messages = append(body.Messages, anthropicMessage{Role: "user", Content: m.Content})
		case "assistant":
			if len(m.ToolCalls) == 0 {
				body.Messages = append(body.Messages, anthropicMessage{Role: "assistant", Content: m.Content})
				continue
			}
			blocks := make([]any, 0, len(m.ToolCalls)+1)
			if m.Content != "" {
				blocks = append(blocks, anthropicTextBlock{Type: "text", Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				blocks = append(blocks, anthropicToolUseBlock{Type: "tool_use", ID: tc.ID, Name: tc.Name, Input: tc.Arguments})
			}
			body.Messages = append(body.Messages, anthropicMessage{Role: "assistant", Content: blocks})
		case "tool":
			blocks := make([]any, 0, 1)
			for ; i < len(req.Messages) && req.Messages[i].Role == "tool"; i++ {
				tm := req.Messages[i]
				blocks = append(blocks, anthropicToolResultBlock{Type: "tool_result", ToolUseID: tm.ToolCallID, Content: tm.Content})
			}
			i--
			body.Messages = append(body.Messages, anthropicMessage{Role: "user", Content: blocks})
		}
	}
	if len(body.Messages) == 0 {
		return ChatResponse{}, fmt.Errorf("%w: anthropic requires a user or assistant message", ErrInvalidInput)
	}
	body.System = strings.Join(systemParts, "\n\n")
	if req.ThinkingBudgetTokens > 0 {
		body.Thinking = &anthropicThinking{Type: "enabled", BudgetTokens: req.ThinkingBudgetTokens}
	}
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, anthropicTool{Name: t.Name, Description: t.Description, InputSchema: t.Parameters})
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

	resp, err := doChatRequest(ctx, client, httpReq)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("vault: provider request failed: %s", sanitizeRequestError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ChatResponse{}, providerErrorFromResponse(e, resp)
	}
	var out anthropicResponseBody
	if err := decodeProviderJSON(resp.Body, &out); err != nil {
		return ChatResponse{}, err
	}
	var text, thinking strings.Builder
	var toolCalls []ToolCall
	for _, block := range out.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "thinking":
			thinking.WriteString(block.Thinking)
		case "tool_use":
			name := strings.TrimSpace(block.Name)
			if validateToolName(name) != nil {
				return ChatResponse{}, fmt.Errorf("%w: invalid tool_use name", ErrInvalidProviderResponse)
			}
			input, err := parseAnthropicToolInput(block.Input)
			if err != nil {
				return ChatResponse{}, err
			}
			id := strings.TrimSpace(block.ID)
			if id == "" {
				id = fmt.Sprintf("call_%d", len(toolCalls)+1)
			} else if validateToolCallID(id) != nil {
				return ChatResponse{}, fmt.Errorf("%w: invalid tool_use id", ErrInvalidProviderResponse)
			}
			if len(toolCalls) >= maxToolCallsPerMsg {
				return ChatResponse{}, fmt.Errorf("%w: too many tool calls", ErrInvalidProviderResponse)
			}
			toolCalls = append(toolCalls, ToolCall{ID: id, Name: name, Arguments: input})
		}
	}
	return ChatResponse{
		Text:       text.String(),
		Reasoning:  thinking.String(),
		StopReason: out.StopReason,
		ToolCalls:  toolCalls,
		Provider:   e.Provider,
		Usage: Usage{
			InputTokens:      max64(out.Usage.InputTokens, 0),
			OutputTokens:     max64(out.Usage.OutputTokens, 0),
			CacheReadTokens:  max64(out.Usage.CacheReadInputTokens, 0),
			CacheWriteTokens: max64(out.Usage.CacheCreationInputTokens, 0),
		},
	}, nil
}

func parseAnthropicToolInput(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return json.RawMessage("{}"), nil
	}
	if trimmed[0] != '{' || len(trimmed) > maxToolArgsLen || !json.Valid(trimmed) {
		return nil, fmt.Errorf("%w: invalid tool input", ErrInvalidProviderResponse)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("%w: invalid tool input", ErrInvalidProviderResponse)
	}
	compact, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid tool input", ErrInvalidProviderResponse)
	}
	return json.RawMessage(compact), nil
}
