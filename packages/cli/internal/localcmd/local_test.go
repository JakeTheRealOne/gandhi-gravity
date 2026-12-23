package localcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeAndDiscoverOllama(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"name":"qwen3-coder:14b"},{"name":"gemma4:latest"}]}`))
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	t.Setenv("OLLAMA_HOST", host)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())

	ep := defaultEndpoints()[0]
	st := probeEndpoint(context.Background(), ep, srv.Client())
	if st.Name != "ollama" || !st.Reachable || len(st.Models) != 2 || st.Models[0] != "qwen3-coder:14b" {
		t.Fatalf("probe = %+v", st)
	}

	var out, errBuf bytes.Buffer
	code := Run([]string{"discover", "--json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("discover exit=%d stderr=%q", code, errBuf.String())
	}
	var list []runtimeStatus
	if err := json.Unmarshal(out.Bytes(), &list); err != nil {
		t.Fatalf("json: %v: %s", err, out.String())
	}
	found := false
	for _, r := range list {
		if r.Name == "ollama" && r.Reachable {
			found = true
		}
	}
	if !found {
		t.Fatalf("discover json = %+v", list)
	}
}

func TestLocalStatusAndErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OLLAMA_HOST", "127.0.0.1:1")
	var out, errBuf bytes.Buffer
	if code := Run([]string{"status", "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("status exit=%d stderr=%q", code, errBuf.String())
	}
	var rep statusReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Hardware == "" || rep.LocalMaxConcurrency != 1 || len(rep.Runtimes) != 4 {
		t.Fatalf("status = %+v", rep)
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"pull", "gemma"}, &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), "not implemented") {
		t.Fatalf("pull exit=%d stderr=%q", code, errBuf.String())
	}
	if code := Run([]string{"serve"}, &out, &errBuf); code != 2 {
		t.Fatalf("serve exit=%d", code)
	}
	if code := Run([]string{"bogus"}, &out, &errBuf); code != 2 {
		t.Fatalf("bogus exit=%d", code)
	}
	if code := Run([]string{"discover"}, &out, &errBuf); code != 0 {
		t.Fatalf("discover text exit=%d", code)
	}
}
