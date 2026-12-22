// Package vault implements Gandhi Gravity's local encrypted key vault
// (PRD-OSS-003): OS keyring-wrapped or Argon2id + AES-256-GCM vault.enc,
// zero-plaintext metadata exposure, and provider connectivity checks.
package vault

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	defaultDirName  = ".gandhi-gravity"
	vaultFileName   = "vault.enc"
	documentVersion = 1
	passphraseEnv   = "GG_VAULT_PASSPHRASE_FILE"

	defaultHTTPTimeout = 15 * time.Second
)

var (
	ErrLocked                 = errors.New("vault: locked")
	ErrUnlockFailed           = errors.New("vault: unlock failed (wrong passphrase or corrupted vault)")
	ErrCorrupt                = errors.New("vault: corrupted vault file")
	ErrNeedsPassphrase        = errors.New("vault: passphrase required (set GG_VAULT_PASSPHRASE_FILE or unlock first)")
	ErrNotFound               = errors.New("vault: key not found")
	ErrInvalidInput           = errors.New("vault: invalid input")
	ErrUnknownProvider        = errors.New("vault: unknown provider")
	ErrKeyringUnavailable     = errors.New("vault: OS keyring unavailable")
	ErrLockHeld               = errors.New("vault: vault is busy (another process holds the lock)")
	ErrInsecurePassphraseFile = errors.New("vault: passphrase file permissions too open")
)

type Options struct {
	Dir            string
	Keyring        Keyring
	PassphraseFile string
	HTTPClient     *http.Client
	Now            func() time.Time
}

// Vault stores encrypted provider credentials. Each operation reloads the
// vault file from disk so keys added by another process take effect hot.
type Vault struct {
	mu sync.Mutex

	dir            string
	path           string
	keyring        Keyring
	passphraseFile string
	httpClient     *http.Client
	now            func() time.Time

	unlocked bool
	mode     string
	wrapKey  []byte
	salt     []byte
	exists   bool
}

type document struct {
	Version int     `json:"version"`
	Keys    []entry `json:"keys"`
}

// entry is the plaintext record stored only inside the encrypted vault file.
type entry struct {
	KeyID         string            `json:"keyId"`
	Provider      string            `json:"provider"`
	Label         string            `json:"label"`
	Secret        string            `json:"secret"`
	BaseURL       string            `json:"baseUrl,omitempty"`
	CustomHeaders map[string]string `json:"customHeaders,omitempty"`
	Enabled       bool              `json:"enabled"`
	CreatedAt     time.Time         `json:"createdAt"`
	UpdatedAt     time.Time         `json:"updatedAt"`
}

// KeyMetadata is the only key representation safe to leave the vault.
type KeyMetadata struct {
	KeyID       string    `json:"keyId"`
	Provider    string    `json:"provider"`
	Label       string    `json:"label"`
	MaskedKey   string    `json:"maskedKey"`
	BaseURL     string    `json:"baseUrl,omitempty"`
	HeaderNames []string  `json:"headerNames,omitempty"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (e *entry) metadata() KeyMetadata {
	names := make([]string, 0, len(e.CustomHeaders))
	for k := range e.CustomHeaders {
		names = append(names, k)
	}
	sort.Strings(names)
	return KeyMetadata{
		KeyID:       e.KeyID,
		Provider:    e.Provider,
		Label:       e.Label,
		MaskedKey:   MaskSecret(e.Secret),
		BaseURL:     e.BaseURL,
		HeaderNames: names,
		Enabled:     e.Enabled,
		CreatedAt:   e.CreatedAt,
		UpdatedAt:   e.UpdatedAt,
	}
}

type AddKeyInput struct {
	Provider      string
	Secret        string
	Label         string
	BaseURL       string
	CustomHeaders map[string]string
}

type UpdateKeyInput struct {
	Label         *string
	BaseURL       *string
	CustomHeaders map[string]string // nil leaves headers unchanged; non-nil replaces them.
	Enabled       *bool
}

type TestResult struct {
	KeyID      string `json:"keyId"`
	Provider   string `json:"provider"`
	Status     string `json:"status"` // valid | invalid | error
	OK         bool   `json:"ok"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
	LatencyMs  int64  `json:"latencyMs"`
	Error      string `json:"error,omitempty"`
}

