// Package agentcmd implements headless `gg -p` prompt execution (PRD-CAP-020).
package agentcmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/slashcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/tui"
	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
	"golang.org/x/term"
)

const usageText = `Usage: gg -p <prompt> [flags]

  -p, --print, --prompt <text>    Run a single prompt non-interactively (headless).
  -i, --prompt-interactive <text> Run the prompt in the interactive TUI and keep it open.
  --alt-screen                    Use the alternate terminal screen in the TUI.
  --model <id>                    Model profile ID from models.json, or "auto" (default).
  -c, --continue                  Resume the most recent conversation in the local store.
  --conversation <id>             Continue an existing conversation by ID.
  --output-format <fmt>           text (default), json, or stream-json (NDJSON events after the turn).
  --input-format <fmt>            text (default), json, or stream-json (NDJSON user/prompt messages on stdin).
  --print-timeout <duration>      Timeout for the whole turn (e.g. 30s, 2m; 0 = none).
  --offline                       Block non-local providers (local runtimes only).
  --sandbox                       Confine run_command via Seatbelt / bubblewrap / AppContainer.
  --shell <shell>                 run_command shell: auto, pwsh, powershell, bash, zsh, wsl, or a path.
  --context-size <tokens>         Override the effective context ceiling (0 = use model profile).
  --auto-compact <85%|ask|off>    Compaction policy (default from settings.json: auto at 85%; ask prompts on a TTY, otherwise pauses).
  --max-spend <usd>               Ephemeral hard-pause session spend cap in USD (0 = off).
  --mode <mode>                   Session mode: default, accept-edits, auto, plan (default from settings.json).
  --effort <level>                Reasoning effort override: minimal, low, medium, high, xhigh, max.
  --thinking-budget <tokens>      Thinking token budget override (0 = off).
  --settings <json|path>          Ephemeral settings.json override (inline JSON object or file path).
  --project <id>                  Bind a new conversation to an existing project.
  --new-project                   Create a project for the current workspace and bind to it.
  --agent <name>                  Bind the session to a custom agent persona (.md prompt).
  --add-dir <path>                Mount an additional directory into the workspace boundary (repeatable).
  --log-file <path>               Append a run summary line to this log file.
  --no-server                     Force the embedded standalone process (default; accepted).
  --server                        Attach to gg server (turn runs in the server workspace).
  --json-schema <schema>          Require the model reply to be JSON matching this schema.
  --disable-slash-commands        Pass leading "/" prompts literally (disable the slash command runtime).
  --dangerously-skip-permissions  Auto-approve Ask tool requests (Deny rules still apply).
  -h, --help                      Show this help.

Environment: GG_VAULT_PASSPHRASE_FILE, GG_OFFLINE=1, GG_CONTEXT_SIZE, GG_AUTO_COMPACT, GG_MAX_SPEND_USD.
`

