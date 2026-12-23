// Package slashcmd implements the shared `/` command dispatcher used by
// headless `gg -p` and the interactive TUI (FSD §4).
package slashcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/blamecmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/checkpointscmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/conversationscmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/costcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/modelscmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/reviewcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/vaultcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

// Env is the runtime context for slash command dispatch.
type Env struct {
	Cwd            string
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Store          *daemon.Store
	Registry       *daemon.ModelRegistry
	ConversationID string
}

const helpText = `Slash commands (core set):
  /help                 Show this help
  /model [id]           List configured models/router, or validate a model id
  /context [size]       Show or set this conversation's context ceiling (e.g. 256k, 1m)
  /compact [--model id] Compact the current/latest conversation transcript
  /cost [--json|...]    Show PAYG token/cost breakdown
  /vault <args>         Manage vault keys (e.g. /vault list)
  /resume [--json]      List recent conversations
  /rename <title>       Rename the current/latest conversation (locks the title)
  /rewind [id] [--code-only|--chat-only]  List checkpoints or restore one
  /permissions          Show permission rule files and rules
  /diff [--stat]        Show working tree diff
  /blame <file> ...     Query Agent Blame provenance
  /review [args...]     Run /review (supports --branch, --stack, --fix, --json)
  /security-review [args...] Run /security-review
  /plan <task>          Run a read-only planning turn
  /keybindings          Show keybindings.json path and active bindings
  /keybindings          Show keybindings.json path and active bindings
  /clear                Clear the conversation view (TUI)
  /exit                 Exit
Use --disable-slash-commands to send a leading "/" prompt literally.
`

var aliases = map[string]string{
	"code-review": "review",
	"sec-review":  "security-review",
	"usage":       "cost",
	"keys":        "vault",
	"undo":        "rewind",
	"checkpoint":  "rewind",
	"quit":        "exit",
	"new":         "clear",
}

// Parse detects a leading slash command and returns the canonical command name
// and whitespace-split arguments. It returns ok=false when input is not a slash
// command or the command token is empty.
func Parse(input string) (name string, args []string, ok bool) {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return "", nil, false
	}
	fields := strings.Fields(trimmed[1:])
	if len(fields) == 0 {
		return "", nil, false
	}
	name = strings.ToLower(fields[0])
	if aliased, exists := aliases[name]; exists {
		name = aliased
	}
	return name, fields[1:], true
}