func New(opts Options) (*Vault, error) {
	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("vault: resolve home directory: %w", err)
		}
		dir = filepath.Join(home, defaultDirName)
	}
	kr := opts.Keyring
	if kr == nil {
		kr = osKeyring{}
	}
	pf := opts.PassphraseFile
	if pf == "" {
		pf = os.Getenv(passphraseEnv)
	}
	client := opts.HTTPClient
	if client == nil {
		// Never follow redirects while carrying provider secrets/custom headers.
		client = &http.Client{
			Timeout:       defaultHTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Vault{
		dir:            dir,
		path:           filepath.Join(dir, vaultFileName),
		keyring:        kr,
		passphraseFile: pf,
		httpClient:     client,
		now:            now,
	}, nil
}

// Unlock prepares the wrapping key. When passphrase is nil it is resolved from
// Options.PassphraseFile / GG_VAULT_PASSPHRASE_FILE if configured; otherwise
// the OS keyring is used for new or keyring-backed vaults.
func (v *Vault) Unlock(passphrase []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.unlockLocked(passphrase)
}

func (v *Vault) unlockLocked(input []byte) error {
	if v.unlocked {
		return nil
	}
	var pass []byte
	owned := false
	if input != nil {
		pass = input
	} else if v.passphraseFile != "" {
		p, err := readPassphraseFile(v.passphraseFile)
		if err != nil {
			return err
		}
		pass = p
		owned = true
	}
	if owned {
		defer zero(pass)
	}

	env, err := readEnvelopeFileIfExists(v.path)
	if err != nil {
		return err
	}
	if env != nil {
		switch env.KDF {
		case kdfArgon2id:
			if len(pass) == 0 {
				return ErrNeedsPassphrase
			}
			salt, err := base64.StdEncoding.DecodeString(env.Salt)
			if err != nil || len(salt) != saltLen {
				return fmt.Errorf("%w: invalid salt", ErrCorrupt)
			}
			key := deriveKey(pass, salt)
			if _, err := open(env, key); err != nil {
				zero(key)
				return err
			}
			v.mode = kdfArgon2id
			v.wrapKey = key
			v.salt = salt
			v.exists = true
			v.unlocked = true
			return nil
		case kdfKeyring:
			key, err := v.keyringGet()
			if err != nil {
				return err
			}
			if _, err := open(env, key); err != nil {
				zero(key)
				return err
			}
			v.mode = kdfKeyring
			v.wrapKey = key
			v.salt = nil
			v.exists = true
			v.unlocked = true
			return nil
		}
	}

	// No vault file yet: choose the backend for the first write.
	if len(pass) > 0 {
		salt, err := randomBytes(saltLen)
		if err != nil {
			return fmt.Errorf("vault: generate salt: %w", err)
		}
		v.mode = kdfArgon2id
		v.salt = salt
		v.wrapKey = deriveKey(pass, salt)
		v.exists = false
		v.unlocked = true
		return nil
	}
	key, err := v.keyringGetOrCreate()
	if err != nil {
		return err
	}
	v.mode = kdfKeyring
	v.wrapKey = key
	v.salt = nil
	v.exists = false
	v.unlocked = true
	return nil
}

// Lock clears the in-memory wrapping key.
func (v *Vault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	zero(v.wrapKey)
	v.wrapKey = nil
	v.salt = nil
	v.mode = ""
	v.unlocked = false
}

// Backend reports the active storage encryption backend ("keyring" or
// "argon2id"), or "" when locked.
func (v *Vault) Backend() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.unlocked {
		return ""
	}
	return v.mode
}

