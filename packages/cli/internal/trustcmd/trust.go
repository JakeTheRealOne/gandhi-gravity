// Package trustcmd implements `gg trust` workspace trust management (PRD-SEC-002).
package trustcmd

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

const usageText = `Usage: gg trust <status [path] | add [path] | remove [path] | list>

  status [path]   Show whether the workspace is trusted or in Restricted Mode (default: cwd).
  add [path]      Trust the workspace so its .agents rules and repo configs apply.
  remove [path]   Revoke trust and return the workspace to Restricted Mode.
  list            List trusted workspaces.
`

func Run(args []string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	sub := args[0]
	rest := args[1:]
	for _, a := range rest {
		if a == "-h" || a == "--help" {
			fmt.Fprint(stdout, usageText)
			return 0
		}
	}
	switch sub {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return 0
	case "list":
		if len(rest) != 0 {
			fmt.Fprintln(stderr, "gg trust: list takes no arguments")
			return 2
		}
	case "status", "add", "remove":
		if len(rest) > 1 {
			fmt.Fprintf(stderr, "gg trust: %s takes at most one workspace path\n", sub)
			return 2
		}
	default:
		fmt.Fprintf(stderr, "gg trust: unknown subcommand %q\n\n%s", sub, usageText)
		return 2
	}
	trust, err := daemon.OpenWorkspaceTrust(daemon.WorkspaceTrustOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg trust: %v\n", err)
		return 1
	}
	if sub == "list" {
		entries, err := trust.List()
		if err != nil {
			fmt.Fprintf(stderr, "gg trust: %v\n", err)
			return 1
		}
		if len(entries) == 0 {
			fmt.Fprintln(stdout, "No trusted workspaces.")
			return 0
		}
		for _, entry := range entries {
			fmt.Fprintln(stdout, entry)
		}
		return 0
	}
	target := cwd
	if len(rest) == 1 {
		target = rest[0]
		if !filepath.IsAbs(target) {
			target = filepath.Join(cwd, target)
		}
	}
	switch sub {
	case "status":
		canonical, trusted, err := status(trust, target)
		if err != nil {
			fmt.Fprintf(stderr, "gg trust: %v\n", err)
			return 1
		}
		if trusted {
			fmt.Fprintf(stdout, "trusted: %s\n", canonical)
		} else {
			fmt.Fprintf(stdout, "restricted: %s\nRestricted Mode is active: workspace .agents rules and repo-controlled configs are ignored. Run \"gg trust add\" to trust this workspace.\n", canonical)
		}
	case "add":
		canonical, err := trust.Trust(target)
		if err != nil {
			fmt.Fprintf(stderr, "gg trust: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "trusted: %s\n", canonical)
	case "remove":
		canonical, err := trust.Revoke(target)
		if err != nil {
			fmt.Fprintf(stderr, "gg trust: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "restricted: %s\n", canonical)
	}
	return 0
}

func status(trust *daemon.WorkspaceTrust, target string) (string, bool, error) {
	canonical, err := filepath.Abs(strings.TrimSpace(target))
	if err != nil {
		return "", false, err
	}
	canonical = filepath.Clean(canonical)
	ok, statusErr := trust.IsTrusted(canonical)
	if statusErr != nil {
		return "", false, statusErr
	}
	return canonical, ok, nil
}
