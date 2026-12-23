package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

const (
	maxReadFileLines      = 800
	maxReadFileBytes      = 45 * 1024
	maxWriteFileBytes     = 16 << 20
	maxEditFileBytes      = 16 << 20
	maxEditCount          = 1000
	maxCommandOutputBytes = 256 * 1024
	defaultCommandTimeout = 120 * time.Second
	maxCommandTimeout     = 10 * time.Minute
	minCommandTimeout     = 100 * time.Millisecond
)

// ToolDefinition is the schema advertised to future model tool-calling.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// BuiltinToolDefinitions returns the schemas for the implemented built-in tools.
func BuiltinToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "read_file",
			Description: "Read a text file in pages. Maximum 800 lines or 45 KiB per call.",
			Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["path"],"properties":{"path":{"type":"string"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":800}}}`),
		},
		{
			Name:        "write_file",
			Description: "Atomically create or overwrite a file with the given UTF-8 content.",
			Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["path","content"],"properties":{"path":{"type":"string"},"content":{"type":"string"}}}`),
		},
		{
			Name:        "edit_file",
			Description: "Atomically apply exact, uniquely matching text replacements to a file.",
			Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["path","edits"],"properties":{"path":{"type":"string"},"edits":{"type":"array","minItems":1,"items":{"type":"object","additionalProperties":false,"required":["oldText","newText"],"properties":{"oldText":{"type":"string","minLength":1},"newText":{"type":"string"}}}}}}`),
		},
		{
			Name:        "run_command",
			Description: "Run a command through the configured execution shell and return exit code, stdout, and stderr.",
			Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command"],"properties":{"command":{"type":"string"},"cwd":{"type":"string"},"timeoutMs":{"type":"integer","minimum":100,"maximum":600000}}}`),
		},
	}
}

type PermissionApprover func(ctx context.Context, req PermissionRequest, decision Decision) (bool, error)

type ToolExecutorOptions struct {
	Workspace     string
	Permissions   *PermissionEngine
	Approver      PermissionApprover
	Shell         string
	ShellResolver ShellResolverOptions
	Sandbox       *Sandbox
	Now           func() time.Time
	PlanOnly      bool // session mode "plan": deny all mutating tools
	// ExtraWorkspaceRoots are additional directories mounted by --add-dir.
	ExtraWorkspaceRoots []string
	// ChildEnv is merged into run_command child environments (e.g. GG_LS_ADDRESS,
	// GG_CSRF_TOKEN from gg server). Per-turn values come via WithToolEnv.
	ChildEnv map[string]string
	// Provenance records Agent Blame hunks for successful file mutations.
	Provenance *ProvenanceStore
	// AllowNonWorkspace permits file tools to target paths outside workspace
	// and mounted roots (settings.allowNonWorkspaceAccess).
	AllowNonWorkspace bool
}

// ToolExecutor runs built-in tools gated by the permission engine and optional
// approval callback, executing commands through the configured shell.
type ToolExecutor struct {
	workspace         string
	permissions       *PermissionEngine
	approver          PermissionApprover
	shell             string
	shellResolver     ShellResolverOptions
	sandbox           *Sandbox
	now               func() time.Time
	planOnly          atomic.Bool
	extraRoots        []string
	childEnv          map[string]string
	provenance        *ProvenanceStore
	allowNonWorkspace bool
}