func Run(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }

	var prompt, model, conversation, outputFormat, inputFormat, shell, autoCompact, maxSpend string
	var modeFlag, effort, settingsOverride, projectID, jsonSchema, agentName, logFile, interactivePrompt string
	var addDirs stringList
	var timeout time.Duration
	var contextSize int64
	var thinkingBudget int
	var offline, disableSlash, skipPermissions, sandboxEnabled, continueConv, newProject, serverFlag, noServer, altScreen bool
	fs.StringVar(&prompt, "p", "", "")
	fs.StringVar(&prompt, "print", "", "")
	fs.StringVar(&prompt, "prompt", "", "")
	fs.StringVar(&interactivePrompt, "i", "", "")
	fs.StringVar(&interactivePrompt, "prompt-interactive", "", "")
	fs.StringVar(&model, "model", "", "")
	fs.BoolVar(&continueConv, "c", false, "")
	fs.BoolVar(&continueConv, "continue", false, "")
	fs.StringVar(&conversation, "conversation", "", "")
	fs.StringVar(&outputFormat, "output-format", "text", "")
	fs.StringVar(&inputFormat, "input-format", "text", "")
	fs.DurationVar(&timeout, "print-timeout", 0, "")
	fs.BoolVar(&offline, "offline", false, "")
	fs.BoolVar(&sandboxEnabled, "sandbox", false, "")
	fs.StringVar(&shell, "shell", "auto", "")
	fs.Int64Var(&contextSize, "context-size", 0, "")
	fs.StringVar(&autoCompact, "auto-compact", "", "")
	fs.StringVar(&maxSpend, "max-spend", "", "")
	fs.StringVar(&modeFlag, "mode", "", "")
	fs.StringVar(&effort, "effort", "", "")
	fs.IntVar(&thinkingBudget, "thinking-budget", -1, "")
	fs.StringVar(&settingsOverride, "settings", "", "")
	fs.StringVar(&projectID, "project", "", "")
	fs.BoolVar(&newProject, "new-project", false, "")
	fs.StringVar(&jsonSchema, "json-schema", "", "")
	fs.StringVar(&agentName, "agent", "", "")
	fs.Var(&addDirs, "add-dir", "")
	fs.StringVar(&logFile, "log-file", "", "")
	fs.BoolVar(&serverFlag, "server", false, "")
	fs.BoolVar(&noServer, "no-server", false, "")
	fs.BoolVar(&altScreen, "alt-screen", false, "")
	fs.BoolVar(&disableSlash, "disable-slash-commands", false, "")
	fs.BoolVar(&skipPermissions, "dangerously-skip-permissions", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	contextSizeSet := setFlags["context-size"]
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gg: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	interactiveMode := setFlags["i"] || setFlags["prompt-interactive"]
	switch inputFormat {
	case "text":
	case "json":
		if interactiveMode {
			fmt.Fprintln(stderr, "gg: --input-format json cannot be combined with -i")
			return 2
		}
		var in struct {
			Prompt         string `json:"prompt"`
			Model          string `json:"model"`
			ConversationID string `json:"conversationId"`
		}
		dec := json.NewDecoder(stdin)
		if err := dec.Decode(&in); err != nil {
			fmt.Fprintf(stderr, "gg: invalid --input-format json: %v\n", err)
			return 2
		}
		if strings.TrimSpace(prompt) == "" {
			prompt = in.Prompt
		}
		if !setFlags["model"] && strings.TrimSpace(model) == "" {
			model = in.Model
		}
		if !setFlags["conversation"] && strings.TrimSpace(in.ConversationID) != "" && !setFlags["c"] && !setFlags["continue"] && strings.TrimSpace(conversation) == "" {
			conversation = in.ConversationID
		}
	case "stream-json":
		if interactiveMode {
			fmt.Fprintln(stderr, "gg: --input-format stream-json cannot be combined with -i")
			return 2
		}
		reader := bufio.NewReader(stdin)
		var parts []string
		for {
			line, rerr := reader.ReadString('\n')
			line = strings.TrimSpace(line)
			if line != "" {
				var obj struct {
					Type           string `json:"type"`
					Text           string `json:"text"`
					Prompt         string `json:"prompt"`
					Model          string `json:"model"`
					ConversationID string `json:"conversationId"`
				}
				if err := json.Unmarshal([]byte(line), &obj); err != nil {
					fmt.Fprintf(stderr, "gg: invalid --input-format stream-json line: %v\n", err)
					return 2
				}
				text := obj.Text
				if strings.TrimSpace(text) == "" {
					text = obj.Prompt
				}
				if strings.TrimSpace(text) != "" {
					parts = append(parts, text)
				}
				if obj.Model != "" && !setFlags["model"] && strings.TrimSpace(model) == "" {
					model = obj.Model
				}
				if obj.ConversationID != "" && !setFlags["conversation"] && !setFlags["c"] && !setFlags["continue"] && strings.TrimSpace(conversation) == "" {
					conversation = obj.ConversationID
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				fmt.Fprintf(stderr, "gg: read --input-format stream-json: %v\n", rerr)
				return 2
			}
		}
		if strings.TrimSpace(prompt) == "" {
			prompt = strings.Join(parts, "\n")
		}
		if strings.TrimSpace(prompt) == "" {
			fmt.Fprintln(stderr, "gg: --input-format stream-json requires at least one user/prompt message")
			return 2
		}
	default:
		fmt.Fprintf(stderr, "gg: invalid --input-format %q (want text or json)\n", inputFormat)
		return 2
	}
	if interactiveMode {
		if strings.TrimSpace(prompt) != "" {
			fmt.Fprintln(stderr, "gg: -p and -i/--prompt-interactive are mutually exclusive")
			return 2
		}
		prompt = interactivePrompt
	} else if strings.TrimSpace(prompt) == "" {
		fmt.Fprintln(stderr, "gg: -p requires a prompt")
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch outputFormat {
	case "text", "json", "stream-json":
	default:
		fmt.Fprintf(stderr, "gg: invalid --output-format %q (want text or json)\n", outputFormat)
		return 2
	}
	if timeout < 0 {
		fmt.Fprintln(stderr, "gg: --print-timeout must be >= 0")
		return 2
	}
	if continueConv && strings.TrimSpace(conversation) != "" {
		fmt.Fprintln(stderr, "gg: -c/--continue and --conversation are mutually exclusive")
		return 2
	}
	if newProject && strings.TrimSpace(projectID) != "" {
		fmt.Fprintln(stderr, "gg: --project and --new-project are mutually exclusive")
		return 2
	}
	if serverFlag && noServer {
		fmt.Fprintln(stderr, "gg: --server and --no-server are mutually exclusive")
		return 2
	}
	if serverFlag && interactiveMode {
		fmt.Fprintln(stderr, "gg: --server cannot be combined with -i/--prompt-interactive yet")
		return 2
	}
	if serverFlag && skipPermissions {
		fmt.Fprintln(stderr, "gg: --dangerously-skip-permissions cannot be combined with --server")
		return 2
	}
	if strings.TrimSpace(agentName) != "" && !validAgentName(agentName) {
		fmt.Fprintf(stderr, "gg: invalid --agent name %q (use letters, digits, hyphens, underscores)\n", agentName)
		return 2
	}
	if strings.TrimSpace(logFile) != "" && (hasControl(logFile) || strings.ContainsRune(logFile, 0)) {
		fmt.Fprintln(stderr, "gg: invalid --log-file path")
		return 2
	}
	if effort != "" {
		effort = strings.ToLower(strings.TrimSpace(effort))
		switch effort {
		case "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			fmt.Fprintf(stderr, "gg: invalid --effort %q (want minimal, low, medium, high, xhigh, or max)\n", effort)
			return 2
		}
	}
	if setFlags["thinking-budget"] && thinkingBudget < 0 {
		fmt.Fprintln(stderr, "gg: --thinking-budget must be >= 0")
		return 2
	}
	if modeFlag != "" {
		switch strings.ToLower(strings.TrimSpace(modeFlag)) {
		case "default", "accept-edits", "auto", "plan":
		default:
			fmt.Fprintf(stderr, "gg: invalid --mode %q (want default, accept-edits, auto, or plan)\n", modeFlag)
			return 2
		}
	}
	if strings.TrimSpace(cwd) == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "gg: resolve working directory: %v\n", err)
			return 1
		}
		cwd = wd
	}
	settings, code := loadSessionSettings(cwd, settingsOverride, stderr)
	if code != 0 {
		return code
	}
	settings, code = applyLocalConcurrencyEnv(settings, stderr)
	if code != 0 {
		return code
	}
	if !setFlags["offline"] && settings.OfflineMode {
		offline = true
	}
	if !offline {
		switch strings.ToLower(strings.TrimSpace(os.Getenv("GG_OFFLINE"))) {
		case "1", "true", "yes":
			offline = true
		}
	}
	if !setFlags["shell"] && strings.TrimSpace(settings.Shell) != "" {
		shell = strings.TrimSpace(settings.Shell)
	}
	if !setFlags["model"] && strings.TrimSpace(model) == "" && strings.TrimSpace(settings.Model) != "" {
		model = strings.TrimSpace(settings.Model)
	}
	if !setFlags["sandbox"] && settings.EnableTerminalSandbox {
		sandboxEnabled = true
	}
	mode := "default"
	if !setFlags["mode"] && strings.TrimSpace(settings.AgentMode) != "" {
		mode = strings.ToLower(strings.TrimSpace(settings.AgentMode))
	}
	if setFlags["mode"] && modeFlag != "" {
		mode = strings.ToLower(strings.TrimSpace(modeFlag))
	}
	if !setFlags["alt-screen"] {
		switch strings.ToLower(strings.TrimSpace(settings.AltScreenMode)) {
		case "always", "on":
			altScreen = true
		}
	}
	var control *tui.Control
	if interactiveMode {
		control = tui.NewControl(mode)
	}
	compaction, code := resolveCompactionConfig(settings, contextSize, contextSizeSet, autoCompact, stderr)
	if code != 0 {
		return code
	}
	spendCaps, code := resolveSpendCaps(settings, maxSpend, stderr)
	if code != 0 {
		return code
	}
	var schema []byte
	if strings.TrimSpace(jsonSchema) != "" {
		schema = []byte(jsonSchema)
		if err := validateSchemaDefinition(schema); err != nil {
			fmt.Fprintf(stderr, "gg: invalid --json-schema: %v\n", err)
			return 2
		}
	}

	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	defer store.Close()
	if continueConv {
		recent, err := store.ListConversations(daemon.ListConversationsInput{PageSize: 1})
		if err != nil {
			return fail(stderr, err)
		}
		if len(recent.Conversations) == 0 {
			return fail(stderr, errors.New("no conversation to continue"))
		}
		conversation = recent.Conversations[0].ID
	}
	boundProjectID := ""
	if newProject {
		p, err := store.CreateProject(daemon.CreateProjectInput{Name: filepath.Base(cwd), Path: cwd})
		if err != nil {
			return fail(stderr, err)
		}
		boundProjectID = p.ID
	} else if strings.TrimSpace(projectID) != "" {
		p, err := store.GetProject(strings.TrimSpace(projectID))
		if err != nil {
			return fail(stderr, err)
		}
		boundProjectID = p.ID
	}
	registry, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	if serverFlag {
		if mode != "default" && mode != "plan" {
			fmt.Fprintf(stderr, "gg: --mode %s cannot be used with --server (only default and plan are allowed)\n", mode)
			return 2
		}
		if !disableSlash {
			if cmdName, cmdArgs, ok := slashcmd.Parse(prompt); ok {
				switch {
				case cmdName == "plan" && len(cmdArgs) > 0:
					prompt = strings.Join(cmdArgs, " ")
					mode = "plan"
				case cmdName == "model" && len(cmdArgs) >= 2 && cmdArgs[0] != "router":
					if _, err := registry.Get(cmdArgs[0]); err != nil {
						fmt.Fprintf(stderr, "gg: /model: %v\n", err)
						return 1
					}
					model = cmdArgs[0]
					prompt = strings.Join(cmdArgs[1:], " ")
				default:
					fmt.Fprintln(stderr, "gg: --server supports model turns; run other slash commands locally without --server")
					return 2
				}
			}
		}
		res, err := callServerTurn(cwd, serverTurnPayload{
			Workspace: cwd, ConversationID: conversation, ProjectID: boundProjectID,
			Prompt: prompt, Model: model, Mode: mode, Offline: offline,
			Sandbox: sandboxEnabled,
		}, timeout)
		if err != nil {
			return fail(stderr, err)
		}
		return writeTurnOutput(res, outputFormat, false, "", stdout, stderr)
	}
	v, err := vault.New(vault.Options{})
	if err != nil {
		return fail(stderr, err)
	}
	if err := v.Unlock(nil); err != nil {
		return fail(stderr, err)
	}
	if !disableSlash {
		if cmdName, cmdArgs, ok := slashcmd.Parse(prompt); ok {
			if cmdName == "plan" {
				if len(cmdArgs) == 0 {
					fmt.Fprintln(stderr, "gg: /plan requires a task description")
					return 2
				}
				prompt = strings.Join(cmdArgs, " ")
				mode = "plan"
			} else if cmdName == "model" && len(cmdArgs) >= 2 && cmdArgs[0] != "router" {
				if _, err := registry.Get(cmdArgs[0]); err != nil {
					fmt.Fprintf(stderr, "gg: /model: %v\n", err)
					return 1
				}
				model = cmdArgs[0]
				prompt = strings.Join(cmdArgs[1:], " ")
			} else {
				code, handled := slashcmd.Dispatch(context.Background(), slashcmd.Env{
					Cwd: cwd, Stdin: stdin, Stdout: stdout, Stderr: stderr,
					Store: store, Registry: registry, ConversationID: conversation,
				}, prompt)
				if handled {
					return code
				}
			}
		}
	}
	trust, err := daemon.OpenWorkspaceTrust(daemon.WorkspaceTrustOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	extraRoots, err := resolveAddDirs(cwd, addDirs)
	if err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return 2
	}
	perms, err := daemon.NewPermissionEngine(cwd, daemon.PermissionEngineOptions{Trust: trust, ExtraWorkspaceRoots: extraRoots})
	if err != nil {
		return fail(stderr, err)
	}
	restricted, err := perms.Restricted()
	if err != nil {
		return fail(stderr, err)
	}
	if restricted && outputFormat == "text" {
		fmt.Fprintln(stderr, `gg: restricted mode: workspace is untrusted; workspace .agents rules are ignored (run "gg trust add" to trust)`)
	}
	var agentPrompt string
	if strings.TrimSpace(agentName) != "" {
		agentPrompt, err = loadAgentPrompt(cwd, strings.TrimSpace(agentName), !restricted)
		if err != nil {
			return fail(stderr, err)
		}
	}
	var sandbox *daemon.Sandbox
	sandboxKind := ""
	if sandboxEnabled {
		sandbox, err = daemon.NewSandbox(daemon.SandboxOptions{Workspace: cwd, ExtraDirs: extraRoots})
		if err != nil {
			return fail(stderr, err)
		}
		defer sandbox.Close()
		sandboxKind = sandbox.Kind()
	}
	planOnly := mode == "plan"
	permissionPreset := strings.ToLower(strings.TrimSpace(settings.ToolPermission))
	if permissionPreset == "" {
		permissionPreset = "request-review"
	}
	// Request-review with default mode keeps a nil approver so Ask fails closed
	// with the standard "approval required" denial (headless has no UI).
	var approver daemon.PermissionApprover
	if interactiveMode {
		approver = func(ctx context.Context, req daemon.PermissionRequest, d daemon.Decision) (bool, error) {
			if permissionPreset == "strict" {
				return false, nil
			}
			if skipPermissions || permissionPreset == "always-proceed" {
				return true, nil
			}
			curMode := control.Mode()
			if curMode == "plan" && d.Action == "read_file" {
				return true, nil
			}
			if permissionPreset == "proceed-in-sandbox" && sandbox != nil {
				return true, nil
			}
			switch curMode {
			case "accept-edits":
				if d.Action == "write_file" {
					return true, nil
				}
			case "auto":
				if sandbox != nil {
					return true, nil
				}
			}
			return control.Approver(ctx, req, d)
		}
	} else if skipPermissions || permissionPreset != "request-review" || mode != "default" {
		approver = func(_ context.Context, _ daemon.PermissionRequest, d daemon.Decision) (bool, error) {
			if permissionPreset == "strict" {
				return false, nil
			}
			if skipPermissions || permissionPreset == "always-proceed" {
				return true, nil
			}
			if planOnly && d.Action == "read_file" {
				return true, nil
			}
			if permissionPreset == "proceed-in-sandbox" && sandbox != nil {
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
	var serverEnv map[string]string
	if !sandboxEnabled {
		serverEnv = loadServerEnv()
	}
	var provenance *daemon.ProvenanceStore
	if settings.AgentBlame.BlameEnabled() {
		provenance, err = daemon.OpenProvenance(daemon.ProvenanceOptions{})
		if err != nil {
			return fail(stderr, err)
		}
		defer provenance.Close()
	}
	tools, err := daemon.NewToolExecutor(daemon.ToolExecutorOptions{
		Workspace:           cwd,
		Permissions:         perms,
		Approver:            approver,
		Shell:               shell,
		Sandbox:             sandbox,
		PlanOnly:            planOnly,
		ExtraWorkspaceRoots: extraRoots,
		ChildEnv:            serverEnv,
		Provenance:          provenance,
		AllowNonWorkspace:   settings.AllowNonWorkspace,
	})
	if err != nil {
		return fail(stderr, err)
	}
	var checkpoints *daemon.CheckpointEngine
	if settings.Checkpoints.CheckpointEnabled() {
		checkpoints, err = daemon.NewCheckpointEngine(daemon.CheckpointEngineOptions{
			Store:         store,
			Workspace:     cwd,
			MaxCount:      settings.Checkpoints.MaxCount,
			RetentionDays: settings.Checkpoints.RetentionDays,
		})
		if err != nil {
			return fail(stderr, err)
		}
	}
	var asker daemon.CompactionAsker
	if interactiveMode {
		asker = control.CompactionAsker
	} else if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		asker = func(_ context.Context, info daemon.CompactionAskInfo) (daemon.CompactionDecision, error) {
			return promptCompactionChoice(stdin, stderr, info)
		}
	}
	var promptParts []string
	if agentPrompt != "" {
		promptParts = append(promptParts, agentPrompt)
	}
	if len(schema) > 0 {
		promptParts = append(promptParts, "Return a single JSON value that validates against this JSON Schema. Do not wrap it in Markdown fences:\n"+string(compactJSON(schema)))
	}
	systemPrompt := strings.Join(promptParts, "\n\n")
	var onEvent daemon.AgentEventFunc
	if interactiveMode {
		onEvent = control.OnEvent
	}
	agent, err := daemon.NewAgent(daemon.AgentOptions{
		Store:               store,
		Models:              registry,
		Chat:                v,
		Tools:               tools,
		Checkpoints:         checkpoints,
		Compaction:          compaction,
		SpendCaps:           spendCaps,
		CompactionAsker:     asker,
		LocalMaxConcurrency: settings.LocalMaxConcurrency,
		SystemPrompt:        systemPrompt,
		OnEvent:             onEvent,
	})
	if err != nil {
		return fail(stderr, err)
	}

	if interactiveMode {
		setMode := func(next string) {
			tools.SetPlanOnly(next == "plan")
			control.SetMode(next)
		}
		var listCP func() ([]daemon.Checkpoint, error)
		var rewindCP func(ctx context.Context, id, rewindMode string) (string, error)
		if checkpoints != nil {
			listCP = func() ([]daemon.Checkpoint, error) {
				return checkpoints.ListCheckpoints(daemon.CheckpointFilter{})
			}
			rewindCP = func(ctx context.Context, id, rewindMode string) (string, error) {
				rm := daemon.RewindMode(rewindMode)
				var sum daemon.TurnSummarizer
				if rm == daemon.RewindSummarizeTail || rm == daemon.RewindSummarizePrefix {
					cfg, err := registry.Load()
					if err != nil {
						return "", err
					}
					modelID := strings.TrimSpace(compaction.Model)
					if modelID == "" {
						modelID = strings.TrimSpace(cfg.AutoRouter.Slots["fast"])
					}
					if modelID == "" {
						return "", fmt.Errorf("%w: no compaction model configured", daemon.ErrInvalidInput)
					}
					sum = &daemon.ChatSummarizer{Chat: v, Registry: registry, ModelID: modelID}
				}
				res, err := checkpoints.Rewind(ctx, id, rm, sum)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("Rewind %s complete: files=%d transcriptEntries=%d removed=%d", res.Mode, res.CodeChangedFiles, res.TranscriptEntries, res.TranscriptRemoved), nil
			}
		}
		err := tui.Run(tui.Options{
			Cwd: cwd, Store: store, Registry: registry,
			RunTurn: func(ctx context.Context, in daemon.TurnInput) (daemon.TurnResult, error) {
				return agent.RunTurn(ctx, in)
			},
			Control: control, Model: model, Mode: mode, ConversationID: conversation,
			InitialPrompt: prompt, SetMode: setMode, AltScreen: altScreen,
			ListCheckpoints: listCP, Rewind: rewindCP,
		})
		if err != nil {
			return fail(stderr, err)
		}
		return 0
	}
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	turnIn := daemon.TurnInput{
		ConversationID:  conversation,
		ProjectID:       boundProjectID,
		Prompt:          prompt,
		Model:           model,
		Offline:         offline,
		ReasoningEffort: effort,
	}
	if setFlags["thinking-budget"] {
		budget := thinkingBudget
		turnIn.ThinkingBudgetTokens = &budget
	}
	res, err := agent.RunTurn(ctx, turnIn)
	if err != nil {
		if logErr := appendRunLog(logFile, cwd, nil, err); logErr != nil {
			fmt.Fprintf(stderr, "gg: log-file: %v\n", logErr)
		}
		return fail(stderr, err)
	}
	if len(schema) > 0 {
		if err := validateInstance(schema, res.Text); err != nil {
			if logErr := appendRunLog(logFile, cwd, &res, err); logErr != nil {
				fmt.Fprintf(stderr, "gg: log-file: %v\n", logErr)
			}
			return fail(stderr, fmt.Errorf("model output does not match --json-schema: %w", err))
		}
	}
	if logErr := appendRunLog(logFile, cwd, &res, nil); logErr != nil {
		fmt.Fprintf(stderr, "gg: log-file: %v\n", logErr)
	}

	return writeTurnOutput(res, outputFormat, restricted, sandboxKind, stdout, stderr)
}

func writeTurnOutput(res daemon.TurnResult, outputFormat string, restricted bool, sandboxKind string, stdout, stderr io.Writer) int {
	if outputFormat == "stream-json" {
		initEvent := map[string]any{"type": "system", "subtype": "init", "conversationId": res.ConversationID, "model": res.ModelID, "provider": res.Provider, "auto": res.Auto}
		if restricted {
			initEvent["restrictedMode"] = true
		}
		if sandboxKind != "" {
			initEvent["sandbox"] = sandboxKind
		}
		resultEvent := map[string]any{"type": "result", "subtype": "success", "result": jsonOutput{TurnResult: res, RestrictedMode: restricted, Sandbox: sandboxKind}}
		for _, ev := range []any{initEvent, resultEvent} {
			data, err := json.Marshal(ev)
			if err != nil {
				return fail(stderr, err)
			}
			fmt.Fprintln(stdout, string(data))
		}
		return 0
	}
	if outputFormat == "json" {
		out := jsonOutput{TurnResult: res, RestrictedMode: restricted, Sandbox: sandboxKind}
		data, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if strings.HasSuffix(res.Text, "\n") {
		fmt.Fprint(stdout, res.Text)
	} else {
		fmt.Fprintln(stdout, res.Text)
	}
	for _, w := range res.SpendWarnings {
		fmt.Fprintf(stderr, "gg: spend warning: %s at %.0f%% (spent $%.6f USD, cap $%.6f USD)\n", w.Scope, w.SpentUSD/w.CapUSD*100, w.SpentUSD, w.CapUSD)
	}
	badge := res.Attribution
	if badge == "" {
		badge = "Model -> " + res.ModelID
	}
	fmt.Fprintf(stderr, "%s | tokens in=%d out=%d cacheRead=%d cacheWrite=%d | cost=$%.6f\n",
		badge, res.Usage.InputTokens, res.Usage.OutputTokens, res.Usage.CacheReadTokens, res.Usage.CacheWriteTokens, res.CostUSD)
	return 0
}

type jsonOutput struct {
	daemon.TurnResult
	RestrictedMode bool   `json:"restrictedMode,omitempty"`
	Sandbox        string `json:"sandbox,omitempty"`
}

// loadSessionSettings loads ~/.gandhi-gravity/cli/settings.json and applies an
// ephemeral --settings override (inline JSON object or file path), which is
// merged over the disk values and never persisted.
func loadSessionSettings(cwd, override string, stderr io.Writer) (daemon.CLISettings, int) {
	f, err := daemon.OpenCLISettings(daemon.CLISettingsOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return daemon.CLISettings{}, 1
	}
	s, err := f.Load()
	if err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return daemon.CLISettings{}, 1
	}
	raw := strings.TrimSpace(override)
	if raw == "" {
		return s, 0
	}
	data := []byte(raw)
	if !strings.HasPrefix(raw, "{") {
		path := raw
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "gg: --settings: %v\n", err)
			return daemon.CLISettings{}, 2
		}
		data = b
	}
	if err := json.Unmarshal(data, &s); err != nil {
		fmt.Fprintf(stderr, "gg: invalid --settings override: %v\n", err)
		return daemon.CLISettings{}, 2
	}
	cfg, err := s.Compaction().Normalize()
	if err != nil {
		fmt.Fprintf(stderr, "gg: invalid --settings override: %v\n", err)
		return daemon.CLISettings{}, 2
	}
	s.ContextCeiling, s.CompactionMode, s.CompactionThresholdPct, s.CompactionModel, s.MaxRuleBytes =
		cfg.ContextCeiling, cfg.Mode, cfg.ThresholdPct, cfg.Model, cfg.MaxRuleBytes
	if err := s.Validate(); err != nil {
		fmt.Fprintf(stderr, "gg: invalid --settings override: %v\n", err)
		return daemon.CLISettings{}, 2
	}
	return s, 0
}

