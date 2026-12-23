// Package acpcmd implements the `gg acp` Agent Client Protocol stdio server
// (FSD §3.1: ACP stdio server with session/fork, PAYG cost metadata, Auto mode).
package acpcmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/diag"
	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const maxACPMessageBytes = 4 << 20

const usageText = `Usage: gg acp

Starts the Agent Client Protocol (ACP) JSON-RPC 2.0 stdio server.
Messages are newline-delimited JSON-RPC on stdin/stdout; logs go to stderr.
`

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type sessionKey struct{}

type sessionState struct {
	id     string
	agent  *daemon.Agent
	cancel context.CancelFunc
	always bool
	runMu  sync.Mutex
}

type server struct {
	cwd         string
	stdout      io.Writer
	stderr      io.Writer
	store       *daemon.Store
	registry    *daemon.ModelRegistry
	chat        daemon.ChatClient
	tools       *daemon.ToolExecutor
	checkpoints *daemon.CheckpointEngine
	compaction  daemon.CompactionConfig
	spendCaps   daemon.SpendCaps
	localMax    int

	writeMu  sync.Mutex
	nextID   atomic.Int64
	pendMu   sync.Mutex
	pending  map[string]chan *rpcMessage
	sessMu   sync.Mutex
	sessions map[string]*sessionState
	wg       sync.WaitGroup
	sem      chan struct{}
	failed   atomic.Bool
}

func (s *server) send(v any) {
	if s.failed.Load() {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintf(s.stderr, "gg acp: marshal: %v\n", err)
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.stdout.Write(append(data, '\n')); err != nil {
		s.failed.Store(true)
		fmt.Fprintf(s.stderr, "gg acp: write failed: %v\n", err)
	}
}

func (s *server) sendResult(id json.RawMessage, result any) {
	raw, err := json.Marshal(result)
	if err != nil {
		s.send(rpcMessage{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32603, Message: "internal error"}})
		return
	}
	s.send(rpcMessage{JSONRPC: "2.0", ID: id, Result: raw})
}

func (s *server) sendError(id json.RawMessage, code int, msg string) {
	s.send(rpcMessage{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}})
}

func (s *server) notify(method string, params any) {
	raw, err := json.Marshal(params)
	if err != nil {
		return
	}
	s.send(rpcMessage{JSONRPC: "2.0", Method: method, Params: raw})
}

// Run serves ACP until stdin reaches EOF.
func Run(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	for _, a := range args {
		if a == "-h" || a == "--help" || a == "help" {
			fmt.Fprint(stdout, usageText)
			return 0
		}
	}
	if len(args) > 0 {
		fmt.Fprintf(stderr, "gg acp: unexpected argument %q\n\n%s", args[0], usageText)
		return 2
	}
	if strings.TrimSpace(cwd) == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "gg acp: %v\n", err)
			return 1
		}
		cwd = wd
	}
	s, closers, err := setupServer(cwd, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gg acp: %v\n", err)
		return 1
	}
	defer func() {
		for _, c := range closers {
			_ = c()
		}
	}()
	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 64*1024), maxACPMessageBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			s.send(rpcMessage{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
			continue
		}
		if msg.Method == "" {
			s.routeResponse(&msg)
			continue
		}
		select {
		case s.sem <- struct{}{}:
		case <-time.After(5 * time.Second):
			s.sendError(msg.ID, -32000, "server busy")
			continue
		}
		cp := msg
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { <-s.sem }()
			defer func() {
				if r := recover(); r != nil {
					diag.LogCrash("acp", r)
					if len(cp.ID) > 0 {
						s.sendError(cp.ID, -32603, "internal error")
					}
				}
			}()
			s.handleRequest(&cp)
		}()
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(stderr, "gg acp: read: %v\n", err)
		s.cancelAll()
		s.wg.Wait()
		return 1
	}
	s.cancelAll()
	s.wg.Wait()
	if s.failed.Load() {
		return 1
	}
	return 0
}

