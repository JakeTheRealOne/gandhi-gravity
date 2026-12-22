package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const (
	agentDefaultMaxIterations = 8
	agentMaxIterationsCap     = 32
	agentDefaultMaxOutput     = 4096
	agentTitleMaxRunes        = 80
	agentMaxSystemPrompt      = 64 << 10
)

var (
	ErrToolsUnavailable    = errors.New("daemon: model requested tools but no tool executor is configured")
	ErrMaxToolIterations   = errors.New("daemon: max tool iterations reached")
	ErrEmptyModelResponse  = errors.New("daemon: model returned empty response")
	ErrOfflineBlocked      = errors.New("daemon: offline mode blocks non-local providers")
	ErrUnsupportedModelRef = errors.New("daemon: unsupported model selector")
)

// ChatClient is the subset of *vault.Vault used by the agent runtime.
type ChatClient interface {
	Chat(ctx context.Context, keyID string, req vault.ChatRequest) (vault.ChatResponse, error)
}

// KeyInspector is optionally implemented by ChatClient (e.g. *vault.Vault) so
// offline mode can reject non-loopback base URLs.
type KeyInspector interface {
	GetKey(keyID string) (vault.KeyMetadata, error)
}

type AgentOptions struct {
	Store         *Store
	Models        *ModelRegistry
	Chat          ChatClient
	Tools         *ToolExecutor
	Checkpoints   *CheckpointEngine
	MaxIterations int
	SystemPrompt  string
}

// Agent runs single-turn prompt execution: model calls, tool-call round trips
// through ToolExecutor, transcript/ledger recording, and pre-turn checkpoints.
type Agent struct {
	store         *Store
	models        *ModelRegistry
	chat          ChatClient
	tools         *ToolExecutor
	checkpoints   *CheckpointEngine
	maxIterations int
	systemPrompt  string
}

func NewAgent(opts AgentOptions) (*Agent, error) {
	if opts.Store == nil || opts.Models == nil || opts.Chat == nil {
		return nil, fmt.Errorf("%w: store, models, and chat are required", ErrInvalidInput)
	}
	maxIter := opts.MaxIterations
	if maxIter == 0 {
		maxIter = agentDefaultMaxIterations
	}
	if maxIter < 1 || maxIter > agentMaxIterationsCap {
		return nil, fmt.Errorf("%w: max iterations must be 1-%d", ErrInvalidInput, agentMaxIterationsCap)
	}
	sys := strings.TrimSpace(opts.SystemPrompt)
	if len(sys) > agentMaxSystemPrompt || !utf8.ValidString(sys) {
		return nil, fmt.Errorf("%w: invalid system prompt", ErrInvalidInput)
	}
	return &Agent{
		store:         opts.Store,
		models:        opts.Models,
		chat:          opts.Chat,
		tools:         opts.Tools,
		checkpoints:   opts.Checkpoints,
		maxIterations: maxIter,
		systemPrompt:  opts.SystemPrompt,
	}, nil
}

type TurnInput struct {
	ConversationID string // empty creates a new conversation
	ProjectID      string
	Prompt         string
	Model          string // profile ID, "auto", or empty (conversation default / auto)
	Offline        bool
}

type TurnResult struct {
	ConversationID string       `json:"conversationId,omitempty"`
	Text           string       `json:"text"`
	Reasoning      string       `json:"reasoning,omitempty"`
	StopReason     string       `json:"stopReason,omitempty"`
	ModelID        string       `json:"model"`
	Provider       string       `json:"provider,omitempty"`
	Auto           bool         `json:"auto"`
	Attribution    string       `json:"attribution,omitempty"`
	Usage          vault.Usage  `json:"usage"`
	CostUSD        float64      `json:"costUsd"`
	Iterations     int          `json:"iterations"`
	ToolResults    []ToolResult `json:"toolResults,omitempty"`
	Checkpoints    []string     `json:"checkpointIds,omitempty"`
}

