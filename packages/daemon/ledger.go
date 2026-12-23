package daemon

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const (
	ledgerFileName = "cost_ledger.sqlite"
	ledgerVersion  = 1

	maxTokensPerEntry  = 1_000_000_000
	maxCostUSDPerEntry = 1_000_000.0
)

const (
	costSourceEstimated = "estimated"
	costSourceReported  = "reported"
)

type LedgerEntry struct {
	ID               string    `json:"id"`
	ConversationID   string    `json:"conversationId,omitempty"`
	Provider         string    `json:"provider"`
	Model            string    `json:"model"`
	InputTokens      int64     `json:"inputTokens"`
	OutputTokens     int64     `json:"outputTokens"`
	ReasoningTokens  int64     `json:"reasoningTokens"`
	CacheReadTokens  int64     `json:"cacheReadTokens"`
	CacheWriteTokens int64     `json:"cacheWriteTokens"`
	CostUSD          float64   `json:"costUsd"`
	CostSource       string    `json:"costSource"`
	ReportedCostUSD  *float64  `json:"reportedCostUsd,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
}

type RecordUsageInput struct {
	ConversationID  string
	Provider        string
	Model           string
	Usage           vault.Usage
	Pricing         PricingPer1M
	ReportedCostUSD *float64
}

// ReconcileConversationCost recomputes a conversation's cost summary columns
// from its ledger entries (repairs a crash between ledger insert and aggregate update).
func (s *Store) ReconcileConversationCost(conversationID string) error {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return err
	}
	if _, err := s.GetConversation(id); err != nil {
		return err
	}
	rows, err := s.ledgerDB.Query(`SELECT input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd FROM ledger_entries WHERE conversation_id = ?`, id)
	if err != nil {
		return fmt.Errorf("daemon: load ledger for reconcile: %w", err)
	}
	var input, output, cached int64
	var total float64
	for rows.Next() {
		var in, out, cr, cw int64
		var cost float64
		if err := rows.Scan(&in, &out, &cr, &cw, &cost); err != nil {
			rows.Close()
			return err
		}
		input += in
		output += out
		cached += cr + cw
		total += cost
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if _, err := s.db.Exec(`UPDATE conversations SET input_tokens = ?, output_tokens = ?, cached_tokens = ?, total_usd = ? WHERE id = ?`,
		input, output, cached, total, id); err != nil {
		return fmt.Errorf("daemon: reconcile conversation cost: %w", err)
	}
	return nil
}

// ReconcileCostSummaries recomputes cost summaries for every conversation.
func (s *Store) ReconcileCostSummaries() error {
	rows, err := s.db.Query(`SELECT id FROM conversations`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, id := range ids {
		if err := s.ReconcileConversationCost(id); err != nil {
			return err
		}
	}
	return nil
}

// ComputeCostUSD estimates cost from normalized usage and per-1M-token pricing.
// InputTokens is uncached input; OutputTokens includes reasoning tokens.
func ComputeCostUSD(u vault.Usage, p PricingPer1M) float64 {
	total := float64(u.InputTokens)*p.Input +
		float64(u.OutputTokens)*p.Output +
		float64(u.CacheReadTokens)*p.CacheRead +
		float64(u.CacheWriteTokens)*p.CacheWrite
	return total / 1_000_000
}

func (s *Store) migrateLedger() error {
	var version int
	if err := s.ledgerDB.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("daemon: read ledger schema version: %w", err)
	}
	if version > ledgerVersion {
		return fmt.Errorf("%w: ledger %d (supported: %d)", ErrUnsupportedStore, version, ledgerVersion)
	}
	if version == ledgerVersion {
		return nil
	}
	tx, err := s.ledgerDB.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS ledger_entries (
		id TEXT PRIMARY KEY,
		conversation_id TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL,
		model TEXT NOT NULL,
		input_tokens INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		reasoning_tokens INTEGER NOT NULL,
		cache_read_tokens INTEGER NOT NULL,
		cache_write_tokens INTEGER NOT NULL,
		cost_usd REAL NOT NULL,
		cost_source TEXT NOT NULL,
		reported_cost_usd REAL,
		created_at INTEGER NOT NULL
	)`); err != nil {
		tx.Rollback()
		return fmt.Errorf("daemon: migrate ledger: %w", err)
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_ledger_created_at ON ledger_entries(created_at)`); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_ledger_conversation ON ledger_entries(conversation_id, created_at)`); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if _, err := s.ledgerDB.Exec(fmt.Sprintf("PRAGMA user_version = %d", ledgerVersion)); err != nil {
		return fmt.Errorf("daemon: set ledger schema version: %w", err)
	}
	return nil
}

