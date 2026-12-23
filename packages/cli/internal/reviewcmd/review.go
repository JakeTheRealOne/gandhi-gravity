// Package reviewcmd implements headless `gg review` and `gg security-review`
// (PRD-CAP-011 / FSD §7.4) until the slash runtime lands.
package reviewcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

const usageText = `Usage: gg review [path] [--branch <base>] [--model <id>] [--json] [--fix]
       gg security-review [path] [--branch <base>] [--model <id>] [--json] [--fix]

  Reviews uncommitted changes (default), a path inside the workspace, or the
  diff of <base>...HEAD.

  --branch <base>   Diff against base branch (base...HEAD).
  --model <id>      Model profile (default: autoRouter.fast).
  --json            Print the structured finding report JSON (FSD §7.4).
  --fix             Apply non-breaking suggested replacements through the permission gate.
  --stack           Review each commit in base..HEAD sequentially (stacked branches).
`

func Run(args []string, mode string, cwd string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	if mode != daemon.ReviewModeReview && mode != daemon.ReviewModeSecurity {
		fmt.Fprintf(stderr, "gg: invalid review mode %q\n", mode)
		return 2
	}
	var baseBranch, modelID, pathArg string
	var asJSON, fix, stack bool
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		value := func(flagName string) (string, bool) {
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "gg %s: %s requires a value\n", mode, flagName)
				return "", false
			}
			i++
			return args[i], true
		}
		switch {
		case a == "-h" || a == "--help" || a == "help":
			fmt.Fprint(stdout, usageText)
			return 0
		case a == "--json":
			asJSON = true
		case a == "--fix":
			fix = true
		case a == "--stack":
			stack = true
		case a == "--branch":
			v, ok := value("--branch")
			if !ok {
				return 2
			}
			baseBranch = v
		case strings.HasPrefix(a, "--branch="):
			baseBranch = strings.TrimPrefix(a, "--branch=")
		case a == "--model":
			v, ok := value("--model")
			if !ok {
				return 2
			}
			modelID = v
		case strings.HasPrefix(a, "--model="):
			modelID = strings.TrimPrefix(a, "--model=")
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(stderr, "gg %s: unknown flag %q\n\n%s", mode, a, usageText)
			return 2
		default:
			positional = append(positional, a)
		}
	}
	if len(positional) > 1 {
		fmt.Fprintf(stderr, "gg %s: at most one path target is supported\n", mode)
		return 2
	}
	if len(positional) == 1 {
		pathArg = positional[0]
	}

	if strings.TrimSpace(cwd) == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "gg %s: %v\n", mode, err)
			return 1
		}
		cwd = wd
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg %s: %v\n", mode, err)
		return 1
	}
	v, err := vault.New(vault.Options{})
	if err != nil {
		fmt.Fprintf(stderr, "gg %s: %v\n", mode, err)
		return 1
	}
	if err := v.Unlock(nil); err != nil {
		fmt.Fprintf(stderr, "gg %s: %v\n", mode, err)
		return 1
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg %s: %v\n", mode, err)
		return 1
	}
	defer store.Close()
	report, err := daemon.RunReview(context.Background(), daemon.ReviewOptions{
		Chat: v, Registry: reg, ModelID: modelID, Store: store,
	}, daemon.ReviewTarget{Mode: mode, Workspace: cwd, BaseBranch: baseBranch, Path: pathArg, Stack: stack})
	if err != nil {
		fmt.Fprintf(stderr, "gg %s: %v\n", mode, err)
		if errors.Is(err, daemon.ErrReviewTarget) || errors.Is(err, daemon.ErrInvalidInput) {
			return 2
		}
		return 1
	}
	var applied []string
	var fixSkipped []daemon.ReviewFixSkip
	if fix {
		applied, fixSkipped, err = applyReviewFixes(cwd, report)
		if err != nil {
			fmt.Fprintf(stderr, "gg %s: --fix: %v\n", mode, err)
			return 1
		}
	}
	fixSummary := func(w io.Writer) {
		if !fix {
			return
		}
		fmt.Fprintf(w, "Applied %d fix(es), skipped %d.\n", len(applied), len(fixSkipped))
		for _, sk := range fixSkipped {
			label := sk.File
			if sk.FindingID != "" {
				label = sk.FindingID + " " + label
			}
			fmt.Fprintf(w, "  skipped %s: %s\n", label, sk.Reason)
		}
	}
	if asJSON {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "gg %s: %v\n", mode, err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		fixSummary(stderr)
		return 0
	}
	fmt.Fprintf(stdout, "%s: %s\n", report.Mode, report.Summary)
	if len(report.Findings) == 0 {
		fmt.Fprintln(stdout, "No findings.")
		fixSummary(stdout)
		return 0
	}
	for _, f := range report.Findings {
		cwe := ""
		if f.CWE != "" {
			cwe = " " + f.CWE
		}
		owasp := ""
		if f.OWASP != "" {
			owasp = " " + f.OWASP
		}
		fmt.Fprintf(stdout, "\n[%s] %s %s:%d-%d %s%s%s\n", strings.ToUpper(f.Severity), f.ID, f.File, f.StartLine, f.EndLine, f.Title, cwe, owasp)
		fmt.Fprintf(stdout, "  category: %s\n", f.Category)
		fmt.Fprintf(stdout, "  %s\n", strings.TrimSpace(f.Explanation))
		if f.SuggestedReplacement != "" {
			fmt.Fprintf(stdout, "  suggested replacement:\n%s\n", f.SuggestedReplacement)
		}
	}
	fixSummary(stdout)
	return 0
}

