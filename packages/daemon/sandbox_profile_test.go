package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSensitivePaths(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	writeWorkspaceFile(t, home, ".ssh/id_rsa", "ssh")
	writeWorkspaceFile(t, home, ".gandhi-gravity/vault.enc", "vault")
	writeWorkspaceFile(t, home, ".git-credentials", "creds")
	writeWorkspaceFile(t, home, ".env", "home-env")
	writeWorkspaceFile(t, ws, ".env", "env")
	writeWorkspaceFile(t, ws, ".env.local", "envlocal")
	writeWorkspaceFile(t, ws, "sub/.env.production", "envprod")
	writeWorkspaceFile(t, ws, ".git-credentials", "wscreds")
	writeWorkspaceFile(t, ws, ".git/.env", "ignored")
	writeWorkspaceFile(t, ws, "keep.txt", "keep")
	writeWorkspaceFile(t, ws, "sub/notes.md", "notes")

	paths, err := sensitivePaths(ws, home)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(paths))
	dirs := map[string]bool{}
	for _, p := range paths {
		got = append(got, p.Path)
		dirs[p.Path] = p.IsDir
	}
	for _, want := range []string{
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".gandhi-gravity", "vault.enc"),
		filepath.Join(home, ".git-credentials"),
		filepath.Join(home, ".env"),
		filepath.Join(ws, ".env"),
		filepath.Join(ws, ".env.local"),
		filepath.Join(ws, "sub", ".env.production"),
		filepath.Join(ws, ".git-credentials"),
	} {
		if !slices.Contains(got, want) {
			t.Errorf("sensitivePaths missing %q; got %v", want, got)
		}
	}
	if !dirs[filepath.Join(home, ".ssh")] {
		t.Error(".ssh should be marked as a directory")
	}
	if dirs[filepath.Join(ws, ".env")] {
		t.Error(".env file marked as directory")
	}
	for _, unwanted := range []string{filepath.Join(ws, "keep.txt"), filepath.Join(ws, ".git", ".env"), filepath.Join(ws, "sub", "notes.md")} {
		if slices.Contains(got, unwanted) {
			t.Errorf("sensitivePaths unexpectedly included %q", unwanted)
		}
	}
	// Deterministic order.
	if !slices.IsSorted(got) {
		t.Errorf("sensitivePaths not sorted: %v", got)
	}
}

func TestSeatbeltProfile(t *testing.T) {
	hidden := []sensitivePath{
		{Path: "/Users/alice/.ssh", IsDir: true},
		{Path: `/Users/alice/proj/.env`, IsDir: false},
		{Path: `/Users/alice/we"ird\dir`, IsDir: false},
	}
	profile := seatbeltProfile(`/Users/alice/proj`, "/tmp/sb", hidden)
	for _, want := range []string{
		"(version 1)",
		"(deny default)",
		"(allow network*)",
		`(allow file-write* (subpath "/Users/alice/proj") (subpath "/tmp/sb") (subpath "/private/tmp") (subpath "/tmp"))`,
		`(deny file-read* file-write* (subpath "/Users/alice/.ssh"))`,
		`(deny file-read* file-write* (literal "/Users/alice/proj/.env"))`,
		`(deny file-read* file-write* (literal "/Users/alice/we\"ird\\dir"))`,
	} {
		if !strings.Contains(profile, want) {
			t.Errorf("seatbelt profile missing %q:\n%s", want, profile)
		}
	}
	// File-write allow list must not include "/" or the home dir.
	if strings.Contains(profile, `(allow file-write* (subpath "/"))`) {
		t.Fatalf("seatbelt profile allows writing everywhere:\n%s", profile)
	}
}

func TestBwrapArgs(t *testing.T) {
	hidden := []sensitivePath{
		{Path: "/home/a/.ssh", IsDir: true},
		{Path: "/home/a/ws/.env", IsDir: false},
	}
	shell := ShellSpec{Name: "sh", Path: "/bin/sh", Args: []string{"-c"}}
	args := bwrapArgs("/home/a/ws", "/tmp/sb", "/home/a/ws/sub", shell, "cat .env", hidden)
	joined := strings.Join(args, "\x1f")
	checksInOrder := []string{
		"--die-with-parent",
		"--ro-bind\x1f/\x1f/",
		"--tmpfs\x1f/tmp",
		"--bind\x1f/tmp/sb\x1f/tmp/sb",
		"--bind\x1f/home/a/ws\x1f/home/a/ws",
		"--chdir\x1f/home/a/ws/sub",
		"--tmpfs\x1f/home/a/.ssh",
		"--ro-bind\x1f/dev/null\x1f/home/a/ws/.env",
		"--\x1f/bin/sh\x1f-c\x1fcat .env",
	}
	last := -1
	for _, c := range checksInOrder {
		idx := strings.Index(joined, c)
		if idx < 0 {
			t.Errorf("bwrap args missing %q: %v", c, args)
			continue
		}
		if idx <= last {
			t.Errorf("bwrap arg %q out of order: %v", c, args)
		}
		last = idx
	}
}

