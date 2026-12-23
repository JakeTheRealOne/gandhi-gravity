package servercmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gandhi-gravity/gandhi-gravity/packages/daemon"
	"github.com/gandhi-gravity/gandhi-gravity/packages/vault"
)

func TestTurnEndpointAuthValidationAndExecution(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	passFile := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(passFile, []byte("turn-test-passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GG_VAULT_PASSPHRASE_FILE", passFile)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-turn-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"remote hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":4}}`)
	}))
	t.Cleanup(provider.Close)
	v, err := vault.New(vault.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(nil); err != nil {
		t.Fatal(err)
	}
	key, err := v.AddKey(vault.AddKeyInput{Provider: "openai", Secret: "sk-turn-secret", BaseURL: provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	reg, err := daemon.OpenModelRegistry(daemon.ModelRegistryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Upsert(daemon.ModelProfile{
		ID: "openai/test-model", Label: "T", ProviderAdapter: "openai", VaultKeyID: key.KeyID, ModelSlug: "test-model",
		PricingPer1MTokensUSD: daemon.PricingPer1M{Input: 1, Output: 2},
	}); err != nil {
		t.Fatal(err)
	}
	store, err := daemon.OpenStore(daemon.StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ws := t.TempDir()
	rt, err := newTurnRuntime(ws, store, "tok-123")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	srv := httptest.NewServer(rt)
	t.Cleanup(srv.Close)
	post := func(headers map[string]string, body string) (int, turnResponse) {
		req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for k, val := range headers {
			req.Header.Set(k, val)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out turnResponse
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	goodHeaders := map[string]string{"Content-Type": "application/json", "X-Gandhi-CSRF-Token": "tok-123"}
	body, _ := json.Marshal(map[string]any{"workspace": ws, "prompt": "hello", "model": "openai/test-model"})
	if code, _ := post(map[string]string{"Content-Type": "application/json"}, string(body)); code != http.StatusForbidden {
		t.Fatalf("missing csrf code=%d", code)
	}
	if code, _ := post(map[string]string{"Content-Type": "application/json", "X-Gandhi-CSRF-Token": "wrong"}, string(body)); code != http.StatusForbidden {
		t.Fatalf("wrong csrf code=%d", code)
	}
	if code, _ := post(map[string]string{"X-Gandhi-CSRF-Token": "tok-123"}, string(body)); code != http.StatusUnsupportedMediaType {
		t.Fatalf("bad content type code=%d", code)
	}
	mism, _ := json.Marshal(map[string]any{"workspace": t.TempDir(), "prompt": "hello", "model": "openai/test-model"})
	if code, out := post(goodHeaders, string(mism)); code != http.StatusConflict || !strings.Contains(out.Error, "workspace") {
		t.Fatalf("workspace mismatch code=%d out=%+v", code, out)
	}
	code, out := post(goodHeaders, string(body))
	if code != http.StatusOK || out.Result == nil || out.Result.Text != "remote hi" || out.Result.CostUSD != 0.00002 || out.Result.ConversationID == "" {
		t.Fatalf("turn code=%d out=%+v", code, out)
	}
	list, err := store.ListConversations(daemon.ListConversationsInput{})
	if err != nil || len(list.Conversations) != 1 || list.Conversations[0].ID != out.Result.ConversationID {
		t.Fatalf("store conversations = %+v err=%v", list, err)
	}
	// Cancel/context and invalid mode/body paths.
	if code, _ := post(goodHeaders, `{"prompt":""}`); code != http.StatusBadRequest {
		t.Fatalf("empty prompt code=%d", code)
	}
	if code, _ := post(goodHeaders, `{"prompt":"hi","mode":"bogus"}`); code != http.StatusBadRequest {
		t.Fatalf("bad mode code=%d", code)
	}
	if code, _ := post(goodHeaders, `{"prompt":"hi","mode":"accept-edits"}`); code != http.StatusBadRequest {
		t.Fatalf("privileged mode code=%d", code)
	}
	if code, _ := post(goodHeaders, `{"prompt":"hi","skipPermissions":true}`); code != http.StatusBadRequest {
		t.Fatalf("skipPermissions field should be rejected, code=%d", code)
	}
	if code, _ := post(goodHeaders, `{"prompt":"hi","unknown":1}`); code != http.StatusBadRequest {
		t.Fatalf("unknown field code=%d", code)
	}
	// GET rejected.
	resp, _ := http.Get(srv.URL)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET code=%d", resp.StatusCode)
	}
	_ = bytes.NewBuffer
}
