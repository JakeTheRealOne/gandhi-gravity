package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newToolTestExecutor(t *testing.T, workspace string, allow, ask, deny []string, approver PermissionApprover) (*ToolExecutor, permPaths) {
	t.Helper()
	eng, paths := newTestPermissionEngine(t, workspace)
	writePermFile(t, paths.global, allow, ask, deny)
	ex, err := NewToolExecutor(ToolExecutorOptions{
		Workspace:   workspace,
		Permissions: eng,
		Approver:    approver,
		Shell:       "auto",
	})
	if err != nil {
		t.Fatal(err)
	}
	return ex, paths
}

func callTool(t *testing.T, ex *ToolExecutor, name string, args any) ToolResult {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return ex.Execute(context.Background(), ToolCall{ID: "call-1", Name: name, Arguments: raw})
}

func decodeToolOutput(t *testing.T, res ToolResult, dst any) {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool returned error: %s", res.Output)
	}
	if err := json.Unmarshal([]byte(res.Output), dst); err != nil {
		t.Fatalf("tool output not JSON (%v): %s", err, res.Output)
	}
}

func TestReadFileToolPagination(t *testing.T) {
	ws := t.TempDir()
	ex, _ := newToolTestExecutor(t, ws, []string{"read_file(src/**)"}, nil, nil, nil)
	if err := os.MkdirAll(filepath.Join(ws, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i := 1; i <= 1000; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "big.txt"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	var page readFileOutput
	res := callTool(t, ex, "read_file", map[string]any{"path": "src/big.txt"})
	decodeToolOutput(t, res, &page)
	lines := strings.Split(page.Content, "\n")
	if len(lines) != 800 || lines[0] != "line 1" || lines[799] != "line 800" {
		t.Fatalf("page 1 lines=%d first=%q last=%q", len(lines), lines[0], lines[len(lines)-1])
	}
	if !page.HasMore || page.NextOffset != 800 {
		t.Fatalf("page 1 meta = %+v", page)
	}

	res = callTool(t, ex, "read_file", map[string]any{"path": "src/big.txt", "offset": page.NextOffset})
	decodeToolOutput(t, res, &page)
	lines = strings.Split(page.Content, "\n")
	if len(lines) != 200 || lines[0] != "line 801" || lines[199] != "line 1000" || page.HasMore {
		t.Fatalf("page 2 lines=%d first=%q last=%q hasMore=%v", len(lines), lines[0], lines[len(lines)-1], page.HasMore)
	}

	// Offset past EOF returns empty content.
	res = callTool(t, ex, "read_file", map[string]any{"path": "src/big.txt", "offset": 5000})
	decodeToolOutput(t, res, &page)
	if page.Content != "" || page.HasMore {
		t.Fatalf("eof page = %+v", page)
	}

	// Byte ceiling (45 KiB) paginates earlier than the line ceiling.
	var wide strings.Builder
	for i := 1; i <= 600; i++ {
		fmt.Fprintf(&wide, "%s\n", strings.Repeat("x", 100))
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "wide.txt"), []byte(wide.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	res = callTool(t, ex, "read_file", map[string]any{"path": "src/wide.txt"})
	decodeToolOutput(t, res, &page)
	if len(page.Content) > maxReadFileBytes {
		t.Fatalf("content bytes = %d > %d", len(page.Content), maxReadFileBytes)
	}
	if !page.HasMore || page.NextOffset != 456 || strings.Count(page.Content, "\n")+1 != 456 {
		t.Fatalf("byte page meta offset=%d next=%d lines=%d", page.Offset, page.NextOffset, strings.Count(page.Content, "\n")+1)
	}
	res = callTool(t, ex, "read_file", map[string]any{"path": "src/wide.txt", "offset": page.NextOffset})
	decodeToolOutput(t, res, &page)
	if page.HasMore || strings.Count(page.Content, "\n")+1 != 144 {
		t.Fatalf("byte page 2 lines=%d hasMore=%v", strings.Count(page.Content, "\n")+1, page.HasMore)
	}

	// Missing file / directory / invalid args.
	if res = callTool(t, ex, "read_file", map[string]any{"path": "src/missing.txt"}); !res.IsError {
		t.Fatal("expected error for missing file")
	}
	if res = callTool(t, ex, "read_file", map[string]any{"path": "src"}); !res.IsError {
		t.Fatal("expected error for directory")
	}
	if res = callTool(t, ex, "read_file", map[string]any{"path": "src/big.txt", "offset": -1}); !res.IsError {
		t.Fatal("expected error for negative offset")
	}
	if res = callTool(t, ex, "read_file", map[string]any{"path": "src/big.txt", "bogus": 1}); !res.IsError {
		t.Fatal("expected error for unknown arg")
	}
	// Path outside allow rule.
	if res = callTool(t, ex, "read_file", map[string]any{"path": "outside.txt"}); !res.Denied || !res.IsError {
		t.Fatalf("outside path result = %+v", res)
	}
}

func TestReadFilePermissionApprovals(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "src", "ask"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "ask", "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	approvals := 0
	var gotReq PermissionRequest
	var gotDecision Decision
	approver := func(ctx context.Context, req PermissionRequest, dec Decision) (bool, error) {
		approvals++
		gotReq = req
		gotDecision = dec
		return true, nil
	}
	ex, _ := newToolTestExecutor(t, ws, nil, []string{"read_file(src/ask/**)"}, nil, approver)
	var page readFileOutput
	res := callTool(t, ex, "read_file", map[string]any{"path": "src/ask/a.txt"})
	decodeToolOutput(t, res, &page)
	if page.Content != "hello" || approvals != 1 || gotReq.Action != "read_file" || gotDecision.Effect != PermissionAsk {
		t.Fatalf("approval flow: content=%q approvals=%d req=%+v dec=%+v", page.Content, approvals, gotReq, gotDecision)
	}

	// No approver -> denied with approval-required message.
	exNoApprover, _ := newToolTestExecutor(t, ws, nil, []string{"read_file(src/ask/**)"}, nil, nil)
	res = callTool(t, exNoApprover, "read_file", map[string]any{"path": "src/ask/a.txt"})
	if !res.Denied || !strings.Contains(res.Output, "approval required") {
		t.Fatalf("no approver result = %+v", res)
	}

	// Approver rejects / errors -> fail closed.
	for _, approveFn := range []PermissionApprover{
		func(context.Context, PermissionRequest, Decision) (bool, error) { return false, nil },
		func(context.Context, PermissionRequest, Decision) (bool, error) { return false, errors.New("boom") },
	} {
		ex2, _ := newToolTestExecutor(t, ws, nil, []string{"read_file(src/ask/**)"}, nil, approveFn)
		res = callTool(t, ex2, "read_file", map[string]any{"path": "src/ask/a.txt"})
		if !res.Denied || !res.IsError {
			t.Fatalf("rejected approval result = %+v", res)
		}
	}

	// Deny rule never reaches approver.
	denyApprover := func(context.Context, PermissionRequest, Decision) (bool, error) {
		t.Fatal("approver must not be called for deny")
		return true, nil
	}
	exDeny, _ := newToolTestExecutor(t, ws, []string{"read_file(*)"}, nil, []string{"read_file(src/ask/**)"}, denyApprover)
	res = callTool(t, exDeny, "read_file", map[string]any{"path": "src/ask/a.txt"})
	if !res.Denied || !strings.Contains(res.Output, "permission denied") {
		t.Fatalf("deny result = %+v", res)
	}

	// Permission config error fails closed.
	exErr, paths := newToolTestExecutor(t, ws, []string{"read_file(*)"}, nil, nil, approver)
	if err := os.WriteFile(paths.global, []byte("{bad json"), 0o600); err != nil {
		t.Fatal(err)
	}
	res = callTool(t, exErr, "read_file", map[string]any{"path": "src/ask/a.txt"})
	if !res.Denied || !strings.Contains(res.Output, "permission check failed") {
		t.Fatalf("config error result = %+v", res)
	}
}

func TestWriteAndEditFileTools(t *testing.T) {
	ws := t.TempDir()
	approver := func(context.Context, PermissionRequest, Decision) (bool, error) { return true, nil }
	ex, _ := newToolTestExecutor(t, ws, []string{"write_file(src/**)"}, nil, []string{"write_file(src/secret/**)"}, approver)

	var wout writeFileOutput
	res := callTool(t, ex, "write_file", map[string]any{"path": "src/nested/a.txt", "content": "alpha\nbeta\ngamma\n"})
	decodeToolOutput(t, res, &wout)
	if wout.BytesWritten != len("alpha\nbeta\ngamma\n") {
		t.Fatalf("write output = %+v", wout)
	}
	full := filepath.Join(ws, "src", "nested", "a.txt")
	content, err := os.ReadFile(full)
	if err != nil || string(content) != "alpha\nbeta\ngamma\n" {
		t.Fatalf("written content = %q, %v", string(content), err)
	}

	// Permission denied paths are not created.
	res = callTool(t, ex, "write_file", map[string]any{"path": "src/secret/x.txt", "content": "no"})
	if !res.Denied {
		t.Fatalf("secret write result = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(ws, "src", "secret", "x.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("denied write created a file")
	}
	if res = callTool(t, ex, "write_file", map[string]any{"path": "src/out.txt"}); !res.IsError {
		t.Fatal("missing content should error")
	}
	if res = callTool(t, ex, "write_file", map[string]any{"path": "src/out.txt", "content": ""}); res.IsError {
		t.Fatalf("empty content write = %+v", res)
	}

	// Multi-hunk edit succeeds atomically.
	var eout editFileOutput
	res = callTool(t, ex, "edit_file", map[string]any{
		"path": "src/nested/a.txt",
		"edits": []map[string]any{
			{"oldText": "alpha", "newText": "ALPHA"},
			{"oldText": "gamma", "newText": "GAMMA"},
		},
	})
	decodeToolOutput(t, res, &eout)
	if eout.EditsApplied != 2 {
		t.Fatalf("edit output = %+v", eout)
	}
	content, _ = os.ReadFile(full)
	if string(content) != "ALPHA\nbeta\nGAMMA\n" {
		t.Fatalf("edited content = %q", string(content))
	}

	// Failing later edit leaves the file untouched.
	before := string(content)
	res = callTool(t, ex, "edit_file", map[string]any{
		"path": "src/nested/a.txt",
		"edits": []map[string]any{
			{"oldText": "beta", "newText": "BETA"},
			{"oldText": "missing", "newText": "X"},
		},
	})
	if !res.IsError {
		t.Fatal("expected missing oldText error")
	}
	after, _ := os.ReadFile(full)
	if string(after) != before {
		t.Fatalf("failed edit modified file: %q", string(after))
	}

	// Ambiguous oldText (matches multiple locations) is rejected.
	if err := os.WriteFile(full, []byte("dup dup\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res = callTool(t, ex, "edit_file", map[string]any{
		"path":  "src/nested/a.txt",
		"edits": []map[string]any{{"oldText": "dup", "newText": "x"}},
	})
	if !res.IsError || !strings.Contains(res.Output, "multiple locations") {
		t.Fatalf("ambiguous edit result = %+v", res)
	}
	if content, _ = os.ReadFile(full); string(content) != "dup dup\n" {
		t.Fatalf("ambiguous edit modified file: %q", string(content))
	}
	if res = callTool(t, ex, "edit_file", map[string]any{"path": "src/nested/a.txt", "edits": []map[string]any{}}); !res.IsError {
		t.Fatal("empty edits should error")
	}
	if res = callTool(t, ex, "edit_file", map[string]any{"path": "src/nested/a.txt", "edits": []map[string]any{{"oldText": "", "newText": "x"}}}); !res.IsError {
		t.Fatal("empty oldText should error")
	}

	// edit_file is gated by write_file permission.
	res = callTool(t, ex, "edit_file", map[string]any{"path": "src/secret/a.txt", "edits": []map[string]any{{"oldText": "a", "newText": "b"}}})
	if !res.Denied {
		t.Fatalf("edit denied result = %+v", res)
	}

	// Preserve existing file mode when overwriting (POSIX only).
	if runtime.GOOS != "windows" {
		if err := os.Chmod(full, 0o600); err != nil {
			t.Fatal(err)
		}
		res = callTool(t, ex, "write_file", map[string]any{"path": "src/nested/a.txt", "content": "mode"})
		if res.IsError {
			t.Fatalf("overwrite failed: %+v", res)
		}
		info, _ := os.Stat(full)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %04o, want 0600", info.Mode().Perm())
		}
	}
}

func TestRunCommandTool(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	ex, _ := newToolTestExecutor(t, ws, []string{"command(echo *)", "command(exit *)"}, nil, []string{"command(rm *)"}, nil)

	var out runCommandOutput
	res := callTool(t, ex, "run_command", map[string]any{"command": "echo hello", "cwd": "sub"})
	decodeToolOutput(t, res, &out)
	if out.ExitCode != 0 || out.TimedOut || !strings.Contains(out.Stdout, "hello") || out.Shell == "" {
		t.Fatalf("run_command output = %+v", out)
	}
	if out.Cwd != filepath.Join(resolveSymlinksBestEffort(ws), "sub") && out.Cwd != filepath.Join(ws, "sub") {
		t.Fatalf("cwd = %q", out.Cwd)
	}

	// Nonzero exit is reported as tool error with exit code.
	res = callTool(t, ex, "run_command", map[string]any{"command": "exit 3"})
	if !res.IsError {
		t.Fatalf("exit 3 should be IsError")
	}
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil || out.ExitCode != 3 {
		t.Fatalf("exit 3 output = %q (%v)", res.Output, err)
	}

	// Denied command is not executed.
	res = callTool(t, ex, "run_command", map[string]any{"command": "rm -rf /"})
	if !res.Denied || strings.Contains(res.Output, "exitCode") {
		t.Fatalf("denied command result = %+v", res)
	}

	// Ask requires approver.
	asked := 0
	approver := func(ctx context.Context, req PermissionRequest, dec Decision) (bool, error) {
		asked++
		return true, nil
	}
	exAsk, _ := newToolTestExecutor(t, ws, nil, []string{"command(echo *)"}, nil, approver)
	res = callTool(t, exAsk, "run_command", map[string]any{"command": "echo approved"})
	decodeToolOutput(t, res, &out)
	if asked != 1 || !strings.Contains(out.Stdout, "approved") {
		t.Fatalf("approved command asked=%d out=%+v", asked, out)
	}

	// Validation.
	if res = callTool(t, ex, "run_command", map[string]any{"command": "   "}); !res.IsError {
		t.Fatal("empty command should error")
	}
	if res = callTool(t, ex, "run_command", map[string]any{"command": "echo hi", "timeoutMs": 10}); !res.IsError {
		t.Fatal("tiny timeout should error")
	}
	if res = callTool(t, ex, "run_command", map[string]any{"command": "echo hi", "cwd": ".."}); !res.IsError || !strings.Contains(res.Output, "workspace") {
		t.Fatalf("outside cwd result = %+v", res)
	}
	if res = callTool(t, ex, "run_command", map[string]any{"command": "echo hi", "bogus": true}); !res.IsError {
		t.Fatal("unknown arg should error")
	}

	// Shell resolution failure is an error result.
	exBadShell, _ := newToolTestExecutor(t, ws, []string{"command(*)"}, nil, nil, nil)
	exBadShell.shell = "bash"
	exBadShell.shellResolver = ShellResolverOptions{
		GOOS:     "linux",
		LookPath: func(string) (string, error) { return "", errors.New("missing") },
	}
	res = callTool(t, exBadShell, "run_command", map[string]any{"command": "echo hi"})
	if !res.IsError || !strings.Contains(res.Output, "not found") {
		t.Fatalf("bad shell result = %+v", res)
	}
}

func TestLimitedBuffer(t *testing.T) {
	b := &limitedBuffer{limit: 4}
	n, err := b.Write([]byte("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if b.String() != "abcd" || !b.truncated {
		t.Fatalf("buffer = %q truncated=%v", b.String(), b.truncated)
	}
	b2 := &limitedBuffer{limit: 4}
	_, _ = b2.Write([]byte("ab"))
	_, _ = b2.Write([]byte("cd"))
	if b2.truncated || b2.String() != "abcd" {
		t.Fatalf("within limit = %q truncated=%v", b2.String(), b2.truncated)
	}
}

func TestRunToolCallsRecordsTranscript(t *testing.T) {
	ws := t.TempDir()
	store := openTestStore(t, t.TempDir(), newClock())
	conv, err := store.CreateConversation(CreateConversationInput{Title: "tools"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "in.txt"), []byte("input data"), 0o600); err != nil {
		t.Fatal(err)
	}
	ex, _ := newToolTestExecutor(t, ws, []string{"read_file(*)", "write_file(*)"}, nil, nil, nil)
	rawRead, _ := json.Marshal(map[string]any{"path": "in.txt"})
	rawWrite, _ := json.Marshal(map[string]any{"path": "out.txt", "content": "written"})
	results, err := ex.RunToolCalls(context.Background(), store, conv.ID, []ToolCall{
		{ID: "1", Name: "read_file", Arguments: rawRead},
		{ID: "2", Name: "write_file", Arguments: rawWrite},
		{ID: "3", Name: "bogus", Arguments: json.RawMessage(`{}`)},
	})
	if err != nil {
		t.Fatalf("RunToolCalls: %v", err)
	}
	if len(results) != 3 || results[0].IsError || results[1].IsError || !results[2].IsError {
		t.Fatalf("results = %+v", results)
	}
	entries, err := store.ReadTranscript(conv.ID)
	if err != nil || len(entries) != 3 {
		t.Fatalf("transcript = %+v, %v", entries, err)
	}
	for i, e := range entries {
		if e.Role != "tool" || !strings.Contains(e.Text, "tool result:") {
			t.Fatalf("entry %d = %+v", i, e)
		}
	}
	if !strings.Contains(entries[0].Text, "input data") || !strings.Contains(entries[1].Text, "write_file") || !strings.Contains(entries[1].Text, "bytesWritten") {
		t.Fatalf("transcript content = %+v", entries)
	}
	if written, err := os.ReadFile(filepath.Join(ws, "out.txt")); err != nil || string(written) != "written" {
		t.Fatalf("written file = %q, %v", string(written), err)
	}
	// Missing conversation surfaces the transcript error while still returning results.
	_, err = ex.RunToolCalls(context.Background(), store, "00000000-0000-4000-8000-000000000000", []ToolCall{{Name: "read_file", Arguments: rawRead}})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing conversation err = %v", err)
	}
}

func TestBuiltinToolDefinitions(t *testing.T) {
	defs := BuiltinToolDefinitions()
	want := map[string]bool{"read_file": false, "write_file": false, "edit_file": false, "run_command": false}
	for _, d := range defs {
		if _, ok := want[d.Name]; !ok {
			t.Fatalf("unexpected tool definition %q", d.Name)
		}
		want[d.Name] = true
		var schema map[string]any
		if err := json.Unmarshal(d.Parameters, &schema); err != nil {
			t.Fatalf("%s parameters not JSON: %v", d.Name, err)
		}
		if schema["type"] != "object" || d.Description == "" {
			t.Fatalf("%s schema = %v", d.Name, schema)
		}
	}
	for name, seen := range want {
		if !seen {
			t.Fatalf("missing definition for %s", name)
		}
	}
	ex := &ToolExecutor{}
	res := ex.Execute(context.Background(), ToolCall{Name: "no_such_tool", Arguments: json.RawMessage(`{}`)})
	if !res.IsError || res.Name != "no_such_tool" {
		t.Fatalf("unknown tool result = %+v", res)
	}
	if _, err := NewToolExecutor(ToolExecutorOptions{Workspace: t.TempDir()}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("missing permissions err = %v", err)
	}
}