func setupServer(cwd string, stdout, stderr io.Writer) (*server, []func() error, error) {
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		return nil, nil, err
	}
	var closers []func() error
	closers = append(closers, store.Close)
	fail := func(err error) (*server, []func() error, error) {
		for _, c := range closers {
			_ = c()
		}
		return nil, nil, err
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return fail(err)
	}
	v, err := vault.New(vault.Options{})
	if err != nil {
		return fail(err)
	}
	if err := v.Unlock(nil); err != nil {
		return fail(err)
	}
	settingsFile, err := daemon.OpenCLISettings(daemon.CLISettingsOptions{})
	if err != nil {
		return fail(err)
	}
	settings, err := settingsFile.Load()
	if err != nil {
		return fail(err)
	}
	compaction, err := settings.Compaction().Normalize()
	if err != nil {
		return fail(err)
	}
	trust, err := daemon.OpenWorkspaceTrust(daemon.WorkspaceTrustOptions{})
	if err != nil {
		return fail(err)
	}
	perms, err := daemon.NewPermissionEngine(cwd, daemon.PermissionEngineOptions{Trust: trust})
	if err != nil {
		return fail(err)
	}
	s := &server{
		cwd: cwd, stdout: stdout, stderr: stderr, store: store, registry: reg, chat: v,
		compaction: compaction, spendCaps: settings.SpendCaps, localMax: settings.LocalMaxConcurrency,
		pending: map[string]chan *rpcMessage{}, sessions: map[string]*sessionState{},
		sem: make(chan struct{}, 32),
	}
	prov, err := daemon.OpenProvenance(daemon.ProvenanceOptions{})
	if err != nil {
		return fail(err)
	}
	closers = append(closers, prov.Close)
	ex, err := daemon.NewToolExecutor(daemon.ToolExecutorOptions{
		Workspace: cwd, Permissions: perms, Approver: s.approve, Shell: firstNonEmpty(settings.Shell, "auto"),
		Provenance: prov, AllowNonWorkspace: settings.AllowNonWorkspace,
	})
	if err != nil {
		return fail(err)
	}
	cp, err := daemon.NewCheckpointEngine(daemon.CheckpointEngineOptions{Store: store, Workspace: cwd})
	if err != nil {
		return fail(err)
	}
	s.tools = ex
	s.checkpoints = cp
	return s, closers, nil
}

func firstNonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func (s *server) newAgentForSession(sid string) (*daemon.Agent, error) {
	return daemon.NewAgent(daemon.AgentOptions{
		Store: s.store, Models: s.registry, Chat: s.chat, Tools: s.tools, Checkpoints: s.checkpoints,
		Compaction: s.compaction, SpendCaps: s.spendCaps, LocalMaxConcurrency: s.localMax,
		OnEvent: func(ev daemon.TurnEvent) { s.emitSessionUpdate(sid, ev) },
	})
}

func (s *server) emitSessionUpdate(sid string, ev daemon.TurnEvent) {
	switch ev.Type {
	case daemon.EventToolCall:
		s.notify("session/update", map[string]any{
			"sessionId": sid,
			"update": map[string]any{
				"sessionUpdate": "tool_call", "toolCallId": ev.ToolCallID, "title": ev.ToolName, "kind": "other", "status": "pending",
			},
		})
	case daemon.EventToolResult:
		status := "completed"
		if ev.ToolIsError || ev.ToolDenied {
			status = "failed"
		}
		s.notify("session/update", map[string]any{
			"sessionId": sid,
			"update": map[string]any{
				"sessionUpdate": "tool_call_update", "toolCallId": ev.ToolCallID, "status": status,
			},
		})
	case daemon.EventTurnFinished:
		if ev.Error == "" && ev.Text != "" {
			s.notify("session/update", map[string]any{
				"sessionId": sid,
				"update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": ev.Text},
				},
			})
		}
	}
}

func (s *server) cancelAll() {
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	for _, st := range s.sessions {
		if st.cancel != nil {
			st.cancel()
		}
	}
}

