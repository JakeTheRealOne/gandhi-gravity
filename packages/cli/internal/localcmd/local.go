// Package localcmd implements `gg local` local runtime discovery (PRD-MOD-002 / FSD §3.1).
package localcmd

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

const usageText = `Usage: gg local <status | discover | pull <model> | serve> [--json]

  status    Show hardware, configured local concurrency, and probed local runtime endpoints.
  discover  List reachable local runtimes (Ollama, LM Studio, vLLM, llama-server).
  pull <model>   Not implemented yet (LiteRT-LM model download).
  serve     Not implemented yet (LiteRT-LM local server).

Environment: OLLAMA_HOST (override Ollama endpoint).
`

type endpoint struct {
	Name string `json:"name"`
	Base string `json:"endpoint"`
	Path string `json:"-"`
	Kind string `json:"-"`
}

type runtimeStatus struct {
	Name      string   `json:"name"`
	Endpoint  string   `json:"endpoint"`
	Reachable bool     `json:"reachable"`
	Models    []string `json:"models,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type statusReport struct {
	Hardware            string          `json:"hardware"`
	LocalMaxConcurrency int             `json:"localMaxConcurrency"`
	Runtimes            []runtimeStatus `json:"runtimes"`
}

func defaultEndpoints() []endpoint {
	ollama := strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	if ollama == "" {
		ollama = "http://127.0.0.1:11434"
	}
	if !strings.HasPrefix(ollama, "http://") && !strings.HasPrefix(ollama, "https://") {
		ollama = "http://" + ollama
	}
	return []endpoint{
		{Name: "ollama", Base: strings.TrimRight(ollama, "/"), Path: "/api/tags", Kind: "ollama"},
		{Name: "lmstudio", Base: "http://127.0.0.1:1234", Path: "/v1/models", Kind: "openai"},
		{Name: "vllm", Base: "http://127.0.0.1:8000", Path: "/v1/models", Kind: "openai"},
		{Name: "llama-server", Base: "http://127.0.0.1:8080", Path: "/v1/models", Kind: "openai"},
	}
}

func probeEndpoint(ctx context.Context, ep endpoint, client *http.Client) runtimeStatus {
	st := runtimeStatus{Name: ep.Name, Endpoint: ep.Base}
	pctx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, ep.Base+ep.Path, nil)
	if err != nil {
		st.Error = "invalid endpoint"
		return st
	}
	resp, err := client.Do(req)
	if err != nil {
		st.Error = "unreachable"
		return st
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		st.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return st
	}
	st.Reachable = true
	var body struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err == nil {
		for _, m := range body.Models {
			if m.Name != "" {
				st.Models = append(st.Models, m.Name)
			}
		}
		for _, m := range body.Data {
			if m.ID != "" {
				st.Models = append(st.Models, m.ID)
			}
		}
	}
	return st
}

func collectRuntimes(ctx context.Context) []runtimeStatus {
	client := &http.Client{Timeout: 600 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	out := make([]runtimeStatus, 0, 4)
	for _, ep := range defaultEndpoints() {
		out = append(out, probeEndpoint(ctx, ep, client))
	}
	return out
}

func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	sub := args[0]
	rest := args[1:]
	if sub == "help" || sub == "-h" || sub == "--help" {
		fmt.Fprint(stdout, usageText)
		return 0
	}
	if sub != "status" && sub != "discover" {
		switch sub {
		case "pull", "serve":
			fmt.Fprintf(stderr, "gg local: %s is not implemented yet\n", sub)
			return 2
		default:
			fmt.Fprintf(stderr, "gg local: unknown subcommand %q\n\n%s", sub, usageText)
			return 2
		}
	}
	fs := flag.NewFlagSet("gg local "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var asJSON bool
	fs.BoolVar(&asJSON, "json", false, "")
	if err := fs.Parse(rest); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "gg local: %s takes no arguments\n", sub)
		return 2
	}
	settings, err := daemon.OpenCLISettings(daemon.CLISettingsOptions{})
	if err != nil {
		fmt.Fprintf(stderr, "gg local: %v\n", err)
		return 1
	}
	loaded, err := settings.Load()
	if err != nil {
		fmt.Fprintf(stderr, "gg local: %v\n", err)
		return 1
	}
	concurrency := loaded.LocalMaxConcurrency
	if concurrency == 0 {
		concurrency = 1
	}
	runtimes := collectRuntimes(context.Background())
	if sub == "discover" && !asJSON {
		found := 0
		for _, r := range runtimes {
			if !r.Reachable {
				continue
			}
			found++
			fmt.Fprintf(stdout, "%s\t%s\t%d model(s)\n", r.Name, r.Endpoint, len(r.Models))
		}
		if found == 0 {
			fmt.Fprintln(stdout, "No local runtimes discovered.")
		}
		return 0
	}
	if sub == "discover" && asJSON {
		reachable := make([]runtimeStatus, 0, len(runtimes))
		for _, r := range runtimes {
			if r.Reachable {
				reachable = append(reachable, r)
			}
		}
		data, err := json.MarshalIndent(reachable, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "gg local: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	report := statusReport{
		Hardware:            fmt.Sprintf("%s/%s (%d CPUs)", runtime.GOOS, runtime.GOARCH, runtime.NumCPU()),
		LocalMaxConcurrency: concurrency,
		Runtimes:            runtimes,
	}
	if asJSON {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "gg local: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	fmt.Fprintf(stdout, "Hardware: %s\nLocal max concurrency: %d\n", report.Hardware, report.LocalMaxConcurrency)
	for _, r := range runtimes {
		status := "unreachable"
		if r.Reachable {
			status = fmt.Sprintf("reachable (%d models)", len(r.Models))
		} else if r.Error != "" {
			status = r.Error
		}
		fmt.Fprintf(stdout, "%-12s %-28s %s\n", r.Name, r.Endpoint, status)
	}
	return 0
}
