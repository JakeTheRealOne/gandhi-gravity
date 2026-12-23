package agentviewcmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
)

func TestAgentViewListAndFilters(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c1, _ := store.CreateConversation(daemon.CreateConversationInput{Title: "Fix parser", Model: "auto"})
	_, _ = store.AppendTranscript(c1.ID, "user", "hello")
	_, _ = store.AppendTranscript(c1.ID, "assistant", "done")
	c2, _ := store.CreateConversation(daemon.CreateConversationInput{Title: "Write docs", Model: "openai/test"})
	_, _ = store.AppendTranscript(c2.ID, "user", "need docs")
	store.Close()

	run := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := Run(args, strings.NewReader(""), &out, &errBuf)
		return code, out.String(), errBuf.String()
	}
	code, out, _ := run()
	if code != 0 || !strings.Contains(out, "Fix parser") || !strings.Contains(out, "! "+c2.ID) {
		t.Fatalf("list exit=%d out=%q", code, out)
	}
	code, out, _ = run("--needs-you")
	if code != 0 || strings.Contains(out, "Fix parser") || !strings.Contains(out, "Write docs") {
		t.Fatalf("needs-you exit=%d out=%q", code, out)
	}
	code, out, _ = run("parser")
	if code != 0 || !strings.Contains(out, "Fix parser") || strings.Contains(out, "Write docs") {
		t.Fatalf("search exit=%d out=%q", code, out)
	}
	code, out, _ = run("--json", "test")
	var items []item
	if code != 0 || json.Unmarshal([]byte(out), &items) != nil || len(items) != 1 || items[0].ID != c2.ID || !items[0].NeedsYou {
		t.Fatalf("json exit=%d out=%q", code, out)
	}
	if code, _, _ := run("--bad"); code != 2 {
		t.Fatalf("bad flag exit=%d", code)
	}
}
