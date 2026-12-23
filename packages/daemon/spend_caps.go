package daemon

import (
	"errors"
	"fmt"
	"time"
)

// ErrSpendCapPaused signals that a user-configured spend cap was reached and
// the turn stopped cleanly before further spending (PRD-OSS-005).
var ErrSpendCapPaused = errors.New("daemon: spend cap reached")

// SpendCapPauseError carries the cap that paused the turn so callers can show
// a Resume / Adjust Cap prompt.
type SpendCapPauseError struct {
	Scope    string  // perTurnUsd | perSessionUsd | dailyUsd
	CapUSD   float64 `json:"capUsd"`
	SpentUSD float64 `json:"spentUsd"`
}

func (e *SpendCapPauseError) Error() string {
	return fmt.Sprintf("%v (%s): %s used of %s cap; raise the cap (e.g. --max-spend) to resume", ErrSpendCapPaused, e.Scope, formatUSD(e.SpentUSD), formatUSD(e.CapUSD))
}

// formatUSD shows cents for normal amounts and keeps up to 6 decimals for
// sub-cent test caps.
func formatUSD(v float64) string {
	switch {
	case v >= 1:
		return fmt.Sprintf("$%.2f", v)
	case v >= 0.01:
		return fmt.Sprintf("$%.4f", v)
	default:
		return fmt.Sprintf("$%.6f", v)
	}
}

func (e *SpendCapPauseError) Unwrap() error { return ErrSpendCapPaused }

// SpendWarning is emitted when usage reaches SpendWarningPct of an active cap
// but the turn has not been paused yet.
type SpendWarning struct {
	Scope    string  `json:"scope"`
	CapUSD   float64 `json:"capUsd"`
	SpentUSD float64 `json:"spentUsd"`
}

// checkSpendCaps evaluates per-turn, per-conversation (session), and rolling
// 24-hour caps against turnCost and the ledger. It returns soft warnings at
// >= SpendWarningPct and a pause if any cap is reached.
func (a *Agent) checkSpendCaps(conversationID string, turnCost float64) ([]SpendWarning, *SpendCapPauseError, error) {
	caps := a.spendCaps
	if caps.PerTurnUSD <= 0 && caps.PerSessionUSD <= 0 && caps.DailyUSD <= 0 {
		return nil, nil, nil
	}
	var sessionCost float64
	if caps.PerSessionUSD > 0 && conversationID != "" {
		entries, err := a.store.ListLedgerEntries(conversationID)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			sessionCost += e.CostUSD
		}
	}
	var dailyCost float64
	if caps.DailyUSD > 0 {
		entries, err := a.store.ListLedgerEntries("")
		if err != nil {
			return nil, nil, err
		}
		cutoff := a.store.now().Add(-24 * time.Hour)
		for _, e := range entries {
			if !e.CreatedAt.Before(cutoff) {
				dailyCost += e.CostUSD
			}
		}
	}
	scopes := []struct {
		name  string
		cap   float64
		spent float64
	}{
		{"perTurnUsd", caps.PerTurnUSD, turnCost},
		{"perSessionUsd", caps.PerSessionUSD, sessionCost},
		{"dailyUsd", caps.DailyUSD, dailyCost},
	}
	var warnings []SpendWarning
	for _, s := range scopes {
		if s.cap <= 0 {
			continue
		}
		if s.spent >= s.cap {
			return warnings, &SpendCapPauseError{Scope: s.name, CapUSD: s.cap, SpentUSD: s.spent}, nil
		}
		if s.spent >= s.cap*SpendWarningPct/100 {
			warnings = append(warnings, SpendWarning{Scope: s.name, CapUSD: s.cap, SpentUSD: s.spent})
		}
	}
	return warnings, nil, nil
}

func appendSpendWarnings(res *TurnResult, seen map[string]bool, warnings []SpendWarning) {
	for _, w := range warnings {
		if seen[w.Scope] {
			continue
		}
		seen[w.Scope] = true
		res.SpendWarnings = append(res.SpendWarnings, w)
	}
}
