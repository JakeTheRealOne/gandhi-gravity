package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestChangedLineHunks(t *testing.T) {
	old := "a\nb\nc\n"
	newContent := "a\nB\nc\nd\ne\n"
	hunks := changedLineHunks(old, newContent)
	if len(hunks) != 2 {
		t.Fatalf("hunks = %+v", hunks)
	}
	if hunks[0].StartLine != 2 || hunks[0].EndLine != 2 || len(hunks[0].Hashes) != 1 {
		t.Fatalf("hunk0 = %+v", hunks[0])
	}
	if hunks[1].StartLine != 4 || hunks[1].EndLine != 5 || len(hunks[1].Hashes) != 2 {
		t.Fatalf("hunk1 = %+v", hunks[1])
	}
	if got := changedLineHunks("same\n", "same\n"); got != nil {
		t.Fatalf("no change hunks = %+v", got)
	}
	if got := changedLineHunks("a\nb\n", "a\n"); got != nil {
		t.Fatalf("deletion-only hunks = %+v", got)
	}
	created := changedLineHunks("", "x\ny\n")
	if len(created) != 1 || created[0].StartLine != 1 || created[0].EndLine != 2 {
		t.Fatalf("new file hunks = %+v", created)
	}
	if NormalizedLineHash("  a   b ") != NormalizedLineHash("a b") {
		t.Fatal("normalization mismatch")
	}
}

