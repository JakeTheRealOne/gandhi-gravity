// Package vaultcmd implements `gg vault` (PRD-OSS-003).
package vaultcmd

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
	"golang.org/x/term"
)

const usageText = `Usage: gg vault <add|list|edit|test|rotate|remove|unlock|lock>

  add <provider> [--label L] [--base-url URL] [--header Name=Value]...
        Add a key; the secret is read from stdin (hidden on a TTY).
  list  List stored key metadata (secrets are never shown).
  edit <key-id> [--label L] [--base-url URL] [--header Name=Value]...
        [--clear-headers] [--enable|--disable]
  test [key-id]  Probe provider connectivity and latency for one or all keys.
  rotate <key-id>  Replace the stored secret (new secret read from stdin).
  remove <key-id>  Delete a key from the vault.
  unlock  Unlock the vault with GG_VAULT_PASSPHRASE_FILE or the OS keyring.
  lock    Clear the in-memory vault key.
`

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch args[0] {
	case "add":
		return runAdd(args[1:], stdin, stdout, stderr)
	case "list":
		return runList(args[1:], stdout, stderr)
	case "edit":
		return runEdit(args[1:], stdout, stderr)
	case "test":
		return runTest(args[1:], stdout, stderr)
	case "rotate":
		return runRotate(args[1:], stdin, stdout, stderr)
	case "remove":
		return runRemove(args[1:], stdout, stderr)
	case "unlock":
		return runUnlock(stdout, stderr)
	case "lock":
		return runLock(stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return 0
	default:
		fmt.Fprintf(stderr, "gg vault: unknown subcommand %q\n\n%s", args[0], usageText)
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
	fmt.Fprintf(stderr, "gg vault: %v\n", err)
	return 1
}

func openVault() (*vault.Vault, error) {
	v, err := vault.New(vault.Options{})
	if err != nil {
		return nil, err
	}
	if err := v.Unlock(nil); err != nil {
		return nil, err
	}
	return v, nil
}

// headerFlags collects repeatable --header Name=Value flags.
type headerFlags struct {
	set   bool
	items []string
}

func (h *headerFlags) String() string { return strings.Join(h.items, ",") }

func (h *headerFlags) Set(v string) error {
	h.set = true
	h.items = append(h.items, v)
	return nil
}

func (h *headerFlags) headers() (map[string]string, error) {
	if !h.set {
		return nil, nil
	}
	out := make(map[string]string, len(h.items))
	for _, item := range h.items {
		name, val, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("invalid --header %q (want Name=Value)", item)
		}
		out[strings.TrimSpace(name)] = strings.TrimSpace(val)
	}
	return out, nil
}

func readSecret(stdin io.Reader, stderr io.Writer, prompt string) (string, error) {
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(stderr, prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(stderr)
		if err != nil {
			return "", fmt.Errorf("read secret: %w", err)
		}
		s := strings.TrimSpace(string(b))
		if s == "" {
			return "", fmt.Errorf("secret is empty")
		}
		return s, nil
	}
	data, err := io.ReadAll(stdin)
	if err != nil {
		return "", fmt.Errorf("read secret: %w", err)
	}
	s := strings.TrimSpace(string(data))
	if s == "" {
		return "", fmt.Errorf("secret is empty")
	}
	return s, nil
}

func runAdd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg vault add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var label, baseURL string
	var headers headerFlags
	fs.StringVar(&label, "label", "", "label for the key")
	fs.StringVar(&baseURL, "base-url", "", "override provider base URL")
	fs.Var(&headers, "header", "custom HTTP header as Name=Value (repeatable)")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"label": true, "base-url": true, "header": true})); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: gg vault add <provider> [--label L] [--base-url URL] [--header Name=Value]...")
		return 2
	}
	hdrs, err := headers.headers()
	if err != nil {
		return fail(stderr, err)
	}
	v, err := openVault()
	if err != nil {
		return fail(stderr, err)
	}
	secret, err := readSecret(stdin, stderr, "API key: ")
	if err != nil {
		return fail(stderr, err)
	}
	meta, err := v.AddKey(vault.AddKeyInput{
		Provider:      fs.Arg(0),
		Secret:        secret,
		Label:         label,
		BaseURL:       baseURL,
		CustomHeaders: hdrs,
	})
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "Added key %s (%s, %s)\n", meta.KeyID, meta.Provider, meta.MaskedKey)
	return 0
}

func runList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg vault list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: gg vault list")
		return 2
	}
	v, err := openVault()
	if err != nil {
		return fail(stderr, err)
	}
	keys, err := v.ListKeys()
	if err != nil {
		return fail(stderr, err)
	}
	if len(keys) == 0 {
		fmt.Fprintln(stdout, "No keys in vault.")
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "KEY ID\tPROVIDER\tLABEL\tMASKED KEY\tBASE URL\tSTATUS\tUPDATED")
	for _, k := range keys {
		status := "enabled"
		if !k.Enabled {
			status = "disabled"
		}
		base := k.BaseURL
		if base == "" {
			base = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			k.KeyID, k.Provider, k.Label, k.MaskedKey, base, status, k.UpdatedAt.Format(time.RFC3339))
	}
	if err := w.Flush(); err != nil {
		return fail(stderr, err)
	}
	return 0
}

