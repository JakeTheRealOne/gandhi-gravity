package checkpointscmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

func runCheckpoints(t *testing.T, cwd string, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := Run(args, cwd, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestHelpAndArgErrors(t *testing.T) {
	isolateHome(t)
	ws := t.TempDir()
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"no args", nil, 2},
		{"help sub", []string{"help"}, 0},
		{"-h", []string{"-h"}, 0},
		{"--help", []string{"--help"}, 0},
		{"sub -h", []string{"list", "-h"}, 0},
		{"unknown", []string{"nope"}, 2},
		{"list extra", []string{"list", "extra"}, 2},
		{"list bad flag", []string{"list", "--bogus"}, 2},
		{"diff missing id", []string{"diff"}, 2},
		{"diff extra", []string{"diff", "a", "b"}, 2},
		{"restore missing id", []string{"restore"}, 2},
		{"restore extra", []string{"restore", "a", "b"}, 2},
		{"restore both modes", []string{"restore", "a", "--code-only", "--chat-only"}, 2},
		{"restore bad flag", []string{"restore", "a", "--bogus"}, 2},
		{"gc extra", []string{"gc", "extra"}, 2},
		{"gc bad flag", []string{"gc", "--bogus"}, 2},
	}
	for _, tc := range cases {
		code, _, _ := runCheckpoints(t, ws, tc.args...)
		if code != tc.want {
			t.Errorf("%s: exit = %d, want %d", tc.name, code, tc.want)
		}
	}
	code, out, _ := runCheckpoints(t, ws, "--help")
	if code != 0 || !strings.Contains(out, "Usage: gg checkpoints") {
		t.Fatalf("help output: exit=%d out=%q", code, out)
	}
}

