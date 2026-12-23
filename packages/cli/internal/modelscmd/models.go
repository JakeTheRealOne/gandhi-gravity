// Package modelscmd implements `gg models` (FSD §3.1).
package modelscmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const usageText = `Usage: gg models <list | add | edit <id> | sync [provider] | router>

  list [--json]
        List configured models and the Auto router config.
  add <id> [--provider-adapter A] [--model-slug S] [--vault-key-id ID] [--label L] [--json]
        Add or replace a model profile in models.json.
  edit <id> [flags] [--json]
        Edit a model profile; with no edit flags, show the profile.
        Flags: --label, --provider-adapter, --model-slug, --vault-key-id,
               --context-length, --max-output-tokens, --temperature, --top-p,
               --thinking-mode, --thinking-budget, --default-effort
  sync [provider] [--key KEY_ID] [--json]
        Add unseen models from provider catalog(s) using stored vault keys.
  router [--enable|--disable] [--fast ID] [--coding ID] [--reasoning ID]
         [--local-private ID] [--fallback SLOT,...] [--json]
        Show or update the Auto router slots.
`

var routerSlots = []string{"fast", "coding", "reasoning", "localPrivate"}

type syncResult struct {
	Provider   string `json:"provider"`
	VaultKeyID string `json:"vaultKeyId"`
	Added      int    `json:"added"`
}

type syncReport struct {
	Results []syncResult `json:"results"`
}

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help", "-help":
		fmt.Fprint(stdout, usageText)
		return 0
	}
	for _, a := range args[1:] {
		switch a {
		case "-h", "--help", "-help":
			fmt.Fprint(stdout, usageText)
			return 0
		}
	}
	switch args[0] {
	case "list":
		return runList(args[1:], stdout, stderr)
	case "add":
		return runAdd(args[1:], stdout, stderr)
	case "edit":
		return runEdit(args[1:], stdout, stderr)
	case "sync":
		return runSync(args[1:], stdout, stderr)
	case "router":
		return runRouter(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "gg models: unknown subcommand %q\n\n%s", args[0], usageText)
		return 2
	}
}

// reorderArgs lets flags appear before or after positional arguments, which
// the standard flag package does not allow.
func reorderArgs(args []string, valueFlags map[string]bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			name, _, hasEq := strings.Cut(strings.TrimLeft(a, "-"), "=")
			if !hasEq && valueFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, a)
	}
	return append(flags, positional...)
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "gg models: %v\n", err)
	return 1
}

func parseExit(err error, stdout io.Writer) int {
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usageText)
		return 0
	}
	return 2
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}

func capabilitiesCSV(c daemon.ModelCapabilities) string {
	var out []string
	if c.Tools {
		out = append(out, "tools")
	}
	if c.Vision {
		out = append(out, "vision")
	}
	if c.PromptCaching {
		out = append(out, "promptCaching")
	}
	if c.StructuredOutputs {
		out = append(out, "structuredOutputs")
	}
	if len(out) == 0 {
		return "-"
	}
	return strings.Join(out, ",")
}

func printAutoRouter(w io.Writer, ar daemon.AutoRouterConfig) {
	state := "disabled"
	if ar.Enabled {
		state = "enabled"
	}
	fmt.Fprintf(w, "Auto router: %s\n", state)
	for _, slot := range routerSlots {
		val := ar.Slots[slot]
		if val == "" {
			val = "-"
		}
		fmt.Fprintf(w, "  %s: %s\n", slot, val)
	}
	fallback := "-"
	if len(ar.FallbackOrder) > 0 {
		fallback = strings.Join(ar.FallbackOrder, ", ")
	}
	fmt.Fprintf(w, "  fallback: %s\n", fallback)
}

