package servercmd

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/diag"
	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

type turnRequest struct {
	Workspace       string `json:"workspace,omitempty"`
	ConversationID  string `json:"conversationId,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	Prompt          string `json:"prompt"`
	Model           string `json:"model,omitempty"`
	Mode            string `json:"mode,omitempty"`
	Offline         bool   `json:"offline,omitempty"`
	Sandbox         bool   `json:"sandbox,omitempty"`
	SkipPermissions bool   `json:"skipPermissions,omitempty"`
}

type turnResponse struct {
	Result *daemon.TurnResult `json:"result,omitempty"`
	Error  string             `json:"error,omitempty"`
}

type turnRuntime struct {
	workspace string
	store     *daemon.Store
	csrf      string
	runMu     sync.Mutex

	initMu      sync.Mutex
	inited      bool
	registry    *daemon.ModelRegistry
	v           *vault.Vault
	settings    daemon.CLISettings
	compaction  daemon.CompactionConfig
	perms       *daemon.PermissionEngine
	checkpoints *daemon.CheckpointEngine
	provenance  *daemon.ProvenanceStore
}

func newTurnRuntime(workspace string, store *daemon.Store, csrf string) (*turnRuntime, error) {
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace: %w", err)
	}
	return &turnRuntime{workspace: abs, store: store, csrf: csrf}, nil
}

func (r *turnRuntime) ensureInit() error {
	r.initMu.Lock()
	defer r.initMu.Unlock()
	if r.inited {
		return nil
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return err
	}
	v, err := vault.New(vault.Options{})
	if err != nil {
		return err
	}
	if err := v.Unlock(nil); err != nil {
		return err
	}
	sf, err := daemon.OpenCLISettings(daemon.CLISettingsOptions{})
	if err != nil {
		return err
	}
	settings, err := sf.Load()
	if err != nil {
		return err
	}
	compaction, err := settings.Compaction().Normalize()
	if err != nil {
		return err
	}
	trust, err := daemon.OpenWorkspaceTrust(daemon.WorkspaceTrustOptions{})
	if err != nil {
		return err
	}
	perms, err := daemon.NewPermissionEngine(r.workspace, daemon.PermissionEngineOptions{Trust: trust})
	if err != nil {
		return err
	}
	cp, err := daemon.NewCheckpointEngine(daemon.CheckpointEngineOptions{
		Store: r.store, Workspace: r.workspace,
		MaxCount: settings.Checkpoints.MaxCount, RetentionDays: settings.Checkpoints.RetentionDays,
	})
	if err != nil {
		return err
	}
	var prov *daemon.ProvenanceStore
	if settings.AgentBlame.BlameEnabled() {
		prov, err = daemon.OpenProvenance(daemon.ProvenanceOptions{})
		if err != nil {
			return err
		}
	}
	r.registry, r.v, r.settings, r.compaction, r.perms, r.checkpoints, r.provenance = reg, v, settings, compaction, perms, cp, prov
	r.inited = true
	return nil
}

// Close releases the runtime's provenance database.
func (r *turnRuntime) Close() error {
	if r.provenance != nil {
		return r.provenance.Close()
	}
	return nil
}

func csrfMatches(configured, provided string) bool {
	a := sha256.Sum256([]byte(configured))
	b := sha256.Sum256([]byte(provided))
	return configured != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

func (r *turnRuntime) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			diag.LogCrash("server.turn", rec)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(turnResponse{Error: "internal error"})
		}
	}()
	writeErr := func(status int, msg string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(turnResponse{Error: msg})
	}
	if req.Method != http.MethodPost {
		writeErr(http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !csrfMatches(r.csrf, req.Header.Get("X-Gandhi-CSRF-Token")) {
		writeErr(http.StatusForbidden, "invalid or missing CSRF token")
		return
	}
	if ct := req.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		writeErr(http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	req.Body = http.MaxBytesReader(w, req.Body, 16<<20)
	var in turnRequest
	dec := json.NewDecoder(req.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeErr(http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(in.Prompt) == "" {
		writeErr(http.StatusBadRequest, "prompt is required")
		return
	}
	if strings.TrimSpace(in.Workspace) != "" {
		abs, err := filepath.Abs(in.Workspace)
		if err != nil || abs != r.workspace {
			writeErr(http.StatusConflict, "workspace does not match server workspace")
			return
		}
	}
	if err := r.ensureInit(); err != nil {
		writeErr(http.StatusInternalServerError, err.Error())
		return
	}
	// The HTTP request may only request the restrictive plan mode or the
	// server's own configured mode; privilege-granting modes (accept-edits/auto)
	// are never client-selectable over the shared CSRF token.
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(r.settings.AgentMode))
		if mode == "" {
			mode = "default"
		}
	}
	if mode != "plan" && mode != "default" {
		writeErr(http.StatusBadRequest, "mode is not allowed on the server turn endpoint")
		return
	}
	r.runMu.Lock()
	defer r.runMu.Unlock()
	settings := r.settings
	preset := strings.ToLower(strings.TrimSpace(settings.ToolPermission))
	if preset == "" {
		preset = "request-review"
	}
	var sandbox *daemon.Sandbox
	if in.Sandbox {
		var err error
		sandbox, err = daemon.NewSandbox(daemon.SandboxOptions{Workspace: r.workspace})
		if err != nil {
			writeErr(http.StatusBadRequest, err.Error())
			return
		}
		defer sandbox.Close()
	}
	planOnly := mode == "plan"
	var approver daemon.PermissionApprover
	if preset != "request-review" || mode != "default" {
		approver = func(_ context.Context, _ daemon.PermissionRequest, d daemon.Decision) (bool, error) {
			if preset == "strict" {
				return false, nil
			}
			if preset == "always-proceed" {
				return true, nil
			}
			if planOnly && d.Action == "read_file" {
				return true, nil
			}
			if preset == "proceed-in-sandbox" && sandbox != nil {
				return true, nil
			}
			switch mode {
			case "accept-edits":
				return d.Action == "write_file", nil
			case "auto":
				return sandbox != nil, nil
			}
			return false, nil
		}
	}
	shell := strings.TrimSpace(settings.Shell)
	if shell == "" {
		shell = "auto"
	}
	tools, err := daemon.NewToolExecutor(daemon.ToolExecutorOptions{
		Workspace: r.workspace, Permissions: r.perms, Approver: approver, Shell: shell, Sandbox: sandbox,
		PlanOnly: planOnly, Provenance: r.provenance, AllowNonWorkspace: settings.AllowNonWorkspace,
	})
	if err != nil {
		writeErr(http.StatusInternalServerError, err.Error())
		return
	}
	agent, err := daemon.NewAgent(daemon.AgentOptions{
		Store: r.store, Models: r.registry, Chat: r.v, Tools: tools, Checkpoints: r.checkpoints,
		Compaction: r.compaction, SpendCaps: settings.SpendCaps, LocalMaxConcurrency: settings.LocalMaxConcurrency,
	})
	if err != nil {
		writeErr(http.StatusInternalServerError, err.Error())
		return
	}
	res, err := agent.RunTurn(req.Context(), daemon.TurnInput{
		ConversationID: in.ConversationID, ProjectID: in.ProjectID, Prompt: in.Prompt,
		Model: in.Model, Offline: in.Offline,
	})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, daemon.ErrInvalidInput) || errors.Is(err, daemon.ErrOfflineBlocked) || errors.Is(err, daemon.ErrSpendCapPaused) || errors.Is(err, daemon.ErrCompactionPause) {
			status = http.StatusBadRequest
		}
		writeErr(status, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(turnResponse{Result: &res})
}

func currentWorkspace() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}
