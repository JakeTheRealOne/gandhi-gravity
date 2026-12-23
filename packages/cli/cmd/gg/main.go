package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/acpcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/agentcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/agentviewcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/blamecmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/checkpointscmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/conversationscmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/costcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/localcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/modelscmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/reviewcmd"
	"github.com/gandhi-gravity/gandhi-gravity/packages/cli/internal/servercmd"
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
	case args[0] == "checkpoints":
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "gg: resolve working directory: %v\n", err)
			os.Exit(1)
		}
		os.Exit(checkpointscmd.Run(args[1:], wd, os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "conversations":
		os.Exit(conversationscmd.Run(args[1:], os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "review" || args[0] == "security-review":
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "gg: resolve working directory: %v\n", err)
			os.Exit(1)
		}
		os.Exit(reviewcmd.Run(args[1:], args[0], wd, os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "blame":
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "gg: resolve working directory: %v\n", err)
			os.Exit(1)
		}
		os.Exit(blamecmd.Run(args[1:], wd, os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "agentview":
		os.Exit(agentviewcmd.Run(args[1:], os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "local":
		os.Exit(localcmd.Run(args[1:], os.Stdout, os.Stderr))
	case args[0] == "acp":
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "gg: resolve working directory: %v\n", err)
			os.Exit(1)
		}
		os.Exit(acpcmd.Run(args[1:], wd, os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "cost" || args[0] == "usage":
		os.Exit(costcmd.Run(args[1:], os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "models":
		os.Exit(modelscmd.Run(args[1:], os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "server":
		os.Exit(servercmd.Run(args[1:], os.Stdin, os.Stdout, os.Stderr))
	case args[0] == "help" || args[0] == "-h" || args[0] == "--help":
		if args[0] == "help" && len(args) > 1 {
			os.Exit(helpSubcommand(args[1:][0]))
		}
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
  gg server <start | status | stop | restart | run> [--addr <host:port>] [--json]
  gg vault <add <provider> | list | edit <key-id> | test [key-id] | rotate <key-id> | remove <key-id> | unlock | lock>
  gg trust <status [path] | add [path] | remove [path] | list>
  gg models <list | add | edit <id> | sync [provider] | router>
  gg cost [--session <id> | --today | --month] [--json]      (alias: usage)
  gg checkpoints <list | diff <id> | restore <id> [--code-only|--chat-only] | gc>
  gg conversations <list | clean | compact>
  gg agentview [search] [--needs-you] [--json]
  gg blame <file> [--lines L1-L2] [--json]
  gg review | gg security-review [path] [--branch <base>] [--model <id>] [--json]
  gg local <status | discover> [--json]
  gg acp                              Run Agent Client Protocol stdio server
  gg help [subcommand]

Run "gg <subcommand> help" for command details.`)
}

func helpSubcommand(sub string) int {
	switch sub {
	case "vault":
		return vaultcmd.Run([]string{"help"}, os.Stdin, os.Stdout, os.Stderr)
	case "trust":
		wd, _ := os.Getwd()
		return trustcmd.Run([]string{"help"}, wd, os.Stdin, os.Stdout, os.Stderr)
	case "models":
		return modelscmd.Run([]string{"help"}, os.Stdin, os.Stdout, os.Stderr)
	case "cost", "usage":
		return costcmd.Run([]string{"-h"}, os.Stdin, os.Stdout, os.Stderr)
	case "conversations":
		return conversationscmd.Run([]string{"help"}, os.Stdin, os.Stdout, os.Stderr)
	case "checkpoints":
		wd, _ := os.Getwd()
		return checkpointscmd.Run([]string{"help"}, wd, os.Stdin, os.Stdout, os.Stderr)
	case "server":
		return servercmd.Run([]string{"help"}, os.Stdin, os.Stdout, os.Stderr)
	case "local":
		return localcmd.Run([]string{"help"}, os.Stdout, os.Stderr)
	case "agentview":
		return agentviewcmd.Run([]string{"--help"}, os.Stdin, os.Stdout, os.Stderr)
	case "blame":
		return blamecmd.Run([]string{"--help"}, getwd(), os.Stdin, os.Stdout, os.Stderr)
	case "review":
		return reviewcmd.Run([]string{"--help"}, "review", getwd(), os.Stdin, os.Stdout, os.Stderr)
	case "security-review":
		return reviewcmd.Run([]string{"--help"}, "security-review", getwd(), os.Stdin, os.Stdout, os.Stderr)
	case "acp":
		return acpcmd.Run([]string{"--help"}, getwd(), os.Stdin, os.Stdout, os.Stderr)
	default:
		fmt.Fprintf(os.Stderr, "gg: unknown subcommand %q\n", sub)
		printUsage(os.Stderr)
		return 2
	}
}

func getwd() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}