// Dispatch executes a core slash command in the given environment. handled is
// false when the input is not a slash command. The `/plan` command is executed
// by the caller's agent loop (read-only plan mode) and is not handled here.
func Dispatch(ctx context.Context, env Env, input string) (code int, handled bool) {
	name, args, ok := Parse(input)
	if !ok {
		return 0, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if env.Stdout == nil {
		env.Stdout = os.Stdout
	}
	if env.Stderr == nil {
		env.Stderr = os.Stderr
	}
	switch name {
	case "help":
		fmt.Fprint(env.Stdout, helpText)
		return 0, true
	case "exit":
		return 0, true
	case "clear":
		return 0, true
	case "plan":
		fmt.Fprintln(env.Stderr, "slash: /plan is executed by the agent turn loop; pass /plan <task> as the prompt")
		return 2, true
	case "model":
		return runModel(env, args), true
	case "context":
		return runContext(env, args), true
	case "compact":
		return runConversationCmd(env, "compact", args), true
	case "resume":
		return runConversationCmd(env, "list", args), true
	case "cost":
		if len(args) > 0 && (args[0] == "cap" || args[0] == "reset-cap") {
			return runCostCap(env, args), true
		}
		return costcmd.Run(args, env.Stdin, env.Stdout, env.Stderr), true
	case "vault":
		return vaultcmd.Run(args, env.Stdin, env.Stdout, env.Stderr), true
	case "rename":
		return runRename(env, args), true
	case "rewind":
		return runRewind(env, args), true
	case "keybindings":
		return runKeybindings(env), true
	case "permissions":
		if len(args) > 0 {
			return runPermissionsEdit(env, args), true
		}
		return runPermissions(env), true
	case "diff":
		return runDiff(ctx, env, args), true
	case "blame":
		return blamecmd.Run(args, env.Cwd, env.Stdin, env.Stdout, env.Stderr), true
	case "review":
		return reviewcmd.Run(args, daemon.ReviewModeReview, env.Cwd, env.Stdin, env.Stdout, env.Stderr), true
	case "security-review":
		return reviewcmd.Run(args, daemon.ReviewModeSecurity, env.Cwd, env.Stdin, env.Stdout, env.Stderr), true
	default:
		fmt.Fprintf(env.Stderr, "gg: unknown slash command /%s (use --disable-slash-commands to send it literally)\n", name)
		return 2, true
	}
}

func currentConversation(env Env) (daemon.Conversation, bool, error) {
	if strings.TrimSpace(env.ConversationID) != "" {
		c, err := env.Store.GetConversation(env.ConversationID)
		return c, true, err
	}
	out, err := env.Store.ListConversations(daemon.ListConversationsInput{PageSize: 1})
	if err != nil {
		return daemon.Conversation{}, false, err
	}
	if len(out.Conversations) == 0 {
		return daemon.Conversation{}, false, nil
	}
	return out.Conversations[0], true, nil
}

func runModel(env Env, args []string) int {
	if len(args) == 0 {
		return modelscmd.Run([]string{"list"}, env.Stdin, env.Stdout, env.Stderr)
	}
	id := strings.TrimSpace(args[0])
	if id == "router" {
		return modelscmd.Run([]string{"router"}, env.Stdin, env.Stdout, env.Stderr)
	}
	if env.Registry == nil {
		fmt.Fprintln(env.Stderr, "slash /model: model registry unavailable")
		return 1
	}
	p, err := env.Registry.Get(id)
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /model: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Model %s (%s / %s) is configured; use it with --model %s in headless mode or select it in the TUI.\n", p.ID, p.ProviderAdapter, p.ModelSlug, p.ID)
	return 0
}

func parseTokenSize(raw string) (int64, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "k"):
		mult = 1024
		s = strings.TrimSuffix(s, "k")
	case strings.HasSuffix(s, "m"):
		mult = 1024 * 1024
		s = strings.TrimSuffix(s, "m")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > 10_000_000/mult {
		return 0, fmt.Errorf("invalid token size %q (e.g. 32768, 256k, 1m)", raw)
	}
	return n * mult, nil
}

func runContext(env Env, args []string) int {
	if env.Store == nil {
		fmt.Fprintln(env.Stderr, "slash /context: store unavailable")
		return 1
	}
	conv, has, err := currentConversation(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /context: %v\n", err)
		return 1
	}
	if len(args) == 0 {
		if !has {
			fmt.Fprintln(env.Stdout, "No active conversation (empty context ceiling).")
			return 0
		}
		ceiling := conv.ContextCeiling
		if ceiling > 0 {
			fmt.Fprintf(env.Stdout, "Conversation %s context ceiling: %d tokens\n", conv.ID, ceiling)
		} else {
			fmt.Fprintf(env.Stdout, "Conversation %s has no override (0 = model profile/session settings).\n", conv.ID)
		}
		return 0
	}
	if len(args) > 1 {
		fmt.Fprintln(env.Stderr, "slash /context: usage: /context [size]")
		return 2
	}
	size, err := parseTokenSize(args[0])
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /context: %v\n", err)
		return 2
	}
	if !has {
		fmt.Fprintln(env.Stderr, "slash /context: no conversation to update")
		return 1
	}
	updated, err := env.Store.UpdateConversationContextCeiling(conv.ID, size)
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /context: %v\n", err)
		return 1
	}
	if size == 0 {
		fmt.Fprintf(env.Stdout, "Context ceiling cleared for %s (uses model/session setting).\n", updated.ID)
	} else {
		fmt.Fprintf(env.Stdout, "Context ceiling set to %d tokens for %s.\n", size, updated.ID)
	}
	return 0
}

func runConversationCmd(env Env, sub string, args []string) int {
	if env.Store == nil {
		fmt.Fprintf(env.Stderr, "slash /%s: store unavailable\n", sub)
		return 1
	}
	if sub == "list" {
		return conversationscmd.Run(append([]string{"list"}, args...), env.Stdin, env.Stdout, env.Stderr)
	}
	conv, has, err := currentConversation(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /%s: %v\n", sub, err)
		return 1
	}
	if !has {
		fmt.Fprintln(env.Stderr, "slash /compact: no conversation to compact")
		return 1
	}
	return conversationscmd.Run(append([]string{"compact", conv.ID}, args...), env.Stdin, env.Stdout, env.Stderr)
}