func (v *Vault) keyringGet() ([]byte, error) {
	raw, err := v.keyring.Get(keyringService, keyringUser)
	if err != nil {
		if errors.Is(err, errKeyringNotFound) {
			return nil, fmt.Errorf("%w: wrapping key missing from OS keyring", ErrUnlockFailed)
		}
		return nil, fmt.Errorf("%w: %v", ErrKeyringUnavailable, err)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(key) != int(argonKeyLen) {
		return nil, fmt.Errorf("%w: malformed wrapping key in OS keyring", ErrCorrupt)
	}
	return key, nil
}

func (v *Vault) keyringGetOrCreate() ([]byte, error) {
	raw, err := v.keyring.Get(keyringService, keyringUser)
	if err == nil {
		key, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
		if decErr != nil || len(key) != int(argonKeyLen) {
			return nil, fmt.Errorf("%w: malformed wrapping key in OS keyring", ErrCorrupt)
		}
		return key, nil
	}
	if !errors.Is(err, errKeyringNotFound) {
		return nil, fmt.Errorf("%w: %v", ErrKeyringUnavailable, err)
	}
	key, err := randomBytes(int(argonKeyLen))
	if err != nil {
		return nil, fmt.Errorf("vault: generate wrapping key: %w", err)
	}
	if err := v.keyring.Set(keyringService, keyringUser, base64.StdEncoding.EncodeToString(key)); err != nil {
		zero(key)
		return nil, fmt.Errorf("%w: %v", ErrKeyringUnavailable, err)
	}
	return key, nil
}

func (v *Vault) loadLatestLocked() (*document, error) {
	if !v.unlocked || len(v.wrapKey) == 0 {
		return nil, ErrLocked
	}
	env, err := readEnvelopeFileIfExists(v.path)
	if err != nil {
		return nil, err
	}
	if env == nil {
		if v.exists {
			return nil, fmt.Errorf("%w: vault file disappeared", ErrCorrupt)
		}
		return &document{Version: documentVersion, Keys: []entry{}}, nil
	}
	if env.KDF != v.mode {
		return nil, fmt.Errorf("%w: vault backend changed; lock and unlock again", ErrLocked)
	}
	if env.KDF == kdfArgon2id {
		salt, err := base64.StdEncoding.DecodeString(env.Salt)
		if err != nil || !bytes.Equal(salt, v.salt) {
			return nil, fmt.Errorf("%w: vault file was re-keyed; unlock again", ErrLocked)
		}
	}
	pt, err := open(env, v.wrapKey)
	if err != nil {
		return nil, err
	}
	var doc document
	if err := json.Unmarshal(pt, &doc); err != nil {
		return nil, fmt.Errorf("%w: malformed vault document: %v", ErrCorrupt, err)
	}
	if doc.Version != documentVersion {
		return nil, fmt.Errorf("%w: unsupported vault document version %d", ErrCorrupt, doc.Version)
	}
	if doc.Keys == nil {
		doc.Keys = []entry{}
	}
	v.exists = true
	return &doc, nil
}

func (v *Vault) saveLocked(doc *document) error {
	pt, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	var env *envelope
	if v.mode == kdfArgon2id {
		env, err = seal(pt, v.wrapKey, kdfArgon2id, v.salt, argonTime, argonMemoryKiB, argonThreads)
	} else {
		env, err = seal(pt, v.wrapKey, kdfKeyring, nil, 0, 0, 0)
	}
	if err != nil {
		return err
	}
	if err := writeEnvelopeFile(v.path, env); err != nil {
		return err
	}
	v.exists = true
	return nil
}

// acquireFileLock serializes read-modify-write across processes.
// shortcut: cross-process lock relies on a lock-file mtime heuristic; swap for OS advisory locks if contention becomes real.
func (v *Vault) acquireFileLock() (func(), error) {
	lockPath := v.path + ".lock"
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return nil, fmt.Errorf("vault: create data directory: %w", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("vault: acquire lock: %w", err)
		}
		if info, statErr := os.Stat(lockPath); statErr == nil && time.Since(info.ModTime()) > 10*time.Second {
			_ = os.Remove(lockPath)
			continue
		}
		if time.Now().After(deadline) {
			return nil, ErrLockHeld
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (v *Vault) read(fn func(doc *document) error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	doc, err := v.loadLatestLocked()
	if err != nil {
		return err
	}
	return fn(doc)
}

// update performs a locked read-modify-write so concurrent processes do not
// overwrite each other's keys.
func (v *Vault) update(fn func(doc *document) error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.unlocked {
		return ErrLocked
	}
	release, err := v.acquireFileLock()
	if err != nil {
		return err
	}
	defer release()
	doc, err := v.loadLatestLocked()
	if err != nil {
		return err
	}
	if err := fn(doc); err != nil {
		return err
	}
	return v.saveLocked(doc)
}

func (d *document) find(keyID string) (int, error) {
	for i := range d.Keys {
		if d.Keys[i].KeyID == keyID {
			return i, nil
		}
	}
	return -1, ErrNotFound
}

func (v *Vault) AddKey(in AddKeyInput) (KeyMetadata, error) {
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	spec, ok := providerSpecs[provider]
	if !ok {
		return KeyMetadata{}, fmt.Errorf("%w: %q (known: %s)", ErrUnknownProvider, provider, strings.Join(knownProviders(), ", "))
	}
	secret := strings.TrimSpace(in.Secret)
	if err := validateSecret(secret); err != nil {
		return KeyMetadata{}, err
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = provider
	}
	if err := validateLabel(label); err != nil {
		return KeyMetadata{}, err
	}
	baseURL, err := resolveBaseURL(provider, spec, in.BaseURL)
	if err != nil {
		return KeyMetadata{}, err
	}
	headers, err := normalizeHeaders(in.CustomHeaders)
	if err != nil {
		return KeyMetadata{}, err
	}
	id, err := newUUID()
	if err != nil {
		return KeyMetadata{}, err
	}
	now := v.now().UTC()
	var meta KeyMetadata
	err = v.update(func(doc *document) error {
		e := entry{
			KeyID:         id,
			Provider:      provider,
			Label:         label,
			Secret:        secret,
			BaseURL:       baseURL,
			CustomHeaders: headers,
			Enabled:       true,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		doc.Keys = append(doc.Keys, e)
		meta = e.metadata()
		return nil
	})
	if err != nil {
		return KeyMetadata{}, err
	}
	return meta, nil
}

func (v *Vault) ListKeys() ([]KeyMetadata, error) {
	out := make([]KeyMetadata, 0)
	err := v.read(func(doc *document) error {
		for i := range doc.Keys {
			out = append(out, doc.Keys[i].metadata())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (v *Vault) GetKey(keyID string) (KeyMetadata, error) {
	id, err := normalizeKeyID(keyID)
	if err != nil {
		return KeyMetadata{}, err
	}
	var meta KeyMetadata
	err = v.read(func(doc *document) error {
		idx, err := doc.find(id)
		if err != nil {
			return err
		}
		meta = doc.Keys[idx].metadata()
		return nil
	})
	if err != nil {
		return KeyMetadata{}, err
	}
	return meta, nil
}

func (v *Vault) UpdateKey(keyID string, in UpdateKeyInput) (KeyMetadata, error) {
	id, err := normalizeKeyID(keyID)
	if err != nil {
		return KeyMetadata{}, err
	}
	if in.Label == nil && in.BaseURL == nil && in.CustomHeaders == nil && in.Enabled == nil {
		return KeyMetadata{}, fmt.Errorf("%w: no fields to update", ErrInvalidInput)
	}
	var label *string
	if in.Label != nil {
		l := strings.TrimSpace(*in.Label)
		if l == "" {
			return KeyMetadata{}, fmt.Errorf("%w: label must not be empty", ErrInvalidInput)
		}
		if err := validateLabel(l); err != nil {
			return KeyMetadata{}, err
		}
		label = &l
	}
	var headers map[string]string
	headersSet := in.CustomHeaders != nil
	if headersSet {
		h, err := normalizeHeaders(in.CustomHeaders)
		if err != nil {
			return KeyMetadata{}, err
		}
		headers = h
	}
	var baseURL *string
	if in.BaseURL != nil {
		raw := strings.TrimSpace(*in.BaseURL)
		if raw != "" {
			val, err := validateBaseURL(raw)
			if err != nil {
				return KeyMetadata{}, err
			}
			baseURL = &val
		} else {
			baseURL = &raw
		}
	}
	var meta KeyMetadata
	err = v.update(func(doc *document) error {
		idx, err := doc.find(id)
		if err != nil {
			return err
		}
		e := &doc.Keys[idx]
		if label != nil {
			e.Label = *label
		}
		if baseURL != nil {
			resolved := *baseURL
			if resolved == "" {
				spec := providerSpecs[e.Provider]
				resolved = spec.defaultBaseURL
				if resolved == "" && spec.auth != authUnsupported {
					return fmt.Errorf("%w: baseUrl is required for provider %q", ErrInvalidInput, e.Provider)
				}
			}
			e.BaseURL = resolved
		}
		if headersSet {
			e.CustomHeaders = headers
		}
		if in.Enabled != nil {
			e.Enabled = *in.Enabled
		}
		e.UpdatedAt = v.now().UTC()
		meta = e.metadata()
		return nil
	})
	if err != nil {
		return KeyMetadata{}, err
	}
	return meta, nil
}

func (v *Vault) SetKeyEnabled(keyID string, enabled bool) (KeyMetadata, error) {
	return v.UpdateKey(keyID, UpdateKeyInput{Enabled: &enabled})
}

func (v *Vault) RotateKey(keyID, newSecret string) (KeyMetadata, error) {
	id, err := normalizeKeyID(keyID)
	if err != nil {
		return KeyMetadata{}, err
	}
	secret := strings.TrimSpace(newSecret)
	if err := validateSecret(secret); err != nil {
		return KeyMetadata{}, err
	}
	var meta KeyMetadata
	err = v.update(func(doc *document) error {
		idx, err := doc.find(id)
		if err != nil {
			return err
		}
		e := &doc.Keys[idx]
		e.Secret = secret
		e.UpdatedAt = v.now().UTC()
		meta = e.metadata()
		return nil
	})
	if err != nil {
		return KeyMetadata{}, err
	}
	return meta, nil
}

func (v *Vault) DeleteKey(keyID string) error {
	id, err := normalizeKeyID(keyID)
	if err != nil {
		return err
	}
	return v.update(func(doc *document) error {
		idx, err := doc.find(id)
		if err != nil {
			return err
		}
		doc.Keys = append(doc.Keys[:idx], doc.Keys[idx+1:]...)
		return nil
	})
}

// TestKey probes the provider endpoint with the stored key (secret never
// logged or returned) and reports validity and latency.
func (v *Vault) TestKey(ctx context.Context, keyID string) (TestResult, error) {
	id, err := normalizeKeyID(keyID)
	if err != nil {
		return TestResult{}, err
	}
	var e entry
	err = v.read(func(doc *document) error {
		idx, err := doc.find(id)
		if err != nil {
			return err
		}
		e = doc.Keys[idx]
		return nil
	})
	if err != nil {
		return TestResult{}, err
	}
	return v.testEntry(ctx, e), nil
}

func resolveBaseURL(provider string, spec providerSpec, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = spec.defaultBaseURL
	}
	if raw == "" {
		if spec.auth == authUnsupported {
			return "", nil
		}
		return "", fmt.Errorf("%w: baseUrl is required for provider %q", ErrInvalidInput, provider)
	}
	return validateBaseURL(raw)
}

func validateBaseURL(raw string) (string, error) {
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return "", fmt.Errorf("%w: baseUrl contains control characters", ErrInvalidInput)
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: baseUrl: %v", ErrInvalidInput, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%w: baseUrl must use http or https", ErrInvalidInput)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%w: baseUrl host is required", ErrInvalidInput)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: baseUrl must not contain credentials", ErrInvalidInput)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: baseUrl must not contain a query or fragment", ErrInvalidInput)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func validateSecret(s string) error {
	if s == "" {
		return fmt.Errorf("%w: secret is required", ErrInvalidInput)
	}
	if len(s) > 8192 {
		return fmt.Errorf("%w: secret is too long", ErrInvalidInput)
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return fmt.Errorf("%w: secret contains whitespace or control characters", ErrInvalidInput)
		}
	}
	return nil
}

func validateLabel(s string) error {
	if len(s) > 200 {
		return fmt.Errorf("%w: label is too long", ErrInvalidInput)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: label must be valid UTF-8", ErrInvalidInput)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: label contains control characters", ErrInvalidInput)
		}
	}
	return nil
}

func normalizeHeaders(in map[string]string) (map[string]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(in))
	for k, val := range in {
		k = strings.TrimSpace(k)
		val = strings.TrimSpace(val)
		if !validHeaderName(k) {
			return nil, fmt.Errorf("%w: invalid header name %q", ErrInvalidInput, k)
		}
		if !validHeaderValue(val) {
			return nil, fmt.Errorf("%w: invalid value for header %q", ErrInvalidInput, k)
		}
		ck := http.CanonicalHeaderKey(k)
		if _, dup := out[ck]; dup {
			return nil, fmt.Errorf("%w: duplicate header %q", ErrInvalidInput, ck)
		}
		out[ck] = val
	}
	return out, nil
}

func validHeaderName(s string) bool {
	if s == "" || len(s) > 200 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '!', c == '#', c == '$', c == '%', c == '&', c == '\'', c == '*', c == '+', c == '-', c == '.', c == '^', c == '_', c == '`', c == '|', c == '~':
		default:
			return false
		}
	}
	return true
}

func validHeaderValue(s string) bool {
	if len(s) > 4096 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\t' {
			continue
		}
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func newUUID() (string, error) {
	b, err := randomBytes(16)
	if err != nil {
		return "", fmt.Errorf("vault: generate key id: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func normalizeKeyID(keyID string) (string, error) {
	id := strings.ToLower(strings.TrimSpace(keyID))
	if len(id) != 36 {
		return "", fmt.Errorf("%w: invalid key id %q", ErrInvalidInput, keyID)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return "", fmt.Errorf("%w: invalid key id %q", ErrInvalidInput, keyID)
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return "", fmt.Errorf("%w: invalid key id %q", ErrInvalidInput, keyID)
			}
		}
	}
	return id, nil
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