// RecordUsage records one turn's PAYG token usage and cost, then rolls the
// totals into the owning conversation's costSummary.
func (s *Store) RecordUsage(in RecordUsageInput) (LedgerEntry, error) {
	convID := ""
	if strings.TrimSpace(in.ConversationID) != "" {
		id, err := normalizeID(in.ConversationID, "conversation")
		if err != nil {
			return LedgerEntry{}, err
		}
		exists, err := s.conversationExists(id)
		if err != nil {
			return LedgerEntry{}, err
		}
		if !exists {
			return LedgerEntry{}, ErrNotFound
		}
		convID = id
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider == "" || len(provider) > maxLabelLen || hasControlChars(provider) {
		return LedgerEntry{}, fmt.Errorf("%w: invalid provider", ErrInvalidInput)
	}
	model := strings.TrimSpace(in.Model)
	if model == "" || len(model) > maxModelLen || hasControlChars(model) || !utf8.ValidString(model) {
		return LedgerEntry{}, fmt.Errorf("%w: invalid model", ErrInvalidInput)
	}
	u := in.Usage
	if u.InputTokens < 0 || u.OutputTokens < 0 || u.ReasoningTokens < 0 || u.CacheReadTokens < 0 || u.CacheWriteTokens < 0 {
		return LedgerEntry{}, fmt.Errorf("%w: token counts must be non-negative", ErrInvalidInput)
	}
	if u.InputTokens > maxTokensPerEntry || u.OutputTokens > maxTokensPerEntry ||
		u.ReasoningTokens > maxTokensPerEntry || u.CacheReadTokens > maxTokensPerEntry || u.CacheWriteTokens > maxTokensPerEntry {
		return LedgerEntry{}, fmt.Errorf("%w: token count out of range", ErrInvalidInput)
	}
	p := in.Pricing
	if !validFloat(p.Input) || !validFloat(p.Output) || !validFloat(p.CacheRead) || !validFloat(p.CacheWrite) ||
		p.Input < 0 || p.Output < 0 || p.CacheRead < 0 || p.CacheWrite < 0 ||
		p.Input > maxCostUSDPerEntry || p.Output > maxCostUSDPerEntry || p.CacheRead > maxCostUSDPerEntry || p.CacheWrite > maxCostUSDPerEntry {
		return LedgerEntry{}, fmt.Errorf("%w: invalid pricing", ErrInvalidInput)
	}
	estimated := ComputeCostUSD(u, p)
	if !validFloat(estimated) || estimated < 0 || estimated > maxCostUSDPerEntry {
		return LedgerEntry{}, fmt.Errorf("%w: cost out of range", ErrInvalidInput)
	}
	// Provider-reported cost is untrusted metadata. It is authoritative only
	// when no local pricing is configured (estimate == 0); otherwise the local
	// estimate drives cost summaries/spend caps and reported cost is diagnostic.
	cost := estimated
	source := costSourceEstimated
	var reported *float64
	if in.ReportedCostUSD != nil {
		r := *in.ReportedCostUSD
		if !validFloat(r) || r < 0 || r > maxCostUSDPerEntry {
			return LedgerEntry{}, fmt.Errorf("%w: invalid reported cost", ErrInvalidInput)
		}
		reported = &r
		if estimated == 0 {
			cost = r
			source = costSourceReported
		}
	}
	id, err := newUUID()
	if err != nil {
		return LedgerEntry{}, err
	}
	now := s.now().UTC()
	var reportedArg any
	if reported != nil {
		reportedArg = *reported
	}
	if _, err := s.ledgerDB.Exec(
		`INSERT INTO ledger_entries (id, conversation_id, provider, model, input_tokens, output_tokens,
			reasoning_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_source, reported_cost_usd, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, convID, provider, model, u.InputTokens, u.OutputTokens, u.ReasoningTokens,
		u.CacheReadTokens, u.CacheWriteTokens, cost, source, reportedArg, now.UnixNano(),
	); err != nil {
		return LedgerEntry{}, fmt.Errorf("daemon: insert ledger entry: %w", err)
	}
	if convID != "" {
		if _, err := s.db.Exec(
			`UPDATE conversations SET input_tokens = input_tokens + ?, output_tokens = output_tokens + ?,
				cached_tokens = cached_tokens + ?, total_usd = total_usd + ? WHERE id = ?`,
			u.InputTokens, u.OutputTokens, u.CacheReadTokens+u.CacheWriteTokens, cost, convID,
		); err != nil {
			return LedgerEntry{}, fmt.Errorf("daemon: update conversation cost summary: %w", err)
		}
	}
	return LedgerEntry{
		ID:               id,
		ConversationID:   convID,
		Provider:         provider,
		Model:            model,
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		ReasoningTokens:  u.ReasoningTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
		CostUSD:          cost,
		CostSource:       source,
		ReportedCostUSD:  reported,
		CreatedAt:        now,
	}, nil
}

// ListLedgerEntries returns ledger entries ordered oldest first; an empty
// conversationID returns entries for all conversations.
func (s *Store) ListLedgerEntries(conversationID string) ([]LedgerEntry, error) {
	query := `SELECT id, conversation_id, provider, model, input_tokens, output_tokens, reasoning_tokens,
		cache_read_tokens, cache_write_tokens, cost_usd, cost_source, reported_cost_usd, created_at
		FROM ledger_entries`
	args := []any{}
	if strings.TrimSpace(conversationID) != "" {
		id, err := normalizeID(conversationID, "conversation")
		if err != nil {
			return nil, err
		}
		query += ` WHERE conversation_id = ?`
		args = append(args, id)
	}
	query += ` ORDER BY created_at ASC, id ASC`
	rows, err := s.ledgerDB.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("daemon: list ledger entries: %w", err)
	}
	defer rows.Close()
	out := make([]LedgerEntry, 0)
	for rows.Next() {
		var e LedgerEntry
		var reported sql.NullFloat64
		var created int64
		if err := rows.Scan(
			&e.ID, &e.ConversationID, &e.Provider, &e.Model, &e.InputTokens, &e.OutputTokens,
			&e.ReasoningTokens, &e.CacheReadTokens, &e.CacheWriteTokens, &e.CostUSD, &e.CostSource,
			&reported, &created,
		); err != nil {
			return nil, err
		}
		if reported.Valid {
			r := reported.Float64
			e.ReportedCostUSD = &r
		}
		e.CreatedAt = time.Unix(0, created).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}
