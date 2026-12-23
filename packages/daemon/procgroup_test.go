package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestRunCommandTimeoutKillsProcessTree(t *testing.T) {
	ws := t.TempDir()
	marker := filepath.Join(ws, "alive.txt")
	var command string
	if runtime.GOOS == "windows" {
		command = fmt.Sprintf(`Start-Process powershell -WindowStyle Hidden -ArgumentList '-NoProfile','-Command','Start-Sleep -Seconds 2; Set-Content -Path "%s" -Value alive'; Start-Sleep -Seconds 5`, marker)
	} else {
		command = fmt.Sprintf(`(sleep 2; echo alive > "%s") & wait`, marker)
	}
	eng, _ := newTestPermissionEngine(t, ws)
	approveAll := func(context.Context, PermissionRequest, Decision) (bool, error) { return true, nil }
	ex, err := NewToolExecutor(ToolExecutorOptions{Workspace: ws, Permissions: eng, Approver: approveAll})
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"command": command, "timeoutMs": 300})
	start := time.Now()
	res := ex.Execute(context.Background(), ToolCall{ID: "1", Name: "run_command", Arguments: args})
	if !res.IsError || time.Since(start) > 2500*time.Millisecond {
		t.Fatalf("expected timeout quickly: elapsed=%v result=%s", time.Since(start), res.Output)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("child process survived timeout and wrote %s", marker)
	}
}
