package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type testClock struct {
	mu   sync.Mutex
	t    time.Time
	step time.Duration
}

func newClock() *testClock {
	return &testClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), step: time.Second}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.t
	c.t = c.t.Add(c.step)
	return now
}

func openTestStore(t *testing.T, dir string, clock *testClock) *Store {
	t.Helper()
	s, err := OpenStore(StoreOptions{DataDir: dir, Now: clock.Now})
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestDefaultDataDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s, err := OpenStore(StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	want := filepath.Join(home, ".gandhi-gravity", "data")
	if s.DataDir() != want {
		t.Fatalf("DataDir = %q, want %q", s.DataDir(), want)
	}
	if _, err := os.Stat(filepath.Join(want, "conversations.sqlite")); err != nil {
		t.Fatalf("conversations.sqlite missing: %v", err)
	}
}

func TestProjectAndConversationLifecycle(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := openTestStore(t, dir, clock)

	project, err := s.CreateProject(CreateProjectInput{Name: "Repo", Path: filepath.Join(dir, "repo")})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if _, err := normalizeID(project.ID, "project"); err != nil {
		t.Fatalf("project id: %v", err)
	}
	gotProject, err := s.GetProject(project.ID)
	if err != nil || gotProject.Name != "Repo" {
		t.Fatalf("GetProject = %+v, %v", gotProject, err)
	}
	projects, err := s.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatalf("ListProjects = %+v, %v", projects, err)
	}
	if _, err := s.CreateProject(CreateProjectInput{Name: "  "}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty project name err = %v", err)
	}
	if _, err := s.GetProject("00000000-0000-4000-8000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project err = %v", err)
	}

	conv, err := s.CreateConversation(CreateConversationInput{
		ProjectID:      project.ID,
		Title:          "First Conversation",
		Tags:           []string{"work", "urgent", "work"},
		ContextCeiling: 128000,
		Prompt:         []string{"hello ", "world"},
	})
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	if _, err := normalizeID(conv.ID, "conversation"); err != nil {
		t.Fatalf("conversation id: %v", err)
	}
	if conv.ProjectID != project.ID || conv.Model != "auto" || conv.RunState != "idle" ||
		conv.Title != "First Conversation" || conv.TitleLocked || conv.ContextCeiling != 128000 {
		t.Fatalf("unexpected conversation: %+v", conv)
	}
	if strings.Join(conv.Tags, ",") != "work,urgent" {
		t.Fatalf("tags not normalized: %v", conv.Tags)
	}
	if !conv.UpdateTime.After(conv.CreatedAt) {
		t.Fatalf("transcript prompt did not bump updateTime: created=%v update=%v", conv.CreatedAt, conv.UpdateTime)
	}

	// Brain directory and JSONL transcript exist on disk.
	brainDir := filepath.Join(dir, "brain", conv.ID)
	if _, err := os.Stat(brainDir); err != nil {
		t.Fatalf("brain dir: %v", err)
	}
	transcriptPath := filepath.Join(brainDir, ".system_generated", "logs", "transcript.jsonl")
	raw, err := os.ReadFile(transcriptPath)
	if err != nil {
		t.Fatalf("transcript file: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("transcript lines = %d", len(lines))
	}
	var line TranscriptEntry
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
		t.Fatalf("transcript line not JSON: %v", err)
	}
	if line.Index != 0 || line.Role != "user" || line.Text != "hello world" {
		t.Fatalf("unexpected transcript entry: %+v", line)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(transcriptPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("transcript mode = %04o", info.Mode().Perm())
		}
	}

	// Append transcript and confirm ordering/time updates.
	prevUpdate := conv.UpdateTime
	entry, err := s.AppendTranscript(conv.ID, "assistant", "hi there")
	if err != nil {
		t.Fatalf("AppendTranscript: %v", err)
	}
	if entry.Index != 1 || entry.Role != "assistant" {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	entries, err := s.ReadTranscript(conv.ID)
	if err != nil || len(entries) != 2 || entries[1].Text != "hi there" {
		t.Fatalf("ReadTranscript = %+v, %v", entries, err)
	}
	afterAppend, err := s.GetConversation(conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !afterAppend.UpdateTime.After(prevUpdate) {
		t.Fatalf("updateTime did not bump on transcript append")
	}

	// Annotations updates: manual title edit locks title; explicit false unlocks.
	newTitle := "Renamed"
	upd, err := s.UpdateConversation(conv.ID, UpdateAnnotations{Title: &newTitle})
	if err != nil {
		t.Fatalf("Update title: %v", err)
	}
	if upd.Title != "Renamed" || !upd.TitleLocked {
		t.Fatalf("manual title edit should lock title: %+v", upd)
	}
	unlocked := false
	upd, err = s.UpdateConversation(conv.ID, UpdateAnnotations{TitleLocked: &unlocked})
	if err != nil || upd.TitleLocked {
		t.Fatalf("explicit unlock = %+v, %v", upd, err)
	}
	title2 := "Unlocked Rename"
	upd, err = s.UpdateConversation(conv.ID, UpdateAnnotations{Title: &title2, TitleLocked: &unlocked})
	if err != nil || upd.Title != title2 || upd.TitleLocked {
		t.Fatalf("title+explicit unlock = %+v, %v", upd, err)
	}
	archived, pinned, starred := true, true, true
	group := "group-1"
	newTags := []string{"alpha", "beta"}
	upd, err = s.UpdateConversation(conv.ID, UpdateAnnotations{
		Tags: &newTags, Archived: &archived, Pinned: &pinned, Starred: &starred, ConversationGroupID: &group,
	})
	if err != nil {
		t.Fatalf("Update annotations: %v", err)
	}
	if !upd.Archived || !upd.Pinned || !upd.Starred || upd.ConversationGroupID != "group-1" ||
		strings.Join(upd.Tags, ",") != "alpha,beta" {
		t.Fatalf("annotations not applied: %+v", upd)
	}
	emptyTags := []string{}
	upd, err = s.UpdateConversation(conv.ID, UpdateAnnotations{Tags: &emptyTags})
	if err != nil || len(upd.Tags) != 0 {
		t.Fatalf("clear tags = %+v, %v", upd, err)
	}

	// Validation.
	blank := "   "
	if _, err := s.UpdateConversation(conv.ID, UpdateAnnotations{Title: &blank}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("blank title err = %v", err)
	}
	if _, err := s.UpdateConversation(conv.ID, UpdateAnnotations{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty update err = %v", err)
	}
	badTags := []string{"bad\ntag"}
	if _, err := s.UpdateConversation(conv.ID, UpdateAnnotations{Tags: &badTags}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad tag err = %v", err)
	}

	// Shared store: a second instance sees the same conversation and transcript.
	s2 := openTestStore(t, dir, newClock())
	got, err := s2.GetConversation(conv.ID)
	if err != nil || got.Title != title2 {
		t.Fatalf("second store get = %+v, %v", got, err)
	}
	entries2, err := s2.ReadTranscript(conv.ID)
	if err != nil || len(entries2) != 2 {
		t.Fatalf("second store transcript = %+v, %v", entries2, err)
	}
	conv2, err := s2.CreateConversation(CreateConversationInput{Title: "From client B"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetConversation(conv2.ID); err != nil || got.Title != "From client B" {
		t.Fatalf("first store cannot see client B conversation: %+v, %v", got, err)
	}

	// Delete removes brain dir/transcript and the row.
	if err := s.DeleteConversation(conv.ID); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	if _, err := s.GetConversation(conv.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted err = %v", err)
	}
	if _, err := os.Stat(brainDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("brain dir still exists: %v", err)
	}
	if _, err := s.ReadTranscript(conv.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read deleted transcript err = %v", err)
	}
	if err := s.DeleteConversation(conv.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice err = %v", err)
	}

	// Deleting the project detaches conversations (FK SET NULL).
	kept, err := s2.CreateConversation(CreateConversationInput{ProjectID: project.ID, Title: "Kept"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(project.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	detached, err := s.GetConversation(kept.ID)
	if err != nil || detached.ProjectID != "" {
		t.Fatalf("conversation not detached: %+v, %v", detached, err)
	}
}

func TestConversationValidation(t *testing.T) {
	s := openTestStore(t, t.TempDir(), newClock())
	project, err := s.CreateProject(CreateProjectInput{Name: "P"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   CreateConversationInput
		want error
	}{
		{"unknown project", CreateConversationInput{ProjectID: "00000000-0000-4000-8000-000000000000"}, ErrProjectNotFound},
		{"bad project id", CreateConversationInput{ProjectID: "nope"}, ErrInvalidInput},
		{"unknown parent", CreateConversationInput{ParentConversationID: "00000000-0000-4000-8000-000000000000"}, ErrParentNotFound},
		{"bad model", CreateConversationInput{Model: "claude-sonnet"}, ErrInvalidInput},
		{"bad title", CreateConversationInput{Title: "line\nbreak"}, ErrInvalidInput},
		{"bad env", CreateConversationInput{EnvironmentID: "bad\x00env"}, ErrInvalidInput},
		{"negative context", CreateConversationInput{ContextCeiling: -1}, ErrInvalidInput},
		{"empty tag", CreateConversationInput{Tags: []string{" "}}, ErrInvalidInput},
		{"too long tag", CreateConversationInput{Tags: []string{strings.Repeat("x", maxTagLen+1)}}, ErrInvalidInput},
		{"too many tags", CreateConversationInput{Tags: make([]string, maxTags+1)}, ErrInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.CreateConversation(tc.in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	// Valid explicit model.
	c, err := s.CreateConversation(CreateConversationInput{ProjectID: project.ID, Model: "openrouter/anthropic/claude-sonnet-5.5"})
	if err != nil {
		t.Fatalf("explicit model: %v", err)
	}
	if c.Model != "openrouter/anthropic/claude-sonnet-5.5" {
		t.Fatalf("model = %q", c.Model)
	}

	// Transcript validation.
	if _, err := s.AppendTranscript(c.ID, "bogus", "x"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad role err = %v", err)
	}
	if _, err := s.AppendTranscript(c.ID, "user", ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty text err = %v", err)
	}
	if _, err := s.AppendTranscript("00000000-0000-4000-8000-000000000000", "user", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing conversation err = %v", err)
	}
	if entries, err := s.ReadTranscript(c.ID); err != nil || len(entries) != 0 {
		t.Fatalf("empty transcript = %+v, %v", entries, err)
	}

	// Corrupt transcript line surfaces ErrCorrupt.
	path := filepath.Join(s.DataDir(), "brain", c.ID, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadTranscript(c.ID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt transcript err = %v", err)
	}
}

func TestListFiltersAndPagination(t *testing.T) {
	s := openTestStore(t, t.TempDir(), newClock())
	p1, err := s.CreateProject(CreateProjectInput{Name: "P1"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := s.CreateProject(CreateProjectInput{Name: "P2"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(in CreateConversationInput) Conversation {
		t.Helper()
		c, err := s.CreateConversation(in)
		if err != nil {
			t.Fatalf("CreateConversation: %v", err)
		}
		return c
	}
	c1 := mk(CreateConversationInput{ProjectID: p1.ID, Title: "c1", Tags: []string{"a", "b"}})
	c2 := mk(CreateConversationInput{ProjectID: p1.ID, Title: "c2", Tags: []string{"b"}})
	c3 := mk(CreateConversationInput{Title: "c3", Tags: []string{"a"}})
	c4 := mk(CreateConversationInput{ProjectID: p1.ID, Title: "c4 archived", Tags: []string{"a"}})
	c5 := mk(CreateConversationInput{ProjectID: p1.ID, ParentConversationID: c1.ID, Title: "c5 fork", Tags: []string{"b"}})
	c6 := mk(CreateConversationInput{ProjectID: p2.ID, Title: "c6", Tags: []string{"a"}})

	archived := true
	if _, err := s.UpdateConversation(c4.ID, UpdateAnnotations{Archived: &archived}); err != nil {
		t.Fatal(err)
	}

	ids := func(out ListConversationsOutput) []string {
		res := make([]string, 0, len(out.Conversations))
		for _, c := range out.Conversations {
			res = append(res, c.ID)
		}
		return res
	}
	assertOrder := func(t *testing.T, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}

	// Default: all non-archived threads, newest first (c6 latest).
	out, err := s.ListConversations(ListConversationsInput{})
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(t, ids(out), c6.ID, c5.ID, c3.ID, c2.ID, c1.ID)
	if out.NextPageToken != "" {
		t.Fatalf("unexpected next token on single page")
	}

	// Top-level only (explicit empty parent).
	emptyParent := ""
	out, err = s.ListConversations(ListConversationsInput{ParentConversationID: &emptyParent})
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(t, ids(out), c6.ID, c3.ID, c2.ID, c1.ID)

	// Children of c1.
	parent := c1.ID
	out, err = s.ListConversations(ListConversationsInput{ParentConversationID: &parent})
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(t, ids(out), c5.ID)

	// Project filter (+ archived toggle).
	out, err = s.ListConversations(ListConversationsInput{ProjectID: p1.ID})
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(t, ids(out), c5.ID, c2.ID, c1.ID)

	out, err = s.ListConversations(ListConversationsInput{ProjectID: p1.ID, IncludeArchived: true})
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(t, ids(out), c4.ID, c5.ID, c2.ID, c1.ID)

	// Tag filter requires all given tags.
	out, err = s.ListConversations(ListConversationsInput{Tags: []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(t, ids(out), c1.ID)

	out, err = s.ListConversations(ListConversationsInput{Tags: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(t, ids(out), c6.ID, c3.ID, c1.ID)

	// Pagination walks all non-archived threads without duplicates.
	var walked []string
	token := ""
	pages := 0
	for {
		page, err := s.ListConversations(ListConversationsInput{PageSize: 2, PageToken: token})
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		walked = append(walked, ids(page)...)
		pages++
		if page.NextPageToken == "" {
			break
		}
		token = page.NextPageToken
		if pages > 10 {
			t.Fatal("pagination loop")
		}
	}
	if pages != 3 {
		t.Fatalf("pages = %d, want 3", pages)
	}
	assertOrder(t, walked, c6.ID, c5.ID, c3.ID, c2.ID, c1.ID)

	// Invalid pagination inputs.
	if _, err := s.ListConversations(ListConversationsInput{PageSize: 101}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("pageSize > max err = %v", err)
	}
	if _, err := s.ListConversations(ListConversationsInput{PageSize: -1}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("negative pageSize err = %v", err)
	}
	if _, err := s.ListConversations(ListConversationsInput{PageToken: "!!!"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad token err = %v", err)
	}
}

func TestConcurrentStores(t *testing.T) {
	dir := t.TempDir()
	a := openTestStore(t, dir, newClock())
	b := openTestStore(t, dir, newClock())
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			if _, err := a.CreateConversation(CreateConversationInput{Title: "from a"}); err != nil {
				errs <- err
			}
		}(i)
		go func(i int) {
			defer wg.Done()
			if _, err := b.CreateConversation(CreateConversationInput{Title: "from b"}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent create: %v", err)
	}
	out, err := a.ListConversations(ListConversationsInput{PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Conversations) != 20 {
		t.Fatalf("created %d conversations, want 20", len(out.Conversations))
	}
}