// RunTurn executes one prompt turn. A pre-turn checkpoint is taken before the
// user prompt is recorded, and another before the first mutating tool call.
func (a *Agent) RunTurn(ctx context.Context, in TurnInput) (TurnResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if in.Prompt == "" || len(in.Prompt) > maxTranscriptText || !utf8.ValidString(in.Prompt) || strings.TrimSpace(in.Prompt) == "" {
		return TurnResult{}, fmt.Errorf("%w: prompt must be non-empty UTF-8", ErrInvalidInput)
	}
	var conv Conversation
	convID := strings.TrimSpace(in.ConversationID)
	if convID != "" {
		var err error
		conv, err = a.store.GetConversation(convID)
		if err != nil {
			return TurnResult{}, err
		}
		convID = conv.ID
	}
	// Resolve the model before creating a conversation so a bad selector does
	// not leave an empty thread behind.
	requested := strings.TrimSpace(in.Model)
	if requested == "" {
		if convID != "" {
			requested = conv.Model
		} else {
			requested = "auto"
		}
	}
	profile, auto, err := a.resolveModel(requested)
	if err != nil {
		return TurnResult{}, err
	}
	if in.Offline {
		if !isLocalProvider(profile.ProviderAdapter) {
			return TurnResult{}, fmt.Errorf("%w: %s", ErrOfflineBlocked, profile.ProviderAdapter)
		}
		if inspector, ok := a.chat.(KeyInspector); ok {
			meta, err := inspector.GetKey(profile.VaultKeyID)
			if err != nil {
				return TurnResult{}, err
			}
			if !isLocalProvider(meta.Provider) {
				return TurnResult{}, fmt.Errorf("%w: %s", ErrOfflineBlocked, meta.Provider)
			}
			if meta.BaseURL != "" && !isLoopbackURL(meta.BaseURL) {
				return TurnResult{}, fmt.Errorf("%w: non-loopback base URL", ErrOfflineBlocked)
			}
		}
	}
	if convID == "" {
		modelSetting := "auto"
		if requested != "auto" {
			modelSetting = profile.ID
		}
		conv, err = a.store.CreateConversation(CreateConversationInput{
			ProjectID: in.ProjectID,
			Model:     modelSetting,
			Title:     titleFromPrompt(in.Prompt),
		})
		if err != nil {
			return TurnResult{}, err
		}
		convID = conv.ID
	}
	res := TurnResult{
		ConversationID: convID,
		ModelID:        profile.ID,
		Provider:       profile.ProviderAdapter,
		Auto:           auto,
	}
	if auto {
		res.Attribution = "Auto -> " + profile.ID
	}

	history, err := a.store.ReadTranscript(convID)
	if err != nil {
		return res, err
	}
	turnIndex := 0
	for _, e := range history {
		if e.Role == "user" {
			turnIndex++
		}
	}
	if a.checkpoints != nil {
		msgIdx := len(history)
		cp, err := a.checkpoints.CreateCheckpoint(ctx, CreateCheckpointInput{
			ConversationID: convID,
			TurnIndex:      turnIndex,
			MessageIndex:   &msgIdx,
		})
		if err != nil {
			return res, err
		}
		res.Checkpoints = append(res.Checkpoints, cp.ID)
	}
	if _, err := a.store.AppendTranscript(convID, "user", in.Prompt); err != nil {
		return res, err
	}
	transcriptLen := len(history) + 1

	messages := make([]vault.ChatMessage, 0, len(history)+2)
	if a.systemPrompt != "" {
		messages = append(messages, vault.ChatMessage{Role: "system", Content: a.systemPrompt})
	}
	messages = append(messages, historyMessages(history)...)
	messages = append(messages, vault.ChatMessage{Role: "user", Content: in.Prompt})

	var toolDefs []vault.ToolDefinition
	if a.tools != nil && profile.Capabilities.Tools {
		for _, def := range BuiltinToolDefinitions() {
			toolDefs = append(toolDefs, vault.ToolDefinition{
				Name:        def.Name,
				Description: def.Description,
				Parameters:  def.Parameters,
			})
		}
	}
	preToolCheckpointDone := false
	for iter := 0; iter < a.maxIterations; iter++ {
		req := buildAgentChatRequest(profile, messages, toolDefs)
		resp, err := a.chat.Chat(ctx, profile.VaultKeyID, req)
		if err != nil {
			return res, err
		}
		res.Iterations++
		res.Provider = firstNonEmptyString(resp.Provider, profile.ProviderAdapter)
		res.StopReason = resp.StopReason
		addUsage(&res.Usage, resp.Usage)
		entry, err := a.store.RecordUsage(RecordUsageInput{
			ConversationID:  convID,
			Provider:        res.Provider,
			Model:           profile.ID,
			Usage:           resp.Usage,
			Pricing:         profile.PricingPer1MTokensUSD,
			ReportedCostUSD: resp.ReportedCostUSD,
		})
		if err != nil {
			return res, err
		}
		res.CostUSD += entry.CostUSD

		if len(resp.ToolCalls) == 0 {
			text := resp.Text
			if strings.TrimSpace(text) == "" {
				return res, ErrEmptyModelResponse
			}
			if _, err := a.store.AppendTranscript(convID, "assistant", text); err != nil {
				return res, err
			}
			res.Text = text
			res.Reasoning = resp.Reasoning
			return res, nil
		}
		if a.tools == nil || len(toolDefs) == 0 {
			return res, ErrToolsUnavailable
		}
		if strings.TrimSpace(resp.Text) != "" {
			if _, err := a.store.AppendTranscript(convID, "assistant", resp.Text); err != nil {
				return res, err
			}
			transcriptLen++
		}
		messages = append(messages, vault.ChatMessage{
			Role:      "assistant",
			Content:   resp.Text,
			ToolCalls: resp.ToolCalls,
		})
		calls := make([]ToolCall, 0, len(resp.ToolCalls))
		needsCheckpoint := false
		for _, tc := range resp.ToolCalls {
			calls = append(calls, ToolCall{ID: tc.ID, Name: tc.Name, Arguments: tc.Arguments})
			if mutatingTool(tc.Name) {
				needsCheckpoint = true
			}
		}
		if needsCheckpoint && a.checkpoints != nil && !preToolCheckpointDone {
			msgIdx := transcriptLen
			cp, err := a.checkpoints.CreateCheckpoint(ctx, CreateCheckpointInput{
				ConversationID: convID,
				TurnIndex:      turnIndex,
				MessageIndex:   &msgIdx,
			})
			if err != nil {
				return res, err
			}
			res.Checkpoints = append(res.Checkpoints, cp.ID)
			preToolCheckpointDone = true
		}
		results, runErr := a.tools.RunToolCalls(ctx, a.store, convID, calls)
		res.ToolResults = append(res.ToolResults, results...)
		transcriptLen += len(calls)
		if runErr != nil {
			return res, runErr
		}
		for _, tr := range results {
			payload, err := json.Marshal(tr)
			if err != nil {
				return res, err
			}
			messages = append(messages, vault.ChatMessage{
				Role:       "tool",
				ToolCallID: tr.CallID,
				Content:    string(payload),
			})
		}
	}
	return res, ErrMaxToolIterations
}

