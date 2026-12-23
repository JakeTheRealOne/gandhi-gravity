package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const (
	ReviewModeReview   = "review"
	ReviewModeSecurity = "security-review"

	ReviewSeverityCritical = "critical"
	ReviewSeverityHigh     = "high"
	ReviewSeverityMedium   = "medium"
	ReviewSeverityLow      = "low"
	ReviewSeverityNit      = "nit"

	maxReviewDiffBytes = 400 << 10
	maxReviewFindings  = 200
	maxReviewSummary   = 4096
	maxReviewTitle     = 300
	maxReviewExplan    = 10_000
	maxReviewSuggested = 64 << 10

	// SecurityReviewScopeFooter is appended to security-review summaries (FSD §7.4).
	SecurityReviewScopeFooter = "Scope: static repository code, configs, and lockfiles only; live cloud IAM/bucket runtime state is not analyzed."
)

var (
	ErrReviewInvalid = errors.New("daemon: invalid review output")
	ErrReviewTarget  = errors.New("daemon: invalid review target")
)

var reviewSeverities = map[string]bool{
	ReviewSeverityCritical: true, ReviewSeverityHigh: true, ReviewSeverityMedium: true,
	ReviewSeverityLow: true, ReviewSeverityNit: true,
}

var reviewCategories = map[string]bool{
	"injection": true, "authz": true, "xss": true, "ssrf": true, "toctou": true,
	"secrets": true, "logic": true, "perf": true, "tests": true,
}

// ReviewFinding matches the FSD §7.4 structured finding schema.
type ReviewFinding struct {
	ID                   string `json:"id"`
	Severity             string `json:"severity"`
	Category             string `json:"category"`
	CWE                  string `json:"cwe,omitempty"`
	OWASP                string `json:"owasp,omitempty"`
	File                 string `json:"file"`
	StartLine            int    `json:"startLine"`
	EndLine              int    `json:"endLine"`
	Title                string `json:"title"`
	Explanation          string `json:"explanation"`
	SuggestedReplacement string `json:"suggestedReplacement,omitempty"`
}

// ReviewReport is the complete /review or /security-review output.
type ReviewReport struct {
	Mode     string          `json:"mode"`
	Summary  string          `json:"summary"`
	Findings []ReviewFinding `json:"findings"`
}

type ReviewTarget struct {
	Mode       string // ReviewModeReview or ReviewModeSecurity
	Workspace  string
	BaseBranch string // --branch: diff against base...HEAD
	Path       string // optional path/dir inside workspace
}

type ReviewOptions struct {
	Chat            ChatClient
	Registry        *ModelRegistry
	ModelID         string
	MaxOutputTokens int
}

var reviewSystemPrompt = "You are a rigorous code reviewer. Inspect the git diff for correctness bugs, logic errors, edge cases, architecture drift, and missing tests. " +
	"Return ONLY a JSON object with no code fences matching: " +
	`{"mode":"review","summary":"...","findings":[{"id":"REV-001","severity":"critical|high|medium|low|nit","category":"injection|authz|xss|ssrf|toctou|secrets|logic|perf|tests","cwe":"optional","owasp":"optional","file":"relative/path","startLine":1,"endLine":2,"title":"...","explanation":"...","suggestedReplacement":"optional"}]}`

var securityReviewSystemPrompt = "You are an application security auditor. Perform semantic multi-file taint and intent analysis on the git diff for injection, XSS/CSRF, authn/authz bypass, SSRF, TOCTOU/race conditions, secret leaks, and insecure configs/dependencies. " +
	"Tag findings with CWE and OWASP IDs. " + SecurityReviewScopeFooter + " " +
	"Return ONLY a JSON object with no code fences matching: " +
	`{"mode":"security-review","summary":"...","findings":[{"id":"SEC-001","severity":"critical|high|medium|low|nit","category":"injection|authz|xss|ssrf|toctou|secrets|logic|perf|tests","cwe":"CWE-89","owasp":"A03:2021-Injection","file":"relative/path","startLine":1,"endLine":2,"title":"...","explanation":"...","suggestedReplacement":"optional"}]}`