func printProfile(w io.Writer, p daemon.ModelProfile) {
	key := p.VaultKeyID
	if key == "" {
		key = "-"
	}
	fmt.Fprintf(w, "ID: %s\n", p.ID)
	fmt.Fprintf(w, "Label: %s\n", p.Label)
	fmt.Fprintf(w, "Provider adapter: %s\n", p.ProviderAdapter)
	fmt.Fprintf(w, "Model slug: %s\n", p.ModelSlug)
	fmt.Fprintf(w, "Vault key ID: %s\n", key)
	fmt.Fprintf(w, "Max hardware context: %d\n", p.MaxHardwareContext)
	fmt.Fprintf(w, "Effective context size: %d\n", p.EffectiveContextSize)
	fmt.Fprintf(w, "Max output tokens: %d\n", p.MaxOutputTokens)
	if p.Parameters.Temperature != nil {
		fmt.Fprintf(w, "Temperature: %g\n", *p.Parameters.Temperature)
	}
	if p.Parameters.TopP != nil {
		fmt.Fprintf(w, "Top P: %g\n", *p.Parameters.TopP)
	}
	if p.Thinking.Mode != "" {
		fmt.Fprintf(w, "Thinking mode: %s\n", p.Thinking.Mode)
	}
	if p.Thinking.DefaultEffort != "" {
		fmt.Fprintf(w, "Default effort: %s\n", p.Thinking.DefaultEffort)
	}
	if p.Thinking.BudgetTokens != 0 {
		fmt.Fprintf(w, "Thinking budget: %d\n", p.Thinking.BudgetTokens)
	}
	fmt.Fprintf(w, "Capabilities: %s\n", capabilitiesCSV(p.Capabilities))
}

func runList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg models list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var asJSON bool
	fs.BoolVar(&asJSON, "json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return parseExit(err, stdout)
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: gg models list [--json]")
		return 2
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	cfg, err := reg.Load()
	if err != nil {
		return fail(stderr, err)
	}
	if asJSON {
		return writeJSON(stdout, stderr, cfg)
	}
	if len(cfg.Models) == 0 {
		fmt.Fprintln(stdout, "No models configured.")
	} else {
		w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tPROVIDER\tSLUG\tVAULT KEY ID\tLABEL\tCONTEXT\tCAPABILITIES")
		for _, p := range cfg.Models {
			key := p.VaultKeyID
			if key == "" {
				key = "-"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
				p.ID, p.ProviderAdapter, p.ModelSlug, key, p.Label, p.EffectiveContextSize, capabilitiesCSV(p.Capabilities))
		}
		if err := w.Flush(); err != nil {
			return fail(stderr, err)
		}
	}
	printAutoRouter(stdout, cfg.AutoRouter)
	return 0
}

func runAdd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg models add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var provider, slug, keyID, label string
	var asJSON bool
	fs.StringVar(&provider, "provider-adapter", "", "provider adapter")
	fs.StringVar(&slug, "model-slug", "", "provider model slug")
	fs.StringVar(&keyID, "vault-key-id", "", "vault key id")
	fs.StringVar(&label, "label", "", "display label")
	fs.BoolVar(&asJSON, "json", false, "output JSON")
	valueFlags := map[string]bool{"provider-adapter": true, "model-slug": true, "vault-key-id": true, "label": true}
	if err := fs.Parse(reorderArgs(args, valueFlags)); err != nil {
		return parseExit(err, stdout)
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: gg models add <id> [--provider-adapter A] [--model-slug S] [--vault-key-id ID] [--label L] [--json]")
		return 2
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	saved, err := reg.Upsert(daemon.ModelProfile{
		ID:              fs.Arg(0),
		Label:           label,
		ProviderAdapter: provider,
		VaultKeyID:      keyID,
		ModelSlug:       slug,
		Thinking:        daemon.ThinkingConfig{Mode: "off"},
	})
	if err != nil {
		return fail(stderr, err)
	}
	if asJSON {
		return writeJSON(stdout, stderr, saved)
	}
	fmt.Fprintf(stdout, "Saved model %s\n", saved.ID)
	return 0
}

