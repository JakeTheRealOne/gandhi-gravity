package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func runGitTest(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func setupReviewRepo(t *testing.T) (repo, initialCommit string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo = t.TempDir()
	runGitTest(t, repo, "init", "-q")
	runGitTest(t, repo, "config", "user.email", "test@example.com")
	runGitTest(t, repo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nfunc run() int { return 1 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "other.go"), []byte("package app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-q", "-m", "initial")
	initialCommit = runGitTest(t, repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nfunc run() int { return 2 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return repo, initialCommit
}

func reviewRegistry(t *testing.T) *ModelRegistry {
	reg := openTestRegistry(t, filepath.Join(t.TempDir(), "config"))
	p := testAgentProfile("openai/review-model", "openai")
	p.ModelSlug = "test-model"
	if _, err := reg.Upsert(p); err != nil {
		t.Fatal(err)
	}
	return reg
}

func reviewJSON(t *testing.T, mode, summary string, findings []map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"mode": mode, "summary": summary, "findings": findings})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestGatherReviewDiffScopes(t *testing.T) {
	repo, initial := setupReviewRepo(t)
	diff, err := GatherReviewDiff(ReviewTarget{Workspace: repo})
	if err != nil || !strings.Contains(diff, "-func run() int { return 1 }") || !strings.Contains(diff, "+func run() int { return 2 }") {
		t.Fatalf("default diff err=%v diff=%q", err, diff)
	}
	filtered, err := GatherReviewDiff(ReviewTarget{Workspace: repo, Path: "other.go"})
	if err != nil || strings.TrimSpace(filtered) != "" {
		t.Fatalf("path filter err=%v diff=%q", err, filtered)
	}
	if _, err := GatherReviewDiff(ReviewTarget{Workspace: repo, Path: "../outside.go"}); !errors.Is(err, ErrReviewTarget) {
		t.Fatalf("escape err=%v", err)
	}
	if _, err := GatherReviewDiff(ReviewTarget{Workspace: repo, BaseBranch: "-bad"}); !errors.Is(err, ErrReviewTarget) {
		t.Fatalf("bad branch err=%v", err)
	}
	// Branch mode: commit the change, then diff base...HEAD.
	runGitTest(t, repo, "commit", "-qam", "change")
	branchDiff, err := GatherReviewDiff(ReviewTarget{Workspace: repo, BaseBranch: initial})
	if err != nil || !strings.Contains(branchDiff, "+func run() int { return 2 }") {
		t.Fatalf("branch diff err=%v diff=%q", err, branchDiff)
	}
	if _, err := GatherReviewDiff(ReviewTarget{Workspace: t.TempDir()}); !errors.Is(err, ErrReviewTarget) {
		t.Fatalf("non-git err=%v", err)
	}
	if got := truncateReviewDiff(strings.Repeat("x", maxReviewDiffBytes+10)); !strings.HasSuffix(got, "[review diff truncated at 400 KiB]\n") || len(got) > maxReviewDiffBytes+64 {
		t.Fatalf("truncate len=%d suffix=%q", len(got), got[len(got)-40:])
	}
}

func TestRunReviewParsesAndValidates(t *testing.T) {
	repo, _ := setupReviewRepo(t)
	finding := map[string]any{
		"id": "REV-001", "severity": "high", "category": "logic", "cwe": "", "owasp": "",
		"file": "app.go", "startLine": 3, "endLine": 3, "title": "Wrong return value",
		"explanation": "run returns 2 instead of 1", "suggestedReplacement": "func run() int { return 1 }",
	}
	fake := &fakeChat{responses: []vault.ChatResponse{{Text: "```json\n" + reviewJSON(t, "review", "Found 1 bug", []map[string]any{finding}) + "\n```", Provider: "openai"}}}
	rep, err := RunReview(context.Background(), ReviewOptions{Chat: fake, Registry: reviewRegistry(t), ModelID: "openai/review-model"}, ReviewTarget{Mode: ReviewModeReview, Workspace: repo})
	if err != nil {
		t.Fatalf("RunReview: %v", err)
	}
	if rep.Mode != "review" || rep.Summary != "Found 1 bug" || len(rep.Findings) != 1 || rep.Findings[0].ID != "REV-001" || rep.Findings[0].StartLine != 3 {
		t.Fatalf("report = %+v", rep)
	}
	if len(fake.requests) != 1 || !strings.Contains(fake.requests[0].Messages[0].Content, "code reviewer") || !strings.Contains(fake.requests[0].Messages[1].Content, "+func run() int { return 2 }") {
		t.Fatalf("request = %+v", fake.requests)
	}

	// Security review: system prompt mentions CWE/OWASP; scope footer appended.
	secFinding := map[string]any{
		"id": "SEC-001", "severity": "critical", "category": "injection", "cwe": "CWE-89", "owasp": "A03:2021-Injection",
		"file": "app.go", "startLine": 3, "endLine": 3, "title": "SQL injection", "explanation": "unparameterized query",
	}
	secFake := &fakeChat{responses: []vault.ChatResponse{{Text: reviewJSON(t, "security-review", "Found 1 issue", []map[string]any{secFinding}), Provider: "openai"}}}
	rep2, err := RunReview(context.Background(), ReviewOptions{Chat: secFake, Registry: reviewRegistry(t), ModelID: "openai/review-model"}, ReviewTarget{Mode: ReviewModeSecurity, Workspace: repo})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rep2.Summary, SecurityReviewScopeFooter) || rep2.Findings[0].CWE != "CWE-89" || !strings.Contains(secFake.requests[0].Messages[0].Content, "application security auditor") {
		t.Fatalf("security report = %+v req=%+v", rep2, secFake.requests)
	}
	// No changes -> no provider call.
	runGitTest(t, repo, "commit", "-qam", "clean")
	cleanFake := &fakeChat{}
	rep3, err := RunReview(context.Background(), ReviewOptions{Chat: cleanFake, Registry: reviewRegistry(t), ModelID: "openai/review-model"}, ReviewTarget{Mode: ReviewModeReview, Workspace: repo})
	if err != nil || rep3.Summary != "No changes to review." || len(rep3.Findings) != 0 || len(cleanFake.requests) != 0 {
		t.Fatalf("clean report=%+v err=%v reqs=%d", rep3, err, len(cleanFake.requests))
	}
}

func TestReviewValidationErrors(t *testing.T) {
	valid := `{"mode":"review","summary":"ok","findings":[]}`
	if _, err := ParseReviewReport(valid); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseReviewReport(valid + " extra"); !errors.Is(err, ErrReviewInvalid) {
		t.Fatalf("trailing err=%v", err)
	}
	if _, err := ParseReviewReport(`{"mode":"review","summary":"ok","findings":[],"x":1}`); !errors.Is(err, ErrReviewInvalid) {
		t.Fatalf("unknown field err=%v", err)
	}
	baseFinding := func() ReviewFinding {
		return ReviewFinding{ID: "F1", Severity: "low", Category: "logic", File: "app.go", StartLine: 1, EndLine: 1, Title: "t", Explanation: "e"}
	}
	cases := []struct {
		name string
		mut  func(*ReviewReport)
	}{
		{"bad mode", func(r *ReviewReport) { r.Mode = "bogus" }},
		{"empty summary", func(r *ReviewReport) { r.Summary = " " }},
		{"bad severity", func(r *ReviewReport) { r.Findings[0].Severity = "urgent" }},
		{"bad category", func(r *ReviewReport) { r.Findings[0].Category = "style" }},
		{"path escape", func(r *ReviewReport) { r.Findings[0].File = "../x.go" }},
		{"abs path", func(r *ReviewReport) { r.Findings[0].File = "/etc/passwd" }},
		{"bad lines", func(r *ReviewReport) { r.Findings[0].EndLine = 0 }},
		{"empty title", func(r *ReviewReport) { r.Findings[0].Title = "" }},
		{"empty explanation", func(r *ReviewReport) { r.Findings[0].Explanation = "" }},
		{"duplicate id", func(r *ReviewReport) { r.Findings = append(r.Findings, r.Findings[0]) }},
	}
	for _, tc := range cases {
		rep := ReviewReport{Mode: "review", Summary: "s", Findings: []ReviewFinding{baseFinding()}}
		tc.mut(&rep)
		if err := ValidateReviewReport(rep, t.TempDir()); !errors.Is(err, ErrReviewInvalid) {
			t.Errorf("%s: err=%v", tc.name, err)
		}
	}
	// Mode mismatch from provider.
	repo, _ := setupReviewRepo(t)
	fake := &fakeChat{responses: []vault.ChatResponse{{Text: reviewJSON(t, "security-review", "wrong", nil)}}}
	if _, err := RunReview(context.Background(), ReviewOptions{Chat: fake, Registry: reviewRegistry(t), ModelID: "openai/review-model"}, ReviewTarget{Mode: ReviewModeReview, Workspace: repo}); !errors.Is(err, ErrReviewInvalid) {
		t.Fatalf("mode mismatch err=%v", err)
	}
}

func TestReviewStackAndFixEdits(t *testing.T) {
	repo, initial := setupReviewRepo(t)
	runGitTest(t, repo, "commit", "-qam", "change app")
	if err := os.WriteFile(filepath.Join(repo, "other.go"), []byte("package app\n\nvar X = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "other.go")
	runGitTest(t, repo, "commit", "-qm", "change other")
	finding := map[string]any{"id": "REV-001", "severity": "low", "category": "logic", "file": "app.go", "startLine": 3, "endLine": 3, "title": "t", "explanation": "e"}
	fake := &fakeChat{responses: []vault.ChatResponse{
		{Text: reviewJSON(t, "review", "first summary", []map[string]any{finding}), Provider: "openai"},
		{Text: reviewJSON(t, "review", "second summary", []map[string]any{finding}), Provider: "openai"},
	}}
	rep, err := RunReview(context.Background(), ReviewOptions{Chat: fake, Registry: reviewRegistry(t), ModelID: "openai/review-model"}, ReviewTarget{Mode: ReviewModeReview, Workspace: repo, BaseBranch: initial, Stack: true})
	if err != nil {
		t.Fatalf("stack review: %v", err)
	}
	if len(fake.requests) != 2 || len(rep.Findings) != 2 || rep.Findings[0].ID == rep.Findings[1].ID {
		t.Fatalf("stack rep=%+v reqs=%d", rep, len(fake.requests))
	}
	if !strings.Contains(fake.requests[0].Messages[1].Content, "commit 1 of 2") || !strings.Contains(fake.requests[1].Messages[1].Content, "commit 2 of 2") ||
		!strings.Contains(fake.requests[1].Messages[1].Content, "first summary") {
		t.Fatalf("stack context missing: %+v", fake.requests)
	}
	if !strings.Contains(rep.Summary, "first summary") || !strings.Contains(rep.Summary, "second summary") {
		t.Fatalf("stack summary = %q", rep.Summary)
	}
}

func TestBuildAndApplyReviewFixEdits(t *testing.T) {
	ws := t.TempDir()
	content := "line1\r\nline2\r\nline3\r\nline4\r\n"
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	report := ReviewReport{Mode: "review", Summary: "s", Findings: []ReviewFinding{
		{ID: "F1", Severity: "low", Category: "logic", File: "a.txt", StartLine: 1, EndLine: 1, Title: "t", Explanation: "e", SuggestedReplacement: "NEW1"},
		{ID: "F2", Severity: "low", Category: "logic", File: "a.txt", StartLine: 3, EndLine: 3, Title: "t", Explanation: "e", SuggestedReplacement: "NEW3\n"},
		{ID: "F3", Severity: "low", Category: "logic", File: "a.txt", StartLine: 3, EndLine: 4, Title: "t", Explanation: "e", SuggestedReplacement: "OVERLAP"},
		{ID: "F4", Severity: "low", Category: "logic", File: "a.txt", StartLine: 9, EndLine: 9, Title: "t", Explanation: "e", SuggestedReplacement: "OOB"},
		{ID: "F5", Severity: "low", Category: "logic", File: "a.txt", StartLine: 1, EndLine: 1, Title: "t", Explanation: "e", SuggestedReplacement: "line1"},
		{ID: "F6", Severity: "low", Category: "logic", File: "a.txt", StartLine: 2, EndLine: 2, Title: "t", Explanation: "e"},
	}}
	edits, skipped, err := BuildReviewFixEdits(ws, report)
	if err != nil {
		t.Fatal(err)
	}
	if len(edits) != 2 || edits[0].FindingID != "F2" || edits[0].NewText != "NEW3" || edits[1].FindingID != "F1" || edits[1].OldText != "line1" {
		t.Fatalf("edits = %+v", edits)
	}
	if len(skipped) != 3 {
		t.Fatalf("skipped = %+v", skipped)
	}
	eng, _ := newTestPermissionEngine(t, ws)
	approveAll := func(context.Context, PermissionRequest, Decision) (bool, error) { return true, nil }
	ex, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Approver: approveAll})
	if err != nil {
		t.Fatal(err)
	}
	applied, skipped2 := ApplyReviewFixEdits(ex, edits)
	if len(applied) != 2 || len(skipped2) != 0 {
		t.Fatalf("applied=%v skipped=%+v", applied, skipped2)
	}
	got, _ := os.ReadFile(filepath.Join(ws, "a.txt"))
	if string(got) != "NEW1\r\nline2\r\nNEW3\r\nline4\r\n" {
		t.Fatalf("fixed content = %q", got)
	}
}

func TestReviewRecordsLedgerUsage(t *testing.T) {
	repo, _ := setupReviewRepo(t)
	store := openTestStore(t, filepath.Join(t.TempDir(), "data"), newClock())
	defer store.Close()
	finding := map[string]any{"id": "REV-1", "severity": "low", "category": "logic", "file": "app.go", "startLine": 1, "endLine": 1, "title": "t", "explanation": "e"}
	fake := &fakeChat{responses: []vault.ChatResponse{{Text: reviewJSON(t, "review", "ok", []map[string]any{finding}), Provider: "openai", Usage: vault.Usage{InputTokens: 1000, OutputTokens: 500}}}}
	reg := reviewRegistry(t)
	if _, err := RunReview(context.Background(), ReviewOptions{Chat: fake, Registry: reg, ModelID: "openai/review-model", Store: store}, ReviewTarget{Mode: ReviewModeReview, Workspace: repo}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.ListLedgerEntries("")
	if err != nil || len(entries) != 1 || entries[0].InputTokens != 1000 || entries[0].OutputTokens != 500 || entries[0].Model != "openai/review-model" || entries[0].CostUSD != 0.002 {
		t.Fatalf("ledger = %+v err=%v", entries, err)
	}
}

func FuzzParseReviewReport(f *testing.F) {
	f.Add(`{"mode":"review","summary":"ok","findings":[]}`)
	f.Add("```json\n{\"mode\":\"security-review\",\"summary\":\"x\",\"findings\":[]}\n```")
	f.Fuzz(func(t *testing.T, text string) {
		rep, err := ParseReviewReport(text)
		if err != nil {
			return
		}
		if err := ValidateReviewReport(rep, ""); err != nil {
			return
		}
	})
}