// approve is the ToolExecutor PermissionApprover for Ask decisions: sends
// session/request_permission to the ACP client and waits for its response.
func (s *server) approve(ctx context.Context, req daemon.PermissionRequest, d daemon.Decision) (bool, error) {
	sid, _ := ctx.Value(sessionKey{}).(string)
	if sid == "" {
		return false, nil
	}
	s.sessMu.Lock()
	st := s.sessions[sid]
	s.sessMu.Unlock()
	if st != nil && st.always {
		return true, nil
	}
	id := fmt.Sprintf("perm-%d", s.nextID.Add(1))
	idRaw, _ := json.Marshal(id)
	key := string(idRaw)
	ch := make(chan *rpcMessage, 1)
	s.pendMu.Lock()
	s.pending[key] = ch
	s.pendMu.Unlock()
	defer func() {
		s.pendMu.Lock()
		delete(s.pending, key)
		s.pendMu.Unlock()
	}()
	s.send(rpcMessage{
		JSONRPC: "2.0", ID: idRaw, Method: "session/request_permission",
		Params: mustRaw(map[string]any{
			"sessionId": sid,
			"toolCall":  map[string]any{"toolCallId": "perm", "title": req.Action + "(" + req.Target + ")", "kind": "other"},
			"options": []map[string]any{
				{"optionId": "allow_once", "name": "Allow once", "kind": "allow_once"},
				{"optionId": "allow_always", "name": "Allow always", "kind": "allow_always"},
				{"optionId": "reject_once", "name": "Reject", "kind": "reject_once"},
			},
		}),
	})
	select {
	case msg := <-ch:
		if msg == nil || msg.Error != nil {
			return false, nil
		}
		var res struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		if err := json.Unmarshal(msg.Result, &res); err != nil || res.Outcome.Outcome != "selected" {
			return false, nil
		}
		switch res.Outcome.OptionID {
		case "allow_once":
			return true, nil
		case "allow_always":
			s.sessMu.Lock()
			if st := s.sessions[sid]; st != nil {
				st.always = true
			}
			s.sessMu.Unlock()
			return true, nil
		}
		return false, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (s *server) routeResponse(msg *rpcMessage) {
	key := string(msg.ID)
	s.pendMu.Lock()
	ch := s.pending[key]
	s.pendMu.Unlock()
	if ch != nil {
		select {
		case ch <- msg:
		default:
		}
	}
}

func mustRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func (s *server) handleRequest(msg *rpcMessage) {
	switch msg.Method {
	case "initialize":
		s.sendResult(msg.ID, map[string]any{
			"protocolVersion":   1,
			"agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": map[string]any{"fork": map[string]any{}}},
			"agentInfo":         map[string]any{"name": "gandhi-gravity", "version": "0.1.0"},
		})
	case "session/new":
		s.handleSessionNew(msg)
	case "session/fork":
		s.handleSessionFork(msg)
	case "session/load":
		s.handleSessionLoad(msg)
	case "session/prompt":
		s.handleSessionPrompt(msg)
	case "session/cancel":
		s.handleSessionCancel(msg)
	default:
		if len(msg.ID) > 0 {
			s.sendError(msg.ID, -32601, "method not found")
		}
	}
}

func (s *server) handleSessionNew(msg *rpcMessage) {
	var p struct {
		Cwd   string `json:"cwd"`
		Model string `json:"model"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	if strings.TrimSpace(p.Cwd) != "" {
		same, err := filepath.Abs(p.Cwd)
		if err != nil || same != mustAbs(s.cwd) {
			s.sendError(msg.ID, -32602, "cwd must match the daemon workspace")
			return
		}
	}
	model := strings.TrimSpace(p.Model)
	if model == "" {
		model = "auto"
	}
	conv, err := s.store.CreateConversation(daemon.CreateConversationInput{Title: "ACP session", Model: model})
	if err != nil {
		s.sendError(msg.ID, -32602, err.Error())
		return
	}
	s.registerSession(conv.ID)
	s.sendResult(msg.ID, map[string]any{"sessionId": conv.ID})
}

func mustAbs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

func (s *server) registerSession(id string) {
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	if _, exists := s.sessions[id]; !exists {
		s.sessions[id] = &sessionState{id: id}
	}
}

func (s *server) handleSessionFork(msg *rpcMessage) {
	var p struct {
		SessionID       string `json:"sessionId"`
		ParentSessionID string `json:"parentSessionId"`
		ConversationID  string `json:"conversationId"`
		Model           string `json:"model"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	parent := firstNonEmpty(p.SessionID, firstNonEmpty(p.ParentSessionID, p.ConversationID))
	if parent == "" {
		s.sendError(msg.ID, -32602, "sessionId is required")
		return
	}
	parentConv, err := s.store.GetConversation(parent)
	if err != nil {
		s.sendError(msg.ID, -32602, "parent session not found")
		return
	}
	model := firstNonEmpty(p.Model, parentConv.Model)
	conv, err := s.store.CreateConversation(daemon.CreateConversationInput{
		Title: "ACP fork: " + parentConv.Title, Model: model, ParentConversationID: parentConv.ID,
	})
	if err != nil {
		s.sendError(msg.ID, -32602, err.Error())
		return
	}
	s.registerSession(conv.ID)
	s.sendResult(msg.ID, map[string]any{"sessionId": conv.ID})
}

func (s *server) handleSessionLoad(msg *rpcMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	if _, err := s.store.GetConversation(p.SessionID); err != nil {
		s.sendError(msg.ID, -32602, "session not found")
		return
	}
	s.registerSession(p.SessionID)
	s.sendResult(msg.ID, map[string]any{"sessionId": p.SessionID})
}

func (s *server) handleSessionCancel(msg *rpcMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	s.sessMu.Lock()
	st := s.sessions[p.SessionID]
	s.sessMu.Unlock()
	if st != nil && st.cancel != nil {
		st.cancel()
	}
}

func promptText(raw json.RawMessage) (string, error) {
	var direct string
	if err := json.Unmarshal(raw, &direct); err == nil {
		return strings.TrimSpace(direct), nil
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", fmt.Errorf("prompt must be a string or content blocks")
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n")), nil
}

func (s *server) handleSessionPrompt(msg *rpcMessage) {
	var p struct {
		SessionID string          `json:"sessionId"`
		Prompt    json.RawMessage `json:"prompt"`
		Model     string          `json:"model"`
	}
	if err := json.Unmarshal(msg.Params, &p); err != nil {
		s.sendError(msg.ID, -32602, "invalid params")
		return
	}
	text, err := promptText(p.Prompt)
	if err != nil || text == "" {
		s.sendError(msg.ID, -32602, "prompt text is required")
		return
	}
	conv, err := s.store.GetConversation(p.SessionID)
	if err != nil {
		s.sendError(msg.ID, -32602, "session not found")
		return
	}
	s.sessMu.Lock()
	st := s.sessions[p.SessionID]
	if st == nil {
		st = &sessionState{id: p.SessionID}
		s.sessions[p.SessionID] = st
	}
	s.sessMu.Unlock()
	st.runMu.Lock()
	defer st.runMu.Unlock()
	if st.agent == nil {
		agent, err := s.newAgentForSession(p.SessionID)
		if err != nil {
			s.sendError(msg.ID, -32603, err.Error())
			return
		}
		st.agent = agent
	}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), sessionKey{}, p.SessionID))
	s.sessMu.Lock()
	prevCancel := st.cancel
	st.cancel = cancel
	s.sessMu.Unlock()
	defer func() {
		cancel()
		s.sessMu.Lock()
		st.cancel = prevCancel
		s.sessMu.Unlock()
	}()
	in := daemon.TurnInput{ConversationID: conv.ID, Prompt: text, Model: firstNonEmpty(p.Model, "")}
	res, runErr := st.agent.RunTurn(ctx, in)
	result := map[string]any{
		"stopReason": "end_turn",
		"usage": map[string]any{
			"inputTokens":      res.Usage.InputTokens,
			"outputTokens":     res.Usage.OutputTokens,
			"reasoningTokens":  res.Usage.ReasoningTokens,
			"cacheReadTokens":  res.Usage.CacheReadTokens,
			"cacheWriteTokens": res.Usage.CacheWriteTokens,
			"costUsd":          res.CostUSD,
		},
		"costUsd":     res.CostUSD,
		"attribution": res.Attribution,
		"model":       res.ModelID,
	}
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) || ctx.Err() != nil {
			result["stopReason"] = "cancelled"
			s.sendResult(msg.ID, result)
			return
		}
		s.sendError(msg.ID, -32000, runErr.Error())
		return
	}
	s.sendResult(msg.ID, result)
}
