package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrKeyDisabled             = errors.New("vault: key is disabled")
	ErrUnsupportedAdapter      = errors.New("vault: provider adapter not implemented")
	ErrInvalidProviderResponse = errors.New("vault: invalid provider response")
)

const (
	maxChatModelLen      = 300
	maxChatContentLen    = 16 << 20
	maxChatStopSeqs      = 8
	maxChatStopLen       = 1024
	maxProviderErrorBody = 64 << 10
	maxProviderRespBody  = 32 << 20
	maxProviderMsgLen    = 512
	maxChatTools         = 64
	maxToolNameLen       = 128
	maxToolDescLen       = 2048
	maxToolCallIDLen     = 200
	maxToolArgsLen       = 1 << 20
	maxToolCallsPerMsg   = 64
)

// Usage is normalized token usage. InputTokens is uncached input only; cached
// tokens are reported separately (CacheReadTokens/CacheWriteTokens). OutputTokens
// includes ReasoningTokens (reasoning is a subset, not additive for pricing).
type Usage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	ReasoningTokens  int64 `json:"reasoningTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// ToolCalls is set on assistant messages; ToolCallID on role "tool" messages.
	ToolCalls  []ToolCall `json:"toolCalls,omitempty"`
	ToolCallID string     `json:"toolCallId,omitempty"`
}

// ToolDefinition describes a tool the model may call. Parameters is a JSON
// Schema object.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolCall is a model-requested tool invocation. Arguments is a JSON object.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type ChatRequest struct {
	Model                string
	Messages             []ChatMessage
	MaxOutputTokens      int
	Temperature          *float64
	TopP                 *float64
	StopSequences        []string
	ReasoningEffort      string
	ThinkingBudgetTokens int
	Tools                []ToolDefinition
}

type ChatResponse struct {
	Text            string     `json:"text"`
	Reasoning       string     `json:"reasoning,omitempty"`
	StopReason      string     `json:"stopReason,omitempty"`
	ToolCalls       []ToolCall `json:"toolCalls,omitempty"`
	Usage           Usage      `json:"usage"`
	ReportedCostUSD *float64   `json:"reportedCostUsd,omitempty"`
	Provider        string     `json:"provider,omitempty"`
}

// ProviderError describes a non-2xx response from a provider. It never carries
// the API secret or custom header values.
type ProviderError struct {
	Provider   string
	StatusCode int
	Code       string
	Message    string
}

func (e *ProviderError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("vault: %s provider returned HTTP %d", e.Provider, e.StatusCode)
	}
	return fmt.Sprintf("vault: %s provider returned HTTP %d: %s", e.Provider, e.StatusCode, e.Message)
}

// Chat sends a normalized chat completion request through the adapter for the
// provider bound to keyID. The stored key is reloaded per call (hot rotation).
func (v *Vault) Chat(ctx context.Context, keyID string, req ChatRequest) (ChatResponse, error) {
	e, err := v.entryFor(keyID)
	if err != nil {
		return ChatResponse{}, err
	}
	if !e.Enabled {
		return ChatResponse{}, ErrKeyDisabled
	}
	if err := validateChatRequest(&req); err != nil {
		return ChatResponse{}, err
	}
	client := v.adapterHTTPClient()
	switch {
	case isOpenAICompatibleProvider(e.Provider):
		return chatOpenAI(ctx, client, e, req)
	case e.Provider == "anthropic":
		return chatAnthropic(ctx, client, e, req)
	default:
		return ChatResponse{}, fmt.Errorf("%w: %q", ErrUnsupportedAdapter, e.Provider)
	}
}

var chatRetryBaseDelay = 200 * time.Millisecond

func retryableChatStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// doChatRequest retries transient provider responses (429/502/503/504) a
// bounded number of times, replaying the request body and honoring Retry-After
// (capped at 2s). Network errors are not retried because POST chat calls are
// not assumed idempotent.
func doChatRequest(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, error) {
	const maxAttempts = 3
	for attempt := 0; ; attempt++ {
		cloned := req.Clone(ctx)
		if req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			cloned.Body = body
		}
		resp, err := client.Do(cloned)
		if err != nil {
			return nil, err
		}
		if attempt >= maxAttempts-1 || !retryableChatStatus(resp.StatusCode) {
			return resp, nil
		}
		delay := chatRetryBaseDelay << attempt
		if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
			if secs, perr := strconv.Atoi(ra); perr == nil && secs >= 0 {
				if d := time.Duration(secs) * time.Second; d < 2*time.Second {
					delay = d
				} else {
					delay = 2 * time.Second
				}
			}
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (v *Vault) entryFor(keyID string) (entry, error) {
	id, err := normalizeKeyID(keyID)
	if err != nil {
		return entry{}, err
	}
	var e entry
	err = v.read(func(doc *document) error {
		idx, err := doc.find(id)
		if err != nil {
			return err
		}
		e = doc.Keys[idx]
		return nil
	})
	if err != nil {
		return entry{}, err
	}
	return e, nil
}

func (v *Vault) adapterHTTPClient() *http.Client {
	c := *v.httpClient
	if c.Timeout == defaultHTTPTimeout {
		c.Timeout = 2 * time.Minute
	}
	return &c
}

func isOpenAICompatibleProvider(provider string) bool {
	switch provider {
	case "openai", "openrouter", "openai-compatible", "deepseek", "groq", "mistral",
		"together", "fireworks", "xai", "ollama", "lmstudio", "vllm":
		return true
	}
	return false
}

func validateChatRequest(req *ChatRequest) error {
	req.Model = strings.TrimSpace(req.Model)
	if req.Model == "" || len(req.Model) > maxChatModelLen || hasControl(req.Model) || strings.ContainsAny(req.Model, " \t") {
		return fmt.Errorf("%w: invalid model", ErrInvalidInput)
	}
	if len(req.Messages) == 0 {
		return fmt.Errorf("%w: at least one message is required", ErrInvalidInput)
	}
	for i := range req.Messages {
		m := &req.Messages[i]
		m.Role = strings.ToLower(strings.TrimSpace(m.Role))
		if len(m.Content) > maxChatContentLen || !utf8.ValidString(m.Content) {
			return fmt.Errorf("%w: invalid message content", ErrInvalidInput)
		}
		switch m.Role {
		case "system", "user":
			if m.Content == "" || len(m.ToolCalls) > 0 || m.ToolCallID != "" {
				return fmt.Errorf("%w: invalid %s message", ErrInvalidInput, m.Role)
			}
		case "assistant":
			if m.Content == "" && len(m.ToolCalls) == 0 {
				return fmt.Errorf("%w: invalid message content", ErrInvalidInput)
			}
			if m.ToolCallID != "" {
				return fmt.Errorf("%w: assistant message cannot carry toolCallId", ErrInvalidInput)
			}
			if len(m.ToolCalls) > maxToolCallsPerMsg {
				return fmt.Errorf("%w: too many tool calls", ErrInvalidInput)
			}
			seen := make(map[string]bool, len(m.ToolCalls))
			for j := range m.ToolCalls {
				if err := validateToolCall(&m.ToolCalls[j]); err != nil {
					return err
				}
				if seen[m.ToolCalls[j].ID] {
					return fmt.Errorf("%w: duplicate tool call id", ErrInvalidInput)
				}
				seen[m.ToolCalls[j].ID] = true
			}
		case "tool":
			if m.Content == "" {
				return fmt.Errorf("%w: invalid message content", ErrInvalidInput)
			}
			if err := validateToolCallID(m.ToolCallID); err != nil {
				return err
			}
			if len(m.ToolCalls) > 0 {
				return fmt.Errorf("%w: tool result message cannot carry tool calls", ErrInvalidInput)
			}
		default:
			return fmt.Errorf("%w: invalid message role %q", ErrInvalidInput, m.Role)
		}
	}
	if len(req.Tools) > maxChatTools {
		return fmt.Errorf("%w: too many tools", ErrInvalidInput)
	}
	seenTools := make(map[string]bool, len(req.Tools))
	for i := range req.Tools {
		t := &req.Tools[i]
		if err := validateToolName(t.Name); err != nil {
			return err
		}
		if seenTools[t.Name] {
			return fmt.Errorf("%w: duplicate tool %q", ErrInvalidInput, t.Name)
		}
		seenTools[t.Name] = true
		if len(t.Description) > maxToolDescLen || !utf8.ValidString(t.Description) || strings.ContainsRune(t.Description, 0) {
			return fmt.Errorf("%w: invalid tool description", ErrInvalidInput)
		}
		if err := normalizeJSONObject(&t.Parameters, "tool parameters"); err != nil {
			return err
		}
	}
	if req.MaxOutputTokens < 0 || req.MaxOutputTokens > 2_000_000 {
		return fmt.Errorf("%w: invalid max output tokens", ErrInvalidInput)
	}
	if req.Temperature != nil && (math.IsNaN(*req.Temperature) || math.IsInf(*req.Temperature, 0) || *req.Temperature < 0 || *req.Temperature > 2) {
		return fmt.Errorf("%w: temperature must be 0-2", ErrInvalidInput)
	}
	if req.TopP != nil && (math.IsNaN(*req.TopP) || math.IsInf(*req.TopP, 0) || *req.TopP < 0 || *req.TopP > 1) {
		return fmt.Errorf("%w: topP must be 0-1", ErrInvalidInput)
	}
	if len(req.StopSequences) > maxChatStopSeqs {
		return fmt.Errorf("%w: too many stop sequences", ErrInvalidInput)
	}
	for _, s := range req.StopSequences {
		if s == "" || len(s) > maxChatStopLen || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return fmt.Errorf("%w: invalid stop sequence", ErrInvalidInput)
		}
	}
	if req.ReasoningEffort != "" {
		switch req.ReasoningEffort {
		case "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return fmt.Errorf("%w: invalid reasoning effort", ErrInvalidInput)
		}
	}
	if req.ThinkingBudgetTokens < 0 || req.ThinkingBudgetTokens > 1_000_000 {
		return fmt.Errorf("%w: invalid thinking budget", ErrInvalidInput)
	}
	return nil
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func applyAuthHeaders(req *http.Request, provider, secret string, custom map[string]string) error {
	spec, ok := providerSpecs[provider]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownProvider, provider)
	}
	for k, val := range spec.defaultHeaders {
		req.Header.Set(k, val)
	}
	for k, val := range custom {
		req.Header.Set(k, val)
	}
	switch spec.auth {
	case authBearer:
		req.Header.Set("Authorization", "Bearer "+secret)
	case authAnthropic:
		req.Header.Set("x-api-key", secret)
	case authGoogAPIKey:
		req.Header.Set("x-goog-api-key", secret)
	case authAzureAPIKey:
		req.Header.Set("api-key", secret)
	default:
		return fmt.Errorf("%w: %q", ErrUnsupportedAdapter, provider)
	}
	return nil
}

func providerErrorFromResponse(e entry, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxProviderErrorBody))
	pe := &ProviderError{Provider: e.Provider, StatusCode: resp.StatusCode}
	var env struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Type    string          `json:"type"`
	}
	if json.Unmarshal(body, &env) == nil {
		if len(env.Error) > 0 {
			var detail struct {
				Message string          `json:"message"`
				Type    string          `json:"type"`
				Code    json.RawMessage `json:"code"`
			}
			if json.Unmarshal(env.Error, &detail) == nil && detail.Message != "" {
				pe.Message = redactSecrets(sanitizeProviderMessage(detail.Message), e)
				pe.Code = redactSecrets(rawCodeOrString(detail.Code), e)
				if pe.Code == "" {
					pe.Code = redactSecrets(sanitizeProviderMessage(detail.Type), e)
				}
			} else {
				var s string
				if json.Unmarshal(env.Error, &s) == nil {
					pe.Message = redactSecrets(sanitizeProviderMessage(s), e)
				}
			}
		}
		if pe.Message == "" && env.Message != "" {
			pe.Message = redactSecrets(sanitizeProviderMessage(env.Message), e)
			pe.Code = redactSecrets(sanitizeProviderMessage(env.Type), e)
		}
	}
	return pe
}

// redactSecrets removes the stored key and custom header values from
// untrusted provider error text before it reaches callers/logs.
func redactSecrets(msg string, e entry) string {
	if msg == "" {
		return msg
	}
	if e.Secret != "" {
		msg = strings.ReplaceAll(msg, e.Secret, "[REDACTED]")
	}
	for _, v := range e.CustomHeaders {
		if v != "" {
			msg = strings.ReplaceAll(msg, v, "[REDACTED]")
		}
	}
	return msg
}

func rawCodeOrString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return sanitizeProviderMessage(s)
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return fmt.Sprintf("%.0f", f)
	}
	return ""
}

func sanitizeProviderMessage(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			b.WriteRune(' ')
		} else {
			b.WriteRune(r)
		}
		if b.Len() >= maxProviderMsgLen {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func decodeProviderJSON(r io.Reader, dst any) error {
	data, err := io.ReadAll(io.LimitReader(r, maxProviderRespBody+1))
	if err != nil {
		return fmt.Errorf("vault: read provider response: %w", err)
	}
	if int64(len(data)) > maxProviderRespBody {
		return fmt.Errorf("%w: response too large", ErrInvalidProviderResponse)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidProviderResponse, err)
	}
	return nil
}

func validCost(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0
}

func validateToolName(name string) error {
	if name == "" || len(name) > maxToolNameLen || !utf8.ValidString(name) {
		return fmt.Errorf("%w: invalid tool name", ErrInvalidInput)
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
			return fmt.Errorf("%w: invalid tool name", ErrInvalidInput)
		}
	}
	return nil
}

func validateToolCallID(id string) error {
	if id == "" || len(id) > maxToolCallIDLen || !utf8.ValidString(id) || hasControl(id) || strings.ContainsAny(id, " \t") {
		return fmt.Errorf("%w: invalid tool call id", ErrInvalidInput)
	}
	return nil
}

func validateToolCall(tc *ToolCall) error {
	if err := validateToolCallID(tc.ID); err != nil {
		return err
	}
	if err := validateToolName(tc.Name); err != nil {
		return err
	}
	return normalizeJSONObject(&tc.Arguments, "tool arguments")
}

// normalizeJSONObject requires *raw to be a JSON object of bounded size and
// replaces it with compact JSON.
func normalizeJSONObject(raw *json.RawMessage, what string) error {
	trimmed := bytes.TrimSpace(*raw)
	if len(trimmed) == 0 || len(trimmed) > maxToolArgsLen || trimmed[0] != '{' || !json.Valid(trimmed) {
		return fmt.Errorf("%w: invalid %s", ErrInvalidInput, what)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return fmt.Errorf("%w: invalid %s", ErrInvalidInput, what)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmed); err != nil {
		return fmt.Errorf("%w: invalid %s", ErrInvalidInput, what)
	}
	if compact.Len() > maxToolArgsLen {
		return fmt.Errorf("%w: invalid %s", ErrInvalidInput, what)
	}
	*raw = append(json.RawMessage(nil), compact.Bytes()...)
	return nil
}
