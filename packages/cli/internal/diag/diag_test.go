package diag

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogCrashRedactsAndAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crash.log")
	t.Setenv("GG_CRASH_LOG", path)
	LogCrash("tui.update", "panic with sk-secret-abcdef123456 and Bearer tok-xyz")
	LogCrash("acp", "second")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-secret") || strings.Contains(string(raw), "tok-xyz") {
		t.Fatalf("secret leaked in crash log: %s", raw)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d", len(lines))
	}
	var entry crashEntry
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil || entry.Component != "tui.update" || entry.Timestamp == "" || !strings.Contains(entry.Stack, "goroutine") {
		t.Fatalf("entry = %+v err=%v", entry, err)
	}
}