func runReviewGit(workspace string, args ...string) ([]byte, []byte, error) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, nil, fmt.Errorf("daemon: git required: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	full := append([]string{"-C", workspace}, args...)
	cmd := exec.CommandContext(ctx, gitPath, full...)
	cmd.Dir = workspace
	cmd.Env = gitSanitizedEnv(nil)
	var out, errOut []byte
	var bOut, bErr strings.Builder
	cmd.Stdout = &bOut
	cmd.Stderr = &bErr
	err = cmd.Run()
	out = []byte(bOut.String())
	errOut = []byte(bErr.String())
	if err != nil {
		return out, errOut, fmt.Errorf("%v: %s", err, sanitizeGitOutput(string(errOut)))
	}
	return out, errOut, nil
}

func validBranchRef(base string) bool {
	b := strings.TrimSpace(base)
	if b == "" || strings.HasPrefix(b, "-") || len(b) > 256 || hasControlChars(b) || strings.ContainsAny(b, " \t\r\n") {
		return false
	}
	return !strings.Contains(b, "..")
}

// GatherReviewDiff returns the git diff for the target scope, truncated to
// maxReviewDiffBytes. Untracked files and stacked branches are not included.
func GatherReviewDiff(target ReviewTarget) (string, error) {
	ws := strings.TrimSpace(target.Workspace)
	if ws == "" {
		return "", fmt.Errorf("%w: workspace is required", ErrReviewTarget)
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return "", fmt.Errorf("%w: workspace", ErrReviewTarget)
	}
	if _, _, err := runReviewGit(abs, "rev-parse", "--is-inside-work-tree"); err != nil {
		return "", fmt.Errorf("%w: not a git repository", ErrReviewTarget)
	}
	pathArg := ""
	if strings.TrimSpace(target.Path) != "" {
		p := strings.TrimSpace(target.Path)
		if strings.ContainsRune(p, 0) || hasControlChars(p) {
			return "", fmt.Errorf("%w: invalid path", ErrReviewTarget)
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(abs, p)
		}
		ap, err := filepath.Abs(p)
		if err != nil {
			return "", fmt.Errorf("%w: invalid path", ErrReviewTarget)
		}
		rel, err := filepath.Rel(abs, ap)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", fmt.Errorf("%w: path must stay inside the workspace", ErrReviewTarget)
		}
		pathArg = filepath.ToSlash(rel)
	}
	base := strings.TrimSpace(target.BaseBranch)
	if base != "" && !validBranchRef(base) {
		return "", fmt.Errorf("%w: invalid base branch", ErrReviewTarget)
	}
	diffArgs := []string{"diff", "--no-color", "--no-ext-diff"}
	if base != "" {
		diffArgs = append(diffArgs, base+"...HEAD")
	} else {
		diffArgs = append(diffArgs, "HEAD")
	}
	if pathArg != "" {
		diffArgs = append(diffArgs, "--", pathArg)
	}
	out, errOut, err := runReviewGit(abs, diffArgs...)
	if err != nil {
		if base == "" {
			// Unborn HEAD (no commits yet): fall back to staged + unstaged diffs.
			staged, _, err1 := runReviewGit(abs, append([]string{"diff", "--no-color", "--no-ext-diff", "--cached"}, withPathSuffix(pathArg)...)...)
			unstaged, _, err2 := runReviewGit(abs, append([]string{"diff", "--no-color", "--no-ext-diff"}, withPathSuffix(pathArg)...)...)
			if err1 == nil && err2 == nil {
				return truncateReviewDiff(string(staged) + string(unstaged)), nil
			}
		}
		_ = errOut
		return "", fmt.Errorf("%w: git diff failed: %v", ErrReviewTarget, err)
	}
	return truncateReviewDiff(string(out)), nil
}