// applyReviewFixes applies suggested replacements through the permission-gated
// edit_file tool, honoring settings toolPermission/agentMode.
func applyReviewFixes(cwd string, report daemon.ReviewReport) ([]string, []daemon.ReviewFixSkip, error) {
	edits, buildSkipped, err := daemon.BuildReviewFixEdits(cwd, report)
	if err != nil {
		return nil, nil, err
	}
	if len(edits) == 0 {
		return nil, buildSkipped, nil
	}
	settingsFile, err := daemon.OpenCLISettings(daemon.CLISettingsOptions{})
	if err != nil {
		return nil, nil, err
	}
	settings, err := settingsFile.Load()
	if err != nil {
		return nil, nil, err
	}
	trust, err := daemon.OpenWorkspaceTrust(daemon.WorkspaceTrustOptions{})
	if err != nil {
		return nil, nil, err
	}
	perms, err := daemon.NewPermissionEngine(cwd, daemon.PermissionEngineOptions{Trust: trust})
	if err != nil {
		return nil, nil, err
	}
	agentMode := strings.ToLower(strings.TrimSpace(settings.AgentMode))
	if agentMode == "" {
		agentMode = "default"
	}
	preset := strings.ToLower(strings.TrimSpace(settings.ToolPermission))
	if preset == "" {
		preset = "request-review"
	}
	planOnly := agentMode == "plan"
	var approver daemon.PermissionApprover
	if preset != "request-review" || agentMode != "default" || planOnly {
		approver = func(_ context.Context, _ daemon.PermissionRequest, d daemon.Decision) (bool, error) {
			if preset == "strict" {
				return false, nil
			}
			if preset == "always-proceed" {
				return true, nil
			}
			switch agentMode {
			case "accept-edits":
				return d.Action == "write_file", nil
			}
			return false, nil
		}
	}
	ex, err := daemon.NewToolExecutor(daemon.ToolExecutorOptions{
		Workspace: cwd, Permissions: perms, Approver: approver, Shell: "auto", PlanOnly: planOnly,
	})
	if err != nil {
		return nil, nil, err
	}
	applied, skipped := daemon.ApplyReviewFixEdits(ex, edits)
	return applied, append(buildSkipped, skipped...), nil
}