func runRename(env Env, args []string) int {
	title := strings.TrimSpace(strings.Join(args, " "))
	if title == "" {
		fmt.Fprintln(env.Stderr, "slash /rename: usage: /rename <title>")
		return 2
	}
	if env.Store == nil {
		fmt.Fprintln(env.Stderr, "slash /rename: store unavailable")
		return 1
	}
	conv, has, err := currentConversation(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /rename: %v\n", err)
		return 1
	}
	if !has {
		fmt.Fprintln(env.Stderr, "slash /rename: no active conversation")
		return 1
	}
	updated, err := env.Store.UpdateConversation(conv.ID, daemon.UpdateAnnotations{Title: &title})
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /rename: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "Renamed conversation %s to %q (title locked).\n", updated.ID, updated.Title)
	return 0
}

func runRewind(env Env, args []string) int {
	if env.Store == nil {
		fmt.Fprintln(env.Stderr, "slash /rewind: store unavailable")
		return 1
	}
	var id string
	var flags []string
	for _, a := range args {
		switch a {
		case "--code-only", "--chat-only", "--json":
			flags = append(flags, a)
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(env.Stderr, "slash /rewind: unknown flag %q\n", a)
				return 2
			}
			if id != "" {
				fmt.Fprintln(env.Stderr, "slash /rewind: at most one checkpoint id")
				return 2
			}
			id = a
		}
	}
	if id == "" {
		return checkpointscmd.Run(append([]string{"list"}, flags...), env.Cwd, env.Stdin, env.Stdout, env.Stderr)
	}
	restoreArgs := append([]string{"restore", id}, flags...)
	return checkpointscmd.Run(restoreArgs, env.Cwd, env.Stdin, env.Stdout, env.Stderr)
}