func TestProvenanceStoreLifecycleAndLocate(t *testing.T) {
	p, err := OpenProvenance(ProvenanceOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.RecordHunk(BlameRecordInput{
		RepoRoot: t.TempDir(), FilePath: "../evil.txt", LineStart: 1, LineEnd: 1,
		NormalizedLineHashes: []string{NormalizedLineHash("x")}, ConversationID: "c",
	}); err == nil {
		t.Fatal("expected path rejection")
	}
	ws := t.TempDir()
	rec, err := p.RecordHunk(BlameRecordInput{
		RepoRoot: ws, FilePath: "notes.txt", LineStart: 2, LineEnd: 3,
		NormalizedLineHashes: []string{NormalizedLineHash("two"), NormalizedLineHash("three")},
		ConversationID:       "conv-1", TurnIndex: 1, ProviderID: "openai", ModelID: "openai/test-model",
		Effort: "high", RoutedViaAuto: true, UserPromptExcerpt: "make notes", ReasoningDigest: "because",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.HunkID == "" || rec.CreatedAt.IsZero() || rec.FilePath != "notes.txt" {
		t.Fatalf("record = %+v", rec)
	}
	list, err := p.ListHunks(BlameFilter{RepoRoot: ws, FilePath: "notes.txt"})
	if err != nil || len(list) != 1 || list[0].HunkID != rec.HunkID || !list[0].RoutedViaAuto || len(list[0].NormalizedLineHashes) != 2 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if other, _ := p.ListHunks(BlameFilter{RepoRoot: ws, FilePath: "other.txt"}); len(other) != 0 {
		t.Fatalf("filter leaked: %+v", other)
	}
	// Shifted lines (prepended line) still locate the hunk.
	located := LocateProvenance(list, "pre\none\ntwo\nthree\n")
	if len(located) != 1 || located[0].CurrentLineStart != 3 || located[0].CurrentLineEnd != 4 {
		t.Fatalf("located = %+v", located)
	}
	if got := LocateProvenance(list, "one\nchanged\nthree\n"); len(got) != 0 {
		t.Fatalf("edited lines should not match: %+v", got)
	}
	// Validation bounds.
	if _, err := p.RecordHunk(BlameRecordInput{RepoRoot: ws, FilePath: "a.txt", LineStart: 1, LineEnd: 2,
		NormalizedLineHashes: []string{NormalizedLineHash("x")}, ConversationID: "c"}); err == nil {
		t.Fatal("expected hash count mismatch")
	}
	if _, err := p.RecordHunk(BlameRecordInput{RepoRoot: ws, FilePath: "a.txt", LineStart: 1, LineEnd: 1,
		NormalizedLineHashes: []string{NormalizedLineHash("x")}, ConversationID: "c",
		UserPromptExcerpt: strings.Repeat("x", 281)}); err == nil {
		t.Fatal("expected excerpt bound")
	}
}

func TestAgentRecordsWriteAndEditProvenance(t *testing.T) {
	ws := t.TempDir()
	prov, err := OpenProvenance(ProvenanceOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Close()
	writeArgs, _ := json.Marshal(map[string]any{"path": "notes.txt", "content": "line1\nline2\n"})
	editArgs, _ := json.Marshal(map[string]any{"path": "notes.txt", "edits": []map[string]string{{"oldText": "line2", "newText": "line2edited"}}})
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: "", Provider: "openai", Reasoning: "write because asked", ToolCalls: []vault.ToolCall{{ID: "c1", Name: "write_file", Arguments: writeArgs}}},
		{Text: "created", Provider: "openai"},
		{Text: "", Provider: "openai", Reasoning: "edit because fix", ToolCalls: []vault.ToolCall{{ID: "c2", Name: "edit_file", Arguments: editArgs}}},
		{Text: "edited", Provider: "openai"},
	}}
	// Build executor with provenance and an approving approver.
	eng, _ := newTestPermissionEngine(t, ws)
	approveAll := func(context.Context, PermissionRequest, Decision) (bool, error) { return true, nil }
	ex, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Shell: "auto", Approver: approveAll, Provenance: prov})
	if err != nil {
		t.Fatal(err)
	}
	agent, store, reg, _ := newTestAgent(t, AgentOptions{Chat: fake, Tools: ex})
	p := testAgentProfile("openai/test-model", "openai")
	p.ModelSlug = "test-model"
	p.Thinking = ThinkingConfig{Mode: "effort_level", DefaultEffort: "high", SupportedEfforts: []string{"low", "high"}}
	if _, err := reg.Upsert(p); err != nil {
		t.Fatal(err)
	}
	res1, err := agent.RunTurn(context.Background(), TurnInput{Prompt: "create notes file", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("turn1: %v", err)
	}
	_, err = agent.RunTurn(context.Background(), TurnInput{ConversationID: res1.ConversationID, Prompt: "fix line2", Model: "openai/test-model"})
	if err != nil {
		t.Fatalf("turn2: %v", err)
	}
	root, rel, _, err := CanonicalBlamePath(ws, "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	list, err := prov.ListHunks(BlameFilter{RepoRoot: root, FilePath: rel})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("records = %+v", list)
	}
	if list[0].ConversationID != res1.ConversationID || list[0].TurnIndex != 0 || list[0].ModelID != "openai/test-model" ||
		list[0].ProviderID != "openai" || list[0].Effort != "high" || list[0].RoutedViaAuto ||
		list[0].UserPromptExcerpt != "create notes file" || list[0].ReasoningDigest != "write because asked" ||
		list[0].LineStart != 1 || list[0].LineEnd != 2 {
		t.Fatalf("write record = %+v", list[0])
	}
	if list[1].TurnIndex != 1 || list[1].LineStart != 2 || list[1].LineEnd != 2 || list[1].ReasoningDigest != "edit because fix" ||
		len(list[1].NormalizedLineHashes) != 1 || list[1].NormalizedLineHashes[0] != NormalizedLineHash("line2edited") {
		t.Fatalf("edit record = %+v", list[1])
	}
	if conv, _ := store.GetConversation(res1.ConversationID); conv.Summary != "" {
		t.Fatal("unexpected state mutation")
	}

	// Denied write records nothing.
	denyEx, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Shell: "auto", Provenance: prov})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithBlameContext(context.Background(), BlameContext{ConversationID: "conv-x", UserPromptExcerpt: "deny"})
	denyArgs, _ := json.Marshal(map[string]any{"path": "denied.txt", "content": "secret"})
	if res := denyEx.Execute(ctx, ToolCall{ID: "d", Name: "write_file", Arguments: denyArgs}); !res.Denied {
		t.Fatalf("expected denial: %+v", res)
	}
	if all, _ := prov.ListHunks(BlameFilter{ConversationID: "conv-x"}); len(all) != 0 {
		t.Fatalf("denied write recorded provenance: %+v", all)
	}
	// Allowed direct write via context captures record with conversation id.
	allowArgs, _ := json.Marshal(map[string]any{"path": "direct.txt", "content": "hello\n"})
	if res := ex.Execute(ctx, ToolCall{ID: "a", Name: "write_file", Arguments: allowArgs}); res.IsError {
		t.Fatalf("direct write: %+v", res)
	}
	if all, _ := prov.ListHunks(BlameFilter{ConversationID: "conv-x"}); len(all) != 1 || all[0].FilePath != "direct.txt" {
		t.Fatalf("direct write provenance = %+v", all)
	}
	if _, err := os.Stat(filepath.Join(ws, "denied.txt")); !os.IsNotExist(err) {
		t.Fatal("denied write created file")
	}
}

