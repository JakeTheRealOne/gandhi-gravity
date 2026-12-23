// Package daemon implements the shared local runtime for Gandhi Gravity:
// the unified conversation/project store (PRD-CAP-001) and the local
// ConversationService Connect HTTP+JSON API (FSD §1.2).
package daemon

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const (
	defaultDataDirName = ".gandhi-gravity/data"
	dbFileName         = "conversations.sqlite"
	schemaVersion      = 2

	defaultPageSize = 20
	maxPageSize     = 100

	maxTitleLen   = 512
	maxLabelLen   = 200
	maxTags       = 64
	maxTagLen     = 64
	maxModelLen   = 200
	maxGroupLen   = 200
	maxPathLen    = 4096
	maxEnvLen     = 200
	maxModelCtx   = 10_000_000
	transcriptDir = "brain"
)

var (
	ErrNotFound         = errors.New("daemon: not found")
	ErrProjectNotFound  = errors.New("daemon: project not found")
	ErrParentNotFound   = errors.New("daemon: parent conversation not found")
	ErrInvalidInput     = errors.New("daemon: invalid input")
	ErrCorrupt          = errors.New("daemon: corrupted store data")
	ErrUnsupportedStore = errors.New("daemon: unsupported store schema version")
)

type StoreOptions struct {
	DataDir string
	Now     func() time.Time
}

type Store struct {
	db       *sql.DB
	ledgerDB *sql.DB
	dataDir  string
	now      func() time.Time
	transMu  chan struct{} // 1-slot mutex for transcript appends
}

type Project struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type CreateProjectInput struct {
	Name string
	Path string
}

type Conversation struct {
	ID                   string
	ProjectID            string
	EnvironmentID        string
	ParentConversationID string
	Model                string
	ContextCeiling       int64
	Title                string
	TitleLocked          bool
	Tags                 []string
	Archived             bool
	Pinned               bool
	Starred              bool
	ConversationGroupID  string
	Summary              string
	RunState             string
	CheckpointCount      int32
	InputTokens          int64
	OutputTokens         int64
	CachedTokens         int64
	TotalUSD             float64
	CreatedAt            time.Time
	UpdatedAt            time.Time
	UpdateTime           time.Time
}

type CreateConversationInput struct {
	ProjectID            string
	EnvironmentID        string
	Title                string
	TitleLocked          bool
	Tags                 []string
	Model                string
	ContextCeiling       int64
	Prompt               []string
	ParentConversationID string
}

type UpdateAnnotations struct {
	Title               *string
	TitleLocked         *bool
	Tags                *[]string
	Archived            *bool
	Pinned              *bool
	Starred             *bool
	ConversationGroupID *string
}

type ListConversationsInput struct {
	PageSize             int32
	PageToken            string
	ProjectID            string
	ParentConversationID *string // nil = any; "" = top-level; value = children
	Tags                 []string
	IncludeArchived      bool
}

type ListConversationsOutput struct {
	Conversations []Conversation
	NextPageToken string
}

// OpenStore opens (or creates) the unified local store at DataDir.
func OpenStore(opts StoreOptions) (*Store, error) {
	dir := strings.TrimSpace(opts.DataDir)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("daemon: resolve home directory: %w", err)
		}
		dir = filepath.Join(home, filepath.FromSlash(defaultDataDirName))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("daemon: create data directory: %w", err)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	db, err := openSQLite(filepath.Join(dir, dbFileName))
	if err != nil {
		return nil, fmt.Errorf("daemon: open store: %w", err)
	}
	ledgerDB, err := openSQLite(filepath.Join(dir, ledgerFileName))
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("daemon: open cost ledger: %w", err)
	}
	s := &Store{
		db:       db,
		ledgerDB: ledgerDB,
		dataDir:  dir,
		now:      now,
		transMu:  make(chan struct{}, 1),
	}
	if err := s.migrate(); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.migrateLedger(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func openSQLite(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA busy_timeout = 5000",
		"PRAGMA journal_mode = WAL",
		"PRAGMA foreign_keys = ON",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", pragma, err)
		}
	}
	return db, nil
}