func runEdit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg vault edit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var label, baseURL string
	var headers headerFlags
	var clearHeaders, enable, disable bool
	fs.StringVar(&label, "label", "", "new label")
	fs.StringVar(&baseURL, "base-url", "", "new base URL (empty resets to provider default)")
	fs.Var(&headers, "header", "replace custom headers with Name=Value (repeatable)")
	fs.BoolVar(&clearHeaders, "clear-headers", false, "remove all custom headers")
	fs.BoolVar(&enable, "enable", false, "enable the key")
	fs.BoolVar(&disable, "disable", false, "disable the key")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"label": true, "base-url": true, "header": true})); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: gg vault edit <key-id> [--label L] [--base-url URL] [--header Name=Value]... [--clear-headers] [--enable|--disable]")
		return 2
	}
	if enable && disable {
		fmt.Fprintln(stderr, "gg vault: --enable and --disable are mutually exclusive")
		return 2
	}
	if clearHeaders && headers.set {
		fmt.Fprintln(stderr, "gg vault: --clear-headers and --header are mutually exclusive")
		return 2
	}
	hdrs, err := headers.headers()
	if err != nil {
		return fail(stderr, err)
	}

	var in vault.UpdateKeyInput
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "label":
			in.Label = &label
		case "base-url":
			in.BaseURL = &baseURL
		case "enable":
			en := true
			in.Enabled = &en
		case "disable":
			en := false
			in.Enabled = &en
		}
	})
	if clearHeaders {
		in.CustomHeaders = map[string]string{}
	} else if headers.set {
		in.CustomHeaders = hdrs
	}

	v, err := openVault()
	if err != nil {
		return fail(stderr, err)
	}
	meta, err := v.UpdateKey(fs.Arg(0), in)
	if err != nil {
		return fail(stderr, err)
	}
	status := "enabled"
	if !meta.Enabled {
		status = "disabled"
	}
	fmt.Fprintf(stdout, "Updated key %s (%s, %s, %s)\n", meta.KeyID, meta.Label, meta.MaskedKey, status)
	return 0
}

func runTest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg vault test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "usage: gg vault test [key-id]")
		return 2
	}
	v, err := openVault()
	if err != nil {
		return fail(stderr, err)
	}
	var ids []string
	if fs.NArg() == 1 {
		ids = []string{fs.Arg(0)}
	} else {
		keys, err := v.ListKeys()
		if err != nil {
			return fail(stderr, err)
		}
		if len(keys) == 0 {
			fmt.Fprintln(stdout, "No keys in vault.")
			return 0
		}
		for _, k := range keys {
			ids = append(ids, k.KeyID)
		}
	}
	allOK := true
	for _, id := range ids {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		res, err := v.TestKey(ctx, id)
		cancel()
		if err != nil {
			return fail(stderr, err)
		}
		if res.OK {
			fmt.Fprintf(stdout, "OK   %s  %s  valid (%dms)\n", res.KeyID, res.Provider, res.LatencyMs)
			continue
		}
		allOK = false
		fmt.Fprintf(stdout, "FAIL %s  %s  %s (%dms) %s\n", res.KeyID, res.Provider, res.Status, res.LatencyMs, res.Error)
	}
	if !allOK {
		return 1
	}
	return 0
}

func runRotate(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg vault rotate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: gg vault rotate <key-id>")
		return 2
	}
	v, err := openVault()
	if err != nil {
		return fail(stderr, err)
	}
	secret, err := readSecret(stdin, stderr, "New API key: ")
	if err != nil {
		return fail(stderr, err)
	}
	meta, err := v.RotateKey(fs.Arg(0), secret)
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "Rotated key %s (%s)\n", meta.KeyID, meta.MaskedKey)
	return 0
}

func runRemove(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gg vault remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: gg vault remove <key-id>")
		return 2
	}
	v, err := openVault()
	if err != nil {
		return fail(stderr, err)
	}
	if err := v.DeleteKey(fs.Arg(0)); err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "Removed key %s\n", fs.Arg(0))
	return 0
}

func runUnlock(stdout, stderr io.Writer) int {
	v, err := openVault()
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "Vault unlocked (%s)\n", v.Backend())
	return 0
}

func runLock(stdout, stderr io.Writer) int {
	v, err := openVault()
	if err != nil {
		return fail(stderr, err)
	}
	v.Lock()
	fmt.Fprintln(stdout, "Vault locked (in-memory key cleared; passphrases are never persisted).")
	return 0
}