func NewToolExecutor(opts ToolExecutorOptions) (*ToolExecutor, error) {
	ws := strings.TrimSpace(opts.Workspace)
	if ws == "" {
		return nil, fmt.Errorf("%w: workspace is required", ErrInvalidInput)
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return nil, fmt.Errorf("daemon: resolve workspace: %w", err)
	}
	if opts.Permissions == nil {
		return nil, fmt.Errorf("%w: permission engine is required", ErrInvalidInput)
	}
	shell := strings.TrimSpace(opts.Shell)
	if shell == "" {
		shell = "auto"
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	var extraRoots []string
	for _, raw := range opts.ExtraWorkspaceRoots {
		r := strings.TrimSpace(raw)
		if r == "" {
			continue
		}
		absRoot, err := filepath.Abs(r)
		if err != nil {
			return nil, fmt.Errorf("daemon: resolve extra root: %w", err)
		}
		extraRoots = append(extraRoots, resolveSymlinksBestEffort(absRoot))
	}
	planOnly := opts.PlanOnly
	ex := &ToolExecutor{
		workspace:         resolveSymlinksBestEffort(abs),
		permissions:       opts.Permissions,
		approver:          opts.Approver,
		shell:             shell,
		shellResolver:     opts.ShellResolver,
		sandbox:           opts.Sandbox,
		now:               now,
		extraRoots:        extraRoots,
		childEnv:          copyStringMap(opts.ChildEnv),
		provenance:        opts.Provenance,
		allowNonWorkspace: opts.AllowNonWorkspace,
	}
	ex.planOnly.Store(planOnly)
	return ex, nil
}

// SetPlanOnly toggles read-only plan mode at runtime (TUI mode cycling).
func (e *ToolExecutor) SetPlanOnly(v bool) { e.planOnly.Store(v) }

type toolEnvContextKey struct{}

// WithToolEnv attaches per-turn environment variables (GG_CONVERSATION_ID,
// GG_PROJECT_ID) that run_command injects into child processes.
func WithToolEnv(ctx context.Context, env map[string]string) context.Context {
	if len(env) == 0 {
		return ctx
	}
	return context.WithValue(ctx, toolEnvContextKey{}, copyStringMap(env))
}

func toolEnvFromContext(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	env, _ := ctx.Value(toolEnvContextKey{}).(map[string]string)
	return env
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// mergedCommandEnv overlays ChildEnv then per-turn context env on os.Environ.
func (e *ToolExecutor) mergedCommandEnv(ctx context.Context) []string {
	base := os.Environ()
	overlay := make(map[string]string, len(e.childEnv)+4)
	for k, v := range e.childEnv {
		overlay[k] = v
	}
	for k, v := range toolEnvFromContext(ctx) {
		overlay[k] = v
	}
	if len(overlay) == 0 {
		return base
	}
	canon := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}
	canonOverlay := make(map[string]string, len(overlay))
	for k, v := range overlay {
		canonOverlay[canon(k)] = v
	}
	out := make([]string, 0, len(base)+len(overlay))
	for _, kv := range base {
		idx := strings.IndexByte(kv, '=')
		if idx > 0 {
			if _, ok := canonOverlay[canon(kv[:idx])]; ok {
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range overlay {
		out = append(out, k+"="+v)
	}
	return out
}

type ToolCall struct {
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type ToolResult struct {
	CallID  string `json:"callId,omitempty"`
	Name    string `json:"name"`
	Output  string `json:"output"`
	IsError bool   `json:"isError"`
	Denied  bool   `json:"denied,omitempty"`
}

// Execute runs one tool call. Validation, permission, and execution failures
// are returned as error/denied ToolResults rather than panicking.
func (e *ToolExecutor) Execute(ctx context.Context, call ToolCall) ToolResult {
	if ctx == nil {
		ctx = context.Background()
	}
	name := strings.TrimSpace(call.Name)
	var res ToolResult
	if e.planOnly.Load() && mutatingTool(name) {
		res = toolError(fmt.Sprintf("plan mode: %s is blocked in read-only planning mode", name))
		res.CallID = call.ID
		res.Name = call.Name
		res.Denied = true
		return res
	}
	switch name {
	case "read_file":
		res = e.runReadFile(ctx, call.Arguments)
	case "write_file":
		res = e.runWriteFile(ctx, call.Arguments)
	case "edit_file":
		res = e.runEditFile(ctx, call.Arguments)
	case "run_command":
		res = e.runCommand(ctx, call.Arguments)
	default:
		res = toolError(fmt.Sprintf("unknown tool %q", call.Name))
	}
	res.CallID = call.ID
	res.Name = call.Name
	return res
}

// RunToolCalls executes calls sequentially, appending each result to the
// conversation's JSONL transcript as a tool entry.
func (e *ToolExecutor) RunToolCalls(ctx context.Context, store *Store, conversationID string, calls []ToolCall) ([]ToolResult, error) {
	results := make([]ToolResult, 0, len(calls))
	var appendErrs []error
	for _, call := range calls {
		res := e.Execute(ctx, call)
		results = append(results, res)
		if store != nil && strings.TrimSpace(conversationID) != "" {
			payload, err := json.Marshal(res)
			if err != nil {
				appendErrs = append(appendErrs, err)
				continue
			}
			text := "tool result: " + string(payload)
			if _, err := store.AppendTranscript(conversationID, "tool", text); err != nil {
				appendErrs = append(appendErrs, err)
			}
		}
	}
	return results, errors.Join(appendErrs...)
}

func toolError(msg string) ToolResult {
	return ToolResult{Output: msg, IsError: true}
}

func toolDenied(msg string) ToolResult {
	return ToolResult{Output: msg, IsError: true, Denied: true}
}

func decodeToolArgs(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: invalid tool arguments: %v", ErrInvalidInput, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("%w: trailing data in tool arguments", ErrInvalidInput)
	}
	return nil
}

// authorize evaluates the request and, for Ask decisions, invokes the approver.
// Any evaluation error fails closed.
func (e *ToolExecutor) authorize(ctx context.Context, req PermissionRequest) (denied bool, message string) {
	decision, err := e.permissions.Evaluate(req)
	if err != nil {
		return true, fmt.Sprintf("permission check failed for %s(%s): %v", req.Action, req.Target, err)
	}
	switch decision.Effect {
	case PermissionAllow:
		return false, ""
	case PermissionDeny:
		return true, fmt.Sprintf("permission denied for %s(%s): matched %s rule %s", req.Action, req.Target, decision.Scope, decision.Rule)
	case PermissionAsk:
		if e.approver == nil {
			return true, fmt.Sprintf("approval required for %s(%s): %s", req.Action, req.Target, decision.Reason)
		}
		approved, err := e.approver(ctx, req, decision)
		if err != nil {
			return true, fmt.Sprintf("approval failed for %s(%s): %v", req.Action, req.Target, err)
		}
		if !approved {
			return true, fmt.Sprintf("approval denied for %s(%s)", req.Action, req.Target)
		}
		return false, ""
	default:
		return true, fmt.Sprintf("permission check failed for %s(%s): unknown decision", req.Action, req.Target)
	}
}

// workspacePath resolves a tool path relative to the canonical workspace and
// follows existing symlinks (matching permission-engine canonicalization).
func (e *ToolExecutor) workspacePath(target string) (string, error) {
	t := strings.TrimSpace(target)
	if t == "" || strings.ContainsRune(t, 0) {
		return "", fmt.Errorf("%w: invalid path", ErrInvalidInput)
	}
	var joined string
	if filepath.IsAbs(t) {
		joined = t
	} else {
		joined = filepath.Join(e.workspace, t)
	}
	abs, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("%w: invalid path", ErrInvalidInput)
	}
	resolved := resolveSymlinksBestEffort(abs)
	if !e.allowNonWorkspace && !e.withinWorkspaceRoots(resolved) {
		return "", fmt.Errorf("%w: path is outside the workspace (set allowNonWorkspaceAccess=true or use --add-dir)", ErrInvalidInput)
	}
	return resolved, nil
}

func (e *ToolExecutor) withinWorkspaceRoots(path string) bool {
	for _, root := range append([]string{e.workspace}, e.extraRoots...) {
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}