func withPathSuffix(pathArg string) []string {
	if pathArg == "" {
		return nil
	}
	return []string{"--", pathArg}
}

func truncateReviewDiff(diff string) string {
	if len(diff) <= maxReviewDiffBytes {
		return diff
	}
	cut := maxReviewDiffBytes
	for cut > 0 && !utf8.RuneStart(diff[cut]) {
		cut--
	}
	return diff[:cut] + "\n[review diff truncated at 400 KiB]\n"
}

// RunReview generates a structured review or security-review report from the
// target diff using the configured model.
func RunReview(ctx context.Context, opts ReviewOptions, target ReviewTarget) (ReviewReport, error) {
	if target.Mode != ReviewModeReview && target.Mode != ReviewModeSecurity {
		return ReviewReport{}, fmt.Errorf("%w: invalid review mode %q", ErrReviewTarget, target.Mode)
	}
	if opts.Chat == nil || opts.Registry == nil {
		return ReviewReport{}, fmt.Errorf("%w: review chat/registry not configured", ErrInvalidInput)
	}
	diff, err := GatherReviewDiff(target)
	if err != nil {
		return ReviewReport{}, err
	}
	if strings.TrimSpace(diff) == "" {
		return ReviewReport{Mode: target.Mode, Summary: "No changes to review.", Findings: []ReviewFinding{}}, nil
	}
	modelID := strings.TrimSpace(opts.ModelID)
	if modelID == "" {
		cfg, err := opts.Registry.Load()
		if err != nil {
			return ReviewReport{}, err
		}
		modelID = strings.TrimSpace(cfg.AutoRouter.Slots["fast"])
		if modelID == "" {
			return ReviewReport{}, fmt.Errorf("%w: no review model configured", ErrInvalidInput)
		}
	}
	profile, err := opts.Registry.Get(modelID)
	if err != nil {
		return ReviewReport{}, err
	}
	if profile.VaultKeyID == "" {
		return ReviewReport{}, fmt.Errorf("%w: review model %q has no vault key", ErrInvalidInput, profile.ID)
	}
	maxOut := opts.MaxOutputTokens
	if maxOut <= 0 {
		if profile.MaxOutputTokens > 0 && profile.MaxOutputTokens <= 2_000_000 {
			maxOut = int(profile.MaxOutputTokens)
		} else {
			maxOut = 4096
		}
	}
	system := reviewSystemPrompt
	if target.Mode == ReviewModeSecurity {
		system = securityReviewSystemPrompt
	}
	req := vault.ChatRequest{
		Model: profile.ModelSlug,
		Messages: []vault.ChatMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: "Review this git diff:\n\n" + diff},
		},
		MaxOutputTokens: maxOut,
		Temperature:     profile.Parameters.Temperature,
		TopP:            profile.Parameters.TopP,
		StopSequences:   profile.Parameters.StopSequences,
	}
	resp, err := opts.Chat.Chat(ctx, profile.VaultKeyID, req)
	if err != nil {
		return ReviewReport{}, err
	}
	report, err := ParseReviewReport(resp.Text)
	if err != nil {
		return ReviewReport{}, err
	}
	if report.Mode != target.Mode {
		return ReviewReport{}, fmt.Errorf("%w: mode %q does not match requested %q", ErrReviewInvalid, report.Mode, target.Mode)
	}
	if err := ValidateReviewReport(report, filepath.Clean(target.Workspace)); err != nil {
		return ReviewReport{}, err
	}
	if target.Mode == ReviewModeSecurity && !strings.Contains(report.Summary, SecurityReviewScopeFooter) {
		report.Summary = strings.TrimSpace(report.Summary + "\n\n" + SecurityReviewScopeFooter)
	}
	return report, nil
}

