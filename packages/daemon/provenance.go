package daemon

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	provenanceDirName  = "blame"
	provenanceFileName = "provenance.sqlite"
	provenanceVersion  = 1

	blameMaxExcerptRunes  = 280
	blameMaxReasonRunes   = 500
	blameMaxPathLen       = 4096
	blameMaxFieldLen      = 200
	blameDiffMaxLines     = 1200
	blameDiffMaxCells     = 2_000_000
	blameBlobHashHexCheck = 64
)

// BlameRecord is one AI-authored hunk provenance record (PRD-CAP-012, FSD §7.3).
type BlameRecord struct {
	HunkID               string    `json:"hunkId"`
	RepoRoot             string    `json:"repoRoot"`
	FilePath             string    `json:"filePath"`
	LineStart            int       `json:"lineStart"`
	LineEnd              int       `json:"lineEnd"`
	NormalizedLineHashes []string  `json:"normalizedLineHashes"`
	ConversationID       string    `json:"conversationId"`
	TurnIndex            int       `json:"turnIndex"`
	ProviderID           string    `json:"providerId"`
	ModelID              string    `json:"modelId"`
	Effort               string    `json:"effort,omitempty"`
	RoutedViaAuto        bool      `json:"routedViaAuto"`
	UserPromptExcerpt    string    `json:"userPromptExcerpt"`
	ReasoningDigest      string    `json:"reasoningDigest"`
	CreatedAt            time.Time `json:"createdAt"`
}

type BlameRecordInput struct {
	RepoRoot             string
	FilePath             string
	LineStart            int
	LineEnd              int
	NormalizedLineHashes []string
	ConversationID       string
	TurnIndex            int
	ProviderID           string
	ModelID              string
	Effort               string
	RoutedViaAuto        bool
	UserPromptExcerpt    string
	ReasoningDigest      string
}

type BlameFilter struct {
	RepoRoot       string
	FilePath       string
	ConversationID string
}

// LocatedHunk is a provenance record mapped onto current file lines by
// normalized line hash matching (handles shifted lines after edits/rebases).
type LocatedHunk struct {
	BlameRecord
	CurrentLineStart int `json:"currentLineStart"`
	CurrentLineEnd   int `json:"currentLineEnd"`
}

type ProvenanceOptions struct {
	Path    string // default <home>/.gandhi-gravity/data/blame/provenance.sqlite
	DataDir string // overrides Path with <DataDir>/blame/provenance.sqlite
	Now     func() time.Time
}

type ProvenanceStore struct {
	db   *sql.DB
	path string
	now  func() time.Time
}

func OpenProvenance(opts ProvenanceOptions) (*ProvenanceStore, error) {
	path := strings.TrimSpace(opts.Path)
	if path == "" {
		if dir := strings.TrimSpace(opts.DataDir); dir != "" {
			path = filepath.Join(dir, provenanceDirName, provenanceFileName)
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("daemon: resolve home directory: %w", err)
			}
			path = filepath.Join(home, ".gandhi-gravity", "data", provenanceDirName, provenanceFileName)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("daemon: create provenance directory: %w", err)
	}
	db, err := openSQLite(path)
	if err != nil {
		return nil, fmt.Errorf("daemon: open provenance store: %w", err)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	p := &ProvenanceStore{db: db, path: path, now: now}
	if err := p.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return p, nil
}

func (p *ProvenanceStore) migrate() error {
	var version int
	if err := p.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("daemon: read provenance schema version: %w", err)
	}
	if version > provenanceVersion {
		return fmt.Errorf("%w: provenance %d (supported: %d)", ErrUnsupportedStore, version, provenanceVersion)
	}
	if version == provenanceVersion {
		return nil
	}
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS blame_hunks (
		hunk_id TEXT PRIMARY KEY,
		repo_root TEXT NOT NULL,
		file_path TEXT NOT NULL,
		line_start INTEGER NOT NULL,
		line_end INTEGER NOT NULL,
		normalized_line_hashes TEXT NOT NULL,
		conversation_id TEXT NOT NULL,
		turn_index INTEGER NOT NULL,
		provider_id TEXT NOT NULL,
		model_id TEXT NOT NULL,
		effort TEXT NOT NULL DEFAULT '',
		routed_via_auto INTEGER NOT NULL DEFAULT 0,
		user_prompt_excerpt TEXT NOT NULL,
		reasoning_digest TEXT NOT NULL,
		created_at INTEGER NOT NULL
	)`); err != nil {
		tx.Rollback()
		return fmt.Errorf("daemon: migrate provenance: %w", err)
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_blame_file ON blame_hunks(repo_root, file_path, created_at)`); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if _, err := p.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", provenanceVersion)); err != nil {
		return fmt.Errorf("daemon: set provenance schema version: %w", err)
	}
	return nil
}