func runPermissions(env Env) int {
	home, _ := os.UserHomeDir()
	scopes := []struct{ name, path string }{
		{"global", filepath.Join(home, ".gandhi-gravity", "cli", "settings.json")},
		{"project", filepath.Join(env.Cwd, ".agents", "settings.json")},
		{"shared", filepath.Join(env.Cwd, ".agents", "shared-settings.json")},
	}
	adminPath := "/etc/gandhi-gravity/admin_settings.json"
	if os.PathSeparator == '\\' {
		adminPath = filepath.Join(os.Getenv("ProgramData"), "GandhiGravity", "admin_settings.json")
	}
	scopes = append([]struct{ name, path string }{{"admin", adminPath}}, scopes...)
	printed := false
	for _, sc := range scopes {
		raw, err := os.ReadFile(sc.path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			fmt.Fprintf(env.Stderr, "slash /permissions: %s: %v\n", sc.name, err)
			continue
		}
		var doc struct {
			Permissions struct {
				Deny  []string `json:"deny"`
				Ask   []string `json:"ask"`
				Allow []string `json:"allow"`
			} `json:"permissions"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			fmt.Fprintf(env.Stderr, "slash /permissions: %s: invalid JSON: %v\n", sc.name, err)
			continue
		}
		printed = true
		fmt.Fprintf(env.Stdout, "[%s] %s\n", sc.name, sc.path)
		for _, r := range doc.Permissions.Deny {
			fmt.Fprintf(env.Stdout, "  deny  %s\n", r)
		}
		for _, r := range doc.Permissions.Ask {
			fmt.Fprintf(env.Stdout, "  ask   %s\n", r)
		}
		for _, r := range doc.Permissions.Allow {
			fmt.Fprintf(env.Stdout, "  allow %s\n", r)
		}
	}
	if !printed {
		fmt.Fprintln(env.Stdout, "No permission rule files found (default: Ask for every tool until a rule allows it).")
	}
	fmt.Fprintln(env.Stdout, "Edit these files directly or use `gg trust` to manage workspace trust; interactive rule editing is planned for the TUI.")
	return 0
}

func runDiff(ctx context.Context, env Env, args []string) int {
	stat := false
	for _, a := range args {
		switch a {
		case "--stat":
			stat = true
		default:
			fmt.Fprintf(env.Stderr, "slash /diff: unknown flag %q\n", a)
			return 2
		}
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		fmt.Fprintln(env.Stderr, "slash /diff: git not found on PATH")
		return 1
	}
	gitArgs := []string{"-C", env.Cwd, "diff", "--no-color", "--no-ext-diff"}
	if stat {
		gitArgs = append(gitArgs, "--stat")
	}
	gitArgs = append(gitArgs, "HEAD")
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, gitPath, gitArgs...)
	cmd.Dir = env.Cwd
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		// Unborn HEAD: show current unstaged/staged diffs and status instead.
		fallback := exec.CommandContext(cctx, gitPath, "-C", env.Cwd, "status", "--short")
		if fb, ferr := fallback.CombinedOutput(); ferr == nil && strings.TrimSpace(string(fb)) != "" {
			fmt.Fprintln(env.Stdout, strings.TrimSpace(string(fb)))
			return 0
		}
		fmt.Fprintf(env.Stderr, "slash /diff: %v: %s\n", err, strings.TrimSpace(errBuf.String()))
		return 1
	}
	diff := out.String()
	if len(diff) > 200<<10 {
		diff = diff[:200<<10] + "\n[diff truncated at 200 KiB]\n"
	}
	if strings.TrimSpace(diff) == "" {
		fmt.Fprintln(env.Stdout, "(no changes)")
		return 0
	}
	fmt.Fprint(env.Stdout, diff)
	return 0
}

func cliSettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gandhi-gravity", "cli", "settings.json"), nil
}

var errSlashRuleNotFound = errors.New("rule not found")

func runCostCap(env Env, args []string) int {
	path, err := cliSettingsPath()
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /cost: %v\n", err)
		return 1
	}
	reset := args[0] == "reset-cap"
	var capUSD float64
	if reset {
		if len(args) != 1 {
			fmt.Fprintln(env.Stderr, "slash /cost: reset-cap takes no arguments")
			return 2
		}
	} else {
		if len(args) != 2 {
			fmt.Fprintln(env.Stderr, "slash /cost: usage: /cost cap <usd> | /cost reset-cap")
			return 2
		}
		val, perr := strconv.ParseFloat(args[1], 64)
		if perr != nil || !(val > 0) || val > 1_000_000 || math.IsNaN(val) || math.IsInf(val, 0) {
			fmt.Fprintf(env.Stderr, "slash /cost: invalid cap %q (must be a positive USD amount up to 1000000)\n", args[1])
			return 2
		}
		capUSD = val
	}
	err = daemon.UpdateJSONFile(path, func(doc map[string]json.RawMessage) error {
		caps := map[string]any{}
		if raw, ok := doc["spendCaps"]; ok {
			_ = json.Unmarshal(raw, &caps)
		}
		if reset {
			caps["perSessionUsd"] = 0
		} else {
			caps["perSessionUsd"] = capUSD
		}
		raw, err := json.Marshal(caps)
		if err != nil {
			return err
		}
		doc["spendCaps"] = raw
		return nil
	})
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /cost: %v\n", err)
		return 1
	}
	if reset {
		fmt.Fprintln(env.Stdout, "Session spend cap reset (perSessionUsd=0).")
	} else {
		fmt.Fprintf(env.Stdout, "Session spend cap set to $%.2f (perSessionUsd).\n", capUSD)
	}
	return 0
}

func settingsPathForScope(scope, cwd string) (string, error) {
	switch scope {
	case "", "global":
		return cliSettingsPath()
	case "project":
		return filepath.Join(cwd, ".agents", "settings.json"), nil
	case "shared":
		return filepath.Join(cwd, ".agents", "shared-settings.json"), nil
	}
	return "", fmt.Errorf("unknown permission scope %q (want global, project, or shared)", scope)
}

func runPermissionsEdit(env Env, args []string) int {
	scope := "global"
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "global", "project", "shared":
			scope = strings.ToLower(args[0])
			args = args[1:]
		}
	}
	if len(args) == 0 {
		fmt.Fprintln(env.Stderr, "slash /permissions: usage: /permissions [global|project|shared] [allow|ask|deny <rule>] | ... remove <rule>")
		return 2
	}
	path, err := settingsPathForScope(scope, env.Cwd)
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /permissions: %v\n", err)
		return 2
	}
	action := strings.ToLower(args[0])
	if action == "remove" {
		if len(args) < 2 || strings.TrimSpace(strings.Join(args[1:], " ")) == "" {
			fmt.Fprintf(env.Stderr, "slash /permissions: usage: /permissions [%s] remove <rule>\n", scope)
			return 2
		}
		rule := strings.TrimSpace(strings.Join(args[1:], " "))
		err = daemon.UpdateJSONFile(path, func(doc map[string]json.RawMessage) error {
			perms := map[string][]string{}
			if raw, ok := doc["permissions"]; ok {
				_ = json.Unmarshal(raw, &perms)
			}
			removed := false
			for _, k := range []string{"deny", "ask", "allow"} {
				out := perms[k][:0]
				for _, r := range perms[k] {
					if r == rule {
						removed = true
						continue
					}
					out = append(out, r)
				}
				perms[k] = out
			}
			if !removed {
				return errSlashRuleNotFound
			}
			raw, err := json.Marshal(perms)
			if err != nil {
				return err
			}
			doc["permissions"] = raw
			return nil
		})
		if errors.Is(err, errSlashRuleNotFound) {
			fmt.Fprintf(env.Stderr, "slash /permissions: rule %q not found in %s settings\n", rule, scope)
			return 1
		}
		if err != nil {
			fmt.Fprintf(env.Stderr, "slash /permissions: %v\n", err)
			return 1
		}
		fmt.Fprintf(env.Stdout, "Removed %s rule %s\n", scope, rule)
		return 0
	}
	if action != "allow" && action != "ask" && action != "deny" {
		fmt.Fprintln(env.Stderr, "slash /permissions: usage: /permissions [global|project|shared] [allow|ask|deny <rule>] | ... remove <rule>")
		return 2
	}
	if len(args) < 2 {
		fmt.Fprintf(env.Stderr, "slash /permissions: usage: /permissions [%s] %s <rule>\n", scope, action)
		return 2
	}
	rule := strings.TrimSpace(strings.Join(args[1:], " "))
	if rule == "" || strings.ContainsAny(rule, "\r\n\x00") || len(rule) > 1024 {
		fmt.Fprintln(env.Stderr, "slash /permissions: invalid rule")
		return 2
	}
	err = daemon.UpdateJSONFile(path, func(doc map[string]json.RawMessage) error {
		perms := map[string][]string{}
		if raw, ok := doc["permissions"]; ok {
			_ = json.Unmarshal(raw, &perms)
		}
		exists := false
		for _, r := range perms[action] {
			if r == rule {
				exists = true
			}
		}
		if !exists {
			perms[action] = append(perms[action], rule)
		}
		raw, err := json.Marshal(perms)
		if err != nil {
			return err
		}
		doc["permissions"] = raw
		return nil
	})
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /permissions: %v\n", err)
		return 1
	}
	if scope != "global" {
		fmt.Fprintf(env.Stdout, "%s rule %s(%s) (workspace rules apply only when the workspace is trusted)\n", strings.Title(scope), action, rule)
	} else {
		fmt.Fprintf(env.Stdout, "Global rule %s(%s)\n", action, rule)
	}
	return 0
}

func runKeybindings(env Env) int {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(env.Stderr, "slash /keybindings: %v\n", err)
		return 1
	}
	path := filepath.Join(home, ".gandhi-gravity", "cli", "keybindings.json")
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		fmt.Fprintf(env.Stdout, "Keybindings file: %s (not created; built-in defaults are active).\n", path)
		fmt.Fprintln(env.Stdout, `Create it as {"bindings":{"cli.exit":"ctrl+d","mode.cycle":"shift+tab","trajectory":"ctrl+o","agentView":"alt+["}}.`)
	case err != nil:
		fmt.Fprintf(env.Stderr, "slash /keybindings: %v\n", err)
		return 1
	default:
		fmt.Fprintf(env.Stdout, "Keybindings file: %s\n%s", path, string(raw))
	}
	return 0
}