// applyLocalConcurrencyEnv applies GG_LOCAL_MAX_CONCURRENCY over settings.
func applyLocalConcurrencyEnv(s daemon.CLISettings, stderr io.Writer) (daemon.CLISettings, int) {
	raw := strings.TrimSpace(os.Getenv("GG_LOCAL_MAX_CONCURRENCY"))
	if raw == "" {
		return s, 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > 32 {
		fmt.Fprintf(stderr, "gg: invalid GG_LOCAL_MAX_CONCURRENCY %q: must be 0-32\n", raw)
		return daemon.CLISettings{}, 2
	}
	s.LocalMaxConcurrency = n
	return s, 0
}

// resolveCompactionConfig merges loaded settings, GG_CONTEXT_SIZE/GG_AUTO_COMPACT
// env vars, and CLI flags (flags win), then validates the policy.
func resolveCompactionConfig(s daemon.CLISettings, contextSize int64, contextSizeSet bool, autoCompact string, stderr io.Writer) (daemon.CompactionConfig, int) {
	cfg := s.Compaction()
	if raw := strings.TrimSpace(os.Getenv("GG_CONTEXT_SIZE")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			fmt.Fprintf(stderr, "gg: invalid GG_CONTEXT_SIZE %q: must be an integer\n", raw)
			return daemon.CompactionConfig{}, 2
		}
		cfg.ContextCeiling = n
	}
	if raw := strings.TrimSpace(os.Getenv("GG_AUTO_COMPACT")); raw != "" {
		mode, pct, err := daemon.ParseAutoCompact(raw)
		if err != nil {
			fmt.Fprintf(stderr, "gg: invalid GG_AUTO_COMPACT %q: %v\n", raw, err)
			return daemon.CompactionConfig{}, 2
		}
		cfg.Mode, cfg.ThresholdPct = mode, pct
	}
	if contextSizeSet {
		cfg.ContextCeiling = contextSize
	}
	if strings.TrimSpace(autoCompact) != "" {
		mode, pct, err := daemon.ParseAutoCompact(autoCompact)
		if err != nil {
			fmt.Fprintf(stderr, "gg: invalid --auto-compact %q: %v\n", autoCompact, err)
			return daemon.CompactionConfig{}, 2
		}
		cfg.Mode, cfg.ThresholdPct = mode, pct
	}
	cfg, err := cfg.Normalize()
	if err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return daemon.CompactionConfig{}, 2
	}
	return cfg, 0
}

