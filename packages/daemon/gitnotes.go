package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	blameNotesRef        = "refs/notes/gandhi-blame"
	maxGitNoteBytes      = 4 << 20
	gitNotesCommandLimit = 15 * time.Second
)

// GitBlameLine is one porcelain blame entry mapped to a current file line.
type GitBlameLine struct {
	Commit    string
	OrigLine  int
	FinalLine int
}

func validHex(s string) bool {
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return false
	}
	return len(s) > 0
}

func validCommitRef(commit string) bool {
	c := strings.TrimSpace(commit)
	if len(c) < 4 || len(c) > 64 {
		return false
	}
	for _, r := range c {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return false
	}
	return true
}

func runGitBlame(repoRoot string, stdin []byte, args ...string) ([]byte, []byte, error) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, nil, fmt.Errorf("daemon: git required: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitNotesCommandLimit)
	defer cancel()
	full := append([]string{"-C", repoRoot}, args...)
	cmd := exec.CommandContext(ctx, gitPath, full...)
	cmd.Dir = repoRoot
	cmd.Env = gitSanitizedEnv(nil)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		return out.Bytes(), errOut.Bytes(), fmt.Errorf("%v: %s", err, sanitizeGitOutput(errOut.String()))
	}
	return out.Bytes(), errOut.Bytes(), nil
}

// WriteGitNotesForCommit serializes compact provenance records onto
// refs/notes/gandhi-blame for commit without touching the index or history.
func WriteGitNotesForCommit(repoRoot, commit string, records []BlameRecord) error {
	if strings.TrimSpace(repoRoot) == "" {
		return fmt.Errorf("%w: repo root is required", ErrInvalidInput)
	}
	if !validCommitRef(commit) {
		return fmt.Errorf("%w: invalid commit hash", ErrInvalidInput)
	}
	if len(records) == 0 {
		return nil
	}
	payload, err := json.Marshal(records)
	if err != nil {
		return err
	}
	if len(payload) > maxGitNoteBytes {
		return fmt.Errorf("%w: provenance note exceeds size limit", ErrInvalidInput)
	}
	if _, _, err := runGitBlame(repoRoot, nil, "rev-parse", "--verify", commit+"^{commit}"); err != nil {
		return fmt.Errorf("%w: unknown commit %s", ErrNotFound, commit)
	}
	if _, _, err := runGitBlame(repoRoot, payload, "notes", "--ref="+blameNotesRef, "add", "-f", "-F", "-", commit); err != nil {
		return fmt.Errorf("daemon: write git note: %w", err)
	}
	return nil
}

// ReadGitNotes returns compact provenance records stored on
// refs/notes/gandhi-blame for any commits in the repository.
func ReadGitNotes(repoRoot string) ([]BlameRecord, error) {
	if strings.TrimSpace(repoRoot) == "" {
		return nil, nil
	}
	if _, _, err := runGitBlame(repoRoot, nil, "rev-parse", "--verify", "--quiet", blameNotesRef); err != nil {
		return nil, nil // notes ref absent
	}
	out, _, err := runGitBlame(repoRoot, nil, "notes", "--ref="+blameNotesRef, "list")
	if err != nil {
		return nil, fmt.Errorf("daemon: list git notes: %w", err)
	}
	var records []BlameRecord
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		for _, commit := range fields[1:] {
			raw, _, err := runGitBlame(repoRoot, nil, "notes", "--ref="+blameNotesRef, "show", commit)
			if err != nil {
				return nil, fmt.Errorf("daemon: read git note: %w", err)
			}
			if len(raw) > maxGitNoteBytes {
				return nil, fmt.Errorf("%w: git note too large", ErrCorrupt)
			}
			var batch []BlameRecord
			if err := json.Unmarshal(raw, &batch); err != nil {
				return nil, fmt.Errorf("%w: invalid git note JSON: %v", ErrCorrupt, err)
			}
			for _, r := range batch {
				if r.HunkID == "" || seen[r.HunkID] {
					continue
				}
				seen[r.HunkID] = true
				records = append(records, r)
			}
		}
	}
	return records, nil
}

// GitBlameLines runs `git blame --porcelain -w -C` and returns current-line ->
// original-line mappings. Returns nil when git/repo blame is unavailable.
func GitBlameLines(repoRoot, relFile string) ([]GitBlameLine, error) {
	f := strings.TrimSpace(relFile)
	if f == "" || strings.HasPrefix(f, "-") || hasControlChars(f) {
		return nil, fmt.Errorf("%w: invalid blame file", ErrInvalidInput)
	}
	out, _, err := runGitBlame(repoRoot, nil, "blame", "--porcelain", "-w", "-C", "--", f)
	if err != nil {
		return nil, err
	}
	var lines []GitBlameLine
	var pending *GitBlameLine
	for _, raw := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(raw, "\t") {
			if pending != nil {
				lines = append(lines, *pending)
				pending = nil
			}
			continue
		}
		fields := strings.Fields(raw)
		if len(fields) >= 3 {
			orig, err1 := strconv.Atoi(fields[1])
			final, err2 := strconv.Atoi(fields[2])
			if err1 == nil && err2 == nil && len(fields[0]) >= 7 && validHex(fields[0]) {
				pending = &GitBlameLine{Commit: fields[0], OrigLine: orig, FinalLine: final}
			}
		}
	}
	return lines, nil
}

// LocateProvenanceWithOrigins is LocateProvenance plus a tie-breaker: when a
// hash sequence matches multiple places, prefer the match whose git blame
// original-line range overlaps the recorded hunk range.
func LocateProvenanceWithOrigins(records []BlameRecord, content string, origins map[int]int) []LocatedHunk {
	lines := splitLines(content)
	curHashes := make([]string, len(lines))
	for i, l := range lines {
		curHashes[i] = NormalizedLineHash(l)
	}
	var out []LocatedHunk
	for _, rec := range records {
		var matches []int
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
					matches = append(matches, i)
				}
			}
		}
		if len(matches) == 0 {
			continue
		}
		chosen := matches[0]
		if len(matches) > 1 && len(origins) > 0 {
			for _, m := range matches {
				overlaps := false
				for line := m + 1; line <= m+len(rec.NormalizedLineHashes); line++ {
					if orig, ok := origins[line]; ok && orig >= rec.LineStart && orig <= rec.LineEnd {
						overlaps = true
						break
					}
				}
				if overlaps {
					chosen = m
					break
				}
			}
		}
		out = append(out, LocatedHunk{BlameRecord: rec, CurrentLineStart: chosen + 1, CurrentLineEnd: chosen + len(rec.NormalizedLineHashes)})
	}
	return out
}
