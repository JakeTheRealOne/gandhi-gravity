package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode"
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
	Store               *Store
	Models              *ModelRegistry
	Chat                ChatClient
	Tools               *ToolExecutor
	Checkpoints         *CheckpointEngine
	MaxIterations       int
	SystemPrompt        string
	LocalMaxConcurrency int // local GPU concurrency limit; 0 = 1, values > 32 are clamped to 32
	Compaction          CompactionConfig
	GlobalRulesDir      string          // pinned AGENTS.md/GANDHI.md dir; default ~/.gandhi-gravity/config
	SpendCaps           SpendCaps       // optional USD spend circuit breakers (PRD-OSS-005)
	CompactionAsker     CompactionAsker // interactive compaction choices when compactionMode=ask
	OnEvent             AgentEventFunc  // optional turn progression callback (TUI/ACP)
}

// Agent runs single-turn prompt execution: model calls, tool-call round trips
// through ToolExecutor, transcript/ledger recording, and pre-turn checkpoints.
type Agent struct {
	store           *Store
	models          *ModelRegistry
	chat            ChatClient
	tools           *ToolExecutor
	checkpoints     *CheckpointEngine
	maxIterations   int
	systemPrompt    string
	localGPU        *LocalGPUGovernor
	compaction      CompactionConfig
	globalRulesDir  string
	spendCaps       SpendCaps
	compactionAsker CompactionAsker
	onEvent         AgentEventFunc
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
	localMax := opts.LocalMaxConcurrency
	if localMax < 0 {
		return nil, fmt.Errorf("%w: local max concurrency must be 0-%d", ErrInvalidInput, agentMaxLocalConcurrencyCap)
	}
	// 0 uses the process-wide default governor so separate agents share the limit.
	governor := defaultLocalGPUGovernor
	if localMax > 0 {
		if localMax > agentMaxLocalConcurrencyCap {
			localMax = agentMaxLocalConcurrencyCap
		}
		governor = NewLocalGPUGovernor(localMax)
	}
	compaction, err := opts.Compaction.Normalize()
	if err != nil {
		return nil, err
	}
	if err := opts.SpendCaps.Validate(); err != nil {
		return nil, err
	}
	return &Agent{
		store:           opts.Store,
		models:          opts.Models,
		chat:            opts.Chat,
		tools:           opts.Tools,
		checkpoints:     opts.Checkpoints,
		maxIterations:   maxIter,
		systemPrompt:    opts.SystemPrompt,
		localGPU:        governor,
		compaction:      compaction,
		globalRulesDir:  opts.GlobalRulesDir,
		spendCaps:       opts.SpendCaps,
		compactionAsker: opts.CompactionAsker,
		onEvent:         opts.OnEvent,
	}, nil
}

type TurnInput struct {
	ConversationID string // empty creates a new conversation
	ProjectID      string
	Prompt         string
	Model          string // profile ID, "auto", or empty (conversation default / auto)
	Offline        bool
	// ReasoningEffort overrides the profile's reasoning effort for this turn
	// (FSD --effort): minimal|low|medium|high|xhigh|max.
	ReasoningEffort string
	// ThinkingBudgetTokens overrides the profile's thinking budget for this turn
	// (FSD --thinking-budget). Non-nil 0 disables thinking; >0 sets the budget.
	ThinkingBudgetTokens *int
}

type TurnResult struct {
	ConversationID string         `json:"conversationId,omitempty"`
	Text           string         `json:"text"`
	Reasoning      string         `json:"reasoning,omitempty"`
	StopReason     string         `json:"stopReason,omitempty"`
	ModelID        string         `json:"model"`
	Provider       string         `json:"provider,omitempty"`
	Auto           bool           `json:"auto"`
	Attribution    string         `json:"attribution,omitempty"`
	Usage          vault.Usage    `json:"usage"`
	CostUSD        float64        `json:"costUsd"`
	Iterations     int            `json:"iterations"`
	Compacted      bool           `json:"compacted,omitempty"`
	SpendWarnings  []SpendWarning `json:"spendWarnings,omitempty"`
	ToolResults    []ToolResult   `json:"toolResults,omitempty"`
	Checkpoints    []string       `json:"checkpointIds,omitempty"`
}