// promptCompactionChoice implements the interactive Ask Before Compacting
// menu: Compact Now, Summarize Partial Range, or Continue Without Compacting.
func promptCompactionChoice(stdin io.Reader, out io.Writer, info daemon.CompactionAskInfo) (daemon.CompactionDecision, error) {
	r := bufio.NewReader(stdin)
	fmt.Fprintf(out, "gg: context threshold reached (%d/%d estimated tokens, threshold %d%%). Choose [1] Compact Now, [2] Summarize Partial Range, [3] Continue Without Compacting: ", info.EstimatedTokens, info.Ceiling, info.ThresholdPct)
	line, err := r.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		return daemon.CompactionDecision{}, fmt.Errorf("%w: compaction choice cancelled: %v", daemon.ErrInvalidInput, err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "1", "compact", "compact now":
		return daemon.CompactionDecision{Action: daemon.CompactionActionCompactNow}, nil
	case "3", "continue", "continue without compacting":
		return daemon.CompactionDecision{Action: daemon.CompactionActionContinue}, nil
	case "2", "partial", "summarize partial range":
		if info.EntryCount <= 0 {
			return daemon.CompactionDecision{}, fmt.Errorf("%w: nothing to summarize", daemon.ErrInvalidInput)
		}
		fmt.Fprintf(out, "gg: summarize entries FROM-TO inclusive (0-%d): ", info.EntryCount-1)
		rangeLine, err := r.ReadString('\n')
		if err != nil && strings.TrimSpace(rangeLine) == "" {
			return daemon.CompactionDecision{}, fmt.Errorf("%w: partial range cancelled: %v", daemon.ErrInvalidInput, err)
		}
		parts := strings.FieldsFunc(strings.TrimSpace(rangeLine), func(c rune) bool { return c == '-' || c == ',' || c == ' ' })
		if len(parts) != 2 {
			return daemon.CompactionDecision{}, fmt.Errorf("%w: partial range must be FROM-TO", daemon.ErrInvalidInput)
		}
		from, err1 := strconv.Atoi(parts[0])
		to, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || from < 0 || to < from || to >= info.EntryCount {
			return daemon.CompactionDecision{}, fmt.Errorf("%w: partial range must be within 0-%d", daemon.ErrInvalidInput, info.EntryCount-1)
		}
		return daemon.CompactionDecision{Action: daemon.CompactionActionSummarizePartial, FromIndex: from, ToIndex: to}, nil
	default:
		return daemon.CompactionDecision{}, fmt.Errorf("%w: invalid compaction choice %q", daemon.ErrInvalidInput, strings.TrimSpace(line))
	}
}

