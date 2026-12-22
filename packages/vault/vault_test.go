package vault

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const testPassphrase = "correct-horse-battery-staple"

type fakeKeyring struct {
	mu      sync.Mutex
	data    map[string]string
	failGet bool
	failSet bool
}

func newFakeKeyring() *fakeKeyring {
	return &fakeKeyring{data: map[string]string{}}
}

func keyringMapKey(service, user string) string { return service + "\x00" + user }

func (f *fakeKeyring) Get(service, user string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failGet {
		return "", errors.New("keyring unavailable")
	}
	v, ok := f.data[keyringMapKey(service, user)]
	if !ok {
		return "", errKeyringNotFound
	}
	return v, nil
}

func (f *fakeKeyring) Set(service, user, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSet {
		return errors.New("keyring unavailable")
	}
	if f.data == nil {
		f.data = map[string]string{}
	}
	f.data[keyringMapKey(service, user)] = secret
	return nil
}

func (f *fakeKeyring) Delete(service, user string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := keyringMapKey(service, user)
	if _, ok := f.data[k]; !ok {
		return errKeyringNotFound
	}
	delete(f.data, k)
	return nil
}

func writePassFile(t *testing.T, pass string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "passphrase")
	if err := os.WriteFile(p, []byte(pass+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func newPassphraseVault(t *testing.T, dir string) *Vault {
	t.Helper()
	v, err := New(Options{
		Dir:            dir,
		Keyring:        newFakeKeyring(),
		PassphraseFile: writePassFile(t, testPassphrase),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(nil); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	return v
}

func TestKeyLifecycle(t *testing.T) {
	dir := t.TempDir()
	v := newPassphraseVault(t, dir)
	if got := v.Backend(); got != kdfArgon2id {
		t.Fatalf("backend = %q, want %q", got, kdfArgon2id)
	}

	keys, err := v.ListKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 0 {
		t.Fatalf("fresh vault has %d keys", len(keys))
	}

	secret1 := "sk-or-v1-abcdefghijklmnop9f2a"
	meta, err := v.AddKey(AddKeyInput{
		Provider:      "OpenRouter",
		Secret:        secret1,
		Label:         "Personal",
		CustomHeaders: map[string]string{"X-Title": "Gandhi", "http-referer": "https://example.test"},
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if !meta.Enabled || meta.Provider != "openrouter" || meta.Label != "Personal" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	if meta.MaskedKey != "sk-or-...9f2a" {
		t.Fatalf("masked = %q", meta.MaskedKey)
	}
	if meta.BaseURL != "https://openrouter.ai/api/v1" {
		t.Fatalf("default base url = %q", meta.BaseURL)
	}
	if strings.Join(meta.HeaderNames, ",") != "Http-Referer,X-Title" {
		t.Fatalf("header names = %v", meta.HeaderNames)
	}
	if _, err := normalizeKeyID(meta.KeyID); err != nil {
		t.Fatalf("key id %q: %v", meta.KeyID, err)
	}

	// Zero plaintext on disk and in metadata.
	rawFile, err := os.ReadFile(filepath.Join(dir, vaultFileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{secret1, "Gandhi", "example.test", "Personal"} {
		if bytes.Contains(rawFile, []byte(needle)) {
			t.Fatalf("vault file leaks plaintext %q", needle)
		}
	}
	metaJSON, _ := json.Marshal(meta)
	for _, needle := range []string{secret1, "Gandhi", "example.test"} {
		if bytes.Contains(metaJSON, []byte(needle)) {
			t.Fatalf("metadata JSON leaks %q", needle)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, vaultFileName))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("vault file mode = %04o, want 0600", info.Mode().Perm())
		}
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if dirInfo.Mode().Perm()&0o077 != 0 {
			t.Fatalf("vault dir mode = %04o, want no group/other access", dirInfo.Mode().Perm())
		}
	}

	// Update metadata, headers, and enabled flag.
	newLabel := "Work"
	newBase := "https://gateway.example.test/v1/"
	updated, err := v.UpdateKey(meta.KeyID, UpdateKeyInput{
		Label:         &newLabel,
		BaseURL:       &newBase,
		CustomHeaders: map[string]string{"X-Custom": "abc"},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Label != "Work" || updated.BaseURL != "https://gateway.example.test/v1" ||
		strings.Join(updated.HeaderNames, ",") != "X-Custom" {
		t.Fatalf("unexpected updated metadata: %+v", updated)
	}
	if !updated.UpdatedAt.After(meta.UpdatedAt) && !updated.UpdatedAt.Equal(meta.UpdatedAt) {
		t.Fatalf("updated timestamp regressed")
	}

	disabled, err := v.SetKeyEnabled(meta.KeyID, false)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.Enabled {
		t.Fatal("key should be disabled")
	}

	// Rotate secret and confirm old/new plaintext never touch the file.
	secret2 := "sk-or-v1-zzzzzzzzzzzzzzzz7777"
	rotated, err := v.RotateKey(meta.KeyID, secret2)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if rotated.MaskedKey != "sk-or-...7777" {
		t.Fatalf("rotated masked = %q", rotated.MaskedKey)
	}
	rawFile, _ = os.ReadFile(filepath.Join(dir, vaultFileName))
	for _, needle := range []string{secret1, secret2} {
		if bytes.Contains(rawFile, []byte(needle)) {
			t.Fatalf("vault file leaks rotated secret %q", needle)
		}
	}

	// Second key + list ordering + delete.
	meta2, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-openai-1234567890abcd"})
	if err != nil {
		t.Fatalf("add second: %v", err)
	}
	if meta2.Label != "openai" {
		t.Fatalf("default label = %q", meta2.Label)
	}
	keys, err = v.ListKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0].KeyID != meta.KeyID || keys[1].KeyID != meta2.KeyID {
		t.Fatalf("unexpected list: %+v", keys)
	}
	if err := v.DeleteKey(meta.KeyID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := v.GetKey(meta.KeyID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted get err = %v", err)
	}
	if err := v.DeleteKey(meta.KeyID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
}

func TestValidation(t *testing.T) {
	v := newPassphraseVault(t, t.TempDir())
	cases := []struct {
		name string
		in   AddKeyInput
		want error
	}{
		{"unknown provider", AddKeyInput{Provider: "nope", Secret: "abcdefghijkl"}, ErrUnknownProvider},
		{"empty secret", AddKeyInput{Provider: "openai", Secret: "   "}, ErrInvalidInput},
		{"secret newline", AddKeyInput{Provider: "openai", Secret: "abc\ndef"}, ErrInvalidInput},
		{"secret space", AddKeyInput{Provider: "openai", Secret: "abc def"}, ErrInvalidInput},
		{"missing base url", AddKeyInput{Provider: "openai-compatible", Secret: "abcdefghijkl"}, ErrInvalidInput},
		{"bad scheme", AddKeyInput{Provider: "openai-compatible", Secret: "abcdefghijkl", BaseURL: "ftp://x.test"}, ErrInvalidInput},
		{"url credentials", AddKeyInput{Provider: "openai-compatible", Secret: "abcdefghijkl", BaseURL: "https://user:pass@x.test/v1"}, ErrInvalidInput},
		{"url query", AddKeyInput{Provider: "openai-compatible", Secret: "abcdefghijkl", BaseURL: "https://x.test/v1?key=abc"}, ErrInvalidInput},
		{"bad header name", AddKeyInput{Provider: "openai", Secret: "abcdefghijkl", CustomHeaders: map[string]string{"Bad Header": "v"}}, ErrInvalidInput},
		{"header injection", AddKeyInput{Provider: "openai", Secret: "abcdefghijkl", CustomHeaders: map[string]string{"X-Test": "a\r\nB: c"}}, ErrInvalidInput},
		{"label control", AddKeyInput{Provider: "openai", Secret: "abcdefghijkl", Label: "bad\nlabel"}, ErrInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := v.AddKey(tc.in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	key, err := v.AddKey(AddKeyInput{Provider: "openai-compatible", Secret: "abcdefghijkl", BaseURL: "http://127.0.0.1:9999/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpdateKey(key.KeyID, UpdateKeyInput{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty update err = %v", err)
	}
	if _, err := v.UpdateKey("not-a-key-id", UpdateKeyInput{Enabled: new(bool)}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad key id err = %v", err)
	}
	empty := ""
	if _, err := v.UpdateKey(key.KeyID, UpdateKeyInput{Label: &empty}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty label err = %v", err)
	}
	if _, err := v.UpdateKey(key.KeyID, UpdateKeyInput{BaseURL: &empty}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("reset base url for provider without default err = %v", err)
	}
	openaiKey, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-openai-reset-123456", BaseURL: "https://proxy.example.test/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if reset, err := v.UpdateKey(openaiKey.KeyID, UpdateKeyInput{BaseURL: &empty}); err != nil || reset.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("reset base url to provider default = %+v, %v", reset, err)
	}

	// Providers with no probe/base URL still store keys for later adapters.
	vertex, err := v.AddKey(AddKeyInput{Provider: "vertex-ai", Secret: "vertex-secret-123456"})
	if err != nil {
		t.Fatalf("add vertex: %v", err)
	}
	if vertex.BaseURL != "" {
		t.Fatalf("vertex base url = %q", vertex.BaseURL)
	}
	res, err := v.TestKey(context.Background(), vertex.KeyID)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Status != "error" {
		t.Fatalf("vertex test = %+v", res)
	}
}

func TestLockedAndWrongPassphrase(t *testing.T) {
	dir := t.TempDir()
	locked, err := New(Options{Dir: dir, Keyring: newFakeKeyring(), PassphraseFile: writePassFile(t, testPassphrase)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := locked.AddKey(AddKeyInput{Provider: "openai", Secret: "abcdefghijkl"}); !errors.Is(err, ErrLocked) {
		t.Fatalf("add while locked err = %v", err)
	}
	if _, err := locked.ListKeys(); !errors.Is(err, ErrLocked) {
		t.Fatalf("list while locked err = %v", err)
	}

	v := newPassphraseVault(t, dir)
	key, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "abcdefghijkl"})
	if err != nil {
		t.Fatal(err)
	}
	v.Lock()
	if v.Backend() != "" {
		t.Fatal("locked vault should have no backend")
	}
	if _, err := v.ListKeys(); !errors.Is(err, ErrLocked) {
		t.Fatalf("list after lock err = %v", err)
	}

	wrongPassFile := writePassFile(t, "definitely-wrong")
	wr, err := New(Options{Dir: dir, Keyring: newFakeKeyring(), PassphraseFile: wrongPassFile})
	if err != nil {
		t.Fatal(err)
	}
	if err := wr.Unlock(nil); !errors.Is(err, ErrUnlockFailed) {
		t.Fatalf("wrong passphrase err = %v", err)
	}

	// Reopen with the right passphrase and confirm the key survived.
	reopened := newPassphraseVault(t, dir)
	got, err := reopened.GetKey(key.KeyID)
	if err != nil {
		t.Fatalf("get after reopen: %v", err)
	}
	if got.MaskedKey != MaskSecret("abcdefghijkl") {
		t.Fatalf("masked after reopen = %q", got.MaskedKey)
	}

	// Direct passphrase unlock (no file).
	direct, err := New(Options{Dir: t.TempDir(), Keyring: newFakeKeyring()})
	if err != nil {
		t.Fatal(err)
	}
	if err := direct.Unlock([]byte("direct-passphrase")); err != nil {
		t.Fatalf("direct unlock: %v", err)
	}
	if direct.Backend() != kdfArgon2id {
		t.Fatalf("direct backend = %q", direct.Backend())
	}
}

func TestTamperDetection(t *testing.T) {
	dir := t.TempDir()
	v := newPassphraseVault(t, dir)
	if _, err := v.AddKey(AddKeyInput{Provider: "openai", Secret: "abcdefghijkl"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, vaultFileName)

	mutate := func(t *testing.T, fn func(e *envelope)) {
		t.Helper()
		env, err := readEnvelopeFileIfExists(path)
		if err != nil {
			t.Fatal(err)
		}
		fn(env)
		if err := writeEnvelopeFile(path, env); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("ciphertext flipped", func(t *testing.T) {
		env, _ := readEnvelopeFileIfExists(path)
		ct, _ := base64.StdEncoding.DecodeString(env.Ciphertext)
		ct[0] ^= 0xff
		mutate(t, func(e *envelope) { e.Ciphertext = base64.StdEncoding.EncodeToString(ct) })
		nv, _ := New(Options{Dir: dir, Keyring: newFakeKeyring(), PassphraseFile: writePassFile(t, testPassphrase)})
		if err := nv.Unlock(nil); !errors.Is(err, ErrUnlockFailed) {
			t.Fatalf("tampered ciphertext err = %v", err)
		}
	})

	t.Run("salt swapped", func(t *testing.T) {
		salt := make([]byte, saltLen)
		_, _ = rand.Read(salt)
		mutate(t, func(e *envelope) { e.Salt = base64.StdEncoding.EncodeToString(salt) })
		nv, _ := New(Options{Dir: dir, Keyring: newFakeKeyring(), PassphraseFile: writePassFile(t, testPassphrase)})
		if err := nv.Unlock(nil); !errors.Is(err, ErrUnlockFailed) {
			t.Fatalf("swapped salt err = %v", err)
		}
	})

	t.Run("kdf downgrade", func(t *testing.T) {
		mutate(t, func(e *envelope) { e.KDF = kdfKeyring })
		nv, _ := New(Options{Dir: dir, Keyring: newFakeKeyring(), PassphraseFile: writePassFile(t, testPassphrase)})
		if err := nv.Unlock(nil); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("kdf downgrade err = %v", err)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		nv, _ := New(Options{Dir: dir, Keyring: newFakeKeyring(), PassphraseFile: writePassFile(t, testPassphrase)})
		if err := nv.Unlock(nil); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("malformed file err = %v", err)
		}
	})
}

func TestPassphraseFileRules(t *testing.T) {
	t.Run("empty file", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "empty")
		if err := os.WriteFile(p, []byte("\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		v, _ := New(Options{Dir: t.TempDir(), Keyring: newFakeKeyring(), PassphraseFile: p})
		if err := v.Unlock(nil); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("empty passphrase file err = %v", err)
		}
	})
	t.Run("wide permissions", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX mode bits are not enforced on Windows")
		}
		p := filepath.Join(t.TempDir(), "wide")
		if err := os.WriteFile(p, []byte(testPassphrase), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		v, _ := New(Options{Dir: t.TempDir(), Keyring: newFakeKeyring(), PassphraseFile: p})
		if err := v.Unlock(nil); !errors.Is(err, ErrInsecurePassphraseFile) {
			t.Fatalf("wide passphrase file err = %v", err)
		}
	})
	t.Run("env var", func(t *testing.T) {
		p := writePassFile(t, testPassphrase)
		t.Setenv(passphraseEnv, p)
		kr := newFakeKeyring()
		v, _ := New(Options{Dir: t.TempDir(), Keyring: kr})
		if err := v.Unlock(nil); err != nil {
			t.Fatal(err)
		}
		if v.Backend() != kdfArgon2id {
			t.Fatalf("env passphrase backend = %q", v.Backend())
		}
		if len(kr.data) != 0 {
			t.Fatal("keyring should not be touched when passphrase file is configured")
		}
	})
	t.Run("missing file", func(t *testing.T) {
		v, _ := New(Options{Dir: t.TempDir(), Keyring: newFakeKeyring(), PassphraseFile: filepath.Join(t.TempDir(), "nope")})
		if err := v.Unlock(nil); err == nil {
			t.Fatal("expected error for missing passphrase file")
		}
	})
}

func TestKeyringBackend(t *testing.T) {
	t.Setenv(passphraseEnv, "")
	dir := t.TempDir()
	kr := newFakeKeyring()

	v, _ := New(Options{Dir: dir, Keyring: kr})
	if err := v.Unlock(nil); err != nil {
		t.Fatalf("keyring unlock: %v", err)
	}
	if v.Backend() != kdfKeyring {
		t.Fatalf("backend = %q, want keyring", v.Backend())
	}
	meta, err := v.AddKey(AddKeyInput{Provider: "anthropic", Secret: "sk-ant-1234567890abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, vaultFileName))
	if bytes.Contains(raw, []byte("sk-ant-1234567890abcdef")) {
		t.Fatal("vault file leaks secret in keyring mode")
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.KDF != kdfKeyring || env.Salt != "" {
		t.Fatalf("unexpected envelope header: %+v", env)
	}
	wrap, ok := kr.data[keyringMapKey(keyringService, keyringUser)]
	if !ok {
		t.Fatal("wrap key not stored in keyring")
	}
	wrapBytes, _ := base64.StdEncoding.DecodeString(wrap)
	if len(wrapBytes) != 32 {
		t.Fatalf("wrap key length = %d", len(wrapBytes))
	}

	// Reopen from a fresh instance.
	v2, _ := New(Options{Dir: dir, Keyring: kr})
	if err := v2.Unlock(nil); err != nil {
		t.Fatalf("reopen keyring: %v", err)
	}
	got, err := v2.GetKey(meta.KeyID)
	if err != nil || got.MaskedKey != meta.MaskedKey {
		t.Fatalf("get after reopen = %+v, %v", got, err)
	}

	// Missing keyring entry cannot be auto-created for an existing vault.
	if err := kr.Delete(keyringService, keyringUser); err != nil {
		t.Fatal(err)
	}
	v3, _ := New(Options{Dir: dir, Keyring: kr})
	if err := v3.Unlock(nil); !errors.Is(err, ErrUnlockFailed) {
		t.Fatalf("missing wrap key err = %v", err)
	}

	// Wrong wrap key fails GCM authentication.
	randomKey := make([]byte, 32)
	_, _ = rand.Read(randomKey)
	_ = kr.Set(keyringService, keyringUser, base64.StdEncoding.EncodeToString(randomKey))
	v4, _ := New(Options{Dir: dir, Keyring: kr})
	if err := v4.Unlock(nil); !errors.Is(err, ErrUnlockFailed) {
		t.Fatalf("wrong wrap key err = %v", err)
	}

	// Unavailable keyring surfaces ErrKeyringUnavailable.
	badKR := &fakeKeyring{failGet: true}
	v5, _ := New(Options{Dir: t.TempDir(), Keyring: badKR})
	if err := v5.Unlock(nil); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("unavailable keyring err = %v", err)
	}
	badSet := &fakeKeyring{failSet: true}
	// Get returns not-found, Set fails.
	v6, _ := New(Options{Dir: t.TempDir(), Keyring: badSet})
	if err := v6.Unlock(nil); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("keyring set failure err = %v", err)
	}
}

func TestHotReloadAcrossInstances(t *testing.T) {
	dir := t.TempDir()
	kr := newFakeKeyring()
	passFile := writePassFile(t, testPassphrase)
	open := func() *Vault {
		v, err := New(Options{Dir: dir, Keyring: kr, PassphraseFile: passFile})
		if err != nil {
			t.Fatal(err)
		}
		if err := v.Unlock(nil); err != nil {
			t.Fatalf("unlock: %v", err)
		}
		return v
	}
	a := open()
	keyA, err := a.AddKey(AddKeyInput{Provider: "openai", Secret: "sk-aaaaaaaaaaaa1111"})
	if err != nil {
		t.Fatal(err)
	}
	b := open()
	keys, err := b.ListKeys()
	if err != nil || len(keys) != 1 || keys[0].KeyID != keyA.KeyID {
		t.Fatalf("b list after a add = %+v, %v", keys, err)
	}
	keyB, err := b.AddKey(AddKeyInput{Provider: "groq", Secret: "gsk-bbbbbbbbbbbb2222"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err = a.ListKeys()
	if err != nil || len(keys) != 2 {
		t.Fatalf("a list after b add = %+v, %v", keys, err)
	}
	if _, err := a.GetKey(keyB.KeyID); err != nil {
		t.Fatalf("a cannot see b key: %v", err)
	}
}

func TestMaskSecret(t *testing.T) {
	cases := map[string]string{
		"":                          "",
		"short":                     "••••",
		"1234567890":                "12...90",
		"12345678":                  "••••",
		"sk-or-v1-abcdefghijkl9f2a": "sk-or-...9f2a",
	}
	for in, want := range cases {
		got := MaskSecret(in)
		if got != want {
			t.Errorf("MaskSecret(%q) = %q, want %q", in, got, want)
		}
		if len(in) > 8 && strings.Contains(got, in) {
			t.Errorf("masked value leaks full secret %q", in)
		}
	}
	if MaskSecret("sk-or-v1-abcdefghijkl9f2a") == "sk-or-v1-abcdefghijkl9f2a" {
		t.Fatal("masking identity")
	}
}
