# Gandhi Gravity — Implementation Notes (Living Document)

This file records what has actually been implemented, the decisions behind it, and what is deferred so future agents do not re-derive or accidentally break it. It is maintained per AGENTS.md §6 Verification Gate 6: **update this file after every completed feature/slice**, and keep the "Current Implementation Status" summary in AGENTS.md §2 in sync when layout, stack, or build commands change.

---

## 1. Toolchain & Commands

* **Stack:** Go for `packages/daemon`, `packages/cli`, `packages/relay`; TypeScript for UI surfaces; proto contracts in `packages/proto`.
* Go modules live per package (`packages/proto`, `packages/vault`, `packages/cli`, later more) and are joined by the root `go.work`. Because the repo root is not itself a module, address modules explicitly from the repo root:
  * `go vet ./packages/proto/... ./packages/vault/... ./packages/cli/...`
  * `go test -count=1 ./packages/vault/... ./packages/cli/...`
  * `go build ./packages/cli/cmd/gg`
  * `gofmt -l packages` (must print nothing)
* `packages/cli/go.mod` also carries `replace github.com/gandhi-gravity/gandhi-gravity/packages/vault => ../vault` so it resolves without a remote.
* **Proto codegen:** proto files must live at `packages/proto/<proto package path>/...` (e.g. `package gandhi.vault.v1` ↔ `gandhi/vault/v1/vault.proto`) or `buf lint` fails. From `packages/proto`: `buf lint && buf generate` (requires `buf` on PATH and `protoc-gen-go` in `GOPATH/bin`). Only Go message bindings are generated so far; TypeScript bindings are deferred until a TS package consumes the proto.

---

## 2. Completed Slices

### PRD-OSS-003 — Encrypted Local Key Vault & `gg vault` (2026-12-22, commit `22001bb`)

**Shipped:**
* `packages/proto/gandhi/vault/v1/vault.proto` + `gen/go/gandhi/vault/v1/vault.pb.go` — `VaultService` contract: `AddKey`, `ListKeys`, `GetKey`, `UpdateKey`, `RotateKey`, `SetKeyEnabled`, `DeleteKey`, `TestKey`, `UnlockVault`, `LockVault`. Secrets and custom header values exist only in request messages; no response carries them. Go struct JSON tags match proto JSON field names; proto `KeyTestStatus` maps to vault status strings `valid | invalid | error`.
* `packages/vault` — `crypto.go`, `keyring.go`, `mask.go`, `providers.go`, `vault.go`.
* `packages/cli` — `cmd/gg/main.go` (only `vault` and `help` so far) and `internal/vaultcmd/vault.go`: `gg vault add|list|edit|test|rotate|remove|unlock|lock`. Secrets are read from stdin only (hidden with `x/term` on a TTY), never from argv; `unlock`/`lock` act on process-local memory because each CLI invocation is short-lived.
* `LICENSE` (Apache-2.0), `go.work`.

**Design decisions & invariants (do not break without updating this file):**
* **Two backends, one file format.** `~/.gandhi-gravity/vault.enc` always holds the AES-256-GCM ciphertext of the JSON key document (`{version, keys[]}`). The `kdf` field in the envelope selects how the 32-byte wrapping key is obtained:
  * `argon2id`: derived from a passphrase (Argon2id `m=65536 KiB, t=3, p=4`, 16-byte salt). Passphrase source: explicit `Unlock(passphrase)`, otherwise `Options.PassphraseFile` / `GG_VAULT_PASSPHRASE_FILE`. Passphrase bytes are never persisted.
  * `keyring`: a random 32-byte wrapping key stored in the OS keyring service `org.gandhi-gravity.vault`, user `vault-wrap-key` (via `github.com/zalando/go-keyring`). The keyring stores only the wrapping key, not the entries.
  * Existing file header decides the backend on unlock. For a new vault, a passphrase (explicit or file/env) selects `argon2id`; otherwise the keyring is used (and created if absent).
  * Envelope AAD binds version, kdf, salt and Argon2 parameters. v1 parameters are pinned to the exact values above; anything else is rejected as corrupt so re-saving can never re-key under different parameters.
