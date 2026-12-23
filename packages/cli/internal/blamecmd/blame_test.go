package blamecmd

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

func setupBlame(t *testing.T) (ws string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ws = t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("pre\none\ntwo\nthree\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prov, err := daemon.OpenProvenance(daemon.ProvenanceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Close()
	if _, err := prov.RecordHunk(daemon.BlameRecordInput{
		RepoRoot: ws, FilePath: "notes.txt", LineStart: 2, LineEnd: 3,
		NormalizedLineHashes: []string{daemon.NormalizedLineHash("two"), daemon.NormalizedLineHash("three")},
		ConversationID:       "conv-123", TurnIndex: 4, ProviderID: "openai-compatible", ModelID: "openai-compatible/deepseek",
		Effort: "high", RoutedViaAuto: true, UserPromptExcerpt: "write two and three", ReasoningDigest: "needed lines",
	}); err != nil {
		t.Fatal(err)
	}
	return ws
}

func run(t *testing.T, ws string, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := Run(args, ws, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestBlameTextJSONAndLineFilter(t *testing.T) {
	ws := setupBlame(t)
	// Lines shifted by one (prepended "pre"), so hunk is now 3-4.
	code, out, errOut := run(t, ws, "notes.txt")
	if code != 0 || errOut != "" {
		t.Fatalf("text exit=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"notes.txt:3-4", "model=openai-compatible/deepseek", "turn=4", "effort=high", "auto=true", "prompt: write two and three", "reasoning: needed lines", "conv-123"} {
		if !strings.Contains(out, want) {
			t.Fatalf("text output missing %q:\n%s", want, out)
		}
	}
	code, out, errOut = run(t, ws, "notes.txt", "--lines", "3-3", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("json exit=%d stderr=%q", code, errOut)
	}
	var located []daemon.LocatedHunk
	if err := json.Unmarshal([]byte(out), &located); err != nil {
		t.Fatalf("json: %v: %s", err, out)
	}
	if len(located) != 1 || located[0].CurrentLineStart != 3 || located[0].CurrentLineEnd != 4 ||
		located[0].ConversationID != "conv-123" || located[0].LineStart != 2 {
		t.Fatalf("located = %+v", located)
	}
	// Line filter outside hunk yields empty JSON array / text no-records.
	code, out, _ = run(t, ws, "notes.txt", "--lines", "L1-L1", "--json")
	if code != 0 || strings.TrimSpace(out) != "[]" {
		t.Fatalf("filtered json exit=%d out=%q", code, out)
	}
	code, out, _ = run(t, ws, "notes.txt", "--lines=1-2")
	if code != 0 || !strings.Contains(out, "No Agent Blame records") {
		t.Fatalf("filtered text exit=%d out=%q", code, out)
	}
	// File without provenance records.
	if err := os.WriteFile(filepath.Join(ws, "plain.txt"), []byte("nothing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = run(t, ws, "plain.txt")
	if code != 0 || !strings.Contains(out, "No Agent Blame records for plain.txt") {
		t.Fatalf("plain exit=%d out=%q", code, out)
	}
}

func TestBlameErrors(t *testing.T) {
	ws := setupBlame(t)
	if code, _, _ := run(t, ws); code != 2 {
		t.Fatalf("no args exit=%d", code)
	}
	if code, _, _ := run(t, ws, "a.txt", "b.txt"); code != 2 {
		t.Fatalf("two files exit=%d", code)
	}
	if code, _, errOut := run(t, ws, "notes.txt", "--lines", "bad"); code != 2 || !strings.Contains(errOut, "invalid line range") {
		t.Fatalf("bad range exit=%d stderr=%q", code, errOut)
	}
	if code, _, _ := run(t, ws, "notes.txt", "--nope"); code != 2 {
		t.Fatalf("bad flag exit=%d", code)
	}
	if code, _, _ := run(t, ws, "../outside.txt"); code != 2 {
		t.Fatalf("outside file exit=%d", code)
	}
	if code, _, _ := run(t, ws, "missing.txt"); code != 1 {
		t.Fatalf("missing file exit=%d", code)
	}
	var out bytes.Buffer
	if code := Run([]string{"--help"}, ws, strings.NewReader(""), &out, &out); code != 0 || !strings.Contains(out.String(), "Usage: gg blame") {
		t.Fatalf("help exit=%d out=%q", code, out.String())
	}
}

func TestBlameSyncNotesAndReadFromNotes(t *testing.T) {
	ws := setupBlame(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", ws}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test")
	git("add", "notes.txt")
	git("commit", "-q", "-m", "initial")
	commit := git("rev-parse", "HEAD")

	// Disabled gitNotes refuses sync.
	if code, _, errOut := run(t, ws, "notes.txt", "--sync-notes", commit); code != 2 || !strings.Contains(errOut, "gitNotes=true") {
		t.Fatalf("disabled sync exit=%d stderr=%q", code, errOut)
	}
	settingsDir := filepath.Join(os.Getenv("HOME"), ".gandhi-gravity", "cli")
	if err := os.MkdirAll(settingsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settingsDir, "settings.json"), []byte(`{"agentBlame":{"gitNotes":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, ws, "notes.txt", "--sync-notes", commit)
	if code != 0 || !strings.Contains(out, "Synced 1 provenance record(s)") || errOut != "" {
		t.Fatalf("sync exit=%d out=%q stderr=%q", code, out, errOut)
	}
	if bad := git("status", "--porcelain"); bad != "" {
		t.Fatalf("sync mutated working tree: %q", bad)
	}
	// Fresh HOME (no provenance.sqlite): gg blame reads records from Git Notes.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	code, out, errOut = run(t, ws, "notes.txt")
	if code != 0 || errOut != "" {
		t.Fatalf("notes blame exit=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "notes.txt:3-4") || !strings.Contains(out, "prompt: write two and three") || !strings.Contains(out, "reasoning: needed lines") {
		t.Fatalf("notes blame output = %q", out)
	}
}