// resolveSpendCaps merges spendCaps from loaded settings with GG_MAX_SPEND_USD
// and --max-spend (flag wins). The ephemeral max-spend override replaces
// spendCaps.perSessionUsd for this run; 0 turns that session cap off.
func resolveSpendCaps(s daemon.CLISettings, maxSpend string, stderr io.Writer) (daemon.SpendCaps, int) {
	caps := s.SpendCaps
	raw, source := strings.TrimSpace(os.Getenv("GG_MAX_SPEND_USD")), "GG_MAX_SPEND_USD"
	if strings.TrimSpace(maxSpend) != "" {
		raw, source = strings.TrimSpace(maxSpend), "--max-spend"
	}
	if raw != "" {
		usd, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(usd) || math.IsInf(usd, 0) || usd < 0 {
			fmt.Fprintf(stderr, "gg: invalid %s %q: must be a non-negative USD amount\n", source, raw)
			return daemon.SpendCaps{}, 2
		}
		caps.PerSessionUSD = usd
	}
	if err := caps.Validate(); err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return daemon.SpendCaps{}, 2
	}
	return caps, 0
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func resolveAddDirs(cwd string, raw []string) ([]string, error) {
	roots := make([]string, 0, len(raw))
	for _, d := range raw {
		d = strings.TrimSpace(d)
		if d == "" || strings.ContainsRune(d, 0) {
			return nil, fmt.Errorf("--add-dir requires a non-empty path")
		}
		if !filepath.IsAbs(d) {
			d = filepath.Join(cwd, d)
		}
		abs, err := filepath.Abs(d)
		if err != nil {
			return nil, fmt.Errorf("--add-dir %q: %v", d, err)
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("--add-dir %q: not an existing directory", abs)
		}
		roots = append(roots, abs)
	}
	return roots, nil
}

