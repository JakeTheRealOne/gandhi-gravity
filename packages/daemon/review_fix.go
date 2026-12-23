package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ReviewFixEdit is one permission-gated edit_file operation generated from a
// finding's suggestedReplacement.
type ReviewFixEdit struct {
	FindingID string
	File      string
	OldText   string
	NewText   string
}

// ReviewFixSkip explains why a finding with a suggested replacement was not
// turned into an edit.
type ReviewFixSkip struct {
	FindingID string
	File      string
	Reason    string
}

func reviewLineSpans(content string) [][2]int {
	var spans [][2]int
	start := 0
	for i := 0; i <= len(content); i++ {
		if i == len(content) || content[i] == '\n' {
			end := i
			if end > start && content[end-1] == '\r' {
				end--
			}
			spans = append(spans, [2]int{start, end})
			start = i + 1
		}
	}
	if len(spans) > 0 && start == len(content)+1 {
		spans = spans[:len(spans)-1]
	}
	return spans
}

// BuildReviewFixEdits converts findings with suggestedReplacement into exact
// edit_file operations (oldText/newText), preserving file line endings and
// ordering edits bottom-up per file so earlier line ranges stay valid.
func BuildReviewFixEdits(workspace string, report ReviewReport) ([]ReviewFixEdit, []ReviewFixSkip, error) {
	if err := ValidateReviewReport(report, workspace); err != nil {
		return nil, nil, err
	}
	byFile := map[string][]ReviewFinding{}
	for _, f := range report.Findings {
		if strings.TrimSpace(f.SuggestedReplacement) == "" {
			continue
		}
		byFile[f.File] = append(byFile[f.File], f)
	}
	files := make([]string, 0, len(byFile))
	for f := range byFile {
		files = append(files, f)
	}
	sort.Strings(files)
	var edits []ReviewFixEdit
	var skipped []ReviewFixSkip
	for _, rel := range files {
		abs, err := filepath.Abs(filepath.Join(workspace, filepath.FromSlash(rel)))
		if err != nil {
			skipped = append(skipped, ReviewFixSkip{File: rel, Reason: "invalid path"})
			continue
		}
		cleanContent, err := os.ReadFile(abs)
		if err != nil {
			for _, f := range byFile[rel] {
				skipped = append(skipped, ReviewFixSkip{FindingID: f.ID, File: rel, Reason: "file not readable"})
			}
			continue
		}
		content := string(cleanContent)
		newline := "\n"
		if strings.Contains(content, "\r\n") {
			newline = "\r\n"
		}
		spans := reviewLineSpans(content)
		findings := append([]ReviewFinding(nil), byFile[rel]...)
		sort.SliceStable(findings, func(i, j int) bool {
			if findings[i].StartLine != findings[j].StartLine {
				return findings[i].StartLine > findings[j].StartLine
			}
			return findings[i].ID < findings[j].ID
		})
		var planned [][2]int
		for _, f := range findings {
			if f.StartLine < 1 || f.EndLine > len(spans) || f.EndLine < f.StartLine {
				skipped = append(skipped, ReviewFixSkip{FindingID: f.ID, File: rel, Reason: "line range out of bounds"})
				continue
			}
			overlaps := false
			for _, p := range planned {
				if f.StartLine <= p[1] && p[0] <= f.EndLine {
					overlaps = true
					break
				}
			}
			if overlaps {
				skipped = append(skipped, ReviewFixSkip{FindingID: f.ID, File: rel, Reason: "overlaps another fix"})
				continue
			}
			var lines []string
			for i := f.StartLine - 1; i <= f.EndLine-1; i++ {
				lines = append(lines, content[spans[i][0]:spans[i][1]])
			}
			oldText := strings.Join(lines, newline)
			newText := strings.ReplaceAll(strings.ReplaceAll(f.SuggestedReplacement, "\r\n", "\n"), "\n", newline)
			newText = strings.TrimRight(newText, "\r\n")
			if oldText == newText {
				skipped = append(skipped, ReviewFixSkip{FindingID: f.ID, File: rel, Reason: "replacement identical to current lines"})
				continue
			}
			planned = append(planned, [2]int{f.StartLine, f.EndLine})
			edits = append(edits, ReviewFixEdit{FindingID: f.ID, File: rel, OldText: oldText, NewText: newText})
		}
	}
	return edits, skipped, nil
}

// ApplyReviewFixEdits executes edit_file operations through a permission-gated
// ToolExecutor (respecting Ask/Deny and plan/accept-edits/always-proceed modes
// configured on the executor).
func ApplyReviewFixEdits(executor *ToolExecutor, edits []ReviewFixEdit) ([]string, []ReviewFixSkip) {
	var applied []string
	var skipped []ReviewFixSkip
	for _, e := range edits {
		args, err := marshalReviewFixArgs(e)
		if err != nil {
			skipped = append(skipped, ReviewFixSkip{FindingID: e.FindingID, File: e.File, Reason: fmt.Sprintf("marshal args: %v", err)})
			continue
		}
		res := executor.Execute(nilContext(), ToolCall{ID: e.FindingID, Name: "edit_file", Arguments: args})
		if res.IsError || res.Denied {
			reason := "apply failed"
			if res.Output != "" {
				reason = res.Output
				if len(reason) > 300 {
					reason = reason[:300]
				}
			}
			skipped = append(skipped, ReviewFixSkip{FindingID: e.FindingID, File: e.File, Reason: reason})
			continue
		}
		applied = append(applied, e.FindingID)
	}
	return applied, skipped
}

func marshalReviewFixArgs(e ReviewFixEdit) ([]byte, error) {
	return json.Marshal(map[string]any{
		"path":  e.File,
		"edits": []map[string]string{{"oldText": e.OldText, "newText": e.NewText}},
	})
}

func nilContext() context.Context { return context.Background() }
