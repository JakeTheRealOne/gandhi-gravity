package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type readFileArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type readFileOutput struct {
	Path       string `json:"path"`
	Offset     int    `json:"offset"`
	Content    string `json:"content"`
	HasMore    bool   `json:"hasMore"`
	NextOffset int    `json:"nextOffset,omitempty"`
}

func (e *ToolExecutor) runReadFile(ctx context.Context, raw json.RawMessage) ToolResult {
	var args readFileArgs
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolError(err.Error())
	}
	if strings.TrimSpace(args.Path) == "" {
		return toolError("read_file: path is required")
	}
	if args.Offset < 0 || args.Limit < 0 {
		return toolError("read_file: offset and limit must be non-negative")
	}
	limit := args.Limit
	if limit == 0 {
		limit = maxReadFileLines
	}
	if limit > maxReadFileLines {
		limit = maxReadFileLines
	}
	if denied, msg := e.authorize(ctx, PermissionRequest{Action: "read_file", Target: args.Path}); denied {
		return toolDenied(msg)
	}
	path, err := e.workspacePath(args.Path)
	if err != nil {
		return toolError(err.Error())
	}
	f, err := os.Open(path)
	if err != nil {
		return toolError(fmt.Sprintf("read_file: %v", err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return toolError(fmt.Sprintf("read_file: %v", err))
	}
	if !info.Mode().IsRegular() {
		return toolError("read_file: path is not a regular file")
	}
	// shortcut: lines longer than 1 MiB are rejected by the scanner; stream chunked reads if that matters.
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)

	var lines []string
	totalBytes := 0
	skipped := 0
	consumed := 0
	hasMore := false
	for scanner.Scan() {
		if skipped < args.Offset {
			skipped++
			continue
		}
		if len(lines) >= limit {
			hasMore = true
			break
		}
		line := scanner.Text()
		addLen := len(line)
		if len(lines) > 0 {
			addLen++
		}
		if totalBytes+addLen > maxReadFileBytes {
			if len(lines) == 0 {
				trunc := truncateUTF8Bytes(line, maxReadFileBytes)
				lines = append(lines, trunc)
				totalBytes = len(trunc)
				consumed++
				if consumed >= limit {
					if scanner.Scan() {
						hasMore = true
					}
					break
				}
				continue
			}
			hasMore = true
			break
		}
		lines = append(lines, line)
		totalBytes += addLen
		consumed++
		if consumed >= limit {
			if scanner.Scan() {
				hasMore = true
			}
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return toolError(fmt.Sprintf("read_file: %v", err))
	}
	out := readFileOutput{
		Path:    args.Path,
		Offset:  args.Offset,
		Content: strings.Join(lines, "\n"),
		HasMore: hasMore,
	}
	if hasMore {
		out.NextOffset = args.Offset + consumed
	}
	payload, err := json.Marshal(out)
	if err != nil {
		return toolError(err.Error())
	}
	return ToolResult{Output: string(payload)}
}

type writeFileArgs struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

type writeFileOutput struct {
	Path         string `json:"path"`
	BytesWritten int    `json:"bytesWritten"`
}

func (e *ToolExecutor) runWriteFile(ctx context.Context, raw json.RawMessage) ToolResult {
	var args writeFileArgs
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolError(err.Error())
	}
	if strings.TrimSpace(args.Path) == "" {
		return toolError("write_file: path is required")
	}
	if args.Content == nil {
		return toolError("write_file: content is required")
	}
	if len(*args.Content) > maxWriteFileBytes {
		return toolError("write_file: content exceeds size limit")
	}
	if denied, msg := e.authorize(ctx, PermissionRequest{Action: "write_file", Target: args.Path}); denied {
		return toolDenied(msg)
	}
	path, err := e.workspacePath(args.Path)
	if err != nil {
		return toolError(err.Error())
	}
	data := []byte(*args.Content)
	oldBytes, _ := os.ReadFile(path)
	if err := writeFileAtomic(path, data); err != nil {
		return toolError(fmt.Sprintf("write_file: %v", err))
	}
	e.recordFileBlame(ctx, path, string(oldBytes), string(data))
	payload, _ := json.Marshal(writeFileOutput{Path: args.Path, BytesWritten: len(data)})
	return ToolResult{Output: string(payload)}
}

type fileEdit struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

type editFileArgs struct {
	Path  string     `json:"path"`
	Edits []fileEdit `json:"edits"`
}

type editFileOutput struct {
	Path         string `json:"path"`
	EditsApplied int    `json:"editsApplied"`
	BytesWritten int    `json:"bytesWritten"`
}

func (e *ToolExecutor) runEditFile(ctx context.Context, raw json.RawMessage) ToolResult {
	var args editFileArgs
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolError(err.Error())
	}
	if strings.TrimSpace(args.Path) == "" {
		return toolError("edit_file: path is required")
	}
	if len(args.Edits) == 0 || len(args.Edits) > maxEditCount {
		return toolError("edit_file: edits must contain 1-1000 entries")
	}
	for i, edit := range args.Edits {
		if edit.OldText == "" || strings.ContainsRune(edit.OldText, 0) {
			return toolError(fmt.Sprintf("edit_file: edit %d has invalid oldText", i))
		}
	}
	if denied, msg := e.authorize(ctx, PermissionRequest{Action: "write_file", Target: args.Path}); denied {
		return toolDenied(msg)
	}
	path, err := e.workspacePath(args.Path)
	if err != nil {
		return toolError(err.Error())
	}
	info, err := os.Stat(path)
	if err != nil {
		return toolError(fmt.Sprintf("edit_file: %v", err))
	}
	if !info.Mode().IsRegular() {
		return toolError("edit_file: path is not a regular file")
	}
	if info.Size() > maxEditFileBytes {
		return toolError("edit_file: file exceeds size limit")
	}
	oldContent, err := os.ReadFile(path)
	if err != nil {
		return toolError(fmt.Sprintf("edit_file: %v", err))
	}
	content := string(oldContent)
	for i, edit := range args.Edits {
		count := strings.Count(content, edit.OldText)
		if count == 0 {
			return toolError(fmt.Sprintf("edit_file: edit %d oldText not found", i))
		}
		if count > 1 {
			return toolError(fmt.Sprintf("edit_file: edit %d oldText matches multiple locations", i))
		}
		content = strings.Replace(content, edit.OldText, edit.NewText, 1)
		if len(content) > maxWriteFileBytes {
			return toolError("edit_file: result exceeds size limit")
		}
	}
	if err := writeFileAtomic(path, []byte(content)); err != nil {
		return toolError(fmt.Sprintf("edit_file: %v", err))
	}
	e.recordFileBlame(ctx, path, string(oldContent), content)
	payload, _ := json.Marshal(editFileOutput{
		Path:         args.Path,
		EditsApplied: len(args.Edits),
		BytesWritten: len(content),
	})
	return ToolResult{Output: string(payload)}
}

// writeFileAtomic writes via temp file + fsync + rename, creating parent
// directories and preserving the existing file mode when overwriting.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent directory: %w", err)
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("path is not a regular file")
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gg-write-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return fmt.Errorf("set temp file mode: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace file: %w", err)
	}
	return nil
}

func truncateUTF8Bytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 0 {
		return ""
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
