// Package servercmd implements `gg server` shared local daemon lifecycle (FSD §3.1).
package servercmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

const usageText = `Usage: gg server <start | status | stop | restart | run> [--addr <host:port>] [--json]

  start [--addr]    Start the shared local daemon in the background (default 127.0.0.1:0).
  status [--json]   Show whether the daemon is running, its pid, and its loopback address.
  stop              Stop a running daemon.
  restart [--addr]  Stop then start the daemon (reuses the previous address unless --addr is given).
  run [--addr]      Run the daemon in the foreground (loopback addresses only).

The daemon serves the CSRF-protected ConversationService API over loopback only.
Its state (including the CSRF token) lives in ~/.gandhi-gravity/cli/daemon/server.json (0600).
`

// executable is overridable in tests so start/stop can spawn a built gg binary.
var executable = os.Executable

type serverState struct {
	PID       int       `json:"pid"`
	Address   string    `json:"address"`
	CSRFToken string    `json:"csrfToken"`
	StartedAt time.Time `json:"startedAt"`
}

func daemonDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".gandhi-gravity", "cli", "daemon"), nil
}

func statePath() (string, error) {
	dir, err := daemonDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "server.json"), nil
}

func logPath() (string, error) {
	dir, err := daemonDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "server.log"), nil
}

func readState(path string) (serverState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return serverState{}, err
	}
	var st serverState
	if err := json.Unmarshal(raw, &st); err != nil {
		return serverState{}, fmt.Errorf("corrupt server state: %w", err)
	}
	if st.PID <= 0 || strings.TrimSpace(st.Address) == "" || st.CSRFToken == "" {
		return serverState{}, errors.New("corrupt server state: missing pid/address/token")
	}
	return st, nil
}

func writeState(path string, st serverState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "server-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, os.ErrPermission) {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func removeStateIfPID(path string, pid int) {
	st, err := readState(path)
	if err == nil && st.PID == pid {
		_ = os.Remove(path)
	}
}

// loadRunning returns the live state, or ok=false when no live daemon exists.
// A stale state file (dead pid) is removed.
func loadRunning(path string) (serverState, bool, error) {
	st, err := readState(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return serverState{}, false, nil
		}
		return serverState{}, false, err
	}
	if !processAlive(st.PID) {
		_ = os.Remove(path)
		return serverState{}, false, nil
	}
	return st, true, nil
}

func validateLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("invalid address %q: %w", addr, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("invalid port in %q", addr)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("address %q must bind a loopback interface (127.0.0.1, ::1, or localhost)", addr)
	}
	return nil
}

func newCSRFToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate CSRF token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	_ = stdin
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	sub := args[0]
	rest := args[1:]
	fs := flag.NewFlagSet("gg server "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }
	var addr string
	var jsonOut bool
	fs.StringVar(&addr, "addr", "", "")
	fs.BoolVar(&jsonOut, "json", false, "")

	switch sub {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return 0
	case "start", "status", "stop", "restart", "run":
	default:
		fmt.Fprintf(stderr, "gg server: unknown subcommand %q\n\n%s", sub, usageText)
		return 2
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gg server: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if jsonOut && (sub == "start" || sub == "stop" || sub == "restart" || sub == "run") {
		fmt.Fprintf(stderr, "gg server: --json is only supported for status\n")
		return 2
	}
	if addr != "" && (sub == "status" || sub == "stop") {
		fmt.Fprintf(stderr, "gg server: %s does not accept --addr\n", sub)
		return 2
	}
	if addr != "" {
		if err := validateLoopbackAddr(addr); err != nil {
			fmt.Fprintf(stderr, "gg server: %v\n", err)
			return 2
		}
	}
	path, err := statePath()
	if err != nil {
		fmt.Fprintf(stderr, "gg server: %v\n", err)
		return 1
	}

	switch sub {
	case "run":
		if addr == "" {
			addr = "127.0.0.1:0"
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := serve(ctx, addr, stdout); err != nil {
			fmt.Fprintf(stderr, "gg server: %v\n", err)
			return 1
		}
		return 0
	case "status":
		st, ok, err := loadRunning(path)
		if err != nil {
			fmt.Fprintf(stderr, "gg server: %v\n", err)
			return 1
		}
		if jsonOut {
			out := struct {
				Running   bool       `json:"running"`
				PID       int        `json:"pid,omitempty"`
				Address   string     `json:"address,omitempty"`
				URL       string     `json:"url,omitempty"`
				StartedAt *time.Time `json:"startedAt,omitempty"`
			}{Running: ok}
			if ok {
				started := st.StartedAt.UTC()
				out.PID = st.PID
				out.Address = st.Address
				out.URL = "http://" + st.Address
				out.StartedAt = &started
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(out)
			return 0
		}
		if !ok {
			fmt.Fprintln(stdout, "gg server: not running")
			return 0
		}
		fmt.Fprintf(stdout, "gg server: running (pid %d) on http://%s since %s\n", st.PID, st.Address, st.StartedAt.UTC().Format(time.RFC3339))
		return 0
	case "stop":
		stopped, pid, err := stopDaemon(path)
		if err != nil {
			fmt.Fprintf(stderr, "gg server: %v\n", err)
			return 1
		}
		if !stopped {
			fmt.Fprintln(stdout, "gg server: not running")
			return 0
		}
		fmt.Fprintf(stdout, "gg server: stopped pid %d\n", pid)
		return 0
	case "start":
		if addr == "" {
			addr = "127.0.0.1:0"
		}
		return startDaemon(path, addr, stdout, stderr)
	case "restart":
		prevAddr := ""
		if st, ok, err := loadRunning(path); err != nil {
			fmt.Fprintf(stderr, "gg server: %v\n", err)
			return 1
		} else if ok {
			prevAddr = st.Address
		}
		if _, _, err := stopDaemon(path); err != nil {
			fmt.Fprintf(stderr, "gg server: %v\n", err)
			return 1
		}
		if addr == "" {
			// Ephemeral :0 ports cannot be reused verbatim; fall back to default.
			if strings.HasSuffix(prevAddr, ":0") {
				addr = "127.0.0.1:0"
			} else if prevAddr != "" {
				addr = prevAddr
			} else {
				addr = "127.0.0.1:0"
			}
		}
		return startDaemon(path, addr, stdout, stderr)
	}
	return 2
}

func startDaemon(path, addr string, stdout, stderr io.Writer) int {
	if st, ok, err := loadRunning(path); err != nil {
		fmt.Fprintf(stderr, "gg server: %v\n", err)
		return 1
	} else if ok {
		fmt.Fprintf(stdout, "gg server: already running (pid %d) on http://%s\n", st.PID, st.Address)
		return 0
	}
	exe, err := executable()
	if err != nil {
		fmt.Fprintf(stderr, "gg server: resolve executable: %v\n", err)
		return 1
	}
	lp, err := logPath()
	if err != nil {
		fmt.Fprintf(stderr, "gg server: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(filepath.Dir(lp), 0o700); err != nil {
		fmt.Fprintf(stderr, "gg server: %v\n", err)
		return 1
	}
	logFile, err := os.OpenFile(lp, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fmt.Fprintf(stderr, "gg server: open log: %v\n", err)
		return 1
	}
	defer logFile.Close()

	cmd := exec.Command(exe, "server", "run", "--addr", addr)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = detachedSysProcAttr()
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "gg server: start failed: %v\n", err)
		return 1
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case waitErr := <-exited:
			// The child may have failed before writing state.
			fmt.Fprintf(stderr, "gg server: daemon exited during startup: %v\n", waitErr)
			fmt.Fprintf(stderr, "gg server: see %s\n", lp)
			return 1
		default:
		}
		if st, ok, err := loadRunning(path); err == nil && ok {
			fmt.Fprintf(stdout, "gg server: started (pid %d) on http://%s\n", st.PID, st.Address)
			return 0
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	fmt.Fprintf(stderr, "gg server: daemon did not become ready in time; see %s\n", lp)
	return 1
}

func stopDaemon(path string) (bool, int, error) {
	st, ok, err := loadRunning(path)
	if err != nil || !ok {
		return false, 0, err
	}
	proc, err := os.FindProcess(st.PID)
	if err != nil {
		return false, 0, err
	}
	if err := proc.Kill(); err != nil && processAlive(st.PID) {
		return false, 0, err
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(st.PID) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = os.Remove(path)
	return true, st.PID, nil
}

// serve listens on a loopback address, records state, and serves the
// ConversationService API until ctx is cancelled.
func serve(ctx context.Context, addr string, stdout io.Writer) error {
	if err := validateLoopbackAddr(addr); err != nil {
		return err
	}
	path, err := statePath()
	if err != nil {
		return err
	}
	token, err := newCSRFToken()
	if err != nil {
		return err
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		return err
	}
	defer store.Close()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	st := serverState{
		PID:       os.Getpid(),
		Address:   ln.Addr().String(),
		CSRFToken: token,
		StartedAt: time.Now().UTC(),
	}
	if err := writeState(path, st); err != nil {
		ln.Close()
		return err
	}
	defer removeStateIfPID(path, st.PID)
	if stdout != nil {
		fmt.Fprintf(stdout, "gg server listening on http://%s\n", st.Address)
	}
	convHandler := daemon.NewConversationHTTPHandler(store, token)
	turnRT, err := newTurnRuntime(currentWorkspace(), store, token)
	if err != nil {
		ln.Close()
		return err
	}
	defer turnRT.Close()
	mux := http.NewServeMux()
	mux.Handle("/v1/turn", turnRT)
	mux.Handle("/", convHandler)
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
