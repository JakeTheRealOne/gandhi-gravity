package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/agentcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/trustcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/vaultcmd"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		printUsage(os.Stderr)
		os.Exit(2)
	}
	switch {
	case args[0] == "vault":
		os.Exit(vaultcmd.Run(args[1:], os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "trust":
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "gg: resolve working directory: %v\n", err)
			os.Exit(1)
		}
		os.Exit(trustcmd.Run(args[1:], wd, os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "help" || args[0] == "-h" || args[0] == "--help":
		printUsage(os.Stdout)
		os.Exit(0)
	case strings.HasPrefix(args[0], "-"):
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "gg: resolve working directory: %v\n", err)
			os.Exit(1)
		}
		os.Exit(agentcmd.Run(args, wd, os.Stdin, os.Stdout, os.Stderr))
	default:
		fmt.Fprintf(os.Stderr, "gg: unknown command %q\n", args[0])
		printUsage(os.Stderr)
		os.Exit(2)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `Gandhi Gravity CLI (gg)

Usage:
  gg -p <prompt> [--model <id>] [--output-format text|json] [--print-timeout <duration>] ...
  gg vault <add <provider> | list | edit <key-id> | test [key-id] | rotate <key-id> | remove <key-id> | unlock | lock>
  gg trust <status [path] | add [path] | remove [path] | list>
  gg help

Run "gg vault help" or "gg trust help" for command details.`)
}
