package servercmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func setupHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func runServer(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := Run(args, strings.NewReader(""), &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func waitForState(t *testing.T, path string, timeout time.Duration) serverState {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if st, err := readState(path); err == nil {
			return st
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("state file %s not written in time", path)
	return serverState{}
}

func TestServeLoopbackCSRFAndStatus(t *testing.T) {
	setupHome(t)
	path, err := statePath()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var serveOut bytes.Buffer
	go func() { done <- serve(ctx, "127.0.0.1:0", &serveOut) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})

	st := waitForState(t, path, 3*time.Second)
	if st.PID != os.Getpid() || !strings.HasPrefix(st.Address, "127.0.0.1:") || len(st.CSRFToken) != 64 {
		t.Fatalf("state = %+v", st)
	}
	if !processAlive(st.PID) {
		t.Fatal("own pid reported dead")
	}
	// Windows ignores POSIX permission bits; the file inherits the user profile ACL.
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("state file permissions too open: %v", info.Mode().Perm())
		}
	}

	url := "http://" + st.Address + "/product.v1.ConversationService/ListConversations"
	do := func(token string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(`{"pageSize":5}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connect-Protocol-Version", "1")
		if token != "" {
			req.Header.Set("x-gandhi-csrf-token", token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := do("")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("no token: status=%d body=%s", resp.StatusCode, body)
	}
	resp = do(st.CSRFToken)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
		t.Fatalf("with token: status=%d body=%s", resp.StatusCode, body)
	}

	code, out, errOut := runServer(t, "status")
	if code != 0 || !strings.Contains(out, "running (pid") || strings.Contains(out, st.CSRFToken) {
		t.Fatalf("status exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runServer(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status json exit=%d err=%q", code, errOut)
	}
	var status struct {
		Running bool   `json:"running"`
		PID     int    `json:"pid"`
		Address string `json:"address"`
		URL     string `json:"url"`
	}
	if err := json.Unmarshal([]byte(out), &status); err != nil || !status.Running || status.PID != os.Getpid() || status.URL != "http://"+st.Address {
		t.Fatalf("status json = %s (err=%v)", out, err)
	}
	if strings.Contains(out, st.CSRFToken) {
		t.Fatal("status --json leaked CSRF token")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("state file not removed on shutdown: %v", err)
	}
	if strings.Contains(serveOut.String(), st.CSRFToken) {
		t.Fatal("serve output leaked CSRF token")
	}
}

func TestRunValidationAndNotRunning(t *testing.T) {
	setupHome(t)
	code, out, _ := runServer(t, "status")
	if code != 0 || !strings.Contains(out, "not running") {
		t.Fatalf("status exit=%d out=%q", code, out)
	}
	code, out, _ = runServer(t, "stop")
	if code != 0 || !strings.Contains(out, "not running") {
		t.Fatalf("stop exit=%d out=%q", code, out)
	}
	code, out, _ = runServer(t, "help")
	if code != 0 || !strings.Contains(out, "Usage: gg server") {
		t.Fatalf("help exit=%d out=%q", code, out)
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"bogus"}, "unknown subcommand"},
		{[]string{"status", "extra"}, "unexpected argument"},
		{[]string{"run", "--addr", "0.0.0.0:1234"}, "loopback"},
		{[]string{"start", "--addr", "192.168.1.10:1234"}, "loopback"},
		{[]string{"status", "--addr", "127.0.0.1:1"}, "does not accept --addr"},
		{[]string{"status", "--json=true", "extra"}, "unexpected argument"},
		{[]string{"stop", "--json"}, "--json is only supported for status"},
	}
	for _, tc := range cases {
		code, _, errOut := runServer(t, tc.args...)
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Errorf("%v: exit=%d stderr=%q (want %q)", tc.args, code, errOut, tc.want)
		}
	}

	// Stale state for a dead pid is reported as not running and removed.
	path, err := statePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeState(path, serverState{PID: 999999, Address: "127.0.0.1:1", CSRFToken: "tok", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runServer(t, "status", "--json")
	if code != 0 || !strings.Contains(out, `"running": false`) {
		t.Fatalf("stale status exit=%d out=%q err=%q", code, out, errOut)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stale state not removed: %v", err)
	}
}

func TestStartStopRestartWithBinary(t *testing.T) {
	setupHome(t)
	bin := filepath.Join(t.TempDir(), "gg-test.exe")
	cmd := exec.Command("go", "build", "-o", bin, "../../cmd/gg")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build gg: %v\n%s", err, out)
	}
	orig := executable
	executable = func() (string, error) { return bin, nil }
	t.Cleanup(func() { executable = orig })

	path, err := statePath()
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runServer(t, "start", "--addr", "127.0.0.1:0")
	if code != 0 || !strings.Contains(out, "started (pid") {
		t.Fatalf("start exit=%d out=%q err=%q", code, out, errOut)
	}
	st := waitForState(t, path, 3*time.Second)
	t.Cleanup(func() {
		_, _, _ = stopDaemon(path)
	})
	if st.PID == os.Getpid() || !processAlive(st.PID) {
		t.Fatalf("child pid not alive: %+v", st)
	}
	// Idempotent start reports the running daemon without spawning a second one.
	code, out, errOut = runServer(t, "start")
	if code != 0 || !strings.Contains(out, "already running") {
		t.Fatalf("second start exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runServer(t, "status")
	if code != 0 || !strings.Contains(out, "running") {
		t.Fatalf("status exit=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runServer(t, "restart", "--addr", "127.0.0.1:0")
	if code != 0 || !strings.Contains(out, "started (pid") {
		t.Fatalf("restart exit=%d out=%q err=%q", code, out, errOut)
	}
	st2 := waitForState(t, path, 3*time.Second)
	if st2.PID == st.PID || !processAlive(st2.PID) {
		t.Fatalf("restart did not replace daemon: old=%d new=%d", st.PID, st2.PID)
	}
	if processAlive(st.PID) {
		t.Fatalf("old daemon pid %d still alive after restart", st.PID)
	}

	code, out, errOut = runServer(t, "stop")
	if code != 0 || !strings.Contains(out, "stopped pid") {
		t.Fatalf("stop exit=%d out=%q err=%q", code, out, errOut)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("state file not removed after stop: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for processAlive(st2.PID) && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if processAlive(st2.PID) {
		t.Fatalf("daemon pid %d still alive after stop", st2.PID)
	}
	lp, err := logPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lp); err != nil {
		t.Fatalf("log file missing: %v", err)
	}
}
