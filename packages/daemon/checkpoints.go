package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	checkpointMaxBlobBytes      = 50 << 20
	checkpointDefaultMaxCount   = 100
	checkpointDefaultRetainDays = 30
	checkpointRefPrefix         = "refs/checkpoints/"
	checkpointDirName           = "checkpoints"
	shadowGitDirName            = "shadow.git"
	shadowIndexName             = "shadow.index"
)

var ErrNoSummarizer = errors.New("daemon: no summarizer configured for partial compaction")

// Checkpoint records the workspace tree snapshot taken before a turn.
type Checkpoint struct {
	ID             string    `json:"id"`
	ProjectID      string    `json:"projectId"`
	ConversationID string    `json:"conversationId,omitempty"`
	WorkspacePath  string    `json:"workspacePath"`
	TurnIndex      int       `json:"turnIndex"`
	MessageIndex   int       `json:"messageIndex"`
	TreeSHA        string    `json:"treeSha"`
	CreatedAt      time.Time `json:"createdAt"`
}

type CreateCheckpointInput struct {
	ConversationID string
	TurnIndex      int
	MessageIndex   *int // nil = current transcript length (0 without conversation)
}

type CheckpointFilter struct {
	ConversationID string
	ProjectID      string
}

type CheckpointEngineOptions struct {
	Store          *Store
	Workspace      string
	ProjectID      string // optional; derived from workspace path when empty
	CheckpointsDir string // optional; default <store.DataDir()>/checkpoints
	MaxCount       int    // default 100
	RetentionDays  int    // default 30
	Now            func() time.Time
}

type CheckpointEngine struct {
	mu           sync.Mutex
	store        *Store
	workspace    string
	projectID    string
	rootDir      string
	projectDir   string
	shadowGit    string
	shadowIndex  string
	gitPath      string
	maxCount     int
	retentionDay int
	now          func() time.Time
}

func NewCheckpointEngine(opts CheckpointEngineOptions) (*CheckpointEngine, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("%w: store is required", ErrInvalidInput)
	}
	ws := strings.TrimSpace(opts.Workspace)
	if ws == "" {
		ws = "."
	}
	absWS, err := filepath.Abs(ws)
	if err != nil {
		return nil, fmt.Errorf("daemon: resolve workspace: %w", err)
	}
	resolvedWS := resolveSymlinksBestEffort(absWS)
	info, err := os.Stat(resolvedWS)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%w: workspace is not a directory: %s", ErrInvalidInput, resolvedWS)
	}
	projectID := strings.TrimSpace(opts.ProjectID)
	if projectID == "" {
		sum := sha256.Sum256([]byte(resolvedWS))
		projectID = "workspace-" + hex.EncodeToString(sum[:8])
	} else if !validProjectComponent(projectID) {
		return nil, fmt.Errorf("%w: invalid project id for checkpoint store", ErrInvalidInput)
	}
	root := strings.TrimSpace(opts.CheckpointsDir)
	if root == "" {
		root = filepath.Join(opts.Store.DataDir(), checkpointDirName)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("daemon: resolve checkpoints directory: %w", err)
	}
	maxCount := opts.MaxCount
	if maxCount == 0 {
		maxCount = checkpointDefaultMaxCount
	}
	if maxCount < 0 {
		return nil, fmt.Errorf("%w: MaxCount must be positive", ErrInvalidInput)
	}
	retention := opts.RetentionDays
	if retention == 0 {
		retention = checkpointDefaultRetainDays
	}
	if retention < 0 {
		return nil, fmt.Errorf("%w: RetentionDays must be positive", ErrInvalidInput)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("daemon: checkpoint engine requires git on PATH: %w", err)
	}
	projectDir := filepath.Join(absRoot, projectID)
	return &CheckpointEngine{
		store:        opts.Store,
		workspace:    resolvedWS,
		projectID:    projectID,
		rootDir:      absRoot,
		projectDir:   projectDir,
		shadowGit:    filepath.Join(projectDir, shadowGitDirName),
		shadowIndex:  filepath.Join(projectDir, shadowIndexName),
		gitPath:      gitPath,
		maxCount:     maxCount,
		retentionDay: retention,
		now:          now,
	}, nil
}