func validAgentName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

const maxAgentPromptBytes = 64 << 10

// loadAgentPrompt reads a custom agent persona from <workspace>/.agents/agents/<name>.md
// (only when the workspace is trusted) or ~/.gandhi-gravity/config/agents/<name>.md.
func loadAgentPrompt(cwd, name string, workspaceTrusted bool) (string, error) {
	var candidates []string
	if workspaceTrusted {
		candidates = append(candidates, filepath.Join(cwd, ".agents", "agents", name+".md"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	candidates = append(candidates, filepath.Join(home, ".gandhi-gravity", "config", "agents", name+".md"))
	for _, path := range candidates {
		raw, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return "", err
		}
		if len(raw) > maxAgentPromptBytes {
			return "", fmt.Errorf("agent %q prompt exceeds %d bytes", name, maxAgentPromptBytes)
		}
		text := strings.TrimSpace(string(raw))
		if text == "" {
			return "", fmt.Errorf("agent %q prompt is empty", name)
		}
		if !utf8.ValidString(text) {
			return "", fmt.Errorf("agent %q prompt is not valid UTF-8", name)
		}
		return text, nil
	}
	return "", fmt.Errorf("agent %q not found (checked workspace .agents/agents and global config/agents)", name)
}

const maxServerEnvValue = 4096

// loadServerEnv reads ~/.gandhi-gravity/cli/daemon/server.json and returns
// GG_LS_ADDRESS and GG_CSRF_TOKEN for sandboxed tool children when a server
// state file is present. Missing/corrupt files yield nil (no injection).
func loadServerEnv() map[string]string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(home, ".gandhi-gravity", "cli", "daemon", "server.json"))
	if err != nil {
		return nil
	}
	var st struct {
		Address   string `json:"address"`
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil
	}
	env := map[string]string{}
	if a := strings.TrimSpace(st.Address); a != "" && len(a) <= maxServerEnvValue && !hasControl(a) {
		env["GG_LS_ADDRESS"] = a
	}
	if t := strings.TrimSpace(st.CSRFToken); t != "" && len(t) <= maxServerEnvValue && !hasControl(t) {
		env["GG_CSRF_TOKEN"] = t
	}
	if len(env) == 0 {
		return nil
	}
	return env
}

