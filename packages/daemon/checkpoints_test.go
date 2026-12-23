package daemon

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func runRealGit(t *testing.T, ws string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = ws
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func newTestCheckpointEngine(t *testing.T, ws string, store *Store, mutate func(*CheckpointEngineOptions)) *CheckpointEngine {
	t.Helper()
	opts := CheckpointEngineOptions{
		Store:     store,
		Workspace: ws,
		ProjectID: "project-1",
	}
	if mutate != nil {
		mutate(&opts)
	}
	eng, err := NewCheckpointEngine(opts)
	if err != nil {
		t.Fatal(err)
	}
	return eng
}

func writeWorkspaceFile(t *testing.T, ws, rel, content string) {
	t.Helper()
	full := filepath.Join(ws, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readWorkspaceFile(t *testing.T, ws, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func TestCheckpointLifecycleAndIsolation(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	runRealGit(t, ws, "init", "-q")
	writeWorkspaceFile(t, ws, "tracked.txt", "tracked base\n")
	runRealGit(t, ws, "add", "tracked.txt")
	runRealGit(t, ws, "commit", "-q", "-m", "initial")

	writeWorkspaceFile(t, ws, "a.txt", "one")
	writeWorkspaceFile(t, ws, "sub/b.txt", "two")
	writeWorkspaceFile(t, ws, "ignored.txt", "ignore me")
	writeWorkspaceFile(t, ws, ".gitignore", "ignored.txt\n")
	bigPath := filepath.Join(ws, "big.bin")
	big, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := big.Truncate(checkpointMaxBlobBytes + 1); err != nil {
		big.Close()
		t.Fatal(err)
	}
	big.Close()

	realIndexBefore, err := os.ReadFile(filepath.Join(ws, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	realHeadBefore, err := os.ReadFile(filepath.Join(ws, ".git", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	refsBefore := runRealGit(t, ws, "show-ref")

	clock := newClock()
	store := openTestStore(t, t.TempDir(), clock)
	conv, err := store.CreateConversation(CreateConversationInput{Title: "Checkpointed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendTranscript(conv.ID, "user", "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendTranscript(conv.ID, "assistant", "reply"); err != nil {
		t.Fatal(err)
	}

	eng := newTestCheckpointEngine(t, ws, store, nil)
	if !strings.HasSuffix(eng.ShadowIndexPath(), filepath.Join("checkpoints", "project-1", "shadow.index")) {
		t.Fatalf("shadow index path = %q", eng.ShadowIndexPath())
	}
	cp, err := eng.CreateCheckpoint(ctx, CreateCheckpointInput{ConversationID: conv.ID, TurnIndex: 1})
	if err != nil {
		t.Fatalf("CreateCheckpoint: %v", err)
	}
	if cp.TurnIndex != 1 || cp.MessageIndex != 2 || cp.TreeSHA == "" || cp.ProjectID != "project-1" {
		t.Fatalf("unexpected checkpoint: %+v", cp)
	}
	if _, err := os.Stat(eng.ShadowIndexPath()); err != nil {
		t.Fatalf("shadow.index missing: %v", err)
	}
	shadowGit := filepath.Join(store.DataDir(), "checkpoints", "project-1", "shadow.git")
	entries := strings.Split(runRealGit(t, filepath.Dir(shadowGit), "--git-dir="+filepath.ToSlash(shadowGit), "ls-tree", "-r", "--name-only", cp.TreeSHA), "\n")
	treeSet := map[string]bool{}
	for _, e := range entries {
		treeSet[strings.TrimSpace(e)] = true
	}
	for _, want := range []string{"a.txt", "sub/b.txt", "tracked.txt", ".gitignore"} {
		if !treeSet[want] {
			t.Fatalf("shadow tree missing %q (have %v)", want, entries)
		}
	}
	for _, bad := range []string{"ignored.txt", "big.bin"} {
		if treeSet[bad] {
			t.Fatalf("shadow tree should exclude %q", bad)
		}
	}
	for p := range treeSet {
		if p == ".git" || strings.HasPrefix(p, ".git/") {
			t.Fatalf("shadow tree includes real .git path %q", p)
		}
	}

	// Real repository metadata is untouched.
	if after, _ := os.ReadFile(filepath.Join(ws, ".git", "index")); !bytes.Equal(after, realIndexBefore) {
		t.Fatal("real .git/index mutated")
	}
	if after, _ := os.ReadFile(filepath.Join(ws, ".git", "HEAD")); !bytes.Equal(after, realHeadBefore) {
		t.Fatal("real .git/HEAD mutated")
	}
	if after := runRealGit(t, ws, "show-ref"); after != refsBefore {
		t.Fatalf("real refs mutated: %q -> %q", refsBefore, after)
	}

	listed, err := eng.ListCheckpoints(CheckpointFilter{ConversationID: conv.ID})
	if err != nil || len(listed) != 1 || listed[0].ID != cp.ID {
		t.Fatalf("ListCheckpoints = %+v, %v", listed, err)
	}
	got, err := eng.GetCheckpoint(cp.ID)
	if err != nil || got.TreeSHA != cp.TreeSHA {
		t.Fatalf("GetCheckpoint = %+v, %v", got, err)
	}

	// Mutate workspace + transcript, then preview.
	writeWorkspaceFile(t, ws, "a.txt", "changed")
	if err := os.Remove(filepath.Join(ws, "sub", "b.txt")); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, ws, "c.txt", "new file")
	if _, err := store.AppendTranscript(conv.ID, "user", "later turn"); err != nil {
		t.Fatal(err)
	}
	preview, err := eng.PreviewCheckpointDiff(ctx, cp.ID)
	if err != nil {
		t.Fatalf("PreviewCheckpointDiff: %v", err)
	}
	for _, want := range []string{"a.txt", "c.txt", "b.txt"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("preview missing %q:\n%s", want, preview)
		}
	}
	if readWorkspaceFile(t, ws, "a.txt") != "changed" {
		t.Fatal("preview mutated workspace")
	}

	res, err := eng.Rewind(ctx, cp.ID, RewindCodeOnly, nil)
	if err != nil {
		t.Fatalf("Rewind code_only: %v", err)
	}
	if res.CodeChangedFiles != 3 || res.TranscriptRemoved != 0 {
		t.Fatalf("rewind result = %+v", res)
	}
	if readWorkspaceFile(t, ws, "a.txt") != "one" || readWorkspaceFile(t, ws, "sub/b.txt") != "two" {
		t.Fatal("code not restored")
	}
	if _, err := os.Stat(filepath.Join(ws, "c.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("c.txt should be removed")
	}
	if readWorkspaceFile(t, ws, "ignored.txt") != "ignore me" {
		t.Fatal("ignored file should be untouched")
	}
	if info, err := os.Stat(bigPath); err != nil || info.Size() != checkpointMaxBlobBytes+1 {
		t.Fatal("large skipped file should be untouched")
	}
	transcript, err := store.ReadTranscript(conv.ID)
	if err != nil || len(transcript) != 3 {
		t.Fatalf("code_only modified transcript: %+v, %v", transcript, err)
	}

	// Workspace now matches the checkpoint: preview is empty.
	preview, err = eng.PreviewCheckpointDiff(ctx, cp.ID)
	if err != nil || preview != "" {
		t.Fatalf("expected empty preview, got %q err=%v", preview, err)
	}
	// Real .git still untouched after restore.
	if after, _ := os.ReadFile(filepath.Join(ws, ".git", "index")); !bytes.Equal(after, realIndexBefore) {
		t.Fatal("restore mutated real .git/index")
	}
	if after := runRealGit(t, ws, "show-ref"); after != refsBefore {
		t.Fatalf("restore mutated real refs: %q", after)
	}
}

func setupRewindScenario(t *testing.T) (ws string, store *Store, eng *CheckpointEngine, conv Conversation, cp Checkpoint) {
	t.Helper()
	ws = t.TempDir()
	writeWorkspaceFile(t, ws, "a.txt", "original")
	clock := newClock()
	store = openTestStore(t, t.TempDir(), clock)
	conv, err := store.CreateConversation(CreateConversationInput{Title: "Rewind"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendTranscript(conv.ID, "user", "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendTranscript(conv.ID, "assistant", "a1"); err != nil {
		t.Fatal(err)
	}
	eng = newTestCheckpointEngine(t, ws, store, func(o *CheckpointEngineOptions) { o.Now = clock.Now })
	cp, err = eng.CreateCheckpoint(context.Background(), CreateCheckpointInput{ConversationID: conv.ID, TurnIndex: 1})
	if err != nil {
		t.Fatal(err)
	}
	// Mutate files and append more transcript after the checkpoint.
	writeWorkspaceFile(t, ws, "a.txt", "mutated")
	writeWorkspaceFile(t, ws, "extra.txt", "extra")
	for _, text := range []string{"u2", "a2", "u3"} {
		if _, err := store.AppendTranscript(conv.ID, "user", text); err != nil {
			t.Fatal(err)
		}
	}
	return ws, store, eng, conv, cp
}

func TestCheckpointRewindChatAndBoth(t *testing.T) {
	ctx := context.Background()

	// chat_only truncates transcript but leaves files.
	ws, store, eng, conv, cp := setupRewindScenario(t)
	res, err := eng.Rewind(ctx, cp.ID, RewindChatOnly, nil)
	if err != nil {
		t.Fatalf("chat_only: %v", err)
	}
	if res.TranscriptRemoved != 3 || res.CodeChangedFiles != 0 {
		t.Fatalf("chat_only result = %+v", res)
	}
	entries, err := store.ReadTranscript(conv.ID)
	if err != nil || len(entries) != cp.MessageIndex {
		t.Fatalf("transcript after chat_only = %+v, %v", entries, err)
	}
	if readWorkspaceFile(t, ws, "a.txt") != "mutated" || readWorkspaceFile(t, ws, "extra.txt") != "extra" {
		t.Fatal("chat_only modified files")
	}

	// code_and_chat restores both.
	ws, store, eng, conv, cp = setupRewindScenario(t)
	res, err = eng.Rewind(ctx, cp.ID, RewindCodeAndChat, nil)
	if err != nil {
		t.Fatalf("code_and_chat: %v", err)
	}
	if res.CodeChangedFiles < 2 || res.TranscriptRemoved != 3 {
		t.Fatalf("code_and_chat result = %+v", res)
	}
	if readWorkspaceFile(t, ws, "a.txt") != "original" {
		t.Fatal("code_and_chat did not restore a.txt")
	}
	if _, err := os.Stat(filepath.Join(ws, "extra.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("code_and_chat did not remove extra.txt")
	}
	entries, _ = store.ReadTranscript(conv.ID)
	if len(entries) != 2 || entries[0].Text != "u1" || entries[1].Text != "a1" {
		t.Fatalf("code_and_chat transcript = %+v", entries)
	}

	// Checkpoint without conversation: code_and_chat/chat_only reject, code_only works.
	ws2 := t.TempDir()
	writeWorkspaceFile(t, ws2, "x.txt", "x")
	store2 := openTestStore(t, t.TempDir(), newClock())
	eng2 := newTestCheckpointEngine(t, ws2, store2, nil)
	cpNoConv, err := eng2.CreateCheckpoint(ctx, CreateCheckpointInput{TurnIndex: 0})
	if err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, ws2, "x.txt", "y")
	if _, err := eng2.Rewind(ctx, cpNoConv.ID, RewindCodeAndChat, nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("code_and_chat without conversation err = %v", err)
	}
	if readWorkspaceFile(t, ws2, "x.txt") != "y" {
		t.Fatal("failed rewind should not change files")
	}
	if _, err := eng2.Rewind(ctx, cpNoConv.ID, RewindCodeOnly, nil); err != nil {
		t.Fatalf("code_only without conversation: %v", err)
	}
	if readWorkspaceFile(t, ws2, "x.txt") != "x" {
		t.Fatal("code_only did not restore")
	}

	// Unknown mode is rejected while the checkpoint still exists.
	ws3, store3, eng3, conv3, cp3 := setupRewindScenario(t)
	if _, err := eng3.Rewind(ctx, cp3.ID, RewindMode("bogus"), nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown mode err = %v", err)
	}
	// Deleted conversation removes its checkpoints and fails before touching files.
	if err := store3.DeleteConversation(conv3.ID); err != nil {
		t.Fatal(err)
	}
	if cps, err := eng3.ListCheckpoints(CheckpointFilter{ConversationID: conv3.ID}); err != nil || len(cps) != 0 {
		t.Fatalf("orphan checkpoints after delete: %+v err=%v", cps, err)
	}
	if refs, _ := eng3.git(ctx, "", "", nil, "for-each-ref", "--format=%(refname)", "refs/checkpoints/"); strings.Contains(string(refs), cp3.ID) {
		t.Fatalf("orphan shadow ref remained: %s", refs)
	}
	if _, err := eng3.Rewind(ctx, cp3.ID, RewindCodeAndChat, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted conversation rewind err = %v", err)
	}
	if readWorkspaceFile(t, ws3, "a.txt") != "mutated" {
		t.Fatal("failed rewind modified workspace")
	}
	if _, err := eng3.GetCheckpoint("00000000-0000-4000-8000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing checkpoint err = %v", err)
	}
}

type fakeSummarizer struct {
	calls int
	got   []TranscriptEntry
	err   error
	text  string
}

func (f *fakeSummarizer) Summarize(ctx context.Context, entries []TranscriptEntry) (string, error) {
	f.calls++
	f.got = append([]TranscriptEntry(nil), entries...)
	if f.err != nil {
		return "", f.err
	}
	if f.text != "" {
		return f.text, nil
	}
	var parts []string
	for _, e := range entries {
		parts = append(parts, e.Text)
	}
	return "SUMMARY[" + strings.Join(parts, "|") + "]", nil
}

func TestCheckpointPartialCompaction(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (string, *Store, *CheckpointEngine, Conversation, Checkpoint) {
		t.Helper()
		ws := t.TempDir()
		writeWorkspaceFile(t, ws, "doc.txt", "untouched")
		clock := newClock()
		store := openTestStore(t, t.TempDir(), clock)
		conv, err := store.CreateConversation(CreateConversationInput{Title: "Compact"})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range []struct{ role, text string }{
			{"user", "u0"}, {"assistant", "a1"}, {"user", "u2"}, {"assistant", "a3"},
		} {
			if _, err := store.AppendTranscript(conv.ID, item.role, item.text); err != nil {
				t.Fatal(err)
			}
		}
		m := 2
		eng := newTestCheckpointEngine(t, ws, store, func(o *CheckpointEngineOptions) { o.Now = clock.Now })
		cp, err := eng.CreateCheckpoint(ctx, CreateCheckpointInput{ConversationID: conv.ID, TurnIndex: 2, MessageIndex: &m})
		if err != nil {
			t.Fatal(err)
		}
		return ws, store, eng, conv, cp
	}

	// Tail compaction: keep 0..1 verbatim, summarize 2..3.
	ws, store, eng, conv, cp := setup(t)
	f := &fakeSummarizer{}
	res, err := eng.Rewind(ctx, cp.ID, RewindSummarizeTail, f)
	if err != nil {
		t.Fatalf("summarize_tail: %v", err)
	}
	if f.calls != 1 || len(f.got) != 2 || f.got[0].Text != "u2" || f.got[1].Text != "a3" {
		t.Fatalf("summary input = %+v", f.got)
	}
	if res.SummaryText != "SUMMARY[u2|a3]" || res.TranscriptEntries != 3 || res.TranscriptRemoved != 1 {
		t.Fatalf("tail result = %+v", res)
	}
	entries, err := store.ReadTranscript(conv.ID)
	if err != nil || len(entries) != 3 {
		t.Fatalf("tail transcript = %+v, %v", entries, err)
	}
	if entries[0].Text != "u0" || entries[1].Text != "a1" {
		t.Fatalf("kept entries changed: %+v", entries)
	}
	last := entries[2]
	if last.Index != 2 || last.Role != "summary" || last.Text != "SUMMARY[u2|a3]" ||
		last.SummaryRange == nil || last.SummaryRange.FromIndex != 2 || last.SummaryRange.ToIndex != 3 {
		t.Fatalf("summary entry = %+v", last)
	}
	if readWorkspaceFile(t, ws, "doc.txt") != "untouched" {
		t.Fatal("compaction modified workspace")
	}

	// Prefix compaction: summarize 0..1, keep 2..3 verbatim reindexed.
	ws2, store2, eng2, conv2, cp2 := setup(t)
	f2 := &fakeSummarizer{}
	res, err = eng2.Rewind(ctx, cp2.ID, RewindSummarizePrefix, f2)
	if err != nil {
		t.Fatalf("summarize_prefix: %v", err)
	}
	if f2.calls != 1 || len(f2.got) != 2 || f2.got[0].Text != "u0" || f2.got[1].Text != "a1" {
		t.Fatalf("prefix summary input = %+v", f2.got)
	}
	if res.SummaryText != "SUMMARY[u0|a1]" || res.TranscriptEntries != 3 {
		t.Fatalf("prefix result = %+v", res)
	}
	entries2, _ := store2.ReadTranscript(conv2.ID)
	if len(entries2) != 3 {
		t.Fatalf("prefix transcript len = %d", len(entries2))
	}
	if entries2[0].Role != "summary" || entries2[0].Index != 0 ||
		entries2[0].SummaryRange == nil || entries2[0].SummaryRange.FromIndex != 0 || entries2[0].SummaryRange.ToIndex != 1 {
		t.Fatalf("prefix summary entry = %+v", entries2[0])
	}
	if entries2[1].Index != 1 || entries2[1].Text != "u2" || entries2[2].Index != 2 || entries2[2].Text != "a3" {
		t.Fatalf("prefix kept entries = %+v", entries2)
	}
	if readWorkspaceFile(t, ws2, "doc.txt") != "untouched" {
		t.Fatal("prefix compaction modified workspace")
	}

	// Errors: no summarizer, summarizer failure, empty summary, empty ranges.
	fail := &fakeSummarizer{err: errors.New("boom")}
	if _, err := eng.Rewind(ctx, cp.ID, RewindSummarizeTail, nil); !errors.Is(err, ErrNoSummarizer) {
		t.Fatalf("nil summarizer err = %v", err)
	}
	if _, err := eng2.Rewind(ctx, cp2.ID, RewindSummarizeTail, fail); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("summarizer error = %v", err)
	}
	if entries, _ := store2.ReadTranscript(conv2.ID); len(entries) != len(entries2) {
		t.Fatalf("failed summarizer modified transcript: len=%d want %d", len(entries), len(entries2))
	}
	empty := &fakeSummarizer{text: "   "}
	if _, err := eng2.Rewind(ctx, cp2.ID, RewindSummarizeTail, empty); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty summary err = %v", err)
	}
	zero := 0
	cpZero, err := eng2.CreateCheckpoint(ctx, CreateCheckpointInput{ConversationID: conv2.ID, TurnIndex: 0, MessageIndex: &zero})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng2.Rewind(ctx, cpZero.ID, RewindSummarizePrefix, &fakeSummarizer{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("prefix zero err = %v", err)
	}
	four := 4
	cpEnd, err := eng2.CreateCheckpoint(ctx, CreateCheckpointInput{ConversationID: conv2.ID, TurnIndex: 4, MessageIndex: &four})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng2.Rewind(ctx, cpEnd.ID, RewindSummarizeTail, &fakeSummarizer{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("tail at end err = %v", err)
	}
}

func TestCheckpointRetention(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	writeWorkspaceFile(t, ws, "a.txt", "a")
	clock := newClock()
	store := openTestStore(t, t.TempDir(), clock)
	eng := newTestCheckpointEngine(t, ws, store, func(o *CheckpointEngineOptions) {
		o.MaxCount = 2
		o.Now = clock.Now
	})
	var cps []Checkpoint
	for i := 0; i < 3; i++ {
		writeWorkspaceFile(t, ws, "a.txt", strings.Repeat("a", i+1))
		cp, err := eng.CreateCheckpoint(ctx, CreateCheckpointInput{TurnIndex: i})
		if err != nil {
			t.Fatal(err)
		}
		cps = append(cps, cp)
	}
	list, err := eng.ListCheckpoints(CheckpointFilter{})
	if err != nil || len(list) != 2 {
		t.Fatalf("retention list = %+v, %v", list, err)
	}
	if list[0].ID != cps[2].ID || list[1].ID != cps[1].ID {
		t.Fatalf("retention kept wrong checkpoints: %+v", list)
	}
	if _, err := eng.GetCheckpoint(cps[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pruned checkpoint still present: %v", err)
	}
	shadowGit := filepath.Join(store.DataDir(), "checkpoints", "project-1", "shadow.git")
	refs := runRealGit(t, ws, "--git-dir="+filepath.ToSlash(shadowGit), "show-ref")
	if strings.Contains(refs, cps[0].ID) {
		t.Fatalf("pruned checkpoint ref still present: %s", refs)
	}
	if !strings.Contains(refs, cps[2].ID) {
		t.Fatalf("retained checkpoint ref missing: %s", refs)
	}

	// Age-based retention.
	ws2 := t.TempDir()
	writeWorkspaceFile(t, ws2, "a.txt", "a")
	clock2 := newClock()
	store2 := openTestStore(t, t.TempDir(), clock2)
	eng2 := newTestCheckpointEngine(t, ws2, store2, func(o *CheckpointEngineOptions) {
		o.RetentionDays = 1
		o.Now = clock2.Now
	})
	old, err := eng2.CreateCheckpoint(ctx, CreateCheckpointInput{TurnIndex: 0})
	if err != nil {
		t.Fatal(err)
	}
	clock2.mu.Lock()
	clock2.t = clock2.t.Add(48 * time.Hour)
	clock2.mu.Unlock()
	writeWorkspaceFile(t, ws2, "a.txt", "b")
	fresh, err := eng2.CreateCheckpoint(ctx, CreateCheckpointInput{TurnIndex: 1})
	if err != nil {
		t.Fatal(err)
	}
	list, err = eng2.ListCheckpoints(CheckpointFilter{})
	if err != nil || len(list) != 1 || list[0].ID != fresh.ID {
		t.Fatalf("age retention list = %+v, %v", list, err)
	}
	if _, err := eng2.GetCheckpoint(old.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("aged checkpoint still present: %v", err)
	}
	if _, err := eng2.Prune(ctx); err != nil {
		t.Fatalf("Prune: %v", err)
	}
}

func createDirLink(t *testing.T, linkPath, target string) {
	t.Helper()
	var err error
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd", "/C", "mklink", "/J", linkPath, target)
		if out, cmdErr := cmd.CombinedOutput(); cmdErr != nil {
			err = errors.New(string(out))
		} else {
			err = nil
		}
		if err != nil {
			err = os.Symlink(target, linkPath)
		}
	} else {
		err = os.Symlink(target, linkPath)
	}
	if err != nil {
		t.Skipf("cannot create directory link (needs junction/symlink support): %v", err)
	}
}

func TestCheckpointDoesNotFollowLinks(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	outside := t.TempDir()
	writeWorkspaceFile(t, outside, "secret.txt", "OUTSIDE-SECRET")
	writeWorkspaceFile(t, ws, "a.txt", "local")
	createDirLink(t, filepath.Join(ws, "link"), outside)

	store := openTestStore(t, t.TempDir(), newClock())
	eng := newTestCheckpointEngine(t, ws, store, nil)
	cp, err := eng.CreateCheckpoint(ctx, CreateCheckpointInput{TurnIndex: 0})
	if err != nil {
		t.Fatalf("CreateCheckpoint with link: %v", err)
	}
	shadowGit := filepath.Join(store.DataDir(), "checkpoints", "project-1", "shadow.git")
	tree := runRealGit(t, ws, "--git-dir="+filepath.ToSlash(shadowGit), "ls-tree", "-r", "--name-only", cp.TreeSHA)
	if !strings.Contains(tree, "a.txt") {
		t.Fatalf("shadow tree missing a.txt: %q", tree)
	}
	if strings.Contains(tree, "link") || strings.Contains(tree, "secret.txt") {
		t.Fatalf("shadow tree followed link: %q", tree)
	}

	writeWorkspaceFile(t, ws, "a.txt", "changed")
	preview, err := eng.PreviewCheckpointDiff(ctx, cp.ID)
	if err != nil {
		t.Fatalf("PreviewCheckpointDiff: %v", err)
	}
	if strings.Contains(preview, "OUTSIDE-SECRET") {
		t.Fatal("preview leaked outside file contents")
	}
	if _, err := eng.Rewind(ctx, cp.ID, RewindCodeOnly, nil); err != nil {
		t.Fatalf("Rewind with skipped link: %v", err)
	}
	if readWorkspaceFile(t, outside, "secret.txt") != "OUTSIDE-SECRET" {
		t.Fatal("rewind modified outside file")
	}
	if readWorkspaceFile(t, ws, "a.txt") != "local" {
		t.Fatal("rewind did not restore a.txt")
	}

	// Restore must fail closed when an existing workspace component becomes a
	// link/junction pointing outside the workspace.
	ws2 := t.TempDir()
	outside2 := t.TempDir()
	writeWorkspaceFile(t, outside2, "f.txt", "EXTERNAL")
	writeWorkspaceFile(t, outside2, "extra.txt", "EXTRA")
	writeWorkspaceFile(t, ws2, "sub/f.txt", "checkpoint-data")
	store2 := openTestStore(t, t.TempDir(), newClock())
	eng2 := newTestCheckpointEngine(t, ws2, store2, nil)
	cp2, err := eng2.CreateCheckpoint(ctx, CreateCheckpointInput{TurnIndex: 0})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(ws2, "sub")); err != nil {
		t.Fatal(err)
	}
	createDirLink(t, filepath.Join(ws2, "sub"), outside2)

	if _, err := eng2.Rewind(ctx, cp2.ID, RewindCodeOnly, nil); err == nil {
		t.Fatal("expected restore to refuse traversing junction/symlink")
	}
	if readWorkspaceFile(t, outside2, "f.txt") != "EXTERNAL" || readWorkspaceFile(t, outside2, "extra.txt") != "EXTRA" {
		t.Fatal("refused restore modified outside files")
	}
}

type usageSummarizer struct {
	fakeSummarizer
	usage vault.Usage
}

func (u *usageSummarizer) SummarizeWithUsage(ctx context.Context, entries []TranscriptEntry) (SummaryResult, error) {
	text, err := u.Summarize(ctx, entries)
	if err != nil {
		return SummaryResult{}, err
	}
	return SummaryResult{Text: text, Usage: u.usage, Provider: "openai", ModelID: "openai/sum", Pricing: PricingPer1M{Input: 1000}}, nil
}

func TestCheckpointSummarizeRecordsLedgerUsage(t *testing.T) {
	_, store, eng, conv, cp := setupRewindScenario(t)
	u := &usageSummarizer{usage: vault.Usage{InputTokens: 1000, OutputTokens: 10}}
	u.fakeSummarizer = fakeSummarizer{text: "usage summary"}
	if _, err := eng.Rewind(context.Background(), cp.ID, RewindSummarizeTail, u); err != nil {
		t.Fatal(err)
	}
	entries, err := store.ListLedgerEntries(conv.ID)
	if err != nil || len(entries) != 1 || entries[0].Provider != "openai" || entries[0].Model != "openai/sum" ||
		entries[0].InputTokens != 1000 || entries[0].OutputTokens != 10 || entries[0].CostUSD != 1 {
		t.Fatalf("checkpoint summary ledger = %+v err=%v", entries, err)
	}
}
