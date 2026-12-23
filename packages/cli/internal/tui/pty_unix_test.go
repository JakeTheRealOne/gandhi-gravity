//go:build !windows

package tui

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

func TestTUIInteractivePTYSmoke(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Skipf("pty unavailable: %v", err)
	}
	defer ptmx.Close()
	defer tty.Close()
	opts := Options{
		Cwd: t.TempDir(), Control: NewControl("default"), NoColor: true, DraftsDir: t.TempDir(),
		Input: tty, Output: tty,
		RunTurn: func(_ context.Context, in daemon.TurnInput) (daemon.TurnResult, error) {
			return daemon.TurnResult{ConversationID: "pty-conv", Text: "# Done\nrendered-ok", ModelID: "test/model"}, nil
		},
	}
	done := make(chan error, 1)
	go func() { done <- Run(opts) }()
	output := make(chan []byte, 64)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				cp := make([]byte, n)
				copy(cp, buf[:n])
				output <- cp
			}
			if err != nil {
				close(output)
				return
			}
		}
	}()
	waitFor := func(needle string) {
		t.Helper()
		var acc strings.Builder
		deadline := time.After(8 * time.Second)
		for {
			select {
			case b := <-output:
				acc.Write(b)
				if strings.Contains(acc.String(), needle) {
					return
				}
			case <-deadline:
				t.Fatalf("timeout waiting for %q in pty output: %q", needle, acc.String())
			}
		}
	}
	waitFor("Gandhi Gravity")
	if _, err := io.WriteString(ptmx, "hello pty\r"); err != nil {
		t.Fatal(err)
	}
	waitFor("rendered-ok")
	if _, err := ptmx.Write([]byte{0x04}); err != nil { // Ctrl+D exits on empty input
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("TUI did not exit after Ctrl+D")
	}
}