// resolveModel returns the profile for an explicit profile ID or the Auto
// router selection. Auto order: fallbackOrder slots, then fast, coding,
// reasoning, localPrivate.
func (a *Agent) resolveModel(requested string) (ModelProfile, bool, error) {
	if requested == "orchestrator" {
		return ModelProfile{}, false, fmt.Errorf("%w: %q", ErrUnsupportedModelRef, requested)
	}
	if requested != "auto" {
		p, err := a.models.Get(requested)
		if err != nil {
			return ModelProfile{}, false, err
		}
		if p.VaultKeyID == "" {
			return ModelProfile{}, false, fmt.Errorf("%w: model %q has no vault key", ErrInvalidInput, p.ID)
		}
		return p, false, nil
	}
	cfg, err := a.models.Load()
	if err != nil {
		return ModelProfile{}, false, err
	}
	p, err := selectAutoProfile(cfg)
	if err != nil {
		return ModelProfile{}, false, err
	}
	if p.VaultKeyID == "" {
		return ModelProfile{}, false, fmt.Errorf("%w: model %q has no vault key", ErrInvalidInput, p.ID)
	}
	return p, true, nil
}

func selectAutoProfile(cfg ModelsConfig) (ModelProfile, error) {
	if !cfg.AutoRouter.Enabled {
		return ModelProfile{}, fmt.Errorf("%w: auto routing is disabled; select a model", ErrInvalidInput)
	}
	order := make([]string, 0, 8)
	seen := map[string]bool{}
	for _, slot := range cfg.AutoRouter.FallbackOrder {
		if !seen[slot] {
			seen[slot] = true
			order = append(order, slot)
		}
	}
	for _, slot := range []string{"fast", "coding", "reasoning", "localPrivate"} {
		if !seen[slot] {
			seen[slot] = true
			order = append(order, slot)
		}
	}
	for _, slot := range order {
		id := strings.TrimSpace(cfg.AutoRouter.Slots[slot])
		if id == "" {
			continue
		}
		for _, p := range cfg.Models {
			if p.ID == id {
				return p, nil
			}
		}
	}
	return ModelProfile{}, fmt.Errorf("%w: auto routing has no configured model slots", ErrInvalidInput)
}

