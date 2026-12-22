package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	vaultVersion = 1
	kdfArgon2id  = "argon2id"
	kdfKeyring   = "keyring"

	argonTime      uint32 = 3
	argonMemoryKiB uint32 = 64 * 1024
	argonThreads   uint8  = 4
	argonKeyLen    uint32 = 32

	saltLen  = 16
	nonceLen = 12
)

// envelope is the on-disk encrypted vault format. AAD binds the KDF header
// fields to the ciphertext so parameter/backend tampering fails decryption.
type envelope struct {
	Version    int    `json:"version"`
	KDF        string `json:"kdf"`
	Salt       string `json:"salt,omitempty"`
	Time       uint32 `json:"time,omitempty"`
	MemoryKiB  uint32 `json:"memoryKiB,omitempty"`
	Threads    uint8  `json:"threads,omitempty"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

func (e *envelope) validate() error {
	if e.Version != vaultVersion {
		return fmt.Errorf("%w: unsupported vault version %d", ErrCorrupt, e.Version)
	}
	switch e.KDF {
	case kdfKeyring:
		if e.Salt != "" || e.Time != 0 || e.MemoryKiB != 0 || e.Threads != 0 {
			return fmt.Errorf("%w: unexpected keyring kdf parameters", ErrCorrupt)
		}
	case kdfArgon2id:
		// Pin to the v1 parameters so a re-save never rewrites the KDF profile
		// under a key derived with different parameters.
		if e.Time != argonTime || e.MemoryKiB != argonMemoryKiB || e.Threads != argonThreads {
			return fmt.Errorf("%w: unsupported argon2id parameters", ErrCorrupt)
		}
		salt, err := base64.StdEncoding.DecodeString(e.Salt)
		if err != nil || len(salt) != saltLen {
			return fmt.Errorf("%w: invalid salt", ErrCorrupt)
		}
	default:
		return fmt.Errorf("%w: unknown kdf %q", ErrCorrupt, e.KDF)
	}
	nonce, err := base64.StdEncoding.DecodeString(e.Nonce)
	if err != nil || len(nonce) != nonceLen {
		return fmt.Errorf("%w: invalid nonce", ErrCorrupt)
	}
	if _, err := base64.StdEncoding.DecodeString(e.Ciphertext); err != nil {
		return fmt.Errorf("%w: invalid ciphertext encoding", ErrCorrupt)
	}
	return nil
}

func (e *envelope) aad() []byte {
	return []byte(fmt.Sprintf("gandhi-vault-v1|%s|%s|%d|%d|%d", e.KDF, e.Salt, e.Time, e.MemoryKiB, e.Threads))
}

func seal(plaintext, key []byte, kdf string, salt []byte, t uint32, memoryKiB uint32, threads uint8) (*envelope, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault: init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("vault: init gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("vault: generate nonce: %w", err)
	}
	e := &envelope{
		Version:   vaultVersion,
		KDF:       kdf,
		Salt:      base64.StdEncoding.EncodeToString(salt),
		Time:      t,
		MemoryKiB: memoryKiB,
		Threads:   threads,
		Nonce:     base64.StdEncoding.EncodeToString(nonce),
	}
	if kdf == kdfKeyring {
		e.Salt = ""
	}
	e.Ciphertext = base64.StdEncoding.EncodeToString(gcm.Seal(nil, nonce, plaintext, e.aad()))
	return e, nil
}

// open decrypts the envelope. Authentication failure (wrong passphrase or
// tampered file) is reported as ErrUnlockFailed.
func open(e *envelope, key []byte) ([]byte, error) {
	if err := e.validate(); err != nil {
		return nil, err
	}
	nonce, _ := base64.StdEncoding.DecodeString(e.Nonce)
	ct, _ := base64.StdEncoding.DecodeString(e.Ciphertext)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault: init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("vault: init gcm: %w", err)
	}
	pt, err := gcm.Open(nil, nonce, ct, e.aad())
	if err != nil {
		return nil, ErrUnlockFailed
	}
	return pt, nil
}

func deriveKey(passphrase, salt []byte) []byte {
	return argon2.IDKey(passphrase, salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
}

func readEnvelopeFileIfExists(path string) (*envelope, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("vault: read %s: %w", path, err)
	}
	var e envelope
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, fmt.Errorf("%w: malformed vault file: %v", ErrCorrupt, err)
	}
	if err := e.validate(); err != nil {
		return nil, err
	}
	return &e, nil
}

// writeEnvelopeFile writes atomically with 0600 permissions and directory 0700.
func writeEnvelopeFile(path string, e *envelope) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("vault: create data directory: %w", err)
	}
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vault.enc.tmp-*")
	if err != nil {
		return fmt.Errorf("vault: create temp vault: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("vault: protect temp vault: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("vault: write temp vault: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("vault: sync temp vault: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("vault: close temp vault: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("vault: replace vault file: %w", err)
	}
	return nil
}

func readPassphraseFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("vault: passphrase file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: passphrase file must be a regular file", ErrInsecurePassphraseFile)
	}
	if info.Size() > 1<<20 {
		return nil, fmt.Errorf("%w: passphrase file is too large", ErrInvalidInput)
	}
	// shortcut: Windows ACLs are not inspected (Go mode bits do not expose them); enforce an ACL check when hardening Windows.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: %s has mode %04o; run chmod 600", ErrInsecurePassphraseFile, path, info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("vault: read passphrase file: %w", err)
	}
	pass := strings.TrimRight(string(data), "\r\n")
	if pass == "" {
		return nil, fmt.Errorf("%w: passphrase file is empty", ErrInvalidInput)
	}
	return []byte(pass), nil
}