func TestCheckpointsFlow(t *testing.T) {
	ctx := context.Background()
	isolateHome(t)
	ws := t.TempDir()
	writeFile(t, ws, "a.txt", "original")

	code, out, errOut := runCheckpoints(t, ws, "list")
	if code != 0 || !strings.Contains(out, "No checkpoints.") {
		t.Fatalf("empty list exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCheckpoints(t, ws, "list", "--json")
	if code != 0 || strings.TrimSpace(out) != "[]" {
		t.Fatalf("empty list json exit=%d out=%q err=%q", code, out, errOut)
	}

	// Seed a conversation, transcript, checkpoint, and a later transcript entry.
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := store.CreateConversation(daemon.CreateConversationInput{Title: "Checkpointed"})
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	for _, text := range []string{"u1", "a1"} {
		if _, err := store.AppendTranscript(conv.ID, "user", text); err != nil {
			store.Close()
			t.Fatal(err)
		}
	}
	eng, err := daemon.NewCheckpointEngine(daemon.CheckpointEngineOptions{Store: store, Workspace: ws})
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	cp, err := eng.CreateCheckpoint(ctx, daemon.CreateCheckpointInput{ConversationID: conv.ID, TurnIndex: 1})
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	projectID := eng.ProjectID()
	if _, err := store.AppendTranscript(conv.ID, "user", "u2"); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// list
	code, out, errOut = runCheckpoints(t, ws, "list")
	if code != 0 || !strings.Contains(out, cp.ID) || !strings.Contains(out, "turn=1") ||
		!strings.Contains(out, "message=2") || !strings.Contains(out, conv.ID) ||
		!strings.Contains(out, cp.TreeSHA[:7]) {
		t.Fatalf("list exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCheckpoints(t, ws, "list", "--json")
	if code != 0 {
		t.Fatalf("list json exit=%d err=%q", code, errOut)
	}
	var list []daemon.Checkpoint
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 1 || list[0].ID != cp.ID {
		t.Fatalf("list json = %q err=%v", out, err)
	}
	code, out, _ = runCheckpoints(t, ws, "list", "--conversation", conv.ID, "--project", projectID)
	if code != 0 || !strings.Contains(out, cp.ID) {
		t.Fatalf("filtered list exit=%d out=%q", code, out)
	}
	code, out, _ = runCheckpoints(t, ws, "list", "--project", "project-other")
	if code != 0 || !strings.Contains(out, "No checkpoints.") {
		t.Fatalf("other project list exit=%d out=%q", code, out)
	}

	// diff
	writeFile(t, ws, "a.txt", "mutated")
	code, out, errOut = runCheckpoints(t, ws, "diff", cp.ID)
	if code != 0 || !strings.Contains(out, "a.txt") || !strings.Contains(out, "mutated") || !strings.Contains(out, "original") {
		t.Fatalf("diff exit=%d out=%q err=%q", code, out, errOut)
	}

	// restore code-only
	code, out, errOut = runCheckpoints(t, ws, "restore", cp.ID, "--code-only")
	if code != 0 || !strings.Contains(out, "mode=code_only") || !strings.Contains(out, "codeChangedFiles=1") {
		t.Fatalf("restore code-only exit=%d out=%q err=%q", code, out, errOut)
	}
	if got := readFile(t, ws, "a.txt"); got != "original" {
		t.Fatalf("a.txt = %q, want original", got)
	}
	code, out, _ = runCheckpoints(t, ws, "diff", cp.ID)
	if code != 0 || !strings.Contains(out, "(no changes)") {
		t.Fatalf("diff after restore exit=%d out=%q", code, out)
	}
	// code-only left transcript at 3 entries.
	code, out, _ = runCheckpoints(t, ws, "list", "--json")
	if code != 0 {
		t.Fatalf("list json exit=%d", code)
	}
	checkTranscriptLen(t, conv.ID, 3)

	// restore chat-only with --json
	writeFile(t, ws, "a.txt", "mutated again")
	code, out, errOut = runCheckpoints(t, ws, "restore", cp.ID, "--chat-only", "--json")
	if code != 0 {
		t.Fatalf("restore chat-only exit=%d out=%q err=%q", code, out, errOut)
	}
	var res daemon.RewindResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("restore json = %q err=%v", out, err)
	}
	if res.Mode != daemon.RewindChatOnly || res.TranscriptRemoved != 1 || res.CodeChangedFiles != 0 || res.Checkpoint.ID != cp.ID {
		t.Fatalf("restore json result = %+v", res)
	}
	if got := readFile(t, ws, "a.txt"); got != "mutated again" {
		t.Fatalf("chat-only changed a.txt to %q", got)
	}
	checkTranscriptLen(t, conv.ID, 2)

	// restore default mode (code and chat)
	store, err = daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendTranscript(conv.ID, "user", "u3"); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()
	code, out, errOut = runCheckpoints(t, ws, "restore", cp.ID)
	if code != 0 || !strings.Contains(out, "mode=code_and_chat") || !strings.Contains(out, "transcriptRemoved=1") {
		t.Fatalf("restore default exit=%d out=%q err=%q", code, out, errOut)
	}
	if got := readFile(t, ws, "a.txt"); got != "original" {
		t.Fatalf("default restore a.txt = %q, want original", got)
	}
	checkTranscriptLen(t, conv.ID, 2)

	// gc
	code, out, errOut = runCheckpoints(t, ws, "gc")
	if code != 0 || !strings.Contains(out, "Pruned 0 checkpoint") {
		t.Fatalf("gc exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCheckpoints(t, ws, "gc", "--json")
	if code != 0 {
		t.Fatalf("gc json exit=%d err=%q", code, errOut)
	}
	var gcRes struct {
		Pruned int `json:"pruned"`
	}
	if err := json.Unmarshal([]byte(out), &gcRes); err != nil || gcRes.Pruned != 0 {
		t.Fatalf("gc json = %q err=%v", out, err)
	}

	// Missing checkpoint id is a runtime error (exit 1).
	code, _, errOut = runCheckpoints(t, ws, "diff", "00000000-0000-0000-0000-000000000000")
	if code != 1 || errOut == "" {
		t.Fatalf("diff missing exit=%d err=%q", code, errOut)
	}
}

func checkTranscriptLen(t *testing.T, convID string, want int) {
	t.Helper()
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries, err := store.ReadTranscript(convID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != want {
		t.Fatalf("transcript length = %d, want %d", len(entries), want)
	}
}
