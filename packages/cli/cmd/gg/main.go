package main

import (
	"fmt"
	"io"
	"os"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/vaultcmd"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		printUsage(os.Stderr)
		os.Exit(2)
	}
	switch args[0] {
	case "vault":
		os.Exit(vaultcmd.Run(args[1:], os.Stdin, os.Stdout, os.Stderr))
	case "help", "-h", "--help":
		printUsage(os.Stdout)
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "gg: unknown command %q\n", args[0])
		printUsage(os.Stderr)
		os.Exit(2)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `Gandhi Gravity CLI (gg)

Usage:
  gg vault <add <provider> | list | edit <key-id> | test [key-id] | rotate <key-id> | remove <key-id> | unlock | lock>
  gg help

Run "gg vault help" for vault command details.`)
}
