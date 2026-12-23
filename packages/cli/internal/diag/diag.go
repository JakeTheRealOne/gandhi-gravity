// Package diag records structured local crash diagnostics (no telemetry).
package diag

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
)

type crashEntry struct {
	Timestamp string `json:"timestamp"`
	Component string `json:"component"`
	Panic     string `json:"panic"`
	Stack     string `json:"stack,omitempty"`
}

// LogPath returns GG_CRASH_LOG override or ~/.gandhi-gravity/cli/crash.log.
func LogPath() string {
	if p := strings.TrimSpace(os.Getenv("GG_CRASH_LOG")); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gandhi-gravity", "cli", "crash.log")
}

// Redact removes common credential patterns from diagnostic text.
func Redact(s string) string {
	fields := strings.Fields(s)
	for i, f := range fields {
		lower := strings.ToLower(f)
		if strings.HasPrefix(lower, "sk-") && len(f) > 8 {
			fields[i] = "[REDACTED]"
		} else if lower == "bearer" && i+1 < len(fields) {
			fields[i+1] = "[REDACTED]"
		}
	}
	return strings.Join(fields, " ")
}

// LogCrash appends one redacted JSON line to the crash log (0600).
func LogCrash(component string, recovered any) {
	path := LogPath()
	if path == "" {
		return
	}
	stack := string(debug.Stack())
	if len(stack) > 8192 {
		stack = stack[:8192]
	}
	entry := crashEntry{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Component: Redact(component),
		Panic:     Redact(fmt.Sprintf("%v", recovered)),
		Stack:     Redact(stack),
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()
}