func TestSensitivePathsWalkError(t *testing.T) {
	if _, err := sensitivePaths(filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected walk error for missing workspace")
	}
}

func TestSandboxEnvOverridesTemp(t *testing.T) {
	env := []string{"PATH=/bin", "TEMP=old", "TMP=old2", "tmpdir=old3", "TEMPED=keep"}
	out := sandboxEnv(env, "/sandbox/tmp")
	got := strings.Join(out, "|")
	for _, want := range []string{"PATH=/bin", "TEMP=/sandbox/tmp", "TMP=/sandbox/tmp", "TMPDIR=/sandbox/tmp", "TEMPED=keep"} {
		if !strings.Contains(got, want) {
			t.Errorf("sandboxEnv missing %q: %v", want, out)
		}
	}
	for _, bad := range []string{"TEMP=old", "TMP=old2", "tmpdir=old3"} {
		if strings.Contains(got, bad) {
			t.Errorf("sandboxEnv kept %q: %v", bad, out)
		}
	}
	_ = os.DevNull
}

func TestSandboxChildEnvScrubsSecrets(t *testing.T) {
	env := []string{
		"PATH=/usr/bin", "HOME=/home/u", "SECRET_TOKEN=abc", "OPENROUTER_API_KEY=sk-x",
		"GG_CSRF_TOKEN=tok", "GG_CONVERSATION_ID=c1", "GG_VAULT_PASSPHRASE_FILE=/secret/pass",
		"GG_UNEXPECTED_SECRET=leak", "HTTPS_PROXY=http://user:pass@proxy",
		"malformed",
	}
	out := sandboxChildEnv(env)
	joined := "\n" + strings.Join(out, "\n") + "\n"
	for _, keep := range []string{"\nPATH=/usr/bin\n", "\nHOME=/home/u\n", "\nGG_CSRF_TOKEN=tok\n", "\nGG_CONVERSATION_ID=c1\n"} {
		if !strings.Contains(joined, keep) {
			t.Fatalf("missing allowed env %q", keep)
		}
	}
	for _, drop := range []string{"SECRET_TOKEN", "OPENROUTER_API_KEY", "HTTPS_PROXY", "malformed", "GG_VAULT_PASSPHRASE_FILE", "GG_UNEXPECTED_SECRET"} {
		if strings.Contains(joined, drop) {
			t.Fatalf("sensitive env %q leaked", drop)
		}
	}
}

func TestSandboxExtraDirsProfilesAndSensitiveScan(t *testing.T) {
	ws := t.TempDir()
	extra := t.TempDir()
	if err := os.WriteFile(filepath.Join(extra, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sb := seatbeltProfileWithRoots(ws, "/tmp/t", []string{extra}, nil)
	if !strings.Contains(sb, "(subpath "+quoteSBPL(extra)+")") {
		t.Fatalf("seatbelt profile missing extra dir: %s", sb)
	}
	shell := ShellSpec{Path: "/bin/sh", Name: "sh"}
	bw := bwrapArgsWithRoots(ws, "/tmp/t", ws, shell, "echo hi", []string{extra}, nil)
	joined := strings.Join(bw, " ")
	if !strings.Contains(joined, "--bind "+extra+" "+extra) {
		t.Fatalf("bwrap args missing extra dir: %v", bw)
	}
	hidden, err := sensitivePathsForRoots(ws, "", []string{extra})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range hidden {
		if h.Path == filepath.Join(extra, ".env") {
			found = true
		}
	}
	if !found {
		t.Fatalf("extra root .env not masked: %+v", hidden)
	}
	if _, err := NewSandbox(SandboxOptions{Workspace: ws, GOOS: "linux", ExtraDirs: []string{filepath.Join(extra, "missing")}}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("missing extra dir err=%v", err)
	}
}

func TestSandboxMasksPassphraseFile(t *testing.T) {
	dir := t.TempDir()
	pass := filepath.Join(dir, "passphrase")
	if err := os.WriteFile(pass, []byte("secret-pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GG_VAULT_PASSPHRASE_FILE", pass)
	hidden, err := sensitivePathsForRoots(t.TempDir(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range hidden {
		if h.Path == pass {
			found = true
		}
	}
	if !found {
		t.Fatalf("passphrase file not in masked paths: %+v", hidden)
	}
}