* **Atomic writes.** Temp file in the vault directory (`0600`), `fsync`, rename over `vault.enc`; directory `0700`.
* **Hot reload + cross-process safety.** Every read/update reloads `vault.enc` from disk (keys added by another process take effect without restart). Updates take a lock file `vault.enc.lock` (O_EXCL; `shortcut:` mtime heuristic for stale locks in `vault.go`) and then reload the latest document before modifying, preventing lost updates.
* **Zero-plaintext metadata.** `KeyMetadata` exposes only `keyId` (UUIDv4), provider, label, `maskedKey`, base URL, sorted `headerNames`, enabled flag, timestamps. Secrets and custom header values never leave the vault in metadata, errors, or test results.
* **Masking.** `MaskSecret`: len ≥ 16 → `first6...last4`; len 10–15 → `first2...last2`; shorter → `••••`.
* **Validation at every boundary.** Known provider only; secret non-empty, ≤ 8192 bytes, no whitespace/control chars; label ≤ 200 chars, no control chars; base URL `http`/`https`, no userinfo/query/fragment; header names RFC-7230 tokens, values without CR/LF/control chars; duplicate canonical headers rejected.
* **Provider probes (`providers.go`).** Static registry with default base URL, auth header style, and `GET <base>/models`:
  * Probe-supported: `openrouter`, `anthropic` (`x-api-key` + `anthropic-version`), `openai`, `google-genai` (`x-goog-api-key`), `azure-foundry` (`api-key`, requires `baseUrl`), `openai-compatible` (Bearer, requires `baseUrl`), plus vendor presets `deepseek`, `groq`, `mistral`, `together`, `fireworks`, `xai`, `ollama`, `lmstudio`, `vllm`.
  * Stored but probe unsupported (`authUnsupported`, test returns `status: error`): `vertex-ai`, `aws-bedrock`, `litert-lm`. Providers with no probe may omit `baseUrl`.
  * Status rules: 2xx → `valid`; 401/403 → `invalid`; anything else (including 3xx) → `error`. Default probe client **refuses redirects** (`CheckRedirect` returns `http.ErrUseLastResponse`) so credential headers are never forwarded; if a caller injects `Options.HTTPClient`, its redirect policy is the caller's responsibility. Error strings are sanitized to drop URL queries and never include secrets or header values.
* **CLI argument parsing** allows flags before or after the positional argument via `reorderArgs` (the stdlib `flag` package stops at the first positional).

**Tests:**
* `packages/vault/vault_test.go` — lifecycle, validation, locked/wrong-passphrase, tamper detection (ciphertext, salt, kdf downgrade, malformed JSON), passphrase-file rules, keyring backend (fake keyring), cross-instance hot reload, masking.
* `packages/vault/providers_test.go` — auth headers per provider, 200/401/503 handling, network-error sanitization, redirect refusal, unsupported probe.
* `packages/cli/internal/vaultcmd/vault_test.go` — end-to-end CLI flow (add→list→edit→rotate→test→remove, unlock/lock/help) and error exits; verifies secret never appears in output or `vault.enc`.

**Deferred / follow-ups / shortcuts:**
* Vault management in the Desktop/Web UI; TypeScript proto bindings.
* Real provider connectivity tests/adapters for `vertex-ai`, `aws-bedrock`, `litert-lm`.
* `shortcut:` in `crypto.go` — Windows passphrase-file ACLs are not checked (POSIX `0600` check enforced only on non-Windows).
* `shortcut:` in `vault.go` — cross-process lock uses a lock-file mtime heuristic; replace with OS advisory locks if contention matters.
* Real OS keyring integration tests (only the fake keyring is exercised; no test touches Windows Credential Manager/macOS Keychain/Secret Service).
* `go test -race` not run (needs cgo/gcc).
* CLI `gg vault lock`/`unlock` do not persist lock state across processes.

---

## 3. Conventions for New Slices

* One vertical slice / requirement ID per commit/PR, headlessly testable.
* Never leak secrets into metadata, errors, logs, output, fixtures, or disk; add a test that scans outputs/files when touching secrets.
* Security-sensitive packages (§3.5 of AGENTS.md) require `/security-review` before merge.
* After finishing a slice: update §2 of this file with the template above (PRD ID, date, commit, shipped, decisions/invariants, tests, deferred/shortcuts) and refresh AGENTS.md §2 status if needed.

## 4. Planned Next Order

1. Daemon unified store + `ConversationService` (PRD-CAP-001).
2. Model registry + provider normalization adapters + token/cost ledger (PRD-MOD-001, PRD-OSS-004).
3. Permission engine (`Deny > Ask > Allow`) + built-in tool loop.
4. Shadow-tree 5-mode checkpoints (PRD-CAP-005).
5. CLI headless `gg -p`.
6. UI theme tokens + CMP primitives, then desktop/web-remote.
