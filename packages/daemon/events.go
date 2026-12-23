package daemon

import "encoding/json"

// Turn event types emitted through AgentOptions.OnEvent (used by TUI/ACP).
const (
	EventTurnStarted  = "turn_started"
	EventModelCall    = "model_call"
	EventToolCall     = "tool_call"
	EventToolResult   = "tool_result"
	EventCheckpoint   = "checkpoint"
	EventCompacted    = "compacted"
	EventSpendWarning = "spend_warning"
	EventPaused       = "paused"
	EventTurnFinished = "turn_finished"
)

// TurnEvent is a lightweight progression event for an active turn.
type TurnEvent struct {
	Type           string              `json:"type"`
	ConversationID string              `json:"conversationId,omitempty"`
	ModelID        string              `json:"modelId,omitempty"`
	Provider       string              `json:"provider,omitempty"`
	Attribution    string              `json:"attribution,omitempty"`
	Auto           bool                `json:"auto,omitempty"`
	Iteration      int                 `json:"iteration,omitempty"`
	StopReason     string              `json:"stopReason,omitempty"`
	Usage          *TurnUsageEvent     `json:"usage,omitempty"`
	CostUSD        float64             `json:"costUsd,omitempty"`
	ToolCallID     string              `json:"toolCallId,omitempty"`
	ToolName       string              `json:"toolName,omitempty"`
	ToolArguments  json.RawMessage     `json:"toolArguments,omitempty"`
	ToolOutput     string              `json:"toolOutput,omitempty"`
	ToolIsError    bool                `json:"toolIsError,omitempty"`
	ToolDenied     bool                `json:"toolDenied,omitempty"`
	CheckpointID   string              `json:"checkpointId,omitempty"`
	TurnIndex      int                 `json:"turnIndex,omitempty"`
	Compacted      bool                `json:"compacted,omitempty"`
	SpendWarning   *SpendWarning       `json:"spendWarning,omitempty"`
	Pause          *SpendCapPauseError `json:"pause,omitempty"`
	Text           string              `json:"text,omitempty"`
	Error          string              `json:"error,omitempty"`
}

// TurnUsageEvent mirrors vault.Usage without importing vault into event callers.
type TurnUsageEvent struct {
	InputTokens      int64
	OutputTokens     int64
	ReasoningTokens  int64
	CacheReadTokens  int64
	CacheWriteTokens int64
}

// AgentEventFunc receives progression events; it must not block the turn.
type AgentEventFunc func(TurnEvent)

func (a *Agent) emit(ev TurnEvent) {
	if a.onEvent != nil {
		a.onEvent(ev)
	}
}

func (a *Agent) emitWarnings(res *TurnResult, seen map[string]bool, warnings []SpendWarning) {
	before := len(res.SpendWarnings)
	appendSpendWarnings(res, seen, warnings)
	for _, w := range res.SpendWarnings[before:] {
		wc := w
		a.emit(TurnEvent{Type: EventSpendWarning, ConversationID: res.ConversationID, ModelID: res.ModelID, Provider: res.Provider, SpendWarning: &wc})
	}
}
