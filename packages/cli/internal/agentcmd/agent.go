// Package agentcmd implements headless `gg -p` prompt execution (PRD-CAP-020).
package agentcmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
	"golang.org/x/term"
)

const usageText = `Usage: gg -p <prompt> [flags]

  -p, --print, --prompt <text>    Run a single prompt non-interactively (headless).
  --model <id>                    Model profile ID from models.json, or "auto" (default).
  -c, --continue                  Resume the most recent conversation in the local store.
  --conversation <id>             Continue an existing conversation by ID.
  --output-format <fmt>           text (default) or json.
  --input-format <fmt>            text (default).
  --print-timeout <duration>      Timeout for the whole turn (e.g. 30s, 2m; 0 = none).
  --offline                       Block non-local providers (local runtimes only).
  --sandbox                       Confine run_command via Seatbelt / bubblewrap / AppContainer.
  --shell <shell>                 run_command shell: auto, pwsh, powershell, bash, zsh, wsl, or a path.
  --context-size <tokens>         Override the effective context ceiling (0 = use model profile).
  --auto-compact <85%|ask|off>    Compaction policy (default from settings.json: auto at 85%; ask prompts on a TTY, otherwise pauses).
  --max-spend <usd>               Ephemeral hard-pause session spend cap in USD (0 = off).
  --disable-slash-commands        Pass leading "/" prompts literally (slash commands are not implemented yet).
  --dangerously-skip-permissions  Auto-approve Ask tool requests (Deny rules still apply).
  -h, --help                      Show this help.

Environment: GG_VAULT_PASSPHRASE_FILE, GG_OFFLINE=1, GG_CONTEXT_SIZE, GG_AUTO_COMPACT, GG_MAX_SPEND_USD.
`

func Run(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }

	var prompt, model, conversation, outputFormat, inputFormat, shell, autoCompact, maxSpend string
	var timeout time.Duration
	var contextSize int64
	var offline, disableSlash, skipPermissions, sandboxEnabled, continueConv bool
	fs.StringVar(&prompt, "p", "", "")
	fs.StringVar(&prompt, "print", "", "")
	fs.StringVar(&prompt, "prompt", "", "")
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
	fs.BoolVar(&disableSlash, "disable-slash-commands", false, "")
	fs.BoolVar(&skipPermissions, "dangerously-skip-permissions", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	contextSizeSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "context-size" {
			contextSizeSet = true
		}
	})
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gg: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if strings.TrimSpace(prompt) == "" {
		fmt.Fprintln(stderr, "gg: -p requires a prompt")
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch outputFormat {
	case "text", "json":
	case "stream-json":
		fmt.Fprintln(stderr, "gg: --output-format stream-json is not implemented yet")
		return 2
	default:
		fmt.Fprintf(stderr, "gg: invalid --output-format %q (want text or json)\n", outputFormat)
		return 2
	}
	if inputFormat != "text" {
		if inputFormat == "stream-json" || inputFormat == "json" {
			fmt.Fprintln(stderr, "gg: --input-format other than text is not implemented yet")
			return 2
		}
		fmt.Fprintf(stderr, "gg: invalid --input-format %q (want text)\n", inputFormat)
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
	// shortcut: slash commands are not implemented yet, so leading "/" prompts are always passed literally.
	_ = disableSlash
	if !offline {
		switch strings.ToLower(strings.TrimSpace(os.Getenv("GG_OFFLINE"))) {
		case "1", "true", "yes":
			offline = true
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
	compaction, code := resolveCompactionConfig(contextSize, contextSizeSet, autoCompact, stderr)
	if code != 0 {
		return code
	}
	spendCaps, code := resolveSpendCaps(maxSpend, stderr)
	if code != 0 {
		return code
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
	registry, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	v, err := vault.New(vault.Options{})
	if err != nil {
		return fail(stderr, err)
	}
	if err := v.Unlock(nil); err != nil {
		return fail(stderr, err)
	}
	trust, err := daemon.OpenWorkspaceTrust(daemon.WorkspaceTrustOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	perms, err := daemon.NewPermissionEngine(cwd, daemon.PermissionEngineOptions{Trust: trust})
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
	var approver daemon.PermissionApprover
	if skipPermissions {
		approver = func(ctx context.Context, req daemon.PermissionRequest, d daemon.Decision) (bool, error) {
			return true, nil
		}
	}
	var sandbox *daemon.Sandbox
	sandboxKind := ""
	if sandboxEnabled {
		sandbox, err = daemon.NewSandbox(daemon.SandboxOptions{Workspace: cwd})
		if err != nil {
			return fail(stderr, err)
		}
		defer sandbox.Close()
		sandboxKind = sandbox.Kind()
	}
	tools, err := daemon.NewToolExecutor(daemon.ToolExecutorOptions{
		Workspace:   cwd,
		Permissions: perms,
		Approver:    approver,
		Shell:       shell,
		Sandbox:     sandbox,
	})
	if err != nil {
		return fail(stderr, err)
	}
	checkpoints, err := daemon.NewCheckpointEngine(daemon.CheckpointEngineOptions{
		Store:     store,
		Workspace: cwd,
	})
	if err != nil {
		return fail(stderr, err)
	}
	var asker daemon.CompactionAsker
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		asker = func(_ context.Context, info daemon.CompactionAskInfo) (daemon.CompactionDecision, error) {
			return promptCompactionChoice(stdin, stderr, info)
		}
	}
	agent, err := daemon.NewAgent(daemon.AgentOptions{
		Store:           store,
		Models:          registry,
		Chat:            v,
		Tools:           tools,
		Checkpoints:     checkpoints,
		Compaction:      compaction,
		SpendCaps:       spendCaps,
		CompactionAsker: asker,
	})
	if err != nil {
		return fail(stderr, err)
	}

	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	res, err := agent.RunTurn(ctx, daemon.TurnInput{
		ConversationID: conversation,
		Prompt:         prompt,
		Model:          model,
		Offline:        offline,
	})
	if err != nil {
		return fail(stderr, err)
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

// resolveCompactionConfig merges settings.json, GG_CONTEXT_SIZE/GG_AUTO_COMPACT
// env vars, and CLI flags (flags win), then validates the policy.
func resolveCompactionConfig(contextSize int64, contextSizeSet bool, autoCompact string, stderr io.Writer) (daemon.CompactionConfig, int) {
	f, err := daemon.OpenCLISettings(daemon.CLISettingsOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return daemon.CompactionConfig{}, 1
	}
	s, err := f.Load()
	if err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return daemon.CompactionConfig{}, 1
	}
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
	cfg, err = cfg.Normalize()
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

// resolveSpendCaps merges spendCaps from settings.json with GG_MAX_SPEND_USD
// and --max-spend (flag wins). The ephemeral max-spend override replaces
// spendCaps.perSessionUsd for this run; 0 turns that session cap off.
func resolveSpendCaps(maxSpend string, stderr io.Writer) (daemon.SpendCaps, int) {
	f, err := daemon.OpenCLISettings(daemon.CLISettingsOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return daemon.SpendCaps{}, 1
	}
	s, err := f.Load()
	if err != nil {
		fmt.Fprintf(stderr, "gg: %v\n", err)
		return daemon.SpendCaps{}, 1
	}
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

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "gg: %v\n", err)
	return 1
}
