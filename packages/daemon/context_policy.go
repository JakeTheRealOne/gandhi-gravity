package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

// Compaction errors (PRD-MOD-003). ErrCompactionPause is returned when
// compactionMode=ask reaches the threshold; the caller may compact manually
// (gg conversations compact) or continue with compactionMode=off.
var (
	ErrCompactionPause  = errCompactionPause{}
	ErrCompactionFailed = errors.New("daemon: auto compaction failed")
)

type errCompactionPause struct{}

func (errCompactionPause) Error() string {
	return "daemon: context threshold reached (compactionMode=ask); compact the conversation or continue with compactionMode=off"
}

// Compaction actions returned by a CompactionAsker when compactionMode=ask.
const (
	CompactionActionCompactNow       = "compact_now"
	CompactionActionSummarizePartial = "summarize_partial"
	CompactionActionContinue         = "continue"
)

// CompactionAskInfo describes why compactionMode=ask paused so a surface can
// offer Compact Now / Summarize Partial Range / Continue Without Compacting.
type CompactionAskInfo struct {
	EstimatedTokens int64
	Ceiling         int64
	ThresholdPct    int
	EntryCount      int
}

// CompactionDecision is the user's choice. For summarize_partial the inclusive
// range FromIndex..ToIndex is compressed into one summary entry.
type CompactionDecision struct {
	Action    string
	FromIndex int
	ToIndex   int
}

// CompactionAsker is invoked on threshold when compactionMode=ask. A nil asker
// preserves the headless pause behavior (ErrCompactionPause).
type CompactionAsker func(ctx context.Context, info CompactionAskInfo) (CompactionDecision, error)

// EstimateTokens is a deterministic local token estimate (~4 UTF-8 runes per
// token). shortcut: no provider tokenizer; replace if exact accounting matters.
func EstimateTokens(text string) int64 {
	runes := utf8.RuneCountInString(text)
	if runes == 0 {
		return 0
	}
	return int64((runes + 3) / 4)
}

func estimateRequestTokens(messages []vault.ChatMessage, tools []vault.ToolDefinition) int64 {
	var total int64
	for _, m := range messages {
		total += 4 + EstimateTokens(m.Content)
	}
	for _, t := range tools {
		if raw, err := json.Marshal(t); err == nil {
			total += 4 + EstimateTokens(string(raw))
		}
	}
	return total
}

// effectiveContextCeiling resolves the ceiling precedence:
// conversation override > settings/session config > model profile.
func effectiveContextCeiling(profile ModelProfile, conv Conversation, cfg CompactionConfig) int64 {
	if conv.ContextCeiling > 0 {
		return conv.ContextCeiling
	}
	if cfg.ContextCeiling > 0 {
		return cfg.ContextCeiling
	}
	if profile.EffectiveContextSize > 0 {
		return profile.EffectiveContextSize
	}
	return profile.MaxHardwareContext
}

func thresholdReached(estimated, ceiling int64, thresholdPct int) bool {
	if ceiling <= 0 {
		return false
	}
	return estimated*100 >= ceiling*int64(thresholdPct)
}

// compactionModelID picks the configured compaction model, else the Auto
// router's fast slot.
func compactionModelID(cfg CompactionConfig, models ModelsConfig) (string, error) {
	if id := strings.TrimSpace(cfg.Model); id != "" {
		return id, nil
	}
	if id := strings.TrimSpace(models.AutoRouter.Slots["fast"]); id != "" {
		return id, nil
	}
	return "", errNoCompactionModel{}
}

type errNoCompactionModel struct{}

func (errNoCompactionModel) Error() string {
	return ErrInvalidInput.Error() + ": no compaction model configured (set compactionModel or autoRouter.fast)"
}

func (errNoCompactionModel) Is(target error) bool { return target == ErrInvalidInput }