func validProjectComponent(id string) bool {
	if len(id) == 0 || len(id) > 100 || id == "." || id == ".." {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// Workspace returns the canonical workspace root bound to this engine.
func (e *CheckpointEngine) Workspace() string { return e.workspace }

// ProjectID returns the project key used for the checkpoint directory.
func (e *CheckpointEngine) ProjectID() string { return e.projectID }

// ShadowIndexPath returns the private git index path (never the user's .git).
func (e *CheckpointEngine) ShadowIndexPath() string { return e.shadowIndex }

// CreateCheckpoint snapshots the current workspace into the private shadow
// object store and records it alongside turn/message indices.
func (e *CheckpointEngine) CreateCheckpoint(ctx context.Context, in CreateCheckpointInput) (Checkpoint, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if in.TurnIndex < 0 {
		return Checkpoint{}, fmt.Errorf("%w: turn index must be non-negative", ErrInvalidInput)
	}
	if in.MessageIndex != nil && *in.MessageIndex < 0 {
		return Checkpoint{}, fmt.Errorf("%w: message index must be non-negative", ErrInvalidInput)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureShadowRepo(ctx); err != nil {
		return Checkpoint{}, err
	}
	convID := ""
	msgIndex := 0
	if strings.TrimSpace(in.ConversationID) != "" {
		id, err := normalizeID(in.ConversationID, "conversation")
		if err != nil {
			return Checkpoint{}, err
		}
		entries, err := e.store.ReadTranscript(id)
		if err != nil {
			return Checkpoint{}, err
		}
		convID = id
		if in.MessageIndex == nil {
			msgIndex = len(entries)
		}
	}
	if in.MessageIndex != nil {
		msgIndex = *in.MessageIndex
	}
	tree, err := e.snapshotWorkspace(ctx, e.workspace, e.shadowIndex)
	if err != nil {
		return Checkpoint{}, err
	}
	cpID, err := newUUID()
	if err != nil {
		return Checkpoint{}, err
	}
	commitEnv := map[string]string{
		"GIT_AUTHOR_NAME":     "Gandhi Gravity",
		"GIT_AUTHOR_EMAIL":    "checkpoint@gandhi-gravity.invalid",
		"GIT_COMMITTER_NAME":  "Gandhi Gravity",
		"GIT_COMMITTER_EMAIL": "checkpoint@gandhi-gravity.invalid",
	}
	commitOut, err := e.git(ctx, e.workspace, "", commitEnv,
		"commit-tree", tree, "-m", fmt.Sprintf("checkpoint %s turn %d", cpID, in.TurnIndex))
	if err != nil {
		return Checkpoint{}, err
	}
	commitSHA := strings.TrimSpace(string(commitOut))
	if _, err := e.git(ctx, e.workspace, "", nil, "update-ref", checkpointRefPrefix+cpID, commitSHA); err != nil {
		return Checkpoint{}, err
	}
	now := e.now().UTC()
	cp := Checkpoint{
		ID:             cpID,
		ProjectID:      e.projectID,
		ConversationID: convID,
		WorkspacePath:  e.workspace,
		TurnIndex:      in.TurnIndex,
		MessageIndex:   msgIndex,
		TreeSHA:        tree,
		CreatedAt:      now,
	}
	if _, err := e.store.db.Exec(
		`INSERT INTO checkpoints (id, project_id, conversation_id, workspace_path, turn_index, message_index, tree_sha, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		cp.ID, cp.ProjectID, cp.ConversationID, cp.WorkspacePath, cp.TurnIndex, cp.MessageIndex, cp.TreeSHA, now.UnixNano(),
	); err != nil {
		_, _ = e.git(ctx, e.workspace, "", nil, "update-ref", "-d", checkpointRefPrefix+cpID)
		return Checkpoint{}, fmt.Errorf("daemon: record checkpoint: %w", err)
	}
	if err := e.pruneProjectLocked(ctx, e.projectID, now); err != nil {
		return cp, err
	}
	return cp, nil
}

func (e *CheckpointEngine) GetCheckpoint(checkpointID string) (Checkpoint, error) {
	id, err := normalizeID(checkpointID, "checkpoint")
	if err != nil {
		return Checkpoint{}, err
	}
	cp, err := e.scanCheckpoint(e.store.db.QueryRow(
		`SELECT id, project_id, conversation_id, workspace_path, turn_index, message_index, tree_sha, created_at
		 FROM checkpoints WHERE id = ?`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Checkpoint{}, ErrNotFound
	}
	if err != nil {
		return Checkpoint{}, fmt.Errorf("daemon: get checkpoint: %w", err)
	}
	if cp.ProjectID != e.projectID {
		return Checkpoint{}, ErrNotFound
	}
	return cp, nil
}

func (e *CheckpointEngine) ListCheckpoints(filter CheckpointFilter) ([]Checkpoint, error) {
	where := []string{"project_id = ?"}
	args := []any{e.projectID}
	if filter.ProjectID != "" {
		where = []string{"project_id = ?"}
		args = []any{filter.ProjectID}
	}
	if filter.ConversationID != "" {
		id, err := normalizeID(filter.ConversationID, "conversation")
		if err != nil {
			return nil, err
		}
		where = append(where, "conversation_id = ?")
		args = append(args, id)
	}
	query := `SELECT id, project_id, conversation_id, workspace_path, turn_index, message_index, tree_sha, created_at
		FROM checkpoints WHERE ` + strings.Join(where, " AND ") + ` ORDER BY created_at DESC, id DESC`
	rows, err := e.store.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("daemon: list checkpoints: %w", err)
	}
	defer rows.Close()
	out := make([]Checkpoint, 0)
	for rows.Next() {
		cp, err := e.scanCheckpoint(rows)
		if err != nil {
			return nil, fmt.Errorf("daemon: scan checkpoint: %w", err)
		}
		out = append(out, cp)
	}
	return out, rows.Err()
}

type checkpointScanner interface {
	Scan(dest ...any) error
}

func (e *CheckpointEngine) scanCheckpoint(row checkpointScanner) (Checkpoint, error) {
	var cp Checkpoint
	var created int64
	if err := row.Scan(&cp.ID, &cp.ProjectID, &cp.ConversationID, &cp.WorkspacePath,
		&cp.TurnIndex, &cp.MessageIndex, &cp.TreeSHA, &created); err != nil {
		return Checkpoint{}, err
	}
	cp.CreatedAt = time.Unix(0, created).UTC()
	return cp, nil
}

// PreviewCheckpointDiff returns a unified diff from the current workspace
// state to the checkpoint's shadow tree.
func (e *CheckpointEngine) PreviewCheckpointDiff(ctx context.Context, checkpointID string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cp, err := e.GetCheckpoint(checkpointID)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureShadowRepo(ctx); err != nil {
		return "", err
	}
	if err := e.verifyTree(ctx, cp.WorkspacePath, cp.TreeSHA); err != nil {
		return "", err
	}
	tempIndex, err := e.newTempIndexPath()
	if err != nil {
		return "", err
	}
	defer os.Remove(tempIndex)
	currentTree, err := e.snapshotWorkspace(ctx, cp.WorkspacePath, tempIndex)
	if err != nil {
		return "", err
	}
	diff, err := e.git(ctx, cp.WorkspacePath, "", nil,
		"diff-tree", "-p", "--no-renames", "--no-ext-diff", "--no-textconv", currentTree, cp.TreeSHA)
	if err != nil {
		return "", err
	}
	return string(diff), nil
}

type RewindMode string

const (
	RewindCodeAndChat     RewindMode = "code_and_chat"
	RewindCodeOnly        RewindMode = "code_only"
	RewindChatOnly        RewindMode = "chat_only"
	RewindSummarizeTail   RewindMode = "summarize_tail"
	RewindSummarizePrefix RewindMode = "summarize_prefix"
)

type TurnSummarizer interface {
	Summarize(ctx context.Context, entries []TranscriptEntry) (string, error)
}

type RewindResult struct {
	Mode              RewindMode `json:"mode"`
	Checkpoint        Checkpoint `json:"checkpoint"`
	CodeChangedFiles  int        `json:"codeChangedFiles,omitempty"`
	TranscriptRemoved int        `json:"transcriptRemoved,omitempty"`
	SummaryText       string     `json:"summaryText,omitempty"`
	TranscriptEntries int        `json:"transcriptEntries,omitempty"`
}

// Rewind applies one of the five atomic checkpoint operations.
func (e *CheckpointEngine) Rewind(ctx context.Context, checkpointID string, mode RewindMode, summarizer TurnSummarizer) (RewindResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cp, err := e.GetCheckpoint(checkpointID)
	if err != nil {
		return RewindResult{}, err
	}
	res := RewindResult{Mode: mode, Checkpoint: cp}
	e.mu.Lock()
	defer e.mu.Unlock()

	switch mode {
	case RewindCodeAndChat:
		if cp.ConversationID == "" {
			return RewindResult{}, fmt.Errorf("%w: checkpoint has no conversation", ErrInvalidInput)
		}
		if _, err := e.store.ReadTranscript(cp.ConversationID); err != nil {
			return RewindResult{}, err
		}
		if err := e.ensureShadowRepo(ctx); err != nil {
			return RewindResult{}, err
		}
		changed, currentTree, err := e.restoreCodeLocked(ctx, cp)
		if err != nil {
			return RewindResult{}, err
		}
		removed, err := e.store.TruncateTranscript(cp.ConversationID, cp.MessageIndex)
		if err != nil {
			e.rollbackCodeLocked(ctx, cp.WorkspacePath, currentTree)
			return RewindResult{}, err
		}
		res.CodeChangedFiles = changed
		res.TranscriptRemoved = removed
	case RewindCodeOnly:
		if err := e.ensureShadowRepo(ctx); err != nil {
			return RewindResult{}, err
		}
		changed, _, err := e.restoreCodeLocked(ctx, cp)
		if err != nil {
			return RewindResult{}, err
		}
		res.CodeChangedFiles = changed
	case RewindChatOnly:
		if cp.ConversationID == "" {
			return RewindResult{}, fmt.Errorf("%w: checkpoint has no conversation", ErrInvalidInput)
		}
		removed, err := e.store.TruncateTranscript(cp.ConversationID, cp.MessageIndex)
		if err != nil {
			return RewindResult{}, err
		}
		res.TranscriptRemoved = removed
	case RewindSummarizeTail, RewindSummarizePrefix:
		if summarizer == nil {
			return RewindResult{}, ErrNoSummarizer
		}
		if cp.ConversationID == "" {
			return RewindResult{}, fmt.Errorf("%w: checkpoint has no conversation", ErrInvalidInput)
		}
		entries, err := e.store.ReadTranscript(cp.ConversationID)
		if err != nil {
			return RewindResult{}, err
		}
		var newEntries []TranscriptEntry
		if mode == RewindSummarizeTail {
			newEntries, res.SummaryText, err = e.buildTailSummary(ctx, cp, entries, summarizer)
		} else {
			newEntries, res.SummaryText, err = e.buildPrefixSummary(ctx, cp, entries, summarizer)
		}
		if err != nil {
			return RewindResult{}, err
		}
		res.TranscriptRemoved = len(entries) - len(newEntries)
		if err := e.store.ReplaceTranscript(cp.ConversationID, newEntries); err != nil {
			return RewindResult{}, err
		}
		res.TranscriptEntries = len(newEntries)
	default:
		return RewindResult{}, fmt.Errorf("%w: unknown rewind mode %q", ErrInvalidInput, mode)
	}
	return res, nil
}

func (e *CheckpointEngine) buildTailSummary(ctx context.Context, cp Checkpoint, entries []TranscriptEntry, summarizer TurnSummarizer) ([]TranscriptEntry, string, error) {
	m := cp.MessageIndex
	if m < 0 || m > len(entries) {
		return nil, "", fmt.Errorf("%w: message index %d out of range (transcript has %d entries)", ErrInvalidInput, m, len(entries))
	}
	if m == len(entries) {
		return nil, "", fmt.Errorf("%w: nothing to summarize from this checkpoint", ErrInvalidInput)
	}
	tail := entries[m:]
	summary, err := e.summarizeForRewind(ctx, cp, tail, summarizer)
	if err != nil {
		return nil, "", err
	}
	if err := validateSummaryText(summary); err != nil {
		return nil, "", err
	}
	out := make([]TranscriptEntry, 0, m+1)
	out = append(out, entries[:m]...)
	out = append(out, TranscriptEntry{
		Index:        m,
		Role:         "summary",
		Text:         summary,
		CreatedAt:    e.now().UTC().Format(time.RFC3339Nano),
		SummaryRange: &SummaryRange{FromIndex: m, ToIndex: len(entries) - 1},
	})
	return out, summary, nil
}

func (e *CheckpointEngine) buildPrefixSummary(ctx context.Context, cp Checkpoint, entries []TranscriptEntry, summarizer TurnSummarizer) ([]TranscriptEntry, string, error) {
	m := cp.MessageIndex
	if m <= 0 || m > len(entries) {
		return nil, "", fmt.Errorf("%w: message index %d out of range (transcript has %d entries)", ErrInvalidInput, m, len(entries))
	}
	head := entries[:m]
	summary, err := e.summarizeForRewind(ctx, cp, head, summarizer)
	if err != nil {
		return nil, "", err
	}
	if err := validateSummaryText(summary); err != nil {
		return nil, "", err
	}
	kept := entries[m:]
	out := make([]TranscriptEntry, 0, len(kept)+1)
	out = append(out, TranscriptEntry{
		Index:        0,
		Role:         "summary",
		Text:         summary,
		CreatedAt:    e.now().UTC().Format(time.RFC3339Nano),
		SummaryRange: &SummaryRange{FromIndex: 0, ToIndex: m - 1},
	})
	for i := range kept {
		entry := kept[i]
		entry.Index = i + 1
		out = append(out, entry)
	}
	return out, summary, nil
}

func (e *CheckpointEngine) summarizeForRewind(ctx context.Context, cp Checkpoint, entries []TranscriptEntry, summarizer TurnSummarizer) (string, error) {
	if us, ok := summarizer.(interface {
		SummarizeWithUsage(context.Context, []TranscriptEntry) (SummaryResult, error)
	}); ok {
		sr, err := us.SummarizeWithUsage(ctx, entries)
		if err != nil {
			return "", err
		}
		if _, err := e.store.RecordUsage(RecordUsageInput{
			ConversationID: cp.ConversationID, Provider: sr.Provider, Model: sr.ModelID,
			Usage: sr.Usage, Pricing: sr.Pricing, ReportedCostUSD: sr.ReportedCostUSD,
		}); err != nil {
			return "", err
		}
		return sr.Text, nil
	}
	return summarizer.Summarize(ctx, entries)
}

func validateSummaryText(summary string) error {
	if strings.TrimSpace(summary) == "" || len(summary) > maxTranscriptText || !utf8.ValidString(summary) {
		return fmt.Errorf("%w: invalid summary text", ErrInvalidInput)
	}
	return nil
}

// --- Private git shadow store ------------------------------------------------

func (e *CheckpointEngine) ensureShadowRepo(ctx context.Context) error {
	if err := os.MkdirAll(e.projectDir, 0o700); err != nil {
		return fmt.Errorf("daemon: create checkpoint directory: %w", err)
	}
	if _, err := os.Stat(filepath.Join(e.shadowGit, "HEAD")); err == nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, e.gitPath, "init", "--bare", "--quiet", gitSlash(e.shadowGit))
	cmd.Dir = e.projectDir
	cmd.Env = gitSanitizedEnv(nil)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("daemon: init shadow repository: %v: %s", err, sanitizeGitOutput(string(out)))
	}
	return nil
}

func (e *CheckpointEngine) newTempIndexPath() (string, error) {
	if err := os.MkdirAll(e.projectDir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(e.projectDir, ".tmp-index-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

func gitSlash(p string) string { return filepath.ToSlash(p) }

func gitSanitizedEnv(extra map[string]string) []string {
	drop := map[string]bool{
		"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true,
		"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_COMMON_DIR": true, "GIT_AUTHOR_NAME": true, "GIT_AUTHOR_EMAIL": true,
		"GIT_COMMITTER_NAME": true, "GIT_COMMITTER_EMAIL": true,
	}
	env := make([]string, 0, len(os.Environ())+8)
	for _, kv := range os.Environ() {
		if idx := strings.IndexByte(kv, '='); idx > 0 && drop[kv[:idx]] {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

func (e *CheckpointEngine) git(ctx context.Context, workTree, indexFile string, extraEnv map[string]string, args ...string) ([]byte, error) {
	full := []string{"--git-dir=" + gitSlash(e.shadowGit)}
	if workTree != "" {
		full = append(full, "--work-tree="+gitSlash(workTree))
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, e.gitPath, full...)
	if workTree != "" {
		cmd.Dir = workTree
	} else {
		cmd.Dir = e.projectDir
	}
	env := gitSanitizedEnv(extraEnv)
	if indexFile != "" {
		env = append(env, "GIT_INDEX_FILE="+indexFile)
	}
	cmd.Env = env
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("daemon: git %s failed: %v: %s", strings.Join(args, " "), err, sanitizeGitOutput(errOut.String()))
	}
	return out.Bytes(), nil
}

func sanitizeGitOutput(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 512 {
		s = s[:512]
	}
	return s
}

func (e *CheckpointEngine) snapshotWorkspace(ctx context.Context, workTree, indexFile string) (string, error) {
	if _, err := e.git(ctx, workTree, indexFile, nil, "read-tree", "--empty"); err != nil {
		return "", err
	}
	candidates, err := collectWorkspaceFiles(workTree)
	if err != nil {
		return "", err
	}
	safe, err := e.filterIgnoredFiles(ctx, workTree, candidates)
	if err != nil {
		return "", err
	}
	if len(safe) > 0 {
		entries := make([]string, 0, len(safe))
		for _, p := range safe {
			entries = append(entries, ":(literal)"+p)
		}
		pathspecFile, err := writePathspecFile(e.projectDir, entries)
		if err != nil {
			return "", err
		}
		if _, err := e.git(ctx, workTree, indexFile, nil,
			"add", "-A", "--pathspec-from-file="+gitSlash(pathspecFile), "--pathspec-file-nul"); err != nil {
			os.Remove(pathspecFile)
			return "", err
		}
		os.Remove(pathspecFile)
	}
	treeOut, err := e.git(ctx, workTree, indexFile, nil, "write-tree")
	if err != nil {
		return "", err
	}
	tree := strings.TrimSpace(string(treeOut))
	if tree == "" || len(tree) < 40 {
		return "", fmt.Errorf("daemon: git write-tree returned invalid tree %q", tree)
	}
	return tree, nil
}

// collectWorkspaceFiles walks the workspace without following symlinks or
// reparse points (Windows junctions), skips .git entries, skips blobs over
// the shadow size limit, and returns slash-relative regular file paths.
func collectWorkspaceFiles(workTree string) ([]string, error) {
	var out []string
	root := filepath.Clean(workTree)
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return fmt.Errorf("checkpoint: walk %s: %w", dir, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == ".git" {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return fmt.Errorf("checkpoint: stat %s: %w", filepath.Join(dir, name), err)
			}
			if isReparseOrSymlink(info) {
				// Do not follow symlinks/junctions or snapshot the link itself.
				continue
			}
			childRel := name
			if rel != "" {
				childRel = rel + "/" + name
			}
			switch {
			case info.IsDir():
				if err := walk(filepath.Join(dir, name), childRel); err != nil {
					return err
				}
			case info.Mode().IsRegular():
				if info.Size() > checkpointMaxBlobBytes {
					continue
				}
				out = append(out, childRel)
			default:
				// Ignore sockets, devices, pipes, and other non-regular entries.
			}
		}
		return nil
	}
	if err := walk(root, ""); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// filterIgnoredFiles applies the workspace's .gitignore rules through git
// check-ignore on our already-vetted path list (never via directory traversal).
func (e *CheckpointEngine) filterIgnoredFiles(ctx context.Context, workTree string, candidates []string) ([]string, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	var input bytes.Buffer
	for _, p := range candidates {
		input.WriteString(p)
		input.WriteByte(0)
	}
	cmd := exec.CommandContext(ctx, e.gitPath,
		"--git-dir="+gitSlash(e.shadowGit),
		"--work-tree="+gitSlash(workTree),
		"check-ignore", "--no-index", "--stdin", "-z")
	cmd.Dir = workTree
	cmd.Env = gitSanitizedEnv(nil)
	cmd.Stdin = &input
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return nil, fmt.Errorf("daemon: git check-ignore failed: %v: %s", err, sanitizeGitOutput(errOut.String()))
		}
	}
	ignored := make(map[string]struct{})
	for _, p := range splitNul(out.Bytes()) {
		ignored[p] = struct{}{}
	}
	safe := make([]string, 0, len(candidates))
	for _, p := range candidates {
		if _, skip := ignored[p]; skip {
			continue
		}
		safe = append(safe, p)
	}
	return safe, nil
}

func writePathspecFile(dir string, entries []string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".pathspec-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		os.Remove(name)
		return "", err
	}
	for _, entry := range entries {
		if _, err := f.WriteString(entry); err != nil {
			f.Close()
			os.Remove(name)
			return "", err
		}
		if _, err := f.Write([]byte{0}); err != nil {
			f.Close()
			os.Remove(name)
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

func splitNul(b []byte) []string {
	parts := bytes.Split(b, []byte{0})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) > 0 {
			out = append(out, string(p))
		}
	}
	return out
}

func (e *CheckpointEngine) verifyTree(ctx context.Context, workTree, tree string) error {
	if _, err := e.git(ctx, workTree, "", nil, "cat-file", "-e", tree+"^{tree}"); err != nil {
		return fmt.Errorf("daemon: checkpoint shadow tree missing: %w", err)
	}
	return nil
}

func (e *CheckpointEngine) lsTree(ctx context.Context, workTree, tree string) ([]string, error) {
	out, err := e.git(ctx, workTree, "", nil, "ls-tree", "-r", "-z", "--name-only", tree)
	if err != nil {
		return nil, err
	}
	return splitNul(out), nil
}

type treeEntry struct {
	mode string
	path string
}

func (e *CheckpointEngine) lsTreeEntries(ctx context.Context, workTree, tree string) ([]treeEntry, error) {
	out, err := e.git(ctx, workTree, "", nil, "ls-tree", "-r", "-z", tree)
	if err != nil {
		return nil, err
	}
	records := splitNul(out)
	entries := make([]treeEntry, 0, len(records))
	for _, rec := range records {
		tab := strings.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("%w: malformed ls-tree record", ErrCorrupt)
		}
		meta := strings.Fields(rec[:tab])
		if len(meta) != 3 {
			return nil, fmt.Errorf("%w: malformed ls-tree metadata", ErrCorrupt)
		}
		entries = append(entries, treeEntry{mode: meta[0], path: rec[tab+1:]})
	}
	return entries, nil
}

// restoreCodeLocked snapshots the current tree, then applies the checkpoint
// tree; returns the number of changed paths and the pre-restore tree for
// rollback.
func (e *CheckpointEngine) restoreCodeLocked(ctx context.Context, cp Checkpoint) (int, string, error) {
	if err := e.verifyTree(ctx, cp.WorkspacePath, cp.TreeSHA); err != nil {
		return 0, "", err
	}
	tempIndex, err := e.newTempIndexPath()
	if err != nil {
		return 0, "", err
	}
	defer os.Remove(tempIndex)
	currentTree, err := e.snapshotWorkspace(ctx, cp.WorkspacePath, tempIndex)
	if err != nil {
		return 0, "", err
	}
	changed, err := e.countTreeChanges(ctx, cp.WorkspacePath, currentTree, cp.TreeSHA)
	if err != nil {
		return 0, "", err
	}
	if err := e.checkoutTree(ctx, cp.WorkspacePath, currentTree, cp.TreeSHA); err != nil {
		e.rollbackCodeLocked(ctx, cp.WorkspacePath, currentTree)
		return 0, "", err
	}
	return changed, currentTree, nil
}

func (e *CheckpointEngine) rollbackCodeLocked(ctx context.Context, workspace, targetTree string) {
	idx, err := e.newTempIndexPath()
	if err != nil {
		return
	}
	defer os.Remove(idx)
	partial, err := e.snapshotWorkspace(ctx, workspace, idx)
	if err != nil {
		return
	}
	_ = e.checkoutTree(ctx, workspace, partial, targetTree)
}

func (e *CheckpointEngine) countTreeChanges(ctx context.Context, workTree, fromTree, toTree string) (int, error) {
	if fromTree == toTree {
		return 0, nil
	}
	out, err := e.git(ctx, workTree, "", nil, "diff-tree", "-r", "--no-renames", "--name-only", "-z", fromTree, toTree)
	if err != nil {
		return 0, err
	}
	return len(splitNul(out)), nil
}

// checkoutTree makes the workspace match targetTree for all snapshot-eligible
// files: validates target entries and paths physically (no symlink/reparse
// components), removes paths present in fromTree but absent from targetTree,
// then checks out targetTree through a private index.
func (e *CheckpointEngine) checkoutTree(ctx context.Context, workspace, fromTree, targetTree string) error {
	targetEntries, err := e.lsTreeEntries(ctx, workspace, targetTree)
	if err != nil {
		return err
	}
	targetSet := make(map[string]struct{}, len(targetEntries))
	for _, entry := range targetEntries {
		if entry.mode != "100644" && entry.mode != "100755" {
			return fmt.Errorf("%w: unsupported tree entry mode %s for %q", ErrInvalidInput, entry.mode, entry.path)
		}
		if err := checkNoReparseComponents(workspace, entry.path, true); err != nil {
			return err
		}
		targetSet[entry.path] = struct{}{}
	}
	currentPaths, err := e.lsTree(ctx, workspace, fromTree)
	if err != nil {
		return err
	}
	var deletePaths []string
	for _, p := range currentPaths {
		if _, keep := targetSet[p]; keep {
			continue
		}
		// Parent components must be real directories; a leaf symlink can be
		// unlinked safely, but an ancestor junction must never be traversed.
		if err := checkNoReparseComponents(workspace, p, false); err != nil {
			return err
		}
		if _, err := safeWorkspaceJoin(workspace, p); err != nil {
			return err
		}
		deletePaths = append(deletePaths, p)
	}
	for _, p := range deletePaths {
		full, err := safeWorkspaceJoin(workspace, p)
		if err != nil {
			return err
		}
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("daemon: remove %s: %w", p, err)
		}
		pruneEmptyParents(workspace, filepath.Dir(full))
	}
	restoreIndex, err := e.newTempIndexPath()
	if err != nil {
		return err
	}
	defer os.Remove(restoreIndex)
	if _, err := e.git(ctx, workspace, restoreIndex, nil, "read-tree", targetTree); err != nil {
		return err
	}
	if _, err := e.git(ctx, workspace, restoreIndex, nil, "checkout-index", "-a", "-f"); err != nil {
		return err
	}
	return nil
}

// checkNoReparseComponents verifies (via Lstat) that no existing path component
// of slashRel is a symlink or Windows reparse point. includeLeaf also checks
// the final component; missing components are safe and stop the check.
func checkNoReparseComponents(workspace, slashRel string, includeLeaf bool) error {
	if slashRel == "" || strings.ContainsRune(slashRel, 0) {
		return fmt.Errorf("%w: invalid tree path", ErrInvalidInput)
	}
	clean := filepath.Clean(filepath.FromSlash(slashRel))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: tree path escapes workspace", ErrInvalidInput)
	}
	parts := strings.Split(filepath.ToSlash(clean), "/")
	cur := filepath.Clean(workspace)
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		isLeaf := i == len(parts)-1
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("daemon: stat workspace path %q: %w", slashRel, err)
		}
		if isLeaf && !includeLeaf {
			return nil
		}
		if isReparseOrSymlink(info) {
			return fmt.Errorf("%w: workspace path %q traverses a symlink or reparse point", ErrInvalidInput, slashRel)
		}
		if !isLeaf && !info.IsDir() {
			return fmt.Errorf("%w: workspace path %q has a non-directory parent", ErrInvalidInput, slashRel)
		}
	}
	return nil
}

func safeWorkspaceJoin(workspace, slashRel string) (string, error) {
	if slashRel == "" || strings.ContainsRune(slashRel, 0) {
		return "", fmt.Errorf("%w: invalid tree path", ErrInvalidInput)
	}
	clean := filepath.Clean(filepath.FromSlash(slashRel))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: tree path escapes workspace", ErrInvalidInput)
	}
	full := filepath.Join(workspace, clean)
	rel, err := filepath.Rel(workspace, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: tree path escapes workspace", ErrInvalidInput)
	}
	return full, nil
}

func pruneEmptyParents(workspace, dir string) {
	workspace = filepath.Clean(workspace)
	for {
		dir = filepath.Clean(dir)
		if dir == workspace || dir == "." || dir == string(filepath.Separator) {
			return
		}
		rel, err := filepath.Rel(workspace, dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return
		}
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// --- Retention / GC -----------------------------------------------------------

func (e *CheckpointEngine) pruneProjectLocked(ctx context.Context, projectID string, now time.Time) error {
	cutoff := now.Add(-time.Duration(e.retentionDay) * 24 * time.Hour)
	rows, err := e.store.db.Query(
		`SELECT id, created_at FROM checkpoints WHERE project_id = ? ORDER BY created_at DESC, id DESC`, projectID)
	if err != nil {
		return fmt.Errorf("daemon: load checkpoints for retention: %w", err)
	}
	type cpRow struct {
		id      string
		created int64
	}
	var all []cpRow
	for rows.Next() {
		var r cpRow
		if err := rows.Scan(&r.id, &r.created); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	var deleteIDs []string
	for i, r := range all {
		created := time.Unix(0, r.created).UTC()
		if i >= e.maxCount || created.Before(cutoff) {
			deleteIDs = append(deleteIDs, r.id)
		}
	}
	if len(deleteIDs) == 0 {
		return nil
	}
	tx, err := e.store.db.Begin()
	if err != nil {
		return err
	}
	for _, id := range deleteIDs {
		if _, err := tx.Exec(`DELETE FROM checkpoints WHERE id = ?`, id); err != nil {
			tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, id := range deleteIDs {
		_, _ = e.git(ctx, e.workspace, "", nil, "update-ref", "-d", checkpointRefPrefix+id)
	}
	_, _ = e.git(ctx, e.workspace, "", nil, "gc", "--prune=now", "--quiet")
	return nil
}

// Prune enforces retention for this engine's project and returns deleted count.
func (e *CheckpointEngine) Prune(ctx context.Context) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var before int
	if err := e.store.db.QueryRow(`SELECT COUNT(*) FROM checkpoints WHERE project_id = ?`, e.projectID).Scan(&before); err != nil {
		return 0, err
	}
	if err := e.ensureShadowRepo(ctx); err != nil {
		return 0, err
	}
	if err := e.pruneProjectLocked(ctx, e.projectID, e.now().UTC()); err != nil {
		return 0, err
	}
	var after int
	if err := e.store.db.QueryRow(`SELECT COUNT(*) FROM checkpoints WHERE project_id = ?`, e.projectID).Scan(&after); err != nil {
		return 0, err
	}
	return before - after, nil
}