// ParseReviewReport extracts the JSON object from model text (allowing a
// single ```json fence) and validates it.
func ParseReviewReport(text string) (ReviewReport, error) {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "```") {
		if i := strings.IndexByte(trimmed, '\n'); i >= 0 {
			trimmed = trimmed[i+1:]
		}
		trimmed = strings.TrimSuffix(strings.TrimSpace(trimmed), "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	var report ReviewReport
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil {
		return ReviewReport{}, fmt.Errorf("%w: %v", ErrReviewInvalid, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return ReviewReport{}, fmt.Errorf("%w: trailing JSON", ErrReviewInvalid)
	}
	return report, nil
}

// ValidateReviewReport enforces the FSD §7.4 finding schema and bounds.
func ValidateReviewReport(r ReviewReport, workspace string) error {
	if r.Mode != ReviewModeReview && r.Mode != ReviewModeSecurity {
		return fmt.Errorf("%w: invalid mode %q", ErrReviewInvalid, r.Mode)
	}
	if strings.TrimSpace(r.Summary) == "" || utf8.RuneCountInString(r.Summary) > maxReviewSummary {
		return fmt.Errorf("%w: invalid summary", ErrReviewInvalid)
	}
	if len(r.Findings) > maxReviewFindings {
		return fmt.Errorf("%w: too many findings", ErrReviewInvalid)
	}
	seen := map[string]bool{}
	for i, f := range r.Findings {
		if strings.TrimSpace(f.ID) == "" || len(f.ID) > 64 || hasControlChars(f.ID) || seen[f.ID] {
			return fmt.Errorf("%w: finding %d has invalid or duplicate id", ErrReviewInvalid, i)
		}
		seen[f.ID] = true
		if !reviewSeverities[f.Severity] {
			return fmt.Errorf("%w: finding %s has invalid severity %q", ErrReviewInvalid, f.ID, f.Severity)
		}
		if !reviewCategories[f.Category] {
			return fmt.Errorf("%w: finding %s has invalid category %q", ErrReviewInvalid, f.ID, f.Category)
		}
		if len(f.CWE) > 40 || hasControlChars(f.CWE) || len(f.OWASP) > 80 || hasControlChars(f.OWASP) {
			return fmt.Errorf("%w: finding %s has invalid reference tag", ErrReviewInvalid, f.ID)
		}
		fp := strings.TrimSpace(f.File)
		if fp == "" || len(fp) > blameMaxPathLen || hasControlChars(fp) || strings.ContainsRune(fp, 0) || filepath.IsAbs(fp) || strings.HasPrefix(fp, "/") || strings.HasPrefix(fp, "\\") {
			return fmt.Errorf("%w: finding %s has invalid file", ErrReviewInvalid, f.ID)
		}
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(filepath.FromSlash(fp))), "./")
		if clean == "." || clean == "" || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("%w: finding %s file escapes workspace", ErrReviewInvalid, f.ID)
		}
		if f.StartLine < 1 || f.EndLine < f.StartLine || f.EndLine > 10_000_000 {
			return fmt.Errorf("%w: finding %s has invalid line range", ErrReviewInvalid, f.ID)
		}
		if strings.TrimSpace(f.Title) == "" || utf8.RuneCountInString(f.Title) > maxReviewTitle || !utf8.ValidString(f.Title) {
			return fmt.Errorf("%w: finding %s has invalid title", ErrReviewInvalid, f.ID)
		}
		if strings.TrimSpace(f.Explanation) == "" || utf8.RuneCountInString(f.Explanation) > maxReviewExplan || !utf8.ValidString(f.Explanation) {
			return fmt.Errorf("%w: finding %s has invalid explanation", ErrReviewInvalid, f.ID)
		}
		if len(f.SuggestedReplacement) > maxReviewSuggested || !utf8.ValidString(f.SuggestedReplacement) {
			return fmt.Errorf("%w: finding %s suggestedReplacement too large", ErrReviewInvalid, f.ID)
		}
	}
	_ = workspace
	return nil
}