func TestRunCommandShellPatchProvenance(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "old.txt"), []byte("keep\nold\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prov, err := OpenProvenance(ProvenanceOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Close()
	eng, _ := newTestPermissionEngine(t, ws)
	approveAll := func(context.Context, PermissionRequest, Decision) (bool, error) { return true, nil }
	shellName := "sh"
	if runtime.GOOS == "windows" {
		shellName = "cmd"
	}
	ex, err := NewToolExecutor(ToolExecutorOptions{
		Workspace: ws, Permissions: eng, Shell: shellName, Approver: approveAll, Provenance: prov,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithBlameContext(context.Background(), BlameContext{
		ConversationID: "shellconv", TurnIndex: 2, ProviderID: "openai", ModelID: "openai/test-model",
		UserPromptExcerpt: "patch files", ReasoningDigest: "shell edit",
	})
	run := func(cmd string) {
		args, _ := json.Marshal(map[string]any{"command": cmd})
		if res := ex.Execute(ctx, ToolCall{ID: "1", Name: "run_command", Arguments: args}); res.IsError {
			t.Fatalf("run_command %q failed: %s", cmd, res.Output)
		}
	}
	run("echo changed > old.txt")
	run("echo fresh > new.txt")
	list, err := prov.ListHunks(BlameFilter{ConversationID: "shellconv"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("shell provenance records = %+v", list)
	}
	byFile := map[string]BlameRecord{}
	for _, r := range list {
		byFile[r.FilePath] = r
	}
	oldRec, ok := byFile["old.txt"]
	if !ok || oldRec.LineStart != 1 || oldRec.LineEnd != 1 || oldRec.NormalizedLineHashes[0] != NormalizedLineHash("changed") ||
		oldRec.UserPromptExcerpt != "patch files" || oldRec.TurnIndex != 2 {
		t.Fatalf("old.txt record = %+v", oldRec)
	}
	newRec, ok := byFile["new.txt"]
	if !ok || newRec.LineStart != 1 || newRec.LineEnd != 1 || newRec.NormalizedLineHashes[0] != NormalizedLineHash("fresh") {
		t.Fatalf("new.txt record = %+v", newRec)
	}
	// Denied command captures nothing.
	denyEx, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Shell: shellName, Provenance: prov})
	if err != nil {
		t.Fatal(err)
	}
	denyCtx := WithBlameContext(context.Background(), BlameContext{ConversationID: "deniedshell"})
	args, _ := json.Marshal(map[string]any{"command": "echo nope > denied.txt"})
	if res := denyEx.Execute(denyCtx, ToolCall{ID: "2", Name: "run_command", Arguments: args}); !res.Denied {
		t.Fatalf("expected denial: %+v", res)
	}
	if got, _ := prov.ListHunks(BlameFilter{ConversationID: "deniedshell"}); len(got) != 0 {
		t.Fatalf("denied command recorded provenance: %+v", got)
	}
}
