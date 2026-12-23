package tui

import (
	"strings"
	"testing"
)

func TestRenderMarkdownSafely(t *testing.T) {
	text := "# Heading\n\n- item **x**\n> quote\n\n[ok](https://example.com) [bad](javascript:alert(1)) <script>alert(1)</script>\n\n```go\nfunc main() { return 1234567890 }\n```"
	out := renderMarkdown(text, 30)
	joined := strings.Join(out, "\n")
	if strings.Contains(joined, "\x1b") || strings.Contains(joined, "<script") || strings.Contains(joined, "javascript:") {
		t.Fatalf("unsafe output: %q", joined)
	}
	for _, want := range []string{"HEADING", "• item", "│ quote", "ok (https://example.com)", "[blocked link]", "┌─ code", "│ "} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in:\n%s", want, joined)
		}
	}
	// Code lines are wrapped within width.
	for _, line := range out {
		if strings.HasPrefix(line, "  │ ") && len([]rune(line)) > 30 {
			t.Fatalf("code line too long: %q", line)
		}
	}
	// Terminal escapes inside markdown are stripped.
	evil := renderMarkdown("hello \x1b[31mred\x1b[0m\x07", 80)
	if strings.Contains(strings.Join(evil, "\n"), "\x1b") {
		t.Fatal("escape leaked")
	}
}