func isLocalProvider(adapter string) bool {
	switch adapter {
	case "ollama", "lmstudio", "vllm", "litert-lm":
		return true
	}
	return false
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func buildAgentChatRequest(profile ModelProfile, messages []vault.ChatMessage, tools []vault.ToolDefinition) vault.ChatRequest {
	maxOut := int(profile.MaxOutputTokens)
	if maxOut <= 0 {
		maxOut = agentDefaultMaxOutput
	}
	req := vault.ChatRequest{
		Model:           profile.ModelSlug,
		Messages:        messages,
		MaxOutputTokens: maxOut,
		Temperature:     profile.Parameters.Temperature,
		TopP:            profile.Parameters.TopP,
		StopSequences:   profile.Parameters.StopSequences,
		Tools:           tools,
	}
	switch profile.Thinking.Mode {
	case "effort_level":
		if profile.Thinking.DefaultEffort != "" {
			req.ReasoningEffort = profile.Thinking.DefaultEffort
		}
	case "token_budget":
		if profile.Thinking.BudgetTokens > 0 && profile.Thinking.BudgetTokens < maxOut {
			req.ThinkingBudgetTokens = profile.Thinking.BudgetTokens
		}
	}
	return req
}

// historyMessages replays persisted user/assistant/system/summary entries.
// shortcut: persisted tool-result entries have no structured call IDs yet and are not replayed into later turns' model history.
func historyMessages(entries []TranscriptEntry) []vault.ChatMessage {
	out := make([]vault.ChatMessage, 0, len(entries))
	for _, e := range entries {
		switch e.Role {
		case "user":
			out = append(out, vault.ChatMessage{Role: "user", Content: e.Text})
		case "assistant":
			out = append(out, vault.ChatMessage{Role: "assistant", Content: e.Text})
		case "system", "summary":
			out = append(out, vault.ChatMessage{Role: "system", Content: e.Text})
		}
	}
	return out
}

func mutatingTool(name string) bool {
	switch name {
	case "write_file", "edit_file", "run_command":
		return true
	}
	return false
}

func addUsage(dst *vault.Usage, u vault.Usage) {
	dst.InputTokens += u.InputTokens
	dst.OutputTokens += u.OutputTokens
	dst.ReasoningTokens += u.ReasoningTokens
	dst.CacheReadTokens += u.CacheReadTokens
	dst.CacheWriteTokens += u.CacheWriteTokens
}

func titleFromPrompt(prompt string) string {
	line := prompt
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	var b strings.Builder
	for _, r := range line {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	title := strings.TrimSpace(b.String())
	if title == "" {
		title = "Untitled"
	}
	runes := []rune(title)
	if len(runes) > agentTitleMaxRunes {
		title = string(runes[:agentTitleMaxRunes])
	}
	return title
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