func runEdit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg models edit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var label, provider, slug, keyID, thinkingMode, defaultEffort string
	var contextLen, maxOutput int64
	var temperature, topP float64
	var thinkingBudget int
	var asJSON bool
	fs.StringVar(&label, "label", "", "display label")
	fs.StringVar(&provider, "provider-adapter", "", "provider adapter")
	fs.StringVar(&slug, "model-slug", "", "provider model slug")
	fs.StringVar(&keyID, "vault-key-id", "", "vault key id")
	fs.Int64Var(&contextLen, "context-length", 0, "context length")
	fs.Int64Var(&maxOutput, "max-output-tokens", 0, "max output tokens")
	fs.Float64Var(&temperature, "temperature", 0, "temperature")
	fs.Float64Var(&topP, "top-p", 0, "top-p")
	fs.StringVar(&thinkingMode, "thinking-mode", "", "thinking mode")
	fs.IntVar(&thinkingBudget, "thinking-budget", 0, "thinking token budget")
	fs.StringVar(&defaultEffort, "default-effort", "", "default reasoning effort")
	fs.BoolVar(&asJSON, "json", false, "output JSON")
	valueFlags := map[string]bool{
		"label": true, "provider-adapter": true, "model-slug": true, "vault-key-id": true,
		"context-length": true, "max-output-tokens": true, "temperature": true, "top-p": true,
		"thinking-mode": true, "thinking-budget": true, "default-effort": true,
	}
	if err := fs.Parse(reorderArgs(args, valueFlags)); err != nil {
		return parseExit(err, stdout)
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: gg models edit <id> [flags] [--json]")
		return 2
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	p, err := reg.Get(fs.Arg(0))
	if err != nil {
		return fail(stderr, err)
	}
	edited := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "json":
		case "label":
			p.Label = label
			edited = true
		case "provider-adapter":
			p.ProviderAdapter = provider
			edited = true
		case "model-slug":
			p.ModelSlug = slug
			edited = true
		case "vault-key-id":
			p.VaultKeyID = keyID
			edited = true
		case "context-length":
			p.MaxHardwareContext = contextLen
			p.EffectiveContextSize = contextLen
			edited = true
		case "max-output-tokens":
			p.MaxOutputTokens = maxOutput
			edited = true
		case "temperature":
			v := temperature
			p.Parameters.Temperature = &v
			edited = true
		case "top-p":
			v := topP
			p.Parameters.TopP = &v
			edited = true
		case "thinking-mode":
			p.Thinking.Mode = thinkingMode
			edited = true
		case "thinking-budget":
			p.Thinking.BudgetTokens = thinkingBudget
			edited = true
		case "default-effort":
			p.Thinking.DefaultEffort = defaultEffort
			edited = true
		}
	})
	if edited {
		p, err = reg.Upsert(p)
		if err != nil {
			return fail(stderr, err)
		}
	}
	if asJSON {
		return writeJSON(stdout, stderr, p)
	}
	printProfile(stdout, p)
	return 0
}

func runSync(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg models sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var keyID string
	var asJSON bool
	fs.StringVar(&keyID, "key", "", "vault key id")
	fs.BoolVar(&asJSON, "json", false, "output JSON")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"key": true})); err != nil {
		return parseExit(err, stdout)
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "usage: gg models sync [provider] [--key KEY_ID] [--json]")
		return 2
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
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
	keys, err := v.ListKeys()
	if err != nil {
		return fail(stderr, err)
	}

	provider := ""
	if fs.NArg() == 1 {
		provider = strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	}
	keyID = strings.ToLower(strings.TrimSpace(keyID))

	type target struct{ provider, keyID string }
	var targets []target
	findKey := func(id string) (vault.KeyMetadata, bool) {
		for _, k := range keys {
			if k.KeyID == id {
				return k, true
			}
		}
		return vault.KeyMetadata{}, false
	}
	switch {
	case provider != "" && keyID != "":
		k, ok := findKey(keyID)
		if !ok {
			return fail(stderr, fmt.Errorf("vault key %s not found", keyID))
		}
		if !k.Enabled {
			return fail(stderr, fmt.Errorf("vault key %s is disabled", keyID))
		}
		if k.Provider != provider {
			fmt.Fprintf(stderr, "gg models: vault key %s belongs to provider %q, not %q\n", keyID, k.Provider, provider)
			return 2
		}
		targets = append(targets, target{provider: provider, keyID: keyID})
	case provider != "":
		var enabled []vault.KeyMetadata
		for _, k := range keys {
			if k.Provider == provider && k.Enabled {
				enabled = append(enabled, k)
			}
		}
		switch len(enabled) {
		case 0:
			return fail(stderr, fmt.Errorf("no enabled vault key for provider %q (add one with gg vault add %s)", provider, provider))
		case 1:
			targets = append(targets, target{provider: provider, keyID: enabled[0].KeyID})
		default:
			fmt.Fprintf(stderr, "gg models: multiple enabled vault keys for provider %q; pass --key <vaultKeyId>\n", provider)
			return 2
		}
	case keyID != "":
		k, ok := findKey(keyID)
		if !ok {
			return fail(stderr, fmt.Errorf("vault key %s not found", keyID))
		}
		if !k.Enabled {
			return fail(stderr, fmt.Errorf("vault key %s is disabled", keyID))
		}
		targets = append(targets, target{provider: k.Provider, keyID: keyID})
	default:
		byProvider := map[string]string{}
		var order []string
		for _, k := range keys {
			if !k.Enabled {
				continue
			}
			if _, dup := byProvider[k.Provider]; dup {
				fmt.Fprintf(stderr, "gg models: multiple enabled vault keys for provider %q; run gg models sync %s --key <vaultKeyId>\n", k.Provider, k.Provider)
				return 2
			}
			byProvider[k.Provider] = k.KeyID
			order = append(order, k.Provider)
		}
		if len(order) == 0 {
			if asJSON {
				return writeJSON(stdout, stderr, syncReport{Results: []syncResult{}})
			}
			fmt.Fprintln(stdout, "No enabled vault keys to sync.")
			return 0
		}
		for _, p := range order {
			targets = append(targets, target{provider: p, keyID: byProvider[p]})
		}
	}

	report := syncReport{Results: make([]syncResult, 0, len(targets))}
	for _, t := range targets {
		added, err := reg.SyncCatalog(context.Background(), v, t.provider, t.keyID)
		if err != nil {
			return fail(stderr, err)
		}
		report.Results = append(report.Results, syncResult{Provider: t.provider, VaultKeyID: t.keyID, Added: added})
	}
	if asJSON {
		return writeJSON(stdout, stderr, report)
	}
	for _, r := range report.Results {
		fmt.Fprintf(stdout, "%s: %d model(s) added\n", r.Provider, r.Added)
	}
	return 0
}