// RunTurn executes one prompt turn and emits turn_started / turn_finished
// progression events when OnEvent is configured.
func (a *Agent) RunTurn(ctx context.Context, in TurnInput) (TurnResult, error) {
	a.emit(TurnEvent{Type: EventTurnStarted, ConversationID: strings.TrimSpace(in.ConversationID)})
	res, err := a.runTurn(ctx, in)
	fin := TurnEvent{
		Type: EventTurnFinished, ConversationID: res.ConversationID, ModelID: res.ModelID,
		Provider: res.Provider, Attribution: res.Attribution, Auto: res.Auto,
		StopReason: res.StopReason, CostUSD: res.CostUSD, Text: res.Text,
		Compacted: res.Compacted,
	}
	if err != nil {
		fin.Error = err.Error()
	}
	a.emit(fin)
	return res, err
}

// runTurn executes one prompt turn. A pre-turn checkpoint is taken before the
// user prompt is recorded, and another before the first mutating tool call.
func (a *Agent) runTurn(ctx context.Context, in TurnInput) (TurnResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if in.Prompt == "" || len(in.Prompt) > maxTranscriptText || !utf8.ValidString(in.Prompt) || strings.TrimSpace(in.Prompt) == "" {
		return TurnResult{}, fmt.Errorf("%w: prompt must be non-empty UTF-8", ErrInvalidInput)
	}
	effort := strings.ToLower(strings.TrimSpace(in.ReasoningEffort))
	if effort != "" && effort != "minimal" && effort != "low" && effort != "medium" && effort != "high" && effort != "xhigh" && effort != "max" {
		return TurnResult{}, fmt.Errorf("%w: effort must be minimal, low, medium, high, xhigh, or max", ErrInvalidInput)
	}
	if in.ThinkingBudgetTokens != nil && (*in.ThinkingBudgetTokens < 0 || *in.ThinkingBudgetTokens > 1_000_000) {
		return TurnResult{}, fmt.Errorf("%w: thinking budget must be 0-1000000", ErrInvalidInput)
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
	var existingHistory []TranscriptEntry
	if convID != "" {
		var err error
		existingHistory, err = a.store.ReadTranscript(convID)
		if err != nil {
			return TurnResult{}, err
		}
	}
	routeCtx := buildAutoRouteContext(in.Prompt, existingHistory)
	profile, auto, err := a.resolveModelWithContext(requested, in.Prompt, in.Offline, routeCtx)
	if err != nil {
		return TurnResult{}, err
	}
	if in.ThinkingBudgetTokens != nil && *in.ThinkingBudgetTokens > 0 {
		maxOut := int(profile.MaxOutputTokens)
		if maxOut <= 0 {
			maxOut = agentDefaultMaxOutput
		}
		if *in.ThinkingBudgetTokens >= maxOut {
			return TurnResult{}, fmt.Errorf("%w: thinking budget must be less than max output tokens (%d)", ErrInvalidInput, maxOut)
		}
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
	// Spend caps are checked before the turn starts (FSD §1.1) so an existing
	// conversation or daily cap pauses cleanly without creating a thread or
	// calling the provider.
	preWarnings, prePause, spendErr := a.checkSpendCaps(convID, 0)
	if spendErr != nil {
		return TurnResult{}, spendErr
	}
	if prePause != nil {
		a.emit(TurnEvent{Type: EventPaused, Pause: prePause})
		return TurnResult{}, prePause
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
	_ = a.store.SetConversationRunState(convID, "running")
	defer func() { _ = a.store.SetConversationRunState(convID, "idle") }()
	res := TurnResult{
		ConversationID: convID,
		ModelID:        profile.ID,
		Provider:       profile.ProviderAdapter,
		Auto:           auto,
	}
	if auto {
		res.Attribution = "Auto -> " + profile.ID
	}
	seenWarnings := map[string]bool{}
	a.emitWarnings(&res, seenWarnings, preWarnings)

	history, err := a.store.ReadTranscript(convID)
	if err != nil {
		return res, err
	}
	// Pinned global rules are re-read every turn and prepended fresh, so
	// compaction of the stored transcript can never evict them (PRD-MOD-003).
	pinnedRules, err := loadPinnedGlobalRules(a.globalRulesDir, a.compaction.MaxRuleBytes)
	if err != nil {
		return res, err
	}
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
	baseMessages := make([]vault.ChatMessage, 0, len(history)+3)
	if pinnedRules != "" {
		baseMessages = append(baseMessages, vault.ChatMessage{Role: "system", Content: pinnedRules})
	}
	if a.systemPrompt != "" {
		baseMessages = append(baseMessages, vault.ChatMessage{Role: "system", Content: a.systemPrompt})
	}
	baseMessages = append(baseMessages, historyMessages(history)...)
	pending := make([]vault.ChatMessage, 0, len(baseMessages)+1)
	pending = append(pending, baseMessages...)
	pending = append(pending, vault.ChatMessage{Role: "user", Content: in.Prompt})

	ceiling := effectiveContextCeiling(profile, conv, a.compaction)
	estimated := estimateRequestTokens(pending, toolDefs)
	if len(history) > 0 && thresholdReached(estimated, ceiling, a.compaction.ThresholdPct) {
		var compacted []TranscriptEntry
		switch a.compaction.Mode {
		case "off":
		case "ask":
			if a.compactionAsker == nil {
				return res, ErrCompactionPause
			}
			dec, err := a.compactionAsker(ctx, CompactionAskInfo{
				EstimatedTokens: estimated,
				Ceiling:         ceiling,
				ThresholdPct:    a.compaction.ThresholdPct,
				EntryCount:      len(history),
			})
			if err != nil {
				return res, err
			}
			switch dec.Action {
			case CompactionActionContinue:
			case CompactionActionCompactNow:
				compacted, err = a.compactRange(ctx, convID, history, 0, len(history)-1, &res)
			case CompactionActionSummarizePartial:
				if dec.FromIndex < 0 || dec.ToIndex < dec.FromIndex || dec.ToIndex >= len(history) {
					return res, fmt.Errorf("%w: invalid partial compaction range %d-%d for %d entries", ErrInvalidInput, dec.FromIndex, dec.ToIndex, len(history))
				}
				compacted, err = a.compactRange(ctx, convID, history, dec.FromIndex, dec.ToIndex, &res)
			default:
				return res, fmt.Errorf("%w: unknown compaction action %q", ErrInvalidInput, dec.Action)
			}
			if err != nil {
				return res, err
			}
		case "auto":
			var err error
			compacted, err = a.compactRange(ctx, convID, history, 0, len(history)-1, &res)
			if err != nil {
				return res, err
			}
		}
		if compacted != nil {
			history = compacted
			baseMessages = baseAgentMessages(pinnedRules, a.systemPrompt, history)
		}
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
		a.emit(TurnEvent{Type: EventCheckpoint, ConversationID: res.ConversationID, ModelID: res.ModelID, CheckpointID: cp.ID, TurnIndex: turnIndex})
	}
	if _, err := a.store.AppendTranscript(convID, "user", in.Prompt); err != nil {
		return res, err
	}
	transcriptLen := len(history) + 1

	messages := make([]vault.ChatMessage, 0, len(baseMessages)+1)
	messages = append(messages, baseMessages...)
	messages = append(messages, vault.ChatMessage{Role: "user", Content: in.Prompt})
	preToolCheckpointDone := false
	for iter := 0; iter < a.maxIterations; iter++ {
		warnings, pause, spendErr := a.checkSpendCaps(convID, res.CostUSD)
		if spendErr != nil {
			return res, spendErr
		}
		a.emitWarnings(&res, seenWarnings, warnings)
		if pause != nil {
			a.emit(TurnEvent{Type: EventPaused, ConversationID: res.ConversationID, ModelID: res.ModelID, Pause: pause})
			return res, pause
		}
		req := buildAgentChatRequest(profile, messages, toolDefs, effort, in.ThinkingBudgetTokens)
		var resp vault.ChatResponse
		var err error
		if isLocalProvider(profile.ProviderAdapter) {
			if err := a.localGPU.Acquire(ctx); err != nil {
				return res, err
			}
			resp, err = a.chat.Chat(ctx, profile.VaultKeyID, req)
			a.localGPU.Release()
		} else {
			resp, err = a.chat.Chat(ctx, profile.VaultKeyID, req)
		}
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
		a.emit(TurnEvent{
			Type: EventModelCall, ConversationID: res.ConversationID, ModelID: res.ModelID, Provider: res.Provider,
			Iteration: res.Iterations, StopReason: res.StopReason, CostUSD: entry.CostUSD,
			Usage: &TurnUsageEvent{InputTokens: resp.Usage.InputTokens, OutputTokens: resp.Usage.OutputTokens, ReasoningTokens: resp.Usage.ReasoningTokens, CacheReadTokens: resp.Usage.CacheReadTokens, CacheWriteTokens: resp.Usage.CacheWriteTokens},
		})
		warnings, pause, spendErr = a.checkSpendCaps(convID, res.CostUSD)
		if spendErr != nil {
			return res, spendErr
		}
		a.emitWarnings(&res, seenWarnings, warnings)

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
		// Pause before executing tools or the next model call once a cap is
		// reached; the reply's cost is already recorded and the transcript intact.
		if pause != nil {
			a.emit(TurnEvent{Type: EventPaused, ConversationID: res.ConversationID, ModelID: res.ModelID, CostUSD: res.CostUSD, Pause: pause})
			return res, pause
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
			a.emit(TurnEvent{Type: EventCheckpoint, ConversationID: res.ConversationID, ModelID: res.ModelID, CheckpointID: cp.ID, TurnIndex: turnIndex})
			preToolCheckpointDone = true
		}
		toolCtx := WithToolEnv(ctx, map[string]string{"GG_CONVERSATION_ID": convID, "GG_PROJECT_ID": conv.ProjectID})
		effectiveEffort := effort
		if effectiveEffort == "" && profile.Thinking.DefaultEffort != "" {
			effectiveEffort = profile.Thinking.DefaultEffort
		}
		toolCtx = WithBlameContext(toolCtx, BlameContext{
			ConversationID:    convID,
			TurnIndex:         turnIndex,
			ProviderID:        res.Provider,
			ModelID:           profile.ID,
			Effort:            effectiveEffort,
			RoutedViaAuto:     auto,
			UserPromptExcerpt: TruncateRunes(in.Prompt, blameMaxExcerptRunes),
			ReasoningDigest:   TruncateRunes(resp.Reasoning, blameMaxReasonRunes),
		})
		for _, call := range calls {
			a.emit(TurnEvent{Type: EventToolCall, ConversationID: res.ConversationID, ModelID: res.ModelID, ToolCallID: call.ID, ToolName: call.Name, ToolArguments: call.Arguments})
		}
		results, runErr := a.tools.RunToolCalls(toolCtx, a.store, convID, calls)
		for _, tr := range results {
			a.emit(TurnEvent{Type: EventToolResult, ConversationID: res.ConversationID, ModelID: res.ModelID, ToolCallID: tr.CallID, ToolName: tr.Name, ToolOutput: tr.Output, ToolIsError: tr.IsError, ToolDenied: tr.Denied})
		}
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

// compactRange summarizes history[from..to] into one summary entry, records
// the summary's usage/cost in the ledger, replaces the transcript, stores
// state.summary, and rebuilds the transcript indexes around the compressed range.
func (a *Agent) compactRange(ctx context.Context, convID string, history []TranscriptEntry, from, to int, res *TurnResult) ([]TranscriptEntry, error) {
	modelsCfg, err := a.models.Load()
	if err != nil {
		return nil, err
	}
	modelID, err := compactionModelID(a.compaction, modelsCfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCompactionFailed, err)
	}
	summarizer := &ChatSummarizer{Chat: a.chat, Registry: a.models, ModelID: modelID}
	sr, err := summarizer.SummarizeWithUsage(ctx, history[from:to+1])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCompactionFailed, err)
	}
	ledgerEntry, err := a.store.RecordUsage(RecordUsageInput{
		ConversationID:  convID,
		Provider:        sr.Provider,
		Model:           sr.ModelID,
		Usage:           sr.Usage,
		Pricing:         sr.Pricing,
		ReportedCostUSD: sr.ReportedCostUSD,
	})
	if err != nil {
		return nil, err
	}
	res.CostUSD += ledgerEntry.CostUSD
	addUsage(&res.Usage, sr.Usage)
	newHistory := buildPartialSummaryEntries(history, from, to, sr.Text, a.store.now().UTC().Format(time.RFC3339Nano))
	if err := a.store.ReplaceTranscript(convID, newHistory); err != nil {
		return nil, err
	}
	if err := a.store.UpdateConversationSummary(convID, sr.Text); err != nil {
		return nil, err
	}
	res.Compacted = true
	a.emit(TurnEvent{Type: EventCompacted, ConversationID: res.ConversationID, ModelID: res.ModelID, Compacted: true})
	return newHistory, nil
}

func buildPartialSummaryEntries(history []TranscriptEntry, from, to int, summary, createdAt string) []TranscriptEntry {
	out := make([]TranscriptEntry, 0, len(history)-(to-from))
	for i := 0; i < from; i++ {
		e := history[i]
		e.Index = len(out)
		out = append(out, e)
	}
	out = append(out, TranscriptEntry{
		Index:        len(out),
		Role:         "summary",
		Text:         summary,
		CreatedAt:    createdAt,
		SummaryRange: &SummaryRange{FromIndex: from, ToIndex: to},
	})
	for i := to + 1; i < len(history); i++ {
		e := history[i]
		e.Index = len(out)
		out = append(out, e)
	}
	return out
}

func baseAgentMessages(pinnedRules, systemPrompt string, history []TranscriptEntry) []vault.ChatMessage {
	out := make([]vault.ChatMessage, 0, len(history)+2)
	if pinnedRules != "" {
		out = append(out, vault.ChatMessage{Role: "system", Content: pinnedRules})
	}
	if systemPrompt != "" {
		out = append(out, vault.ChatMessage{Role: "system", Content: systemPrompt})
	}
	return append(out, historyMessages(history)...)
}

// resolveModel is the legacy no-context form used by direct callers/tests.
func (a *Agent) resolveModel(requested, prompt string, offline bool) (ModelProfile, bool, error) {
	return a.resolveModelWithContext(requested, prompt, offline, AutoRouteContext{})
}

// resolveModelWithContext returns the profile for an explicit profile ID or
// the Auto router selection. Auto routing classifies the turn (see
// classifyTurnSlot) and uses the matching slot; offline prefers local slots.
// When no slot is chosen or the chosen slot is empty, it preserves the legacy
// order: fallbackOrder slots, then fast, coding, reasoning, localPrivate.
func (a *Agent) resolveModelWithContext(requested, prompt string, offline bool, routeCtx AutoRouteContext) (ModelProfile, bool, error) {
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
	p, err := selectAutoProfileWithContext(cfg, prompt, offline, routeCtx)
	if err != nil {
		return ModelProfile{}, false, err
	}
	if p.VaultKeyID == "" {
		return ModelProfile{}, false, fmt.Errorf("%w: model %q has no vault key", ErrInvalidInput, p.ID)
	}
	return p, true, nil
}

const autoLongContextTokens = 32000

// AutoRouteContext carries FSD §7.5 turn-complexity inputs beyond the prompt
// text: transcript token length, leading slash command, tool/diff presence,
// and error stack traces.
type AutoRouteContext struct {
	EstimatedTokens int64
	SlashCommand    string
	HasToolHistory  bool
	HasDiff         bool
	HasStackTrace   bool
}

func buildAutoRouteContext(prompt string, history []TranscriptEntry) AutoRouteContext {
	ctx := AutoRouteContext{EstimatedTokens: EstimateTokens(prompt), SlashCommand: slashCommandFromPrompt(prompt)}
	var all strings.Builder
	all.WriteString(prompt)
	all.WriteByte('\n')
	for _, e := range history {
		ctx.EstimatedTokens += EstimateTokens(e.Text) + 4
		if e.Role == "tool" {
			ctx.HasToolHistory = true
		}
		all.WriteString(e.Text)
		all.WriteByte('\n')
	}
	text := all.String()
	ctx.HasDiff = strings.Contains(text, "diff --git") || strings.Contains(text, "@@ -") ||
		(strings.Contains(text, "--- a/") && strings.Contains(text, "+++ b/"))
	ctx.HasStackTrace = strings.Contains(text, "panic:") || strings.Contains(text, "Traceback (most recent call last)") ||
		strings.Contains(text, "goroutine ") || strings.Contains(text, "stack trace")
	return ctx
}

// selectAutoProfile is the legacy no-context form.
func selectAutoProfile(cfg ModelsConfig, prompt string, offline bool) (ModelProfile, error) {
	return selectAutoProfileWithContext(cfg, prompt, offline, AutoRouteContext{})
}

// selectAutoProfileWithContext picks the Auto router model. Routing heuristic:
//  1. offline: localPrivate slot if it names a local provider, else the first
//     configured slot whose model is local; if none, legacy fallback (so the
//     caller's offline check still reports ErrOfflineBlocked).
//  2. reasoning: stack traces, debugging/architecture/algorithm/audit/"why".
//  3. coding: diff/tool history, code fences/backticks, file paths/extensions,
//     identifiers, or fix/implement/refactor/test/compile/build/function/bug/patch/diff.
//  4. slash commands: review/security-review/plan/etc -> reasoning; diff/rewind/
//     fork/blame/etc -> coding; known utility commands -> fast.
//  5. long context (>= 32000 estimated tokens) -> reasoning.
//  6. fast: <= 80 runes or <= 12 words with no coding/reasoning signal, or
//     greeting/translate/format/title prompts -> fast.
//  7. otherwise (or when the chosen slot is empty): fallbackOrder then
//     fast, coding, reasoning, localPrivate.
func selectAutoProfileWithContext(cfg ModelsConfig, prompt string, offline bool, routeCtx AutoRouteContext) (ModelProfile, error) {
	if !cfg.AutoRouter.Enabled {
		return ModelProfile{}, fmt.Errorf("%w: auto routing is disabled; select a model", ErrInvalidInput)
	}
	order := autoSlotOrder(cfg)
	if offline {
		if p, ok := autoSlotProfile(cfg, "localPrivate"); ok && isLocalProvider(p.ProviderAdapter) {
			return p, nil
		}
		for _, slot := range order {
			if p, ok := autoSlotProfile(cfg, slot); ok && isLocalProvider(p.ProviderAdapter) {
				return p, nil
			}
		}
		return selectAutoFallback(cfg, order)
	}
	switch classifyTurnSlot(prompt, routeCtx) {
	case "reasoning":
		if p, ok := autoSlotProfile(cfg, "reasoning"); ok {
			return p, nil
		}
	case "coding":
		if p, ok := autoSlotProfile(cfg, "coding"); ok {
			return p, nil
		}
	case "fast":
		if p, ok := autoSlotProfile(cfg, "fast"); ok {
			return p, nil
		}
	}
	return selectAutoFallback(cfg, order)
}

var (
	autoReasoningCommands = map[string]bool{
		"review": true, "code-review": true, "security-review": true, "sec-review": true,
		"plan": true, "boost": true, "swarm": true, "teamwork": true, "run-workflow": true,
		"goal": true, "grill-me": true, "learn": true,
	}
	autoUtilityCommands = map[string]bool{
		"help": true, "model": true, "context": true, "compact": true, "cost": true, "usage": true,
		"vault": true, "keys": true, "clear": true, "new": true, "rename": true, "resume": true,
		"switch": true, "conversation": true, "config": true, "settings": true, "copy": true,
		"exit": true, "quit": true, "statusline": true, "tasks": true, "theme": true,
		"thinking": true, "title": true, "voice": true, "record": true, "btw": true,
		"add-dir": true, "agents": true, "open": true, "projects": true, "customizations": true,
		"guide": true, "feedback": true, "local-models": true, "local": true,
	}
	autoCodingCommands = map[string]bool{
		"diff": true, "rewind": true, "undo": true, "checkpoint": true, "fork": true,
		"branch": true, "blame": true, "permissions": true, "mcp": true, "plugin": true,
		"plugins": true, "migrate-agent-settings": true, "migrate-workflows": true, "skills": true,
	}
)

func autoSlotOrder(cfg ModelsConfig) []string {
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
	return order
}

func autoSlotProfile(cfg ModelsConfig, slot string) (ModelProfile, bool) {
	id := strings.TrimSpace(cfg.AutoRouter.Slots[slot])
	if id == "" {
		return ModelProfile{}, false
	}
	for _, p := range cfg.Models {
		if p.ID == id {
			return p, true
		}
	}
	return ModelProfile{}, false
}

func selectAutoFallback(cfg ModelsConfig, order []string) (ModelProfile, error) {
	for _, slot := range order {
		if p, ok := autoSlotProfile(cfg, slot); ok {
			return p, nil
		}
	}
	return ModelProfile{}, fmt.Errorf("%w: auto routing has no configured model slots", ErrInvalidInput)
}

var (
	autoReasoningWords = map[string]bool{
		"why": true, "debug": true, "debugging": true, "traceback": true, "stacktrace": true,
		"panic": true, "architecture": true, "architect": true, "design": true, "prove": true,
		"proof": true, "algorithm": true, "concurrency": true, "deadlock": true, "race": true,
		"audit": true, "analyze": true, "analysis": true,
	}
	autoReasoningPhrases = []string{
		"stack trace", "root cause", "security audit", "security review", "race condition",
	}
	autoCodingWords = map[string]bool{
		"fix": true, "implement": true, "refactor": true, "test": true, "compile": true,
		"build": true, "function": true, "bug": true, "patch": true, "diff": true,
		"code": true, "method": true, "class": true, "struct": true, "api": true,
		"commit": true, "lint": true, "import": true, "package": true,
	}
	autoFastWords = map[string]bool{
		"hello": true, "hi": true, "hey": true, "thanks": true, "translate": true,
		"translation": true, "format": true, "title": true,
	}
	autoCodeExtensions = map[string]bool{
		".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".py": true,
		".rs": true, ".java": true, ".c": true, ".cpp": true, ".h": true, ".cs": true,
		".rb": true, ".sh": true, ".json": true, ".yaml": true, ".yml": true, ".md": true,
		".toml": true, ".sql": true, ".html": true, ".css": true,
	}
)

// classifyPromptSlot is the legacy prompt-only form.
func classifyPromptSlot(prompt string) string {
	return classifyTurnSlot(prompt, AutoRouteContext{})
}

// classifyTurnSlot returns "reasoning", "coding", "fast", or "" using a
// deterministic heuristic over the prompt plus FSD §7.5 turn context (slash
// command, estimated tokens, tool history, diff, stack traces; no regex, no
// network, < 5ms).
// slashCommandFromPrompt returns the lowercase leading slash command name
// (e.g. "/review --fix" -> "review"), or "" when the prompt has none.
func slashCommandFromPrompt(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	if !strings.HasPrefix(trimmed, "/") {
		return ""
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 || len(fields[0]) <= 1 {
		return ""
	}
	cmd := strings.ToLower(fields[0][1:])
	if strings.ContainsAny(cmd, "/\t\r\n") {
		return ""
	}
	return cmd
}

func classifyTurnSlot(prompt string, routeCtx AutoRouteContext) string {
	cmd := strings.ToLower(strings.TrimSpace(routeCtx.SlashCommand))
	if cmd == "" {
		cmd = slashCommandFromPrompt(prompt)
	}
	if cmd != "" {
		switch {
		case autoReasoningCommands[cmd]:
			return "reasoning"
		case autoCodingCommands[cmd]:
			return "coding"
		case autoUtilityCommands[cmd]:
			return "fast"
		}
	}
	lower := strings.ToLower(prompt)
	words := strings.FieldsFunc(lower, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	rawFields := strings.Fields(lower)
	if routeCtx.HasStackTrace || hasAnyWord(words, autoReasoningWords) || containsAny(lower, autoReasoningPhrases) {
		return "reasoning"
	}
	if routeCtx.HasDiff || routeCtx.HasToolHistory || strings.Contains(lower, "`") || hasCodeToken(rawFields) || hasAnyWord(words, autoCodingWords) {
		return "coding"
	}
	if routeCtx.EstimatedTokens >= autoLongContextTokens {
		return "reasoning"
	}
	if utf8.RuneCountInString(prompt) <= 80 || len(words) <= 12 || hasAnyWord(words, autoFastWords) {
		return "fast"
	}
	return ""
}

func hasAnyWord(words []string, set map[string]bool) bool {
	for _, w := range words {
		if set[w] {
			return true
		}
	}
	return false
}

func containsAny(s string, phrases []string) bool {
	for _, p := range phrases {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func hasCodeToken(fields []string) bool {
	for _, f := range fields {
		f = strings.Trim(f, ".,;:!?)]}\"'")
		if f == "" || strings.HasPrefix(f, "http://") || strings.HasPrefix(f, "https://") {
			continue
		}
		if strings.Contains(f, "/") && hasLetter(f) {
			return true
		}
		if i := strings.LastIndexByte(f, '.'); i > 0 && autoCodeExtensions[f[i:]] {
			return true
		}
		if strings.Contains(f, "()") {
			return true
		}
		if i := strings.IndexByte(f, '_'); i > 0 && i < len(f)-1 && isLetter(f[i-1]) && isLetter(f[i+1]) {
			return true
		}
	}
	return false
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func isLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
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

func buildAgentChatRequest(profile ModelProfile, messages []vault.ChatMessage, tools []vault.ToolDefinition, effortOverride string, budgetOverride *int) vault.ChatRequest {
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
	if effortOverride != "" {
		req.ReasoningEffort = effortOverride
	}
	if budgetOverride != nil {
		if *budgetOverride == 0 {
			req.ReasoningEffort = ""
			req.ThinkingBudgetTokens = 0
		} else {
			req.ThinkingBudgetTokens = *budgetOverride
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
