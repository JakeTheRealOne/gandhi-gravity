package daemon

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initGitRepo(t *testing.T) (repo string, commit string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("one\ntwo\nthree\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "file.txt")
	run("commit", "-q", "-m", "initial")
	return repo, run("rev-parse", "HEAD")
}

func TestGitNotesWriteReadAndNoIndexMutation(t *testing.T) {
	repo, commit := initGitRepo(t)
	rec, err := OpenProvenance(ProvenanceOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	hunk, err := rec.RecordHunk(BlameRecordInput{
		RepoRoot: repo, FilePath: "file.txt", LineStart: 2, LineEnd: 2,
		NormalizedLineHashes: []string{NormalizedLineHash("two")}, ConversationID: "conv-1",
		TurnIndex: 3, ProviderID: "openai", ModelID: "openai/test-model", UserPromptExcerpt: "write two",
		ReasoningDigest: "because", RoutedViaAuto: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec.Close()
	if err := WriteGitNotesForCommit(repo, "deadbeef", []BlameRecord{hunk}); !errors.Is(err, ErrNotFound) {
		// deadbeef may be a valid prefix if extremely unlikely; ensure validity check path with bad chars separately
		t.Fatalf("unknown commit err=%v", err)
	}
	if err := WriteGitNotesForCommit(repo, "not-a-hash", []BlameRecord{hunk}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad hash err=%v", err)
	}
	if err := WriteGitNotesForCommit(repo, commit, []BlameRecord{hunk}); err != nil {
		t.Fatal(err)
	}
	// Idempotent overwrite.
	if err := WriteGitNotesForCommit(repo, commit, []BlameRecord{hunk}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadGitNotes(repo)
	if err != nil || len(got) != 1 || got[0].HunkID != hunk.HunkID || got[0].ModelID != "openai/test-model" ||
		!got[0].RoutedViaAuto || got[0].ConversationID != "conv-1" || len(got[0].NormalizedLineHashes) != 1 {
		t.Fatalf("read notes = %+v err=%v", got, err)
	}
	// HEAD and working tree index remain untouched.
	cmd := exec.Command("git", "-C", repo, "status", "--porcelain")
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("working tree mutated: %q err=%v", out, err)
	}
	if notes, err := ReadGitNotes(t.TempDir()); err != nil || len(notes) != 0 {
		t.Fatalf("non-repo notes = %+v err=%v", notes, err)
	}
}

func TestGitBlameLinesAndOriginTieBreak(t *testing.T) {
	repo, _ := initGitRepo(t)
	// Human inserts a line at the top and commits.
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("zero\none\ntwo\nthree\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "file.txt"}, {"commit", "-q", "-m", "insert"}} {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	lines, err := GitBlameLines(repo, "file.txt")
	if err != nil {
		t.Fatal(err)
	}
	byFinal := map[int]GitBlameLine{}
	for _, l := range lines {
		byFinal[l.FinalLine] = l
	}
	if byFinal[3].OrigLine != 2 || byFinal[4].OrigLine != 3 || len(byFinal[1].Commit) < 7 {
		t.Fatalf("blame lines = %+v", byFinal)
	}
	// Tie-break: duplicate line sequence; origins prefer the hunk whose orig line overlaps.
	content := "dup\nc\nb\ndup\nc\n"
	rec := BlameRecord{LineStart: 3, LineEnd: 4, NormalizedLineHashes: []string{NormalizedLineHash("dup"), NormalizedLineHash("c")}}
	located := LocateProvenanceWithOrigins([]BlameRecord{rec}, content, map[int]int{1: 10, 2: 11, 4: 3, 5: 4})
	if len(located) != 1 || located[0].CurrentLineStart != 4 || located[0].CurrentLineEnd != 5 {
		t.Fatalf("tie-break locate = %+v", located)
	}
	if bad := LocateProvenanceWithOrigins([]BlameRecord{rec}, content, map[int]int{1: 10, 2: 11, 4: 1, 5: 2}); len(bad) != 1 || bad[0].CurrentLineStart != 1 {
		t.Fatalf("tie-break without overlap = %+v", bad)
	}
}