func (p *ProvenanceStore) Close() error {
	if p == nil || p.db == nil {
		return nil
	}
	return p.db.Close()
}

func (p *ProvenanceStore) Path() string { return p.path }

func (p *ProvenanceStore) RecordHunk(in BlameRecordInput) (BlameRecord, error) {
	repoRoot := canonicalBlameRoot(in.RepoRoot)
	if repoRoot == "" {
		return BlameRecord{}, fmt.Errorf("%w: repo root is required", ErrInvalidInput)
	}
	filePath := strings.TrimSpace(in.FilePath)
	if filePath == "" || len(filePath) > blameMaxPathLen || hasControlChars(filePath) || strings.ContainsRune(filePath, 0) {
		return BlameRecord{}, fmt.Errorf("%w: invalid blame file path", ErrInvalidInput)
	}
	filePath = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(filepath.FromSlash(filePath))), "./")
	if filePath == "." || filePath == "" || strings.HasPrefix(filePath, "../") {
		return BlameRecord{}, fmt.Errorf("%w: blame file path must be relative inside the workspace", ErrInvalidInput)
	}
	if in.LineStart < 1 || in.LineEnd < in.LineStart || in.LineEnd > 10_000_000 {
		return BlameRecord{}, fmt.Errorf("%w: invalid blame line range", ErrInvalidInput)
	}
	wantHashes := in.LineEnd - in.LineStart + 1
	if len(in.NormalizedLineHashes) != wantHashes {
		return BlameRecord{}, fmt.Errorf("%w: normalized hashes must match line range", ErrInvalidInput)
	}
	for _, h := range in.NormalizedLineHashes {
		if len(h) != blameBlobHashHexCheck {
			return BlameRecord{}, fmt.Errorf("%w: invalid normalized line hash", ErrInvalidInput)
		}
	}
	if strings.TrimSpace(in.ConversationID) == "" || hasControlChars(in.ConversationID) || len(in.ConversationID) > blameMaxFieldLen {
		return BlameRecord{}, fmt.Errorf("%w: invalid blame conversation id", ErrInvalidInput)
	}
	if in.TurnIndex < 0 {
		return BlameRecord{}, fmt.Errorf("%w: invalid blame turn index", ErrInvalidInput)
	}
	for _, f := range []struct {
		name string
		val  string
	}{{"providerId", in.ProviderID}, {"modelId", in.ModelID}, {"effort", in.Effort}} {
		if len(f.val) > blameMaxFieldLen || hasControlChars(f.val) || strings.ContainsRune(f.val, 0) {
			return BlameRecord{}, fmt.Errorf("%w: invalid blame %s", ErrInvalidInput, f.name)
		}
	}
	if !utf8.ValidString(in.UserPromptExcerpt) || utf8.RuneCountInString(in.UserPromptExcerpt) > blameMaxExcerptRunes {
		return BlameRecord{}, fmt.Errorf("%w: prompt excerpt exceeds %d chars or is invalid UTF-8", ErrInvalidInput, blameMaxExcerptRunes)
	}
	if !utf8.ValidString(in.ReasoningDigest) || utf8.RuneCountInString(in.ReasoningDigest) > blameMaxReasonRunes {
		return BlameRecord{}, fmt.Errorf("%w: reasoning digest exceeds %d chars or is invalid UTF-8", ErrInvalidInput, blameMaxReasonRunes)
	}
	id, err := newUUID()
	if err != nil {
		return BlameRecord{}, err
	}
	hashesJSON, err := json.Marshal(in.NormalizedLineHashes)
	if err != nil {
		return BlameRecord{}, err
	}
	now := p.now().UTC()
	if _, err := p.db.Exec(
		`INSERT INTO blame_hunks (hunk_id, repo_root, file_path, line_start, line_end, normalized_line_hashes,
		 conversation_id, turn_index, provider_id, model_id, effort, routed_via_auto, user_prompt_excerpt, reasoning_digest, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, repoRoot, filePath, in.LineStart, in.LineEnd, string(hashesJSON),
		in.ConversationID, in.TurnIndex, in.ProviderID, in.ModelID, in.Effort, boolInt(in.RoutedViaAuto),
		in.UserPromptExcerpt, in.ReasoningDigest, now.UnixNano(),
	); err != nil {
		return BlameRecord{}, fmt.Errorf("daemon: record blame hunk: %w", err)
	}
	return BlameRecord{
		HunkID: id, RepoRoot: repoRoot, FilePath: filePath, LineStart: in.LineStart, LineEnd: in.LineEnd,
		NormalizedLineHashes: append([]string(nil), in.NormalizedLineHashes...), ConversationID: in.ConversationID,
		TurnIndex: in.TurnIndex, ProviderID: in.ProviderID, ModelID: in.ModelID, Effort: in.Effort,
		RoutedViaAuto: in.RoutedViaAuto, UserPromptExcerpt: in.UserPromptExcerpt,
		ReasoningDigest: in.ReasoningDigest, CreatedAt: now,
	}, nil
}

func (p *ProvenanceStore) ListHunks(f BlameFilter) ([]BlameRecord, error) {
	query := `SELECT hunk_id, repo_root, file_path, line_start, line_end, normalized_line_hashes,
		conversation_id, turn_index, provider_id, model_id, effort, routed_via_auto,
		user_prompt_excerpt, reasoning_digest, created_at FROM blame_hunks`
	var where []string
	var args []any
	if strings.TrimSpace(f.RepoRoot) != "" {
		where = append(where, "repo_root = ?")
		args = append(args, canonicalBlameRoot(f.RepoRoot))
	}
	if strings.TrimSpace(f.FilePath) != "" {
		fp := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(f.FilePath)))), "./")
		where = append(where, "file_path = ?")
		args = append(args, fp)
	}
	if strings.TrimSpace(f.ConversationID) != "" {
		where = append(where, "conversation_id = ?")
		args = append(args, strings.TrimSpace(f.ConversationID))
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY created_at ASC, hunk_id ASC"
	rows, err := p.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("daemon: list blame hunks: %w", err)
	}
	defer rows.Close()
	var out []BlameRecord
	for rows.Next() {
		var r BlameRecord
		var hashesJSON string
		var routed int
		var created int64
		if err := rows.Scan(&r.HunkID, &r.RepoRoot, &r.FilePath, &r.LineStart, &r.LineEnd, &hashesJSON,
			&r.ConversationID, &r.TurnIndex, &r.ProviderID, &r.ModelID, &r.Effort, &routed,
			&r.UserPromptExcerpt, &r.ReasoningDigest, &created); err != nil {
			return nil, fmt.Errorf("daemon: scan blame hunk: %w", err)
		}
		if err := json.Unmarshal([]byte(hashesJSON), &r.NormalizedLineHashes); err != nil {
			return nil, fmt.Errorf("%w: corrupt blame hashes", ErrCorrupt)
		}
		r.RoutedViaAuto = routed != 0
		r.CreatedAt = time.Unix(0, created).UTC()
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func canonicalBlameRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	s, err := fileMatchPath(resolveSymlinksBestEffort(abs))
	if err != nil {
		return ""
	}
	return s
}

// NormalizedLineHash returns the sha256 hex of a whitespace-normalized line.
func NormalizedLineHash(line string) string {
	norm := strings.Join(strings.Fields(strings.TrimSpace(line)), " ")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

// TruncateRunes cuts s to at most max runes (valid UTF-8 preserved).
func TruncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

type blameHunkRange struct {
	StartLine int
	EndLine   int
	Hashes    []string
}

// changedLineHunks computes the new-file line ranges that differ between old
// and new content, plus the normalized hash of each changed line.
// shortcut: O(n*m) LCS capped at 1200 lines / 2M cells; larger files record
// the whole new file as one hunk.
func changedLineHunks(oldContent, newContent string) []blameHunkRange {
	if newContent == "" || oldContent == newContent {
		return nil
	}
	oldLines := splitLines(oldContent)
	newLines := splitLines(newContent)
	if len(newLines) == 0 {
		return nil
	}
	wholeFile := func() []blameHunkRange {
		hashes := make([]string, len(newLines))
		for i, l := range newLines {
			hashes[i] = NormalizedLineHash(l)
		}
		return []blameHunkRange{{StartLine: 1, EndLine: len(newLines), Hashes: hashes}}
	}
	m, n := len(oldLines), len(newLines)
	if m == 0 {
		return wholeFile()
	}
	if m > blameDiffMaxLines || n > blameDiffMaxLines || m*n > blameDiffMaxCells {
		return wholeFile()
	}
	width := n + 1
	dp := make([]int32, (m+1)*width)
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i*width+j] = dp[(i+1)*width+j+1] + 1
			} else if a, b := dp[(i+1)*width+j], dp[i*width+j+1]; a >= b {
				dp[i*width+j] = a
			} else {
				dp[i*width+j] = b
			}
		}
	}
	changed := make([]bool, n)
	i, j := 0, 0
	for i < m && j < n {
		if oldLines[i] == newLines[j] {
			i++
			j++
		} else if dp[(i+1)*width+j] >= dp[i*width+j+1] {
			i++
		} else {
			changed[j] = true
			j++
		}
	}
	for j < n {
		changed[j] = true
		j++
	}
	var hunks []blameHunkRange
	for idx := 0; idx < n; idx++ {
		if !changed[idx] {
			continue
		}
		start := idx
		var hashes []string
		for idx < n && changed[idx] {
			hashes = append(hashes, NormalizedLineHash(newLines[idx]))
			idx++
		}
		hunks = append(hunks, blameHunkRange{StartLine: start + 1, EndLine: idx, Hashes: hashes})
	}
	return hunks
}

func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

// LocateProvenance maps stored hunks onto current file content by matching
// their normalized line-hash sequences (handles lines shifted by edits/rebases).
func LocateProvenance(records []BlameRecord, content string) []LocatedHunk {
	lines := splitLines(content)
	curHashes := make([]string, len(lines))
	for i, l := range lines {
		curHashes[i] = NormalizedLineHash(l)
	}
	var out []LocatedHunk
	for _, rec := range records {
		found := -1
		if len(rec.NormalizedLineHashes) > 0 {
			for i := 0; i+len(rec.NormalizedLineHashes) <= len(curHashes); i++ {
				match := true
				for k, h := range rec.NormalizedLineHashes {
					if curHashes[i+k] != h {
						match = false
						break
					}
				}
				if match {
					found = i
					break
				}
			}
		}
		if found < 0 {
			continue
		}
		loc := LocatedHunk{BlameRecord: rec, CurrentLineStart: found + 1, CurrentLineEnd: found + len(rec.NormalizedLineHashes)}
		out = append(out, loc)
	}
	return out
}

// CanonicalBlamePath resolves a workspace file to the stored repo_root and
// relative file_path used by provenance records.
func CanonicalBlamePath(workspace, file string) (repoRoot, relPath, resolvedFile string, err error) {
	root := canonicalBlameRoot(workspace)
	if root == "" {
		return "", "", "", fmt.Errorf("%w: invalid workspace", ErrInvalidInput)
	}
	f := strings.TrimSpace(file)
	if f == "" || strings.ContainsRune(f, 0) {
		return "", "", "", fmt.Errorf("%w: invalid file path", ErrInvalidInput)
	}
	if !filepath.IsAbs(f) {
		f = filepath.Join(workspace, f)
	}
	absFile, err := filepath.Abs(f)
	if err != nil {
		return "", "", "", fmt.Errorf("%w: invalid file path", ErrInvalidInput)
	}
	resolved := resolveSymlinksBestEffort(absFile)
	rel, err := filepath.Rel(resolveSymlinksBestEffort(mustAbs(workspace)), resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", "", fmt.Errorf("%w: file must be inside the workspace", ErrInvalidInput)
	}
	relSlash := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(rel)), "./")
	return root, relSlash, resolved, nil
}

func mustAbs(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// BlameContext carries per-turn provenance metadata from the agent to tools.
type BlameContext struct {
	ConversationID    string
	TurnIndex         int
	ProviderID        string
	ModelID           string
	Effort            string
	RoutedViaAuto     bool
	UserPromptExcerpt string
	ReasoningDigest   string
}

type blameContextKey struct{}

func WithBlameContext(ctx context.Context, bc BlameContext) context.Context {
	return context.WithValue(ctx, blameContextKey{}, bc)
}

func blameContextFromContext(ctx context.Context) (BlameContext, bool) {
	if ctx == nil {
		return BlameContext{}, false
	}
	bc, ok := ctx.Value(blameContextKey{}).(BlameContext)
	return bc, ok
}

// recordFileBlame stores provenance hunks for a successful write/edit tool.
// Best-effort: provenance failures never fail the already-applied file write.
func (e *ToolExecutor) recordFileBlame(ctx context.Context, path, oldContent, newContent string) {
	if e.provenance == nil {
		return
	}
	bc, ok := blameContextFromContext(ctx)
	if !ok || strings.TrimSpace(bc.ConversationID) == "" {
		return
	}
	hunks := changedLineHunks(oldContent, newContent)
	if len(hunks) == 0 {
		return
	}
	root, rel, _, err := CanonicalBlamePath(e.workspace, path)
	if err != nil {
		return
	}
	for _, h := range hunks {
		_, _ = e.provenance.RecordHunk(BlameRecordInput{
			RepoRoot: root, FilePath: rel, LineStart: h.StartLine, LineEnd: h.EndLine,
			NormalizedLineHashes: h.Hashes, ConversationID: bc.ConversationID, TurnIndex: bc.TurnIndex,
			ProviderID: bc.ProviderID, ModelID: bc.ModelID, Effort: bc.Effort, RoutedViaAuto: bc.RoutedViaAuto,
			UserPromptExcerpt: bc.UserPromptExcerpt, ReasoningDigest: bc.ReasoningDigest,
		})
	}
}