func parseFallback(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func runRouter(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg models router", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var enable, disable, asJSON bool
	var fast, coding, reasoning, localPrivate, fallbackRaw string
	fs.BoolVar(&enable, "enable", false, "enable auto routing")
	fs.BoolVar(&disable, "disable", false, "disable auto routing")
	fs.StringVar(&fast, "fast", "", "fast slot model id (empty clears)")
	fs.StringVar(&coding, "coding", "", "coding slot model id (empty clears)")
	fs.StringVar(&reasoning, "reasoning", "", "reasoning slot model id (empty clears)")
	fs.StringVar(&localPrivate, "local-private", "", "localPrivate slot model id (empty clears)")
	fs.StringVar(&fallbackRaw, "fallback", "", "comma-separated fallback slot order (empty clears)")
	fs.BoolVar(&asJSON, "json", false, "output JSON")
	valueFlags := map[string]bool{
		"fast": true, "coding": true, "reasoning": true, "local-private": true, "fallback": true,
	}
	if err := fs.Parse(reorderArgs(args, valueFlags)); err != nil {
		return parseExit(err, stdout)
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: gg models router [--enable|--disable] [--fast ID] [--coding ID] [--reasoning ID] [--local-private ID] [--fallback SLOT,...] [--json]")
		return 2
	}
	if enable && disable {
		fmt.Fprintln(stderr, "gg models: --enable and --disable are mutually exclusive")
		return 2
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		return fail(stderr, err)
	}
	cfg, err := reg.Load()
	if err != nil {
		return fail(stderr, err)
	}
	ar := cfg.AutoRouter
	if ar.Slots == nil {
		ar.Slots = map[string]string{}
	}
	changed := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "json":
		case "enable":
			ar.Enabled = enable
			changed = true
		case "disable":
			ar.Enabled = !disable
			changed = true
		case "fast":
			ar.Slots["fast"] = strings.TrimSpace(fast)
			changed = true
		case "coding":
			ar.Slots["coding"] = strings.TrimSpace(coding)
			changed = true
		case "reasoning":
			ar.Slots["reasoning"] = strings.TrimSpace(reasoning)
			changed = true
		case "local-private":
			ar.Slots["localPrivate"] = strings.TrimSpace(localPrivate)
			changed = true
		case "fallback":
			ar.FallbackOrder = parseFallback(fallbackRaw)
			changed = true
		}
	})
	if changed {
		ar, err = reg.UpdateAutoRouter(ar)
		if err != nil {
			return fail(stderr, err)
		}
	}
	if asJSON {
		return writeJSON(stdout, stderr, ar)
	}
	printAutoRouter(stdout, ar)
	return 0
}