func (s *Store) Close() error {
	var errs []error
	if s.db != nil {
		errs = append(errs, s.db.Close())
	}
	if s.ledgerDB != nil {
		errs = append(errs, s.ledgerDB.Close())
	}
	return errors.Join(errs...)
}

// DataDir returns the root directory of the unified store.
func (s *Store) DataDir() string { return s.dataDir }

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("daemon: read schema version: %w", err)
	}
	if version > schemaVersion {
		return fmt.Errorf("%w: %d (supported: %d)", ErrUnsupportedStore, version, schemaVersion)
	}
	if version == schemaVersion {
		return nil
	}
	schema := []string{
		`CREATE TABLE IF NOT EXISTS projects (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			path TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS conversations (
			id TEXT PRIMARY KEY,
			project_id TEXT REFERENCES projects(id) ON UPDATE CASCADE ON DELETE SET NULL,
			environment_id TEXT NOT NULL DEFAULT '',
			parent_conversation_id TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT 'auto',
			context_ceiling INTEGER NOT NULL DEFAULT 0,
			title TEXT NOT NULL DEFAULT '',
			title_locked INTEGER NOT NULL DEFAULT 0,
			tags TEXT NOT NULL DEFAULT '[]',
			archived INTEGER NOT NULL DEFAULT 0,
			pinned INTEGER NOT NULL DEFAULT 0,
			starred INTEGER NOT NULL DEFAULT 0,
			conversation_group_id TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			run_state TEXT NOT NULL DEFAULT 'idle',
			checkpoint_count INTEGER NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0,
			output_tokens INTEGER NOT NULL DEFAULT 0,
			cached_tokens INTEGER NOT NULL DEFAULT 0,
			total_usd REAL NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			update_time INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_conversations_update_time
			ON conversations(update_time DESC, id DESC)`,
		`CREATE TABLE IF NOT EXISTS checkpoints (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			conversation_id TEXT NOT NULL DEFAULT '',
			workspace_path TEXT NOT NULL,
			turn_index INTEGER NOT NULL,
			message_index INTEGER NOT NULL DEFAULT 0,
			tree_sha TEXT NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_checkpoints_project
			ON checkpoints(project_id, created_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_checkpoints_conversation
			ON checkpoints(conversation_id, turn_index)`,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for _, stmt := range schema {
		if _, err := tx.Exec(stmt); err != nil {
			tx.Rollback()
			return fmt.Errorf("daemon: migrate store: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if _, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return fmt.Errorf("daemon: set schema version: %w", err)
	}
	return nil
}

func (s *Store) CreateProject(in CreateProjectInput) (Project, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > maxLabelLen || hasControlChars(name) {
		return Project{}, fmt.Errorf("%w: invalid project name", ErrInvalidInput)
	}
	path := strings.TrimSpace(in.Path)
	if len(path) > maxPathLen || hasControlChars(path) {
		return Project{}, fmt.Errorf("%w: invalid project path", ErrInvalidInput)
	}
	id, err := newUUID()
	if err != nil {
		return Project{}, err
	}
	now := s.now().UTC()
	p := Project{ID: id, Name: name, Path: path, CreatedAt: now, UpdatedAt: now}
	if _, err := s.db.Exec(
		`INSERT INTO projects (id, name, path, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Path, p.CreatedAt.UnixNano(), p.UpdatedAt.UnixNano(),
	); err != nil {
		return Project{}, fmt.Errorf("daemon: create project: %w", err)
	}
	return p, nil
}

func (s *Store) GetProject(projectID string) (Project, error) {
	id, err := normalizeID(projectID, "project")
	if err != nil {
		return Project{}, err
	}
	var p Project
	var created, updated int64
	err = s.db.QueryRow(
		`SELECT id, name, path, created_at, updated_at FROM projects WHERE id = ?`, id,
	).Scan(&p.ID, &p.Name, &p.Path, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, fmt.Errorf("daemon: get project: %w", err)
	}
	p.CreatedAt = time.Unix(0, created).UTC()
	p.UpdatedAt = time.Unix(0, updated).UTC()
	return p, nil
}

func (s *Store) ListProjects() ([]Project, error) {
	rows, err := s.db.Query(
		`SELECT id, name, path, created_at, updated_at FROM projects ORDER BY updated_at DESC, id DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("daemon: list projects: %w", err)
	}
	defer rows.Close()
	out := make([]Project, 0)
	for rows.Next() {
		var p Project
		var created, updated int64
		if err := rows.Scan(&p.ID, &p.Name, &p.Path, &created, &updated); err != nil {
			return nil, err
		}
		p.CreatedAt = time.Unix(0, created).UTC()
		p.UpdatedAt = time.Unix(0, updated).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeleteProject(projectID string) error {
	id, err := normalizeID(projectID, "project")
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("daemon: delete project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

const conversationColumns = `id, COALESCE(project_id, ''), environment_id, parent_conversation_id, model,
	context_ceiling, title, title_locked, tags, archived, pinned, starred, conversation_group_id,
	summary, run_state, checkpoint_count, input_tokens, output_tokens, cached_tokens, total_usd,
	created_at, updated_at, update_time`

const conversationInsertColumns = `id, project_id, environment_id, parent_conversation_id, model,
	context_ceiling, title, title_locked, tags, archived, pinned, starred, conversation_group_id,
	summary, run_state, checkpoint_count, input_tokens, output_tokens, cached_tokens, total_usd,
	created_at, updated_at, update_time`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanConversation(row rowScanner) (Conversation, error) {
	var c Conversation
	var titleLocked, archived, pinned, starred int
	var tagsJSON string
	var created, updated, updateTime int64
	if err := row.Scan(
		&c.ID, &c.ProjectID, &c.EnvironmentID, &c.ParentConversationID, &c.Model,
		&c.ContextCeiling, &c.Title, &titleLocked, &tagsJSON, &archived, &pinned, &starred,
		&c.ConversationGroupID, &c.Summary, &c.RunState, &c.CheckpointCount,
		&c.InputTokens, &c.OutputTokens, &c.CachedTokens, &c.TotalUSD,
		&created, &updated, &updateTime,
	); err != nil {
		return Conversation{}, err
	}
	if err := json.Unmarshal([]byte(tagsJSON), &c.Tags); err != nil {
		return Conversation{}, fmt.Errorf("%w: invalid stored tags", ErrCorrupt)
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
	c.TitleLocked = titleLocked != 0
	c.Archived = archived != 0
	c.Pinned = pinned != 0
	c.Starred = starred != 0
	c.CreatedAt = time.Unix(0, created).UTC()
	c.UpdatedAt = time.Unix(0, updated).UTC()
	c.UpdateTime = time.Unix(0, updateTime).UTC()
	return c, nil
}

func (s *Store) CreateConversation(in CreateConversationInput) (Conversation, error) {
	projectID := strings.TrimSpace(in.ProjectID)
	if projectID != "" {
		pid, err := normalizeID(projectID, "project")
		if err != nil {
			return Conversation{}, err
		}
		if err := s.requireProject(pid); err != nil {
			return Conversation{}, err
		}
		projectID = pid
	}
	parentID := strings.TrimSpace(in.ParentConversationID)
	if parentID != "" {
		pid, err := normalizeID(parentID, "conversation")
		if err != nil {
			return Conversation{}, err
		}
		if exists, err := s.conversationExists(pid); err != nil {
			return Conversation{}, err
		} else if !exists {
			return Conversation{}, ErrParentNotFound
		}
		parentID = pid
	}
	envID := strings.TrimSpace(in.EnvironmentID)
	if len(envID) > maxEnvLen || hasControlChars(envID) {
		return Conversation{}, fmt.Errorf("%w: invalid environment id", ErrInvalidInput)
	}
	title := strings.TrimSpace(in.Title)
	if err := validateTitle(title); err != nil {
		return Conversation{}, err
	}
	tags, err := normalizeTags(in.Tags)
	if err != nil {
		return Conversation{}, err
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = "auto"
	}
	if err := validateModel(model); err != nil {
		return Conversation{}, err
	}
	if in.ContextCeiling < 0 || in.ContextCeiling > maxModelCtx {
		return Conversation{}, fmt.Errorf("%w: invalid context ceiling", ErrInvalidInput)
	}
	id, err := newUUID()
	if err != nil {
		return Conversation{}, err
	}
	now := s.now().UTC()
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return Conversation{}, err
	}
	var projectArg any
	if projectID != "" {
		projectArg = projectID
	}
	if _, err := s.db.Exec(
		`INSERT INTO conversations (`+conversationInsertColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, 0, '', '', 'idle', 0, 0, 0, 0, 0, ?, ?, ?)`,
		id, projectArg, envID, parentID, model, in.ContextCeiling, title, boolInt(in.TitleLocked),
		string(tagsJSON), now.UnixNano(), now.UnixNano(), now.UnixNano(),
	); err != nil {
		return Conversation{}, fmt.Errorf("daemon: create conversation: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(s.dataDir, transcriptDir, id), 0o700); err != nil {
		_, _ = s.db.Exec(`DELETE FROM conversations WHERE id = ?`, id)
		return Conversation{}, fmt.Errorf("daemon: create brain directory: %w", err)
	}
	prompt := strings.Join(in.Prompt, "")
	if prompt != "" {
		if _, err := s.AppendTranscript(id, "user", prompt); err != nil {
			_ = s.DeleteConversation(id)
			return Conversation{}, err
		}
	}
	return s.GetConversation(id)
}

func (s *Store) GetConversation(conversationID string) (Conversation, error) {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return Conversation{}, err
	}
	c, err := scanConversation(s.db.QueryRow(
		`SELECT `+conversationColumns+` FROM conversations WHERE id = ?`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, fmt.Errorf("daemon: get conversation: %w", err)
	}
	return c, nil
}

func (s *Store) ListConversations(in ListConversationsInput) (ListConversationsOutput, error) {
	pageSize := int(in.PageSize)
	if pageSize == 0 {
		pageSize = defaultPageSize
	}
	if pageSize < 0 || pageSize > maxPageSize {
		return ListConversationsOutput{}, fmt.Errorf("%w: pageSize must be 1-%d (0 = default)", ErrInvalidInput, maxPageSize)
	}
	var where []string
	var args []any
	if projectID := strings.TrimSpace(in.ProjectID); projectID != "" {
		pid, err := normalizeID(projectID, "project")
		if err != nil {
			return ListConversationsOutput{}, err
		}
		where = append(where, "project_id = ?")
		args = append(args, pid)
	}
	if in.ParentConversationID != nil {
		if *in.ParentConversationID == "" {
			where = append(where, "(parent_conversation_id = '' OR parent_conversation_id IS NULL)")
		} else {
			pid, err := normalizeID(*in.ParentConversationID, "conversation")
			if err != nil {
				return ListConversationsOutput{}, err
			}
			where = append(where, "parent_conversation_id = ?")
			args = append(args, pid)
		}
	}
	if !in.IncludeArchived {
		where = append(where, "archived = 0")
	}
	tags, err := normalizeTags(in.Tags)
	if err != nil {
		return ListConversationsOutput{}, err
	}
	for _, tag := range tags {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(conversations.tags) WHERE json_each.value = ?)")
		args = append(args, tag)
	}
	if in.PageToken != "" {
		tok, err := decodePageToken(in.PageToken)
		if err != nil {
			return ListConversationsOutput{}, err
		}
		where = append(where, "(update_time < ? OR (update_time = ? AND id < ?))")
		args = append(args, tok.T, tok.T, tok.I)
	}
	query := `SELECT ` + conversationColumns + ` FROM conversations`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += ` ORDER BY update_time DESC, id DESC LIMIT ?`
	args = append(args, pageSize+1)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return ListConversationsOutput{}, fmt.Errorf("daemon: list conversations: %w", err)
	}
	defer rows.Close()
	convs := make([]Conversation, 0)
	for rows.Next() {
		c, err := scanConversation(rows)
		if err != nil {
			return ListConversationsOutput{}, fmt.Errorf("daemon: scan conversation: %w", err)
		}
		convs = append(convs, c)
	}
	if err := rows.Err(); err != nil {
		return ListConversationsOutput{}, err
	}
	out := ListConversationsOutput{Conversations: convs}
	if len(convs) > pageSize {
		out.Conversations = convs[:pageSize]
		out.NextPageToken = encodePageToken(convs[pageSize-1])
	}
	return out, nil
}

func (s *Store) UpdateConversation(conversationID string, a UpdateAnnotations) (Conversation, error) {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return Conversation{}, err
	}
	if a.Title == nil && a.TitleLocked == nil && a.Tags == nil && a.Archived == nil &&
		a.Pinned == nil && a.Starred == nil && a.ConversationGroupID == nil {
		return Conversation{}, fmt.Errorf("%w: no annotation fields to update", ErrInvalidInput)
	}
	var title *string
	if a.Title != nil {
		t := strings.TrimSpace(*a.Title)
		if t == "" {
			return Conversation{}, fmt.Errorf("%w: title must not be empty", ErrInvalidInput)
		}
		if err := validateTitle(t); err != nil {
			return Conversation{}, err
		}
		title = &t
	}
	var tags *[]string
	if a.Tags != nil {
		normalized, err := normalizeTags(*a.Tags)
		if err != nil {
			return Conversation{}, err
		}
		tags = &normalized
	}
	var groupID *string
	if a.ConversationGroupID != nil {
		g := strings.TrimSpace(*a.ConversationGroupID)
		if len(g) > maxGroupLen || hasControlChars(g) {
			return Conversation{}, fmt.Errorf("%w: invalid conversation group id", ErrInvalidInput)
		}
		groupID = &g
	}

	tx, err := s.db.Begin()
	if err != nil {
		return Conversation{}, err
	}
	defer tx.Rollback()
	cur, err := scanConversation(tx.QueryRow(
		`SELECT `+conversationColumns+` FROM conversations WHERE id = ?`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, fmt.Errorf("daemon: update conversation: %w", err)
	}
	if title != nil {
		cur.Title = *title
		// Manual title edits lock the title unless the caller explicitly sets title_locked.
		if a.TitleLocked == nil {
			cur.TitleLocked = true
		}
	}
	if a.TitleLocked != nil {
		cur.TitleLocked = *a.TitleLocked
	}
	if tags != nil {
		cur.Tags = *tags
	}
	if a.Archived != nil {
		cur.Archived = *a.Archived
	}
	if a.Pinned != nil {
		cur.Pinned = *a.Pinned
	}
	if a.Starred != nil {
		cur.Starred = *a.Starred
	}
	if groupID != nil {
		cur.ConversationGroupID = *groupID
	}
	now := s.now().UTC()
	cur.UpdatedAt = now
	cur.UpdateTime = now
	tagsJSON, err := json.Marshal(cur.Tags)
	if err != nil {
		return Conversation{}, err
	}
	if _, err := tx.Exec(
		`UPDATE conversations SET title = ?, title_locked = ?, tags = ?, archived = ?, pinned = ?,
			starred = ?, conversation_group_id = ?, updated_at = ?, update_time = ? WHERE id = ?`,
		cur.Title, boolInt(cur.TitleLocked), string(tagsJSON), boolInt(cur.Archived), boolInt(cur.Pinned),
		boolInt(cur.Starred), cur.ConversationGroupID, now.UnixNano(), now.UnixNano(), id,
	); err != nil {
		return Conversation{}, fmt.Errorf("daemon: update conversation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Conversation{}, err
	}
	return cur, nil
}

// UpdateConversationContextCeiling updates a conversation's per-thread
// context ceiling override (0 = use session/model profile, up to 10M).
func (s *Store) UpdateConversationContextCeiling(conversationID string, ceiling int64) (Conversation, error) {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return Conversation{}, err
	}
	if ceiling < 0 || ceiling > maxContextCeiling {
		return Conversation{}, fmt.Errorf("%w: context ceiling must be 0-%d", ErrInvalidInput, maxContextCeiling)
	}
	now := s.now().UTC()
	res, err := s.db.Exec(
		`UPDATE conversations SET context_ceiling = ?, updated_at = ?, update_time = ? WHERE id = ?`,
		ceiling, now.UnixNano(), now.UnixNano(), id,
	)
	if err != nil {
		return Conversation{}, fmt.Errorf("daemon: update context ceiling: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Conversation{}, err
	}
	if n == 0 {
		return Conversation{}, ErrNotFound
	}
	return s.GetConversation(id)
}

// SetConversationRunState updates the conversation's run_state (e.g. running/idle).
func (s *Store) SetConversationRunState(conversationID, state string) error {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return err
	}
	state = strings.TrimSpace(state)
	if state == "" || len(state) > 32 || hasControlChars(state) {
		return fmt.Errorf("%w: invalid run state", ErrInvalidInput)
	}
	now := s.now().UTC()
	res, err := s.db.Exec(`UPDATE conversations SET run_state = ?, updated_at = ?, update_time = ? WHERE id = ?`, state, now.UnixNano(), now.UnixNano(), id)
	if err != nil {
		return fmt.Errorf("daemon: set run state: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateConversationSummary stores the latest compaction summary in the
// conversation's state.summary and bumps update_time.
func (s *Store) UpdateConversationSummary(conversationID, summary string) error {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return err
	}
	if !utf8.ValidString(summary) || len(summary) > maxTranscriptText {
		return fmt.Errorf("%w: invalid conversation summary", ErrInvalidInput)
	}
	now := s.now().UTC()
	res, err := s.db.Exec(
		`UPDATE conversations SET summary = ?, updated_at = ?, update_time = ? WHERE id = ?`,
		summary, now.UnixNano(), now.UnixNano(), id,
	)
	if err != nil {
		return fmt.Errorf("daemon: update conversation summary: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteConversation permanently removes the conversation row, its brain
// directory (transcripts and artifacts), and leaves no resume state behind.
func (s *Store) DeleteConversation(conversationID string) error {
	id, err := normalizeID(conversationID, "conversation")
	if err != nil {
		return err
	}
	// Capture orphan checkpoints tied to this conversation before deleting the
	// rows (FSD §1.2) so their private shadow refs can be removed too.
	rows, err := s.db.Query(`SELECT id, project_id FROM checkpoints WHERE conversation_id = ?`, id)
	if err != nil {
		return fmt.Errorf("daemon: load conversation checkpoints: %w", err)
	}
	var checkpointIDs []string
	projectRefs := map[string][]string{}
	for rows.Next() {
		var cpID, projectID string
		if err := rows.Scan(&cpID, &projectID); err != nil {
			rows.Close()
			return err
		}
		checkpointIDs = append(checkpointIDs, cpID)
		projectRefs[projectID] = append(projectRefs[projectID], cpID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM conversations WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("daemon: delete conversation: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM checkpoints WHERE conversation_id = ?`, id); err != nil {
		return fmt.Errorf("daemon: delete conversation checkpoints: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(s.dataDir, transcriptDir, id)); err != nil {
		return fmt.Errorf("daemon: delete brain directory: %w", err)
	}
	if len(checkpointIDs) > 0 {
		s.cleanupCheckpointRefs(projectRefs)
	}
	return nil
}

// cleanupCheckpointRefs best-effort removes orphan refs/checkpoints/<id> from
// each project's private shadow git repo and prunes unreachable objects.
func (s *Store) cleanupCheckpointRefs(projectRefs map[string][]string) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return
	}
	for projectID, ids := range projectRefs {
		if !validProjectComponent(projectID) {
			continue
		}
		projectDir := filepath.Join(s.dataDir, checkpointDirName, projectID)
		shadowGit := filepath.Join(projectDir, shadowGitDirName)
		if _, err := os.Stat(shadowGit); err != nil {
			continue
		}
		env := gitSanitizedEnv(nil)
		for _, cpID := range ids {
			cmd := exec.Command(gitPath, "--git-dir="+gitSlash(shadowGit), "update-ref", "-d", checkpointRefPrefix+cpID)
			cmd.Dir = projectDir
			cmd.Env = env
			_ = cmd.Run()
		}
		cmd := exec.Command(gitPath, "--git-dir="+gitSlash(shadowGit), "gc", "--prune=now", "--quiet")
		cmd.Dir = projectDir
		cmd.Env = env
		_ = cmd.Run()
	}
}

func (s *Store) conversationExists(id string) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM conversations WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("daemon: check conversation: %w", err)
	}
	return true, nil
}

func (s *Store) requireProject(id string) error {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM projects WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrProjectNotFound
	}
	if err != nil {
		return fmt.Errorf("daemon: check project: %w", err)
	}
	return nil
}

func validateTitle(title string) error {
	if len(title) > maxTitleLen || !utf8.ValidString(title) || hasControlChars(title) {
		return fmt.Errorf("%w: invalid conversation title", ErrInvalidInput)
	}
	return nil
}

func validateModel(model string) error {
	if len(model) > maxModelLen || !utf8.ValidString(model) || hasControlChars(model) || strings.ContainsAny(model, " \t") {
		return fmt.Errorf("%w: invalid model", ErrInvalidInput)
	}
	if model != "auto" && !strings.Contains(model, "/") {
		return fmt.Errorf("%w: model must be \"auto\" or \"<provider>/<model-slug>\"", ErrInvalidInput)
	}
	return nil
}

func normalizeTags(tags []string) ([]string, error) {
	out := make([]string, 0, len(tags))
	if len(tags) > maxTags {
		return nil, fmt.Errorf("%w: too many tags", ErrInvalidInput)
	}
	seen := make(map[string]struct{}, len(tags))
	for _, raw := range tags {
		t := strings.TrimSpace(raw)
		if t == "" || len(t) > maxTagLen || !utf8.ValidString(t) || hasControlChars(t) {
			return nil, fmt.Errorf("%w: invalid tag %q", ErrInvalidInput, raw)
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out, nil
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func normalizeID(id, kind string) (string, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if len(id) != 36 {
		return "", fmt.Errorf("%w: invalid %s id", ErrInvalidInput, kind)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return "", fmt.Errorf("%w: invalid %s id", ErrInvalidInput, kind)
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return "", fmt.Errorf("%w: invalid %s id", ErrInvalidInput, kind)
			}
		}
	}
	return id, nil
}

func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("daemon: generate id: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

type pageToken struct {
	T int64  `json:"t"`
	I string `json:"i"`
}

func encodePageToken(c Conversation) string {
	b, _ := json.Marshal(pageToken{T: c.UpdateTime.UnixNano(), I: c.ID})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodePageToken(raw string) (pageToken, error) {
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return pageToken{}, fmt.Errorf("%w: invalid page token", ErrInvalidInput)
	}
	var tok pageToken
	if err := json.Unmarshal(data, &tok); err != nil {
		return pageToken{}, fmt.Errorf("%w: invalid page token", ErrInvalidInput)
	}
	if tok.I == "" {
		return pageToken{}, fmt.Errorf("%w: invalid page token", ErrInvalidInput)
	}
	id, err := normalizeID(tok.I, "conversation")
	if err != nil {
		return pageToken{}, fmt.Errorf("%w: invalid page token", ErrInvalidInput)
	}
	tok.I = id
	return tok, nil
}
