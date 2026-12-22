package vault

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedHeaders struct {
	mu    sync.Mutex
	reqs  []http.Header
	paths []string
}

func newHeaderServer(t *testing.T, status int) (*httptest.Server, *capturedHeaders) {
	t.Helper()
	cap := &capturedHeaders{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cap.mu.Lock()
		cap.reqs = append(cap.reqs, r.Header.Clone())
		cap.paths = append(cap.paths, r.URL.Path)
		cap.mu.Unlock()
		if r.URL.Path != "/models" && !strings.HasSuffix(r.URL.Path, "/models") {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, cap
}

func TestTestKeyHTTP(t *testing.T) {
	// Server that validates the bearer token.
	srv, cap := newHeaderServer(t, 200)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cap.mu.Lock()
		cap.reqs = append(cap.reqs, r.Header.Clone())
		cap.paths = append(cap.paths, r.URL.Path)
		cap.mu.Unlock()
		if r.URL.Path == "/models" && r.Header.Get("Authorization") == "Bearer good-secret-123456" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})

	v := newPassphraseVault(t, t.TempDir())
	goodSecret := "good-secret-123456"
	good, err := v.AddKey(AddKeyInput{
		Provider:      "openrouter",
		Secret:        goodSecret,
		BaseURL:       srv.URL + "/",
		CustomHeaders: map[string]string{"X-Title": "Gandhi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := v.TestKey(context.Background(), good.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Status != "valid" || res.HTTPStatus != 200 {
		t.Fatalf("good key result = %+v", res)
	}
	if res.LatencyMs < 0 {
		t.Fatalf("negative latency: %d", res.LatencyMs)
	}
	cap.mu.Lock()
	if len(cap.reqs) != 1 {
		t.Fatalf("requests = %d", len(cap.reqs))
	}
	h := cap.reqs[0]
	if h.Get("Authorization") != "Bearer "+goodSecret || h.Get("X-Title") != "Gandhi" {
		t.Fatalf("unexpected headers: %v", h)
	}
	if cap.paths[0] != "/models" {
		t.Fatalf("probe path = %q", cap.paths[0])
	}
	cap.mu.Unlock()

	badSecret := "bad-secret-98765432"
	bad, err := v.AddKey(AddKeyInput{Provider: "openrouter", Secret: badSecret, BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	res, err = v.TestKey(context.Background(), bad.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Status != "invalid" || res.HTTPStatus != 401 {
		t.Fatalf("bad key result = %+v", res)
	}
	checkNoLeak(t, res, badSecret)

	// Server error -> error status.
	srvErr, _ := newHeaderServer(t, 503)
	keyErr, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-error-1234567890", BaseURL: srvErr.URL})
	if err != nil {
		t.Fatal(err)
	}
	res, err = v.TestKey(context.Background(), keyErr.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Status != "error" || res.HTTPStatus != 503 {
		t.Fatalf("server error result = %+v", res)
	}
}

func TestTestKeyProviderAuthHeaders(t *testing.T) {
	cases := []struct {
		provider string
		baseURL  string // empty means use server URL
		header   string
		want     func(secret string) string
	}{
		{"anthropic", "", "x-api-key", func(s string) string { return s }},
		{"google-genai", "", "x-goog-api-key", func(s string) string { return s }},
		{"azure-foundry", "", "api-key", func(s string) string { return s }},
		{"openrouter", "", "Authorization", func(s string) string { return "Bearer " + s }},
		{"openai-compatible", "", "Authorization", func(s string) string { return "Bearer " + s }},
	}
	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			srv, cap := newHeaderServer(t, 200)
			v := newPassphraseVault(t, t.TempDir())
			secret := "secret-" + tc.provider + "-1234"
			base := tc.baseURL
			if base == "" {
				base = srv.URL
			}
			meta, err := v.AddKey(AddKeyInput{Provider: tc.provider, Secret: secret, BaseURL: base})
			if err != nil {
				t.Fatal(err)
			}
			res, err := v.TestKey(context.Background(), meta.KeyID)
			if err != nil {
				t.Fatal(err)
			}
			if !res.OK {
				t.Fatalf("result = %+v", res)
			}
			cap.mu.Lock()
			h := cap.reqs[0]
			cap.mu.Unlock()
			if got := h.Get(tc.header); got != tc.want(secret) {
				t.Fatalf("%s = %q, want %q", tc.header, got, tc.want(secret))
			}
			if tc.provider == "anthropic" && h.Get("anthropic-version") == "" {
				t.Fatal("anthropic-version header missing")
			}
		})
	}
}

func TestTestKeyNetworkErrorSanitized(t *testing.T) {
	v := newPassphraseVault(t, t.TempDir())
	// Port 1 is closed on loopback -> connection refused quickly.
	meta, err := v.AddKey(AddKeyInput{
		Provider: "openai",
		Secret:   "sk-network-secret-123456",
		BaseURL:  "http://127.0.0.1:1/v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := v.TestKey(ctx, meta.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Status != "error" || res.Error == "" {
		t.Fatalf("network error result = %+v", res)
	}
	checkNoLeak(t, res, "sk-network-secret-123456")
}

func TestTestKeyNotSupportedAndMissingKey(t *testing.T) {
	v := newPassphraseVault(t, t.TempDir())
	key, err := v.AddKey(AddKeyInput{Provider: "aws-bedrock", Secret: "bedrock-secret-123456"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := v.TestKey(context.Background(), key.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Status != "error" || !strings.Contains(res.Error, "not supported") {
		t.Fatalf("bedrock test = %+v", res)
	}
	if _, err := v.TestKey(context.Background(), "00000000-0000-4000-8000-000000000000"); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestTestKeyRefusesRedirects(t *testing.T) {
	var mu sync.Mutex
	targetHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		targetHits++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()

	v := newPassphraseVault(t, t.TempDir())
	secret := "sk-redirect-secret-123456"
	key, err := v.AddKey(AddKeyInput{
		Provider:      "anthropic",
		Secret:        secret,
		BaseURL:       redirector.URL,
		CustomHeaders: map[string]string{"X-Extra": "custom-header-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := v.TestKey(context.Background(), key.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Status != "error" || res.HTTPStatus != http.StatusFound {
		t.Fatalf("redirect result = %+v", res)
	}
	mu.Lock()
	hits := targetHits
	mu.Unlock()
	if hits != 0 {
		t.Fatalf("secret-bearing probe followed redirect (%d hits)", hits)
	}
	checkNoLeak(t, res, secret)
}

func checkNoLeak(t *testing.T, res TestResult, secret string) {
	t.Helper()
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), secret) || strings.Contains(res.Error, secret) {
		t.Fatalf("test result leaks secret: %s", string(b))
	}
}