// appendRunLog appends one summary line to --log-file (no prompt or secrets).
func appendRunLog(logFile, cwd string, res *daemon.TurnResult, runErr error) error {
	if strings.TrimSpace(logFile) == "" {
		return nil
	}
	path := strings.TrimSpace(logFile)
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	ts := time.Now().UTC().Format(time.RFC3339)
	if runErr != nil {
		_, err = fmt.Fprintf(f, "%s ERROR %v\n", ts, runErr)
		return err
	}
	_, err = fmt.Fprintf(f, "%s OK model=%s conversation=%s cost=%.6f tokens=%d/%d\n", ts, res.ModelID, res.ConversationID, res.CostUSD, res.Usage.InputTokens, res.Usage.OutputTokens)
	return err
}

type serverTurnPayload struct {
	Workspace      string `json:"workspace,omitempty"`
	ConversationID string `json:"conversationId,omitempty"`
	ProjectID      string `json:"projectId,omitempty"`
	Prompt         string `json:"prompt"`
	Model          string `json:"model,omitempty"`
	Mode           string `json:"mode,omitempty"`
	Offline        bool   `json:"offline,omitempty"`
	Sandbox        bool   `json:"sandbox,omitempty"`
}

func callServerTurn(cwd string, payload serverTurnPayload, timeout time.Duration) (daemon.TurnResult, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return daemon.TurnResult{}, err
	}
	raw, err := os.ReadFile(filepath.Join(home, ".gandhi-gravity", "cli", "daemon", "server.json"))
	if err != nil {
		return daemon.TurnResult{}, fmt.Errorf("gg server is not running (start with: gg server start): %w", err)
	}
	var st struct {
		Address   string `json:"address"`
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(raw, &st); err != nil || strings.TrimSpace(st.Address) == "" || st.CSRFToken == "" {
		return daemon.TurnResult{}, errors.New("gg server state is invalid; restart with: gg server restart")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return daemon.TurnResult{}, err
	}
	ctx := context.Background()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+st.Address+"/v1/turn", bytes.NewReader(body))
	if err != nil {
		return daemon.TurnResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gandhi-CSRF-Token", st.CSRFToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return daemon.TurnResult{}, fmt.Errorf("gg server request failed: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Result *daemon.TurnResult `json:"result,omitempty"`
		Error  string             `json:"error,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&out); err != nil {
		return daemon.TurnResult{}, fmt.Errorf("gg server returned invalid response (HTTP %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || out.Result == nil {
		msg := out.Error
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return daemon.TurnResult{}, fmt.Errorf("gg server: %s", msg)
	}
	return *out.Result, nil
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "gg: %v\n", err)
	return 1
}
