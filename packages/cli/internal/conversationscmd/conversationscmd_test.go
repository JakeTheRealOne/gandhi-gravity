package conversationscmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const (
	testSecret  = "sk-conversations-secret-123456"
	summaryText = "SUMMARY: compacted transcript"
	testModelID = "openai/test-model"
)

func setupHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GG_OFFLINE", "")
}

func runCmd(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := Run(args, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func withStore(t *testing.T, fn func(*daemon.Store)) {
	t.Helper()
	s, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fn(s)
}

func mustConversation(t *testing.T, s *daemon.Store, in daemon.CreateConversationInput, archived bool) daemon.Conversation {
	t.Helper()
	c, err := s.CreateConversation(in)
	if err != nil {
		t.Fatal(err)
	}
	if archived {
		arch := true
		c, err = s.UpdateConversation(c.ID, daemon.UpdateAnnotations{Archived: &arch})
		if err != nil {
			t.Fatal(err)
		}
	}
	return c
}

type listItem struct {
	ID        string   `json:"id"`
	ProjectID string   `json:"projectId"`
	Title     string   `json:"title"`
	Model     string   `json:"model"`
	UpdatedAt string   `json:"updatedAt"`
	Archived  bool     `json:"archived"`
	Tags      []string `json:"tags"`
}

func decodeList(t *testing.T, raw string) []listItem {
	t.Helper()
	var items []listItem
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatalf("decode list json: %v: %s", err, raw)
	}
	return items
}

func TestListFilteringAndOutput(t *testing.T) {
	setupHome(t)
	var proj daemon.Project
	var alpha, beta, gamma daemon.Conversation
	withStore(t, func(s *daemon.Store) {
		var err error
		proj, err = s.CreateProject(daemon.CreateProjectInput{Name: "Proj"})
		if err != nil {
			t.Fatal(err)
		}
		alpha = mustConversation(t, s, daemon.CreateConversationInput{
			ProjectID: proj.ID, Title: "Alpha", Model: testModelID,
			Tags: []string{"x", "y"}, Prompt: []string{"hello"},
		}, false)
		beta = mustConversation(t, s, daemon.CreateConversationInput{
			Title: "Beta", Model: "auto",
		}, false)
		gamma = mustConversation(t, s, daemon.CreateConversationInput{
			ProjectID: proj.ID, Title: "Gamma", Model: testModelID,
		}, true)
	})

	// Default excludes archived.
	code, out, errOut := runCmd(t, "list", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("list exit=%d stderr=%q", code, errOut)
	}
	items := decodeList(t, out)
	if len(items) != 2 {
		t.Fatalf("default list = %+v", items)
	}
	for _, it := range items {
		if it.ID == gamma.ID {
			t.Fatal("archived conversation listed by default")
		}
		if it.UpdatedAt == "" {
			t.Fatal("missing updatedAt")
		}
		if _, err := time.Parse(time.RFC3339, it.UpdatedAt); err != nil {
			t.Fatalf("updatedAt not RFC3339: %q", it.UpdatedAt)
		}
	}
	var sawAlpha bool
	for _, it := range items {
		if it.ID == alpha.ID {
			sawAlpha = true
			if it.Title != "Alpha" || it.Model != testModelID || it.ProjectID != proj.ID ||
				len(it.Tags) != 2 || it.Tags[0] != "x" || it.Tags[1] != "y" {
				t.Fatalf("alpha json = %+v", it)
			}
		}
	}
	if !sawAlpha {
		t.Fatalf("alpha missing from list: %+v", items)
	}
	foundBeta := false
	for _, it := range items {
		if it.ID == beta.ID {
			foundBeta = true
			if it.ProjectID != "" || len(it.Tags) != 0 {
				t.Fatalf("beta json = %+v", it)
			}
		}
	}
	if !foundBeta {
		t.Fatal("beta missing from list")
	}

	// Project filter excludes other projects and archived unless --all.
	code, out, errOut = runCmd(t, "list", "--project", proj.ID, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("list project exit=%d stderr=%q", code, errOut)
	}
	items = decodeList(t, out)
	if len(items) != 1 || items[0].ID != alpha.ID {
		t.Fatalf("project list = %+v", items)
	}

	code, out, errOut = runCmd(t, "list", "--project", proj.ID, "--all", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("list project all exit=%d stderr=%q", code, errOut)
	}
	items = decodeList(t, out)
	if len(items) != 2 {
		t.Fatalf("project --all list = %+v", items)
	}
	archivedFound := false
	for _, it := range items {
		if it.ID == gamma.ID {
			archivedFound = it.Archived
		}
	}
	if !archivedFound {
		t.Fatalf("archived conversation missing or not marked: %+v", items)
	}

	// Limit.
	code, out, errOut = runCmd(t, "list", "--limit", "1", "--json")
	if code != 0 || errOut != "" || len(decodeList(t, out)) != 1 {
		t.Fatalf("limit 1 exit=%d stderr=%q out=%s", code, errOut, out)
	}

	// Text table has all columns and archived marker.
	code, out, errOut = runCmd(t, "list", "--project", proj.ID, "--all")
	if code != 0 || errOut != "" {
		t.Fatalf("list text exit=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"ID", "TITLE", "MODEL", "UPDATED", "ARCHIVED", "TAGS", alpha.ID, "Alpha", testModelID, "x,y", gamma.ID, "archived"} {
		if !strings.Contains(out, want) {
			t.Fatalf("text output missing %q: %q", want, out)
		}
	}
}

func TestListPagination(t *testing.T) {
	setupHome(t)
	const total = 105
	withStore(t, func(s *daemon.Store) {
		for i := 0; i < total; i++ {
			mustConversation(t, s, daemon.CreateConversationInput{
				Title: fmt.Sprintf("Conv %03d", i),
			}, false)
		}
	})
	code, out, errOut := runCmd(t, "list", "--limit", fmt.Sprint(total), "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("list all exit=%d stderr=%q", code, errOut)
	}
	items := decodeList(t, out)
	if len(items) != total {
		t.Fatalf("paged list len=%d want %d", len(items), total)
	}
	seen := make(map[string]bool, total)
	for _, it := range items {
		if seen[it.ID] {
			t.Fatalf("duplicate id across pages: %s", it.ID)
		}
		seen[it.ID] = true
	}
	code, out, errOut = runCmd(t, "list", "--json")
	if code != 0 || errOut != "" || len(decodeList(t, out)) != 20 {
		t.Fatalf("default limit exit=%d stderr=%q out=%s", code, errOut, out)
	}
}

func TestCleanArchivedOnly(t *testing.T) {
	setupHome(t)
	var active, arch1, arch2 daemon.Conversation
	withStore(t, func(s *daemon.Store) {
		active = mustConversation(t, s, daemon.CreateConversationInput{Title: "Active"}, false)
		arch1 = mustConversation(t, s, daemon.CreateConversationInput{Title: "Archived 1"}, true)
		arch2 = mustConversation(t, s, daemon.CreateConversationInput{Title: "Archived 2"}, true)
	})

	// Dry run reports the archived ids without deleting.
	code, out, errOut := runCmd(t, "clean", "--dry-run")
	if code != 0 || errOut != "" {
		t.Fatalf("clean dry-run exit=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"would delete: " + arch1.ID, "would delete: " + arch2.ID, "would delete 2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("dry-run output missing %q: %q", want, out)
		}
	}
	withStore(t, func(s *daemon.Store) {
		got, err := s.GetConversation(arch1.ID)
		if err != nil || got.Archived != true {
			t.Fatalf("dry-run deleted/updated archived conversation: %+v err=%v", got, err)
		}
	})

	code, out, errOut = runCmd(t, "clean", "--dry-run", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("clean dry-run json exit=%d stderr=%q", code, errOut)
	}
	var dry struct {
		DryRun  bool     `json:"dryRun"`
		Deleted []string `json:"deleted"`
	}
	if err := json.Unmarshal([]byte(out), &dry); err != nil {
		t.Fatalf("dry json: %v: %s", err, out)
	}
	if !dry.DryRun || len(dry.Deleted) != 2 {
		t.Fatalf("dry json = %+v", dry)
	}

	// Actual clean deletes only archived.
	code, out, errOut = runCmd(t, "clean", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("clean exit=%d stderr=%q", code, errOut)
	}
	var res struct {
		DryRun  bool     `json:"dryRun"`
		Deleted []string `json:"deleted"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("clean json: %v: %s", err, out)
	}
	if res.DryRun || len(res.Deleted) != 2 {
		t.Fatalf("clean json = %+v", res)
	}
	got := map[string]bool{}
	for _, id := range res.Deleted {
		got[id] = true
	}
	if !got[arch1.ID] || !got[arch2.ID] {
		t.Fatalf("deleted ids = %v", res.Deleted)
	}
	withStore(t, func(s *daemon.Store) {
		if _, err := s.GetConversation(active.ID); err != nil {
			t.Fatalf("active conversation deleted: %v", err)
		}
		for _, id := range []string{arch1.ID, arch2.ID} {
			if _, err := s.GetConversation(id); err == nil {
				t.Fatalf("archived conversation %s still present", id)
			}
		}
		if _, err := s.GetProject(active.ProjectID); err != nil && active.ProjectID != "" {
			t.Fatalf("project affected: %v", err)
		}
	})

	// Nothing left to clean.
	code, out, errOut = runCmd(t, "clean", "--json")
	if code != 0 || errOut != "" || !strings.Contains(out, `"deleted": []`) {
		t.Fatalf("empty clean exit=%d stderr=%q out=%s", code, errOut, out)
	}
}

type compactEnv struct {
	server *httptest.Server
	mu     sync.Mutex
	msgs   []string
}

func setupCompactEnv(t *testing.T) *compactEnv {
	t.Helper()
	setupHome(t)
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte("conversations-test-passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(passFile, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GG_VAULT_PASSPHRASE_FILE", passFile)

	env := &compactEnv{}
	env.server = httptest.NewServer(http.HandlerFunc(env.handle))
	t.Cleanup(env.server.Close)

	v, err := vault.New(vault.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(nil); err != nil {
		t.Fatal(err)
	}
	key, err := v.AddKey(vault.AddKeyInput{Provider: "openai", Secret: testSecret, BaseURL: env.server.URL})
	if err != nil {
		t.Fatal(err)
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Upsert(daemon.ModelProfile{
		ID:              testModelID,
		Label:           "Test Model",
		ProviderAdapter: "openai",
		VaultKeyID:      key.KeyID,
		ModelSlug:       "test-model",
	}); err != nil {
		t.Fatal(err)
	}
	return env
}

func (e *compactEnv) handle(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+testSecret {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	for _, m := range body.Messages {
		if m.Role == "user" {
			e.mu.Lock()
			e.msgs = append(e.msgs, m.Content)
			e.mu.Unlock()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"`+summaryText+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
}

func TestCompactReplacesTranscript(t *testing.T) {
	env := setupCompactEnv(t)
	var convID, autoID string
	withStore(t, func(s *daemon.Store) {
		c := mustConversation(t, s, daemon.CreateConversationInput{
			Title: "Compact me", Model: testModelID, Prompt: []string{"first user prompt"},
		}, false)
		convID = c.ID
		if _, err := s.AppendTranscript(convID, "assistant", "assistant reply"); err != nil {
			t.Fatal(err)
		}
		reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.UpdateAutoRouter(daemon.AutoRouterConfig{
			Enabled: true, Slots: map[string]string{"fast": testModelID},
		}); err != nil {
			t.Fatal(err)
		}
		ac := mustConversation(t, s, daemon.CreateConversationInput{
			Title: "Auto selector", Prompt: []string{"auto prompt"},
		}, false)
		autoID = ac.ID
	})

	code, out, errOut := runCmd(t, "compact", convID, "--model", testModelID, "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("compact exit=%d stderr=%q", code, errOut)
	}
	var entry daemon.TranscriptEntry
	if err := json.Unmarshal([]byte(out), &entry); err != nil {
		t.Fatalf("compact json: %v: %s", err, out)
	}
	if entry.Index != 0 || entry.Role != "summary" || entry.Text != summaryText ||
		entry.SummaryRange == nil || entry.SummaryRange.FromIndex != 0 || entry.SummaryRange.ToIndex != 1 ||
		entry.CreatedAt == "" {
		t.Fatalf("summary entry = %+v", entry)
	}
	withStore(t, func(s *daemon.Store) {
		entries, err := s.ReadTranscript(convID)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Role != "summary" || entries[0].Text != summaryText ||
			entries[0].SummaryRange == nil || entries[0].SummaryRange.FromIndex != 0 || entries[0].SummaryRange.ToIndex != 1 {
			t.Fatalf("stored transcript = %+v", entries)
		}
		conv, err := s.GetConversation(convID)
		if err != nil {
			t.Fatal(err)
		}
		if conv.Summary != summaryText {
			t.Fatalf("state.summary = %q", conv.Summary)
		}
		ledger, err := s.ListLedgerEntries(convID)
		if err != nil {
			t.Fatal(err)
		}
		if len(ledger) != 1 || ledger[0].InputTokens != 10 || ledger[0].OutputTokens != 5 || ledger[0].Model != testModelID {
			t.Fatalf("summary ledger = %+v", ledger)
		}
	})
	env.mu.Lock()
	msgs := append([]string(nil), env.msgs...)
	env.mu.Unlock()
	if len(msgs) == 0 || !strings.Contains(msgs[0], "first user prompt") || !strings.Contains(msgs[0], "assistant reply") {
		t.Fatalf("summarizer prompt = %q", msgs)
	}

	// Without --model, the autoRouter fast slot is used; text output.
	code, out, errOut = runCmd(t, "compact", autoID)
	if code != 0 || errOut != "" || out != summaryText+"\n" {
		t.Fatalf("auto compact exit=%d stderr=%q out=%q", code, errOut, out)
	}
	if strings.Contains(out+errOut, testSecret) {
		t.Fatal("secret leaked")
	}

	// Empty transcript and unknown conversation are runtime errors.
	var emptyID string
	withStore(t, func(s *daemon.Store) {
		emptyID = mustConversation(t, s, daemon.CreateConversationInput{Title: "Empty"}, false).ID
	})
	code, _, errOut = runCmd(t, "compact", emptyID, "--model", testModelID)
	if code != 1 || !strings.Contains(errOut, "no transcript") {
		t.Fatalf("empty transcript exit=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runCmd(t, "compact", "00000000-0000-0000-0000-000000000000", "--model", testModelID)
	if code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("unknown conversation exit=%d stderr=%q", code, errOut)
	}
}

func TestCompactRequiresModel(t *testing.T) {
	setupCompactEnv(t)
	var convID string
	withStore(t, func(s *daemon.Store) {
		convID = mustConversation(t, s, daemon.CreateConversationInput{
			Title: "No model", Prompt: []string{"hello"},
		}, false).ID
		reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.UpdateAutoRouter(daemon.AutoRouterConfig{Enabled: true, Slots: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
	})
	code, _, errOut := runCmd(t, "compact", convID)
	if code != 1 || !strings.Contains(errOut, "--model") {
		t.Fatalf("no model exit=%d stderr=%q", code, errOut)
	}
}

func TestUsageAndArgErrors(t *testing.T) {
	setupHome(t)
	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"no args", nil, 2, "Usage: gg conversations"},
		{"unknown subcommand", []string{"bogus"}, 2, "unknown subcommand"},
		{"list extra arg", []string{"list", "extra"}, 2, "unexpected argument"},
		{"list zero limit", []string{"list", "--limit", "0"}, 2, "--limit must be > 0"},
		{"list negative limit", []string{"list", "--limit", "-3"}, 2, "--limit must be > 0"},
		{"list bad flag", []string{"list", "--nope"}, 2, "flag provided but not defined"},
		{"clean extra arg", []string{"clean", "extra"}, 2, "unexpected argument"},
		{"compact missing id", []string{"compact"}, 2, "exactly one conversation id"},
		{"compact extra args", []string{"compact", "a", "b"}, 2, "exactly one conversation id"},
	}
	for _, tc := range cases {
		code, _, errOut := runCmd(t, tc.args...)
		if code != tc.code || !strings.Contains(errOut, tc.want) {
			t.Errorf("%s: exit=%d stderr=%q (want exit %d, %q)", tc.name, code, errOut, tc.code, tc.want)
		}
	}
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}, {"list", "--help"}, {"compact", "--help"}} {
		code, out, errOut := runCmd(t, args...)
		if code != 0 {
			t.Errorf("help %v: exit=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
		if !strings.Contains(out+errOut, "Usage: gg conversations") {
			t.Errorf("help %v missing usage: out=%q err=%q", args, out, errOut)
		}
	}
}
