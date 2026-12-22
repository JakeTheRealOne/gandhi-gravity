package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestModelSummarizer(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":" condensed summary "}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer srv.Close()

	v, err := vault.New(vault.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock([]byte("summarizer-passphrase")); err != nil {
		t.Fatal(err)
	}
	key, err := v.AddKey(vault.AddKeyInput{
		Provider: "openai-compatible",
		Secret:   "sk-summarizer-secret-123456",
		BaseURL:  srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	reg, err := OpenModelRegistry(ModelRegistryOptions{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	profile := validProfile("openai-compatible/test-model")
	profile.ProviderAdapter = "openai-compatible"
	profile.VaultKeyID = key.KeyID
	profile.ModelSlug = "test-model"
	profile.MaxOutputTokens = 512
	profile.Thinking = ThinkingConfig{Mode: "effort_level", DefaultEffort: "low", SupportedEfforts: []string{"low", "high"}}
	profile.Parameters.Temperature = nil
	profile.Parameters.TopP = nil
	profile.Parameters.TopK = nil
	profile.Parameters.StopSequences = nil
	if _, err := reg.Upsert(profile); err != nil {
		t.Fatal(err)
	}

	s := &ModelSummarizer{Vault: v, Registry: reg, ModelID: profile.ID}
	entries := []TranscriptEntry{
		{Index: 2, Role: "user", Text: "fix the bug"},
		{Index: 3, Role: "assistant", Text: "done"},
	}
	summary, err := s.Summarize(context.Background(), entries)
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if summary != "condensed summary" {
		t.Fatalf("summary = %q", summary)
	}
	if gotPath != "/chat/completions" || gotAuth != "Bearer sk-summarizer-secret-123456" {
		t.Fatalf("request path=%q auth=%q", gotPath, gotAuth)
	}
	if gotBody["model"] != "test-model" || gotBody["max_tokens"] != float64(512) || gotBody["reasoning_effort"] != "low" {
		t.Fatalf("request body = %v", gotBody)
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", gotBody["messages"])
	}
	second, _ := msgs[1].(map[string]any)
	if !strings.Contains(second["content"].(string), "[2] user: fix the bug") || !strings.Contains(second["content"].(string), "[3] assistant: done") {
		t.Fatalf("transcript prompt = %v", second)
	}

	if _, err := s.Summarize(context.Background(), nil); err == nil {
		t.Fatal("expected error for empty entries")
	}
	bad := &ModelSummarizer{Vault: v, Registry: reg, ModelID: "openrouter/missing"}
	if _, err := bad.Summarize(context.Background(), entries); err == nil {
		t.Fatal("expected missing model error")
	}
}
