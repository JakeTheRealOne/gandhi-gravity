# Gandhi Gravity — Implementation Notes (Living Document)

This file records what has actually been implemented, the decisions behind it, and what is deferred so future agents do not re-derive or accidentally break it. It is maintained per AGENTS.md §6 Verification Gate 6: **update this file after every completed feature/slice**, and keep the "Current Implementation Status" summary in AGENTS.md §2 in sync when layout, stack, or build commands change.

**Source of truth:** the three files in `specs/` (`gandhi_gravity_prd.md`, `gandhi_gravity_fsd.md`, `gandhi_gravity_stitch_ui_components.md`, plus `gandhi_gravity_design_system.md`) define requirements. This file and `STATUS.md` must follow them; where the code diverges from a spec, record it as an open gap rather than changing the spec from here.

---

## 1. Toolchain & Commands

* **Stack:** Go for `packages/daemon`, `packages/cli`, `packages/relay`; TypeScript for UI surfaces; proto contracts in `packages/proto`.
* Go modules live per package (`packages/proto`, `packages/vault`, `packages/cli`, `packages/daemon`, later more) and are joined by the root `go.work`. Because the repo root is not itself a module, address modules explicitly from the repo root:
  * `go vet ./packages/proto/... ./packages/vault/... ./packages/cli/... ./packages/daemon/...`
  * `go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...`
  * `go build -o <tmp>/gg ./packages/cli/cmd/gg` (avoid building into the repo root, which would leave `gg.exe`)
  * `gofmt -l packages` (must print nothing)
* `packages/cli/go.mod` carries `replace .../packages/vault => ../vault` and `packages/daemon/go.mod` carries `replace .../packages/proto => ../proto` so modules resolve without a remote.
* **Proto codegen:** proto files must live at `packages/proto/<proto package path>/...` (e.g. `package gandhi.vault.v1` ↔ `gandhi/vault/v1/vault.proto`) or `buf lint` fails. From `packages/proto`: `buf lint && buf generate` (requires `buf` on PATH, plus `protoc-gen-go` and `protoc-gen-connect-go` in `GOPATH/bin`). Generates Go messages plus Connect service stubs for every service; TypeScript bindings are deferred until a TS package consumes the proto.
* JSON Schema contracts live under `packages/proto/schemas/` (currently `models.schema.json`); they are hand-maintained and mirrored by Go validation/tests (no JSON-schema runtime dependency).

---

## 2. Completed Slices

### PRD-OSS-003 — Encrypted Local Key Vault & `gg vault` (2026-12-22, commit `22001bb`)

**Shipped:**
* `packages/proto/gandhi/vault/v1/vault.proto` + `gen/go/gandhi/vault/v1/vault.pb.go` — `VaultService` contract: `AddKey`, `ListKeys`, `GetKey`, `UpdateKey`, `RotateKey`, `SetKeyEnabled`, `DeleteKey`, `TestKey`, `UnlockVault`, `LockVault`. Secrets and custom header values exist only in request messages; no response carries them. Go struct JSON tags match proto JSON field names; proto `KeyTestStatus` maps to vault status strings `valid | invalid | error`.
* `packages/vault` — `crypto.go`, `keyring.go`, `mask.go`, `providers.go`, `vault.go`.
* `packages/cli` — `cmd/gg/main.go` (only `vault` and `help` so far) and `internal/vaultcmd/vault.go`: `gg vault add|list|edit|test|rotate|remove|unlock|lock`. `edit` accepts label, base URL, custom headers, and `--enable|--disable` (mutually exclusive); `test` reports validity and latency (`LatencyMs`). Secrets are read from stdin only (hidden with `x/term` on a TTY), never from argv; `unlock`/`lock` act on process-local memory because each CLI invocation is short-lived.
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

### PRD-CAP-001 — Unified Local Store & `ConversationService` (2026-12-22, commit `0592cde`)

**Shipped:**
* `packages/proto/product/v1/conversation.proto` → `gen/go/product/v1/conversation.pb.go` + `productv1connect/conversation.connect.go` (and Connect stubs for `VaultService`). Contract matches FSD §1.2: `CreateConversation`, `ListConversations`, `GetConversation`, `UpdateConversation`, `DeleteConversation`. Added optional `parent_conversation_id` to create (needed by the list filter and `/fork`). `context_ceiling` is `int32` so protojson emits a JSON number; the other 64-bit fields (token counts, timestamps as RFC3339 strings) follow standard protojson rules.
* `packages/daemon/store.go` — SQLite `~/.gandhi-gravity/data/conversations.sqlite` (dir `0700`, WAL, `busy_timeout=5000`, `foreign_keys=ON`, schema version pinned via `PRAGMA user_version=1`), single connection per `Store`. Tables: `projects`, `conversations`. Store API: `CreateProject/GetProject/ListProjects/DeleteProject`, `CreateConversation/GetConversation/ListConversations/UpdateConversation/DeleteConversation`, `AppendTranscript/ReadTranscript`.
* `packages/daemon/transcript.go` — shared JSONL transcript at `brain/<conversation-id>/.system_generated/logs/transcript.jsonl` (`0600`), entries `{index, role, text, createdAt}`.
* `packages/daemon/service.go` — `ConversationService` Connect handler + `NewConversationHTTPHandler(store, csrfToken)` enforcing the FSD §1.2 local API headers.

**Design decisions & invariants (do not break without updating this file):**
* **Layout:** `brain/<id>/` is created on conversation create (0700) and removed on delete; `transcript.jsonl` lives under it. Deleting a conversation deletes the row + brain dir (transcript/artifacts). Deleting a project detaches conversations via `ON DELETE SET NULL` (stored/returned as `""`).
* **IDs & validation:** UUIDv4 conversation/project IDs, normalized lowercase and validated on every lookup/update/delete and in page tokens. Known-project/parent checks: `ErrProjectNotFound`, `ErrParentNotFound`. Model defaults to `"auto"`; any other value must contain `/` (`<provider>/<model-slug>`), max 200, no whitespace/control. Title ≤ 512 no control; tags trimmed, deduped (insertion order), ≤ 64 tags of ≤ 64 chars; context ceiling `0..10_000_000`; environment/group ≤ 200; all SQL parameterized.
* **Title lock rule:** `UpdateConversation` with a `Title` sets `title_locked=true` unless `title_locked` is explicitly present in the same update (explicit `false` unlocks). Title cannot be set to empty.
* **Updates & times:** `updated_at` and `update_time` are the same UTC clock value (RFC3339Nano in proto); metadata edits and transcript appends bump both. `CreateConversation` with `prompt` joins prompt part texts and appends a `user` transcript entry (which is what bumps `update_time` past `created_at`).
* **List semantics:** default page size 20, max 100 (values <0 or >100 are `InvalidArgument`, 0 = default). Order `update_time DESC, id DESC`. Keyset `page_token` = base64url(JSON `{t: unixNano, i: uuid}`); opaque to clients, invalid tokens are `InvalidArgument`. `parent_conversation_id` is tri-state: unset = any (including forks), explicit `""` = top-level only, value = direct children. `project_id` empty = any. `tags` require all listed tags (SQLite `json_each`). Archived excluded unless `include_archived`.
* **Transcripts:** roles `user|assistant|system|tool` (lowercased), text non-empty valid UTF-8 ≤ 16 MiB, append assigns sequential `index`; read returns `[]` when no file exists. `shortcut:` in `transcript.go` — append/index assumes a single local writer per conversation (O_APPEND); revisit if multiple daemons write the same thread.
* **Service headers:** `NewConversationHTTPHandler` accepts only `POST` (405), requires `x-gandhi-csrf-token` matching the configured token via SHA-256 constant-time compare (403, including when the configured token is empty), `Connect-Protocol-Version: 1` (400), and `Content-Type: application/json` (415). Responses are Connect unary JSON (camelCase protojson). Store sentinel errors map to Connect codes: not-found family → `NotFound`, invalid input → `InvalidArgument`, anything else → generic `Internal` (no internal paths leaked).
* **Shared store:** every operation reads/writes the SQLite file directly, so separate `Store`/handler instances (and processes) immediately see each other's changes. No separate per-surface databases.
* **Cost summary** columns (`input_tokens`, `output_tokens`, `cached_tokens`, `total_usd`) are aggregated by `RecordUsage` from the cost ledger (PRD-OSS-004, commit `f9a1649`).

**Tests:**
* `packages/daemon/store_test.go` — default data dir, project/conversation lifecycle, title-lock rule, annotations, validation, transcript JSONL + permissions + corrupt detection, delete cleanup, project-detach FK, filters/parent/archive/tags, multi-page keyset pagination, two instances sharing the store, concurrent writers across two stores.
* `packages/daemon/service_test.go` — Connect JSON round trip (create/list/get/update/delete), error code mapping, raw JSON camelCase shape, cross-instance second daemon client + transcript share, header enforcement (CSRF/protocol/content-type/method/empty token).

**Deferred / follow-ups / shortcuts (current state):**
* Landed in A4 below: orphaned shadow-checkpoint cleanup on conversation delete and `GG_LS_ADDRESS`/`GG_CSRF_TOKEN`/`GG_CONVERSATION_ID`/`GG_PROJECT_ID` child env injection. Still open: 403 inside terminal sandbox (marker).
* Landed in later slices: `gg server` lifecycle (`f5e7bea`), `gg conversations list|clean|compact`, `gg -c` resume (`f5e7bea`), shadow checkpoints (`cea9741`). Fork is still unimplemented.
* Artifact content CRUD under `brain/<id>/` (PRD-CAP-008); only the brain dir lifecycle exists here.
* TypeScript proto bindings for the UI/remote client.
* `run_state` stays `idle`; no agent runtime yet to transition it. Cost summary is populated by the ledger (PRD-OSS-004 below).

### PRD-MOD-001 + PRD-OSS-004 — Model Registry, Provider Adapters & PAYG Cost Ledger (2026-12-22, commit `f9a1649`)

**Shipped:**
* `packages/proto/schemas/models.schema.json` — JSON Schema (2020-12) contract for `models.json` (FSD §1.4). No runtime schema validator dependency; Go validation mirrors it and tests cover the rules.
* `packages/vault/chat.go`, `chat_openai.go`, `chat_anthropic.go` — normalized chat adapters + `Vault.Chat(ctx, keyID, ChatRequest)`.
* `packages/vault/catalog.go` — `Vault.ListCatalog(ctx, keyID)` for provider model discovery.
* `packages/daemon/models.go` — `ModelRegistry` over `~/.gandhi-gravity/config/models.json` (+ `CatalogLister` interface, catalog sync).
* `packages/daemon/ledger.go` + `store.go` wiring — `cost_ledger.sqlite` ledger and conversation `cost_summary` aggregation.
* Tests: `packages/vault/chat_test.go`, `packages/vault/catalog_test.go`, `packages/daemon/models_test.go`, `packages/daemon/ledger_test.go`.

**Design decisions & invariants (do not break without updating this file):**
* **Adapters implemented:** OpenAI Chat Completions wire format (`POST <base>/chat/completions`) for `openai`, `openrouter`, `openai-compatible`, `deepseek`, `groq`, `mistral`, `together`, `fireworks`, `xai`, `ollama`, `lmstudio`, `vllm`; Anthropic Messages (`POST <base>/messages`). Unsupported chat adapters (return `ErrUnsupportedAdapter`): `google-genai`, `azure-foundry`, `vertex-ai`, `aws-bedrock`, `litert-lm`. Disabled keys return `ErrKeyDisabled` (both Chat and ListCatalog).
* **Secrets at call time:** each `Chat` / `ListCatalog` reloads the vault entry by `keyId`, so key rotation/enable-disable apply on the next call without reopening. Auth headers are applied by `applyAuthHeaders`: spec default headers → key custom headers → auth header last. Responses and `ProviderError` never include secrets or raw non-JSON error bodies; error JSON message/code are sanitized, truncated, and the stored key/custom header values are replaced with `[REDACTED]` if a provider echoes them (security-review fix `e09b221`).
* **HTTP safety:** adapters reuse the vault client, ensure a 2-minute timeout when the default 15s probe timeout is in use, and never follow redirects by default (same `CheckRedirect` as TestKey); an injected `Options.HTTPClient` owns its redirect policy. Request validation (`validateChatRequest`): model non-empty/no whitespace, roles `system|user|assistant`, non-empty UTF-8 content ≤ 16 MiB, temp 0–2, topP 0–1, ≤ 8 stop sequences, efforts `minimal..max`, thinking budget ≤ 1M.
* **Request mapping:** OpenAI family sends `model`, `messages`, `max_tokens`, `temperature`, `top_p`, `stop`, `reasoning_effort` (when set); Anthropic concatenates system messages with `\n\n`, requires `maxOutputTokens > 0`, maps `ThinkingBudgetTokens > 0` to `thinking:{type:"enabled",budget_tokens}`. Not yet: streaming, tool calls, vision parts, OpenAI-family thinking budgets, effort→budget mapping for Anthropic.
* **Normalized `Usage` semantics (cost critical):** `InputTokens` = **uncached** input; `CacheReadTokens` and `CacheWriteTokens` separate; `OutputTokens` includes `ReasoningTokens` (subset, not re-billed). OpenAI: `uncached = prompt_tokens - cached_tokens - cache_write_tokens` (clamped ≥0), reasoning from `completion_tokens_details.reasoning_tokens`, cost from OpenRouter `usage.cost` if valid. Anthropic: `input_tokens` as-is, cache read/creation fields, reasoning token count 0 (thinking text returned in `ChatResponse.Reasoning`). `ChatResponse` = `Text`, `Reasoning`, `StopReason`, `Usage`, optional `ReportedCostUSD`.
* **Catalog:** `GET <base>/models` with the key's auth; OpenAI-compatible responses parse `data[].id/name/context_length/top_provider.max_completion_tokens`; OpenRouter pricing strings/numbers are **per token** in the wire format and converted to USD per 1M (`×1e6`): `prompt`, `completion`, `input_cache_read`, `input_cache_write`; capabilities from `supported_parameters` (`tools`, `response_format`/`structured_outputs`) and `architecture.input_modalities` (`image`); Anthropic parses `data[].id/display_name`. Results sorted by slug. `ErrUnsupportedAdapter` for providers without catalog support.
* **`models.json` registry:** default when file missing is `{autoRouter:{enabled:true,slots:{}},models:[]}`. Strict decode (`DisallowUnknownFields`, trailing data rejected); atomic 0600 writes; validation errors are `ErrInvalidInput`, malformed JSON/unknown fields `ErrCorrupt`. Profile validation: `id` non-empty with `/` and no whitespace, `label`, known `providerAdapter` (`vault.KnownProviders()`), optional UUID `vaultKeyId`, `modelSlug`, contexts 0–10M with effective ≤ hardware, maxOutput ≤ effective when both >0, temp/topP/topK ranges, ≤8 stop seqs, `customHeaders` **must be empty** (secrets belong in the vault key), thinking mode ∈ {`""`,`off`,`effort_level`,`token_budget`}, efforts allowed with default included in supported, token_budget needs budget >0, pricing finite ≥0. Unique model IDs.
* **Auto router config (`autoRouter`):** slots limited to `fast`, `coding`, `reasoning`, `localPrivate`; non-empty slot values must reference an existing model ID; `fallbackOrder` lists unique slot names. Deleting a model referenced by a slot returns `ErrModelInUse`.
* **Catalog sync:** `ModelRegistry.SyncCatalog(ctx, listers, providerAdapter, vaultKeyID)` creates profiles with ID `<providerAdapter>/<slug>` and only **adds unseen IDs** — existing profiles (including user edits) are never overwritten, so overrides survive re-sync. No file is written when nothing was added. `shortcut:` concurrent `models.json` edits are last-writer-wins across processes.
* **Cost ledger:** `cost_ledger.sqlite` (schema version 1) table `ledger_entries` with token counts, `cost_usd`, `cost_source` (`estimated|reported`), optional `reported_cost_usd`, `created_at`, indexes on `created_at` and `(conversation_id, created_at)`. `ComputeCostUSD` = `(input*inputPrice + output*outputPrice + cacheRead*cacheReadPrice + cacheWrite*cacheWritePrice) / 1e6`; reasoning is not added separately. **Provider-reported cost is untrusted metadata** (security-review fix `e09b221`): it is stored in `reported_cost_usd` as a diagnostic, and is used as the authoritative `cost_usd` (`cost_source=reported`) **only when the local estimate is 0** (no pricing configured). Otherwise the locally computed estimate drives cost summaries and spend caps. Token counts are capped at `maxTokensPerEntry` (1e9), prices and per-entry cost/reported cost at `maxCostUSDPerEntry` ($1,000,000), and NaN/Inf/overflow are rejected. Conversation aggregate update (`input_tokens += input`, `output_tokens += output`, `cached_tokens += cacheRead + cacheWrite`, `total_usd += cost`) happens after the ledger insert; a failure there leaves the ledger row in place (`shortcut:` separate DB files; reconcile if needed). Empty `conversationID` is allowed (global usage, no conversation aggregate); non-empty must exist (`ErrNotFound`). `ListLedgerEntries(conversationID)` orders `created_at ASC, id ASC`; empty filter = all.

**Tests:**
* `packages/vault/chat_test.go` — OpenAI body/headers/usage/reported cost; Anthropic system/thinking/usage; key-disabled, unsupported adapter, request validation, 401 error JSON mapping, 500 body redaction, malformed/empty responses, redirect refusal, hot rotation.
* `packages/vault/catalog_test.go` — OpenRouter-shaped catalog mapping/prices/capabilities, Anthropic catalog, disabled/unsupported/401 errors.
* `packages/daemon/models_test.go` — default config, upsert/get/reopen/edit persistence, auto router validation and delete-in-use guard, profile validation table, corrupt/strict JSON cases, catalog sync override preservation/idempotency/errors.
* `packages/daemon/ledger_test.go` — cost math, estimated vs reported costs, conversation summary aggregation, filters, reopen persistence, validation.

**Deferred / follow-ups / shortcuts (current state):**
* Landed in later slices: `gg models`, `gg cost` (`f5e7bea`); tool/function calls (`ff14703`); Auto slot selection + attribution + local GPU governor (`33bac89`).
* Still open: UI; `gg vault` catalog; provider adapters for `google-genai`, `azure-foundry`, `vertex-ai`, `aws-bedrock`, `litert-lm`; streaming responses, multimodal content; Orchestrator (PRD-MOD-005).
* Still open: OpenAI-family thinking-budget wire mapping, Anthropic effort→budget mapping; spend caps (PRD-OSS-005). Compaction settings landed in `d13b966` (PRD-MOD-003).
* Real-network provider tests (all fake/httptest) and non-OpenRouter/Anthropic catalog shapes.
* `shortcut:` `models.json` cross-process last-writer-wins lock; ledger cross-DB summary update; `RecordUsage` doesn't bump conversation `update_time`.
* TypeScript bindings for schemas/proto.

### PRD-SEC-001 — Deterministic `Deny > Ask > Allow` Permission Engine (2026-12-22, commit `2ebf10d`)

**Shipped:**
* `packages/daemon/permissions.go` — rule loading/parsing, scope precedence, file/URL/command/mcp evaluators, wildcard matchers.
* `packages/daemon/shell.go` — conservative shell command analyzer (segments, substitutions, wrappers, env-hijack/redirection flags).
* `packages/proto/schemas/permissions.schema.json` — rule file contract.
* `packages/daemon/permissions_test.go` — precedence/scopes, config errors, command hardening, file paths/symlinks, URL/localhost isolation, MCP, glob matchers.

**Design decisions & invariants (do not break without updating this file):**
* **Actions:** exactly `read_file`, `write_file`, `read_url`, `execute_url`, `download_url`, `command`, `mcp`. Rule syntax `action(target)` (opening `(` first, final `)`; target trimmed, non-empty, no control chars). Action names case-insensitive; targets are glob patterns with `*` any sequence, `?` one rune, `\` escapes.
* **Scope files:** each file is JSON with `permissions.{deny,ask,allow}` arrays of rule strings; other top-level fields are ignored so the same file can hold other settings. Missing files are skipped; malformed JSON/rules return an error from `Evaluate` (callers **must fail closed** as Deny). Rules are reloaded on every `Evaluate` call (edits apply hot). Default paths:
  * **admin** (ceiling): `/etc/gandhi-gravity/admin_settings.json` or `%ProgramData%\GandhiGravity\admin_settings.json`
  * **shared**: `<workspace>/.agents/shared-settings.json`
  * **project**: `<workspace>/.agents/settings.json`
  * **global**: `~/.gandhi-gravity/config/settings.json`
  Load order admin → shared → project → global; `PermissionEngineOptions` overrides any path (tests/UI use it).
* **Precedence:** strict **Deny > Ask > Allow** across every matching rule in every scope (admin deny/ask can never be overridden by lower allows). No matching rule defaults to **Ask** (`no matching rule`). Effects are resolved by ranking, not first-match, so rule list order does not change the outcome. `Decision` carries `Effect`, `Action`, `Target`, matched `Rule`+`Scope` (or empty for default/hardening), and `Reason`.
* **Command evaluator:** analyzer splits top-level `;`, `&&`, `||`, `|`, `&`, newline respecting single quotes, double-quote escapes, and escapes; extracts `$(...)` (including inside double quotes) and backticks; every nested script is recursively analyzed (max depth 8) and **each segment** must independently be allowed. Shell wrappers are unpacked: `bash/sh/zsh/dash/ksh` with any combined short flag containing `c` (`-c`, `-lc`, …), `pwsh/powershell` `-c`/`-command`, `cmd/cmd.exe` `/c`/`/k`, and `eval` args; encoded PowerShell flags (`-enc*`, `-e`, `-ec`) mark the command **opaque** → Ask. Rule match is applied per segment against rules normalized for whitespace; the full raw command can only trip deny/ask rules (it can never single-handedly grant allow for a compound command). Hardening flags escalate to Ask unless a deny rule matched: sensitive env assignments (`LD_PRELOAD`, `LD_*`, `DYLD_*`, `PATH`, `BASH_ENV`, `ENV`, `IFS`, `CDPATH`, `SHELLOPTS`) or `$IFS`/`${IFS}`; unquoted redirections `<`, `>`, `>>`, heredoc, process substitution (fd dups `>&`/`<&` are not flagged); opaque wrappers. Unterminated quotes/substitutions/backticks return an error.
* **File evaluator:** targets resolve relative to the canonical workspace, `filepath.Clean`, and symlinks are resolved best-effort (deepest existing ancestor) **before** matching so symlink escapes do not match workspace allow patterns. Rule patterns are canonicalized the same way (relative joined to workspace); matching is slash-separated path globs where `*`/`?` stay within one segment and `**` spans zero or more segments; rule target `*` matches any path. Windows matching is case-folded.
* **URL evaluator:** targets must be `http`/`https` URLs with host, no userinfo, no fragment, no control/whitespace, valid port; effective default ports (80/443) are compared explicitly. Full URL rules pin scheme+host+port (+path/query pattern); shorthand rules without `://` (e.g. `localhost:3000/*`) match http or https with that exact port and host pattern. A rule **omitting the port** only matches default ports (80/443) — it never grants arbitrary localhost/custom ports. `localhost:3000/*` matches `localhost:3000` only, not `127.0.0.1`, `localhost:3001`, or `localhost.evil.com`; host patterns may use wildcards (`*.cdn.example.com`). Query is matched only when the rule includes `?query`; otherwise path alone is compared.
* **MCP evaluator:** simple wildcard match on the target string (e.g. `github:issues:*`).

**Security-review hardening (2026-12-23, commit `8a6ebd8`, after the permission/tool security review):**
* Command rules match both raw and shell-decoded token text (quotes/escapes removed). Unresolved `$VAR`/`${...}` expansions, escaped-backtick nesting, encoded/abbreviated PowerShell flags, script-file or interactive shell invocations, and `wsl` wrappers force Ask (`Opaque`) so allow rules cannot auto-approve uninspectable commands. `>&word`/`<&word` count as file redirections unless the word is a pure numeric/`-` fd duplication; backslash before `<`/`>` is flagged conservatively; cmd attached `/c...` bodies are recursively analyzed and PowerShell `-Comm`/`-Command` prefixes are recognized.
* URL targets/rules reject `.`/`..` path segments and encoded `/`/`\`/NUL; hosts canonicalize trailing dots and legacy IPv4 shorthand (`127.1`, `2130706433`) for IP rules.
* File matching lowercases on macOS too; on Windows each component trims trailing dots/spaces and rejects `:` (ADS) and reserved device names (`CON`, `NUL`, `COM1`, …).

**Tests:** `packages/daemon/permissions_test.go` covers no-rule defaults, admin/shared/project/global precedence and hot reload, ignored extra settings fields, 8 malformed-config cases, compound/pipeline/subshell/backtick/wrapper/encoded/env/redirection handling (including nested backticks, `>&word`, quoted/escaped args, PowerShell/cmd prefixes, script-file/wsl wrappers, `$VAR` expansion), symlink/workspace-relative/double-star file paths, Windows path aliases, localhost port isolation + URL traversal/canonicalization, MCP, and wildcard/path glob unit cases.

**Deferred / follow-ups / shortcuts (current state):**
* Landed in later slices: tool-loop integration (`05edf38`, `ff14703`), Workspace Trust / Restricted Mode (`deb26a3`).
* Still open: approval UI/remote synchronization; `/permissions` manage command. (Resolved in A3 below: global permission rules now read from `~/.gandhi-gravity/cli/settings.json` per FSD §5.2.)
* Admin policy fields beyond permissions (allowed provider base URLs, sandbox requirement, MCP allowlists, relay URL — PRD-GOV-001) belong to later slices.
* Shell analyzer is conservative, not a full POSIX AST: scripts invoked by file (`bash script.sh`), aliases/functions, and code builtins (`python -c`, `node -e`, …) are not inspected; they still require an explicit matching command rule (default Ask). Encoded/opaque PowerShell is forced to Ask. Windows configurable execution shell selection is a later slice.
* `Evaluate` returns config errors; any caller must treat an error as Deny.

### FSD §7.1 — Built-in Tool Loop (2026-12-22, commit `05edf38`)

**Shipped:**
* `packages/daemon/shell_resolve.go` (+ test) — configurable shell resolution (`ShellSpec`, `ResolveShell`).
* `packages/daemon/tools.go` — `ToolExecutor`, `ToolCall`/`ToolResult`, approval hook, `RunToolCalls` transcript recording, `BuiltinToolDefinitions` schemas.
* `packages/daemon/tools_file.go` — `read_file`, `write_file`, `edit_file` (atomic writes).
* `packages/daemon/tools_command.go` — `run_command` with workspace-confined cwd, timeout, bounded output capture.
* `packages/daemon/tools_test.go` — pagination, approvals, deny/config fail-closed, atomic edits, command execution, cwd/shell errors, transcript recording, definitions.

**Design decisions & invariants (do not break without updating this file):**
* **Shell resolver:** `shell` setting accepts `auto` (default), `pwsh`, `powershell`, `bash`, `zsh`, `sh`, `cmd`, `wsl`, or an explicit path. `auto` picks `pwsh → powershell → cmd` on Windows and `bash → zsh → sh` elsewhere. Spec args: PowerShell/pwsh `-NoProfile -NonInteractive -Command`; cmd `/d /s /c`; wsl `-- sh -c`; bash/zsh/sh/custom `-c`; custom paths map by basename (`pwsh`/`powershell`/`cmd`) else `-c`. Resolution happens per `run_command` call; never hardcodes Windows PowerShell 5.1.
* **Executor gating:** `NewToolExecutor` requires a canonical workspace and a `PermissionEngine`. Every tool validates args first, then calls `Permissions.Evaluate`; `Allow` proceeds; `Deny` returns a `Denied` error result; `Ask` calls `Approver(ctx, request, decision)` — missing approver, rejection, error, or any evaluate error fails closed (`Denied`). Tool results never include secrets.
* **Arguments & IO:** strict JSON decoding (unknown fields/trailing data rejected); paths resolve relative to workspace and follow symlinks best-effort (`workspacePath`), matching the permission engine. Tool failures are `ToolResult{IsError:true}` rather than Go errors.
* **`read_file`:** args `path`, `offset` (0-based lines skipped), `limit` (default and max 800); output JSON `{path, offset, content, hasMore, nextOffset?}`; byte ceiling 45 KiB per page; regular files only; scanner line cap 1 MiB (`shortcut:` reject longer lines); offset past EOF returns empty content.
* **`write_file`:** args `path`, `content` (required, empty allowed; ≤16 MiB); atomic temp+fsync+rename, creates parent dirs, preserves existing mode else `0644`; gated as `write_file`.
* **`edit_file`:** args `path`, `edits` (1–1000 `{oldText,newText}`); each `oldText` must match **exactly once** at the time it is applied; edits applied sequentially in memory and written atomically only if all succeed; preserves mode; gated as `write_file`; file/result ≤16 MiB.
* **`run_command`:** args `command`, optional `cwd` (canonical path must resolve inside workspace; default workspace), optional `timeoutMs` (default 120 s, allowed 100 ms–10 min); permission action `command` on the raw command string; runs resolved shell with `exec.CommandContext`; stdout/stderr captured separately with 256 KiB caps + truncation flags; output JSON `{command, cwd, shell, exitCode, stdout, stderr, stdoutTruncated?, stderrTruncated?, timedOut?, durationMs}`; `IsError` when exit ≠ 0 or timed out. `shortcut:` timeout kills only the direct shell process (no process-group/job-object cleanup); async/background task APIs (`WaitMsBeforeAsync`, `NotificationTimeoutSeconds`, `IsDaemon`) are not implemented.
* **Transcript loop helper:** `RunToolCalls` executes calls sequentially and appends `role: "tool"` transcript entries with text `tool result: <ToolResult JSON>` via `Store.AppendTranscript`; append errors are returned via `errors.Join` while results are still returned. No LLM tool-calling loop yet at this slice — `BuiltinToolDefinitions()` exposes the four tool JSON schemas; tool calling and `Agent.RunTurn` land in the FSD §7.1 tool-calling + `gg -p` slice below (`ff14703`).

**Deferred / follow-ups / shortcuts (current state):**
* Landed in later slices: model-facing tool calling + multi-turn `Agent.RunTurn` loop (`ff14703`); OS sandbox + Workspace Trust/Restricted Mode (`deb26a3`).
* Still open: approval UI/remote sync, interactive approval prompts; other FSD §7.1 tools: `manage_task`, `schedule`, `ask_question`, `update_focus`, `update_steps`, `search_web`, `search_marketplace`, `list_plugin_accounts`, LSP queries, `ArtifactMetadata` in `brain/<id>/`, `run_command` async/background fields; background command persistence, shell resolver caching, process-group/job-object cleanup.
* `read_file` 1 MiB single-line cap; `run_command` child-process cleanup; TOCTOU between permission canonicalization and file open/write (sandbox slice should close).

### PRD-CAP-005 — Shadow-Tree 5-Mode Checkpoints & Partial Compaction (2026-12-23, commit `cea9741`)

**Shipped:**
* `packages/daemon/checkpoints.go` — `CheckpointEngine` (`CreateCheckpoint`, `GetCheckpoint`, `ListCheckpoints`, `PreviewCheckpointDiff`, `Rewind` with 5 modes, `Prune`), private git shadow operations, retention.
* `packages/daemon/summarizer.go` — `ModelSummarizer` implementing `TurnSummarizer` from a `models.json` profile + vault key.
* `packages/daemon/store.go` — schema v2 adds `checkpoints` table on `conversations.sqlite` (migrates old v1 DBs via `CREATE IF NOT EXISTS`).
* `packages/daemon/transcript.go` — `SummaryRange` field + `Role: "summary"`, `ReplaceTranscript` (atomic rewrite + validation), `TruncateTranscript`.
* Tests: `checkpoints_test.go` (isolation, lifecycle, preview/restore, all 5 modes, retention/GC, errors), `summarizer_test.go`.

**Design decisions & invariants (do not break without updating this file):**
* **Private shadow store:** `<data>/checkpoints/<project-key>/shadow.index` (exact spec path) + `shadow.git` (bare private repo) live under the store's data dir. Project key is `ProjectID` option (safe path component) or derived `workspace-<sha256(workspace)[:16]>`. All git subprocesses use explicit `--git-dir`/`--work-tree`, a sanitized environment (drops inherited `GIT_*`, disables system/global config, `GIT_TERMINAL_PROMPT=0`), and never touch the user's `.git/index`, `HEAD`, refs, stash, or reflog (tested against a real git repo).
* **Snapshot:** clears the private index (`read-tree --empty`), enumerates current non-ignored files (`ls-files --others --exclude-standard -z`), excludes `.git`, `.git/**`, and any regular file `> 50 MiB` via a NUL pathspec file, stages everything (`git add -A --pathspec-from-file … --pathspec-file-nul`), `write-tree`, then `commit-tree` + `refs/checkpoints/<id>` so objects stay reachable. Checkpoint row records `tree_sha`, `turn_index`, `message_index`, `workspace_path`, `project_id`, `conversation_id`, `created_at`. `MessageIndex` defaults to the current transcript length when a conversation is given.
* **Retention:** defaults `MaxCount=100`, `RetentionDays=30` per project; enforced after each `CreateCheckpoint` and by `Prune(ctx)`. Excess/aged rows are deleted, their shadow refs removed, and `git gc --prune=now --quiet` runs on the shadow repo.
* **Preview:** builds a transient current-state tree with a temp private index and returns `diff-tree -p --no-renames` from current → checkpoint tree; no workspace or transcript mutation. Identical state returns `""`.
* **Code restore:** snapshots current state, deletes paths present in the current tree but absent from the target tree (ignored files and excluded large files are left untouched), checks out the target tree through a temporary private index (`read-tree` + `checkout-index -a -f`), and reports changed path count. Any failure attempts a rollback to the pre-restore tree; `code_and_chat` rolls the workspace back if transcript truncation fails.
* **Rewind modes (`RewindMode`):** `code_and_chat`, `code_only`, `chat_only`, `summarize_tail`, `summarize_prefix`. Conversation modes require a checkpoint with a conversation and validate transcript readability **before** mutating code. `chat_only` truncates transcript to `MessageIndex` (no-op when already shorter). Summary modes:
  * `summarize_tail`: `entries[:m]` verbatim, `entries[m:]` compressed into one `role:"summary"` entry at index `m` with `SummaryRange{m, len-1}`.
  * `summarize_prefix`: `entries[:m]` compressed into one `role:"summary"` entry at index 0 with `SummaryRange{0, m-1}`; `entries[m:]` kept verbatim and reindexed 1..N.
  * Empty/out-of-range ranges return `ErrInvalidInput`; nil summarizer returns `ErrNoSummarizer`; summary text must be non-empty valid UTF-8 ≤ 16 MiB; transcript is replaced atomically and untouched on any failure.
* **`ModelSummarizer`:** loads profile by `ModelID` from `ModelRegistry`, requires `VaultKeyID`, sends the transcript (`[index] role: text`) with a fixed summary system prompt via `vault.Chat` using profile `modelSlug`, max output (profile or override, default 1024), temperature/topP/stops, effort mode default effort, and Anthropic-compatible token budget (`budget < maxOutputTokens`).
* **Transcript writes:** `ReplaceTranscript` validates sequential indices `0..len-1`, allowed roles (`user|assistant|system|tool|summary`), text bounds, summary ranges, then atomically swaps the JSONL file (0600) and bumps conversation `update_time`.
* **Security-review hardening (2026-12-23, commit `d54d5a2`):** workspace snapshots use a custom `Lstat`/reparse-aware walk (`path_reparse_windows.go` detects Windows reparse points/junctions, non-Windows checks symlinks) that skips all symlinks/reparse points and `.git` entries; `.gitignore` is applied via `git check-ignore --no-index --stdin -z` on that vetted list, and git stages only explicit literal paths (never recursive `.` traversal). Restore validates target tree modes (`100644`/`100755` only) and every existing path component with `Lstat` against symlinks/reparse points **before** deleting or checking out anything, failing closed (with rollback) if a link/junction would be traversed. Tests cover junction/symlink snapshot exclusion, preview leakage, and fail-closed restore.

**Deferred / follow-ups / shortcuts (current state):**
* Landed in later slice `ff14703`: auto-snapshot wiring into `Agent.RunTurn` (pre-turn and before first mutating tool).
* Symlink/junction/reparse entries inside a workspace are excluded from snapshots entirely (not backed up or restored) for safety.
* Landed in A4 below: `DeleteConversation` removes checkpoint rows and best-effort deletes their shadow refs + GCs the project repo. Still open: `CheckpointEngine` has no cross-project GC sweep yet; summarize modes (4)/(5) not exposed via CLI/slash yet.
* Large files `> 50 MiB` are absent from shadow trees and therefore untouched by restore (by design, recorded here).
* `ModelSummarizer` usage is not recorded in the cost ledger; `state.summary` is not updated from compaction output.
* No `/rewind` UI/CLI picker yet (`gg checkpoints list/diff/restore/gc` landed in `f5e7bea`; slash/UI still absent), no preview size cap, no shadow checkpoint creation for forks/worktrees yet.

### FSD §7.1 tool-calling + headless `gg -p` (PRD-CAP-020 / FSD §3.1–3.2) (2026-12-23, commit `ff14703`)

**Shipped:**
* `packages/vault/chat.go`, `chat_openai.go`, `chat_anthropic.go` — tool-calling request/response mapping:
  * `ChatMessage` gains `ToolCalls` (assistant) and `ToolCallID` (role `tool`); new `ToolDefinition` / `ToolCall` types; `ChatRequest.Tools`; `ChatResponse.ToolCalls` + `Provider`.
  * OpenAI Chat Completions: `tools[]` (`function.parameters` raw schema), assistant `tool_calls[]` with `type:"function"` and stringified arguments, `role:"tool"` with `tool_call_id`; response `message.tool_calls[]` parsed (stringified JSON or inline object) into validated JSON-object arguments.
  * Anthropic Messages: `tools[]` with `input_schema`, assistant `tool_use` blocks, consecutive `role:"tool"` messages merged into one `user` message of `tool_result` blocks; response `tool_use` blocks parsed into `ToolCalls`.
* `packages/daemon/agent.go` — `Agent.RunTurn` single-turn loop: model resolution (explicit profile or `Auto`), provider call via `ChatClient`, tool-call execution through `ToolExecutor` (permissions + approval, fail-closed), transcript/ledger/checkpoint recording.
* `packages/cli/internal/agentcmd/agent.go` + `packages/cli/cmd/gg/main.go` — headless `gg -p` (flags below).
* Tests: `packages/vault/chat_test.go` (OpenAI/Anthropic tool-call round trips, invalid provider tool args/names, message/tool validation), `packages/daemon/agent_test.go` (plain turn, tool round trip, denied tool, tools unavailable/disabled, max iterations, auto/offline, checkpoints/history), `packages/cli/internal/agentcmd/agent_test.go` (end-to-end CLI against fake provider: tool flow, approval deny/skip, JSON output, timeout, offline, arg errors, secret leak scan).

**Design decisions & invariants (do not break without updating this file):**
* **Tool data validation (vault boundary):** tool names `[A-Za-z0-9_.-]{1,128}`; tool call IDs non-empty ≤200 chars, no whitespace/control; arguments and tool parameter schemas must be JSON **objects** ≤1 MiB and are stored compacted; ≤64 tools, unique names; ≤64 tool calls per assistant message with unique IDs. `role:tool` messages require `toolCallId` + non-empty content; assistant messages may have empty content only when carrying tool calls. Provider responses with invalid tool name/id/arguments fail with `ErrInvalidProviderResponse`. Provider tool call IDs missing in a response are synthesized (`call_<n>`).
* **Model resolution:** explicit `<provider>/<slug>` profile ID, or `auto` (conversation default when created). `orchestrator` returns `ErrUnsupportedModelRef`. Auto router must be enabled and pick the first configured slot in `fallbackOrder`, then `fast`, `coding`, `reasoning`, `localPrivate`; no configured slot → `ErrInvalidInput`. Profiles must have a `vaultKeyId`. Auto turns emit `Attribution = "Auto -> <profile id>"` and store conversation `model` as `"auto"`; explicit turns store the profile ID as conversation `model`.
* **Offline mode:** requires the profile's `providerAdapter` and (when `Chat` exposes `GetKey`, i.e. `*vault.Vault`) the vault key's actual provider to be in `{ollama, lmstudio, vllm, litert-lm}`; a non-empty key `baseUrl` must be a loopback URL (`localhost` or loopback IP, http/https). Otherwise returns `ErrOfflineBlocked` before any conversation creation or network call.
* **Request mapping from profile:** `modelSlug`, max output tokens (profile, default 4096), temperature/topP/stop sequences, thinking `effort_level` → `ReasoningEffort`, `token_budget` budget only if `< maxOutputTokens`. Built-in tool schemas (`BuiltinToolDefinitions`) are advertised only when a `ToolExecutor` is configured **and** `profile.capabilities.tools` is true. A provider returning tool calls when tools were not advertised returns `ErrToolsUnavailable` without executing them.
* **Loop limits:** default 8 iterations, cap 32 (`0` = default; `<1` or `>32` is `ErrInvalidInput`). Exceeding returns `ErrMaxToolIterations` with partial result. Each model call records one ledger entry (`provider` = response provider fallback profile adapter, `model` = profile ID, profile pricing/reported cost) and sums `Usage`/`CostUSD` into the result; conversation cost summary is updated by the ledger.
* **Transcript & history:** user prompt appended before the loop; interim assistant text appended only if non-empty; each tool call result appended as `role:"tool"` by `RunToolCalls`; final non-empty assistant text required (`ErrEmptyModelResponse` otherwise). Next turns replay transcript as `user`/`assistant` → same roles, `system`/`summary` → `system`; persisted `tool` entries are skipped (`shortcut:` structured tool calls are not yet persisted in the transcript). `AgentOptions.SystemPrompt` is prepended to each request but not stored in the transcript.
* **Checkpoints:** before appending the user prompt, create a checkpoint with `MessageIndex = len(history)` and `TurnIndex = count(user entries)`; before the first mutating tool (`write_file`, `edit_file`, `run_command`) in a turn, create another with `MessageIndex` = transcript length at that point. Checkpoint errors abort the turn. All created IDs are returned in `TurnResult.Checkpoints`.
* **`gg -p` flags:** `-p` / `--print` / `--prompt <text>` (required, non-blank); `--model <id>`; `--conversation <id>`; `--output-format text|json` (`stream-json` rejected as not implemented); `--input-format text` only; `--print-timeout <duration>` (0 = none); `--offline` (also `GG_OFFLINE=1|true|yes`); `--shell <shell>`; `--disable-slash-commands` (accepted; slash runtime not implemented so `/` prompts always pass literally — `shortcut:`); `--dangerously-skip-permissions` (approver returns true for `Ask` only; `Deny` and evaluation errors still block). Without that flag headless has no approver, so `Ask` fails closed.
* **`gg -p` setup:** opens the unified store (`~/.gandhi-gravity/data`), `models.json` registry, encrypted vault (`Unlock(nil)`: passphrase file or OS keyring), permission engine rooted at cwd, tool executor, and checkpoint engine for cwd (requires `git` on PATH). Text mode prints only the answer text to stdout and an attribution/model + token + cost receipt to stderr; JSON mode prints `TurnResult` JSON to stdout with no stderr receipt. Invalid flags/usage exit 2; runtime failures exit 1.
* **Title:** new conversations get an unlocked title from the first line of the prompt (control chars stripped, ≤80 runes, `"Untitled"` if blank).

**Deferred / follow-ups / shortcuts (current state):**
* `shortcut:` slash commands are not implemented; leading `/` prompts are always passed literally (flag is accepted for forward compatibility).
* `shortcut:` persisted tool-result transcript entries lack structured call IDs and are not replayed into later turns' model history.
* Landed in later slices: `-c` resume and `gg models`/`gg cost`/`gg conversations`/`gg checkpoints` (`f5e7bea`); context-ceiling enforcement + auto/ask/off compaction (`d13b966`); multi-slot Auto routing (`33bac89`).
* Still open: `stream-json` / `--input-format stream-json|json`, `--json-schema`, `--offline` with local `openai-compatible` base URLs, interactive approval prompts, `Orchestrator`, spend caps (PRD-OSS-005); streaming responses; sequential tool calls; no tool result size trimming beyond tool limits.
* `historyMessages` may grow unbounded across turns; transcript tool results can include workspace data by design (local 0600 files).
* Checkpoint failure on an existing conversation aborts the turn; on a new conversation an empty conversation row/dir may remain if checkpoint creation fails after creation.

### PRD-SEC-002 — Workspace Trust (Restricted Mode) & OS Kernel Sandboxing (2026-12-23, commit `deb26a3`)

**Shipped:**
* `packages/daemon/trust.go` + `trust_test.go` — `WorkspaceTrust` over `~/.gandhi-gravity/cli/settings.json` (`trustedWorkspaces`): `IsTrusted`, `Trust`, `Revoke`, `List`.
* `packages/daemon/permissions.go` (`PermissionEngineOptions.Trust`, `Restricted()`) — Restricted Mode skips workspace `.agents` project/shared rule files when untrusted; trust errors fail closed.
* `packages/daemon/sandbox.go`, `sandbox_profile.go`, `sandbox_darwin.go`, `sandbox_linux.go`, `sandbox_windows.go`, `sandbox_unsupported.go` (+ `sandbox_profile_test.go`, `sandbox_test.go`) — OS sandbox backends and profile builders.
* `packages/daemon/tools.go`, `tools_command.go` — `ToolExecutorOptions.Sandbox`; `run_command` routes through the sandbox and reports `sandbox` in its JSON output; no unsandboxed fallback.
* `packages/cli/internal/trustcmd/` — `gg trust <status [path] | add [path] | remove [path] | list>`; wired in `packages/cli/cmd/gg/main.go`.
* `packages/cli/internal/agentcmd/` — `gg -p --sandbox`, wires `WorkspaceTrust` into the permission engine, prints a Restricted Mode notice to stderr in text mode, adds `restrictedMode` to JSON output and `sandbox` when `--sandbox` is on.

**Design decisions & invariants (do not break without updating this file):**
* **Trust file:** `trustedWorkspaces` string array in `~/.gandhi-gravity/cli/settings.json` (overridable via `WorkspaceTrustOptions.SettingsPath`), exact canonical workspace paths only (absolute, symlinks resolved best-effort, case-insensitive compare on Windows; no parent-directory inheritance). `Trust` requires an existing directory. Writes are atomic 0600 and preserve unrelated settings keys. Missing file/absent/null field = empty list. Malformed JSON, non-string/relative/empty entries return `ErrCorrupt`; `PermissionEngine.Evaluate`/`Restricted()` return that error so callers fail closed (CLI exits 1).
* **Restricted Mode enforcement:** when `PermissionEngineOptions.Trust` is set and the workspace is untrusted, the workspace `shared` and `project` (`.agents/shared-settings.json`, `.agents/settings.json`) rule sources are skipped entirely (even malformed ones are ignored). `admin_settings.json` (ceiling) and global `~/.gandhi-gravity/config/settings.json` rules still load. Dynamic: changes to the trust file apply on the next `Evaluate` because trust is rechecked per call. `Trust == nil` preserves trusted behavior for library tests/callers; production surfaces must set it.
* **Sandbox availability fails closed:** `NewSandbox` returns `ErrSandboxUnavailable` when `sandbox-exec` (macOS) or `bwrap` (Linux) is missing, on Windows builds below 26100 (Windows 11 24H2), or on unsupported OSes. `run_command` reports a tool error and never runs unsandboxed. `Sandbox.Run` after `Close` returns `ErrSandboxUnavailable`; `Close` is idempotent and removes the owned temp dir.
* **Masked sensitive paths** (`sensitivePaths`, recomputed per Unix command / per Windows command): `~/.ssh` (dir), `~/.git-credentials`, `~/.env`, `~/.env.local|production|development|test`, `~/.gandhi-gravity/vault.enc`, plus every regular workspace file named `.env`, `.env.*`, or `.git-credentials`. Workspace traversal skips `.git` directories and never follows symlinks/reparse points; walk errors fail the command. Host files are untouched by masking except Windows ACL changes noted below.
* **macOS Seatbelt:** `sandbox-exec -p <profile> <shell> <args...>`; profile denies by default, allows process/signal/sysctl/mach-lookup/network/file-read; allows `file-write*` only for workspace, sandbox temp dir, `/tmp`, `/private/tmp`; denies `file-read*`+`file-write*` for each masked `literal` (file) or `subpath` (dir). SBPL strings escape `\` and `"` and strip control chars.
* **Linux bubblewrap:** `bwrap --die-with-parent --ro-bind / / --dev /dev --proc /proc --tmpfs /tmp --bind <tempDir> <tempDir> --bind <workspace> <workspace> --chdir <cwd>`, then per masked dir `--tmpfs <path>` and per masked file `--ro-bind /dev/null <path>`, then `-- <shell> <shell args...>`. Masks come after binds so they override. Temp dir is a dedicated `gg-sandbox-*` directory with `TEMP/TMP/TMPDIR` overridden to it; `/tmp` is an isolated tmpfs.
* **Windows AppContainer (build ≥ 26100):** stable per-workspace container profile `gandhi-gravity.sandbox.<sha256(lowercase canonical workspace)[:16]>`, created via `CreateAppContainerProfile` with the **internetClient** capability SID `S-1-15-3-1` registered on the profile (note `S-1-15-2-1` is ALL APPLICATION PACKAGES, not a capability; passing capability SIDs in `SECURITY_CAPABILITIES` at `CreateProcess` failed with ERROR_INVALID_PARAMETER on 24H2, while profile-registered capabilities work). Process launched with `CreateProcessW` + `STARTUPINFOEX` + `PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES` (struct field order AppContainerSid, Capabilities, CapabilityCount, Reserved; size 24) + `PROC_THREAD_ATTRIBUTE_HANDLE_LIST` for stdin/out/err pipes, sorted Unicode environment block (TEMP/TMP/TMPDIR pointed at the sandbox temp dir, though Windows redirects `%TEMP%` to the container's own profile `AC\Temp`), `CREATE_UNICODE_ENVIRONMENT | EXTENDED_STARTUPINFO_PRESENT | CREATE_NO_WINDOW`. Exit code/timeout/cancel normalized; timeout kills only the direct shell process.
* **Windows ACL handling:** `icacls` is invoked from the **System32 absolute path** (no PATH binary planting). Workspace gets `*<containerSID>:(OI)(CI)F /T`. Masked paths **inside the workspace** get `/inheritance:d` and removal of the container SID and `*S-1-15-2-1` (ALL APPLICATION PACKAGES). **Explicit deny ACEs for the AppContainer package SID are not honored by AppContainer access checks** (verified empirically), so deny ACEs were replaced by this protected-DACL + allow-removal approach. Masked paths outside the workspace are unreachable by the container and are not modified. Re-masking runs before every command so `.env` files created later are masked. Masked files were verified unreadable/unwritable/undeletable by sandboxed commands.
* **Tool loop wiring:** `ToolExecutorOptions.Sandbox`; `run_command` passes the resolved shell, raw command, canonical cwd, captured buffers, and `os.Environ()` as the sandbox run request; sandbox failure returns `run_command: failed to start sandbox: ...` (fail closed). Output JSON gains `"sandbox": "seatbelt|bubblewrap|appcontainer"` when sandboxed. `read_file`/`write_file`/`edit_file` stay daemon-side (already permission-gated); the OS sandbox applies to shell commands.
* **`gg trust` CLI:** `status [path]` prints `trusted: <path>` or `restricted: <path>` + Restricted Mode notice; `add [path]` trusts (must exist as dir); `remove [path]` revokes; `list` prints stored entries or "No trusted workspaces."; exit 0 ok / 1 runtime or corrupt trust / 2 usage. Path argument resolves relative to cwd. Added beyond the FSD 19-subcommand list as the CLI trust surface.
* **`gg -p` Restricted Mode UX:** text mode writes the Restricted Mode notice to stderr; JSON output includes `"restrictedMode": true` only when restricted (and `"sandbox": "<kind>"` only with `--sandbox`). Headless `Ask` decisions still fail closed (no approver) unless `--dangerously-skip-permissions` is passed; Deny rules are unaffected.

**Tests:**
* `packages/daemon/trust_test.go` — lifecycle/idempotency/revoke/list, missing/non-dir rejection, preservation of unrelated settings, corrupt JSON/field/entry cases fail closed, Restricted Mode ignores project/shared rules (and malformed ones) while admin/global apply, trust/revoke hot toggle, corrupt trust fails closed, default path.
* `packages/daemon/sandbox_profile_test.go` — sensitive path discovery/exclusions/order, Seatbelt profile contents & escaping, bwrap arg order/masking, env temp override, walk errors.
* `packages/daemon/sandbox_test.go` — live sandbox (Windows AppContainer executed here; Unix backends skip if unavailable): workspace read/write, `.env`/`.ssh`/`vault.enc` masking, late `.env` masking, masked overwrite/delete denial and host bytes unchanged, outside-write denial, temp write, exit-code propagation, timeout, `ToolExecutor` integration + sandbox field, unsupported host, temp-dir cleanup.
* `packages/cli/internal/trustcmd/trust_test.go` — CLI flow, relative paths, list/help/errors, corrupt status.
* `packages/cli/internal/agentcmd/agent_test.go` — Additions: Restricted Mode ignores repo allow rule (denied headless), restricted JSON flag/no stderr notice, trust add enables rule, `--sandbox` JSON output.

**Deferred / follow-ups / shortcuts (current state):**
* macOS Seatbelt and Linux bubblewrap code is compile-checked (`GOOS=darwin`, `GOOS=linux`) and their profile/arg builders are unit-tested, but live execution was only possible on Windows; they need runtime verification on macOS/Linux hosts (still open).
* Restricted Mode currently gates only workspace `.agents` permission rule files. Workspace `mcp_config.json`, `hooks.json`, workspace custom agents, Python workflows, plugin binaries, and repo env vars are not implemented/loaded yet; their loaders must consult `WorkspaceTrust.IsTrusted`. The Workspace Trust modal/UI is deferred.
* `shortcut:` trust settings writes are last-writer-wins across processes; add file locking if concurrent GUI/CLI edits matter.
* `shortcut:` Windows ACL edits persist on disk: workspaces retain the container SID full-control ACE, and masked files have inheritance disabled with the two SIDs removed; there is no unmask/restore command, and container profiles accumulate under `AppData\Local\Packages\<container>`. `icacls` runs recursively over the workspace at sandbox creation and the workspace is re-walked before every command (cost scales with workspace size).
* Windows AppContainer grants `internetClient` (no private-network/loopback exemption, so localhost services are unreachable from sandboxed commands); `--sandbox` is opt-in and no admin policy (PRD-GOV-001) forces it yet.
* `shortcut:` sandboxed timeouts terminate only the direct shell process (same as the existing unsandboxed path; no job object/process group).
* Masking hides secrets for existing sensitive filenames; Unix writes to a masked file hit `/dev/null` and are discarded rather than erroring, while Windows denies read/write/delete. The `~/.env.*` home enumeration is a fixed list (workspace `.env.*` is exhaustive).
* `sandbox_env` inherits the full parent environment; no env scrubbing/secrets allowlist yet.

### CLI Management Surface — `gg server`, `gg models`, `gg cost`, `gg checkpoints`, `gg conversations`, `-c` resume (FSD §3.1–3.2, 2026-12-23, commit `f5e7bea`)

**Shipped:**
* `packages/cli/internal/servercmd/` — `gg server <start|status|stop|restart|run> [--addr <host:port>]` (+ `status --json`), `proc_windows.go`/`proc_unix.go` process liveness + detached spawn.
* `packages/cli/internal/modelscmd/` — `gg models <list [--json] | add <id> | edit <id> | sync [provider] | router>`.
* `packages/cli/internal/costcmd/` — `gg cost [--session <id> | --today | --month] [--json]` (alias `usage`).
* `packages/cli/internal/checkpointscmd/` — `gg checkpoints <list | diff <id> | restore <id> [--code-only|--chat-only] | gc>`.
* `packages/cli/internal/conversationscmd/` — `gg conversations <list | clean | compact>`.
* `packages/cli/internal/agentcmd/` — `-c`/`--continue` flags resume the most recent conversation (mutually exclusive with `--conversation`; error when store has no conversations).
* `packages/cli/cmd/gg/main.go` — wires all new subcommands; `usage` alias; updated help.

**Design decisions & invariants (do not break without updating this file):**
* **`gg server run`:** rejects non-loopback `--addr` (only `localhost`, `127.0.0.1`, or any loopback IP; default `127.0.0.1:0`) before listening. Generates a random 32-byte hex CSRF token per run, serves only `daemon.NewConversationHTTPHandler` (Connect JSON, POST + CSRF + protocol + content-type enforcement from PRD-CAP-001), and writes `~/.gandhi-gravity/cli/daemon/server.json` (dir 0700, file 0600, atomic replace) with `{pid, address, csrfToken, startedAt}`. On context cancel (SIGINT/SIGTERM) shuts down with a 5s deadline and removes the state file only if the pid still matches. Prints only the URL, never the token.
* **`start`/`restart`:** spawn `<gg> server run --addr <addr>` as a detached child (Unix `Setsid`; Windows `CREATE_NEW_PROCESS_GROUP|CREATE_NO_WINDOW`), stdout/stderr appended to `~/.gandhi-gravity/cli/daemon/server.log` (0600), then poll the state file up to 5s. Already-running `start` is idempotent (exit 0). `restart` reuses the previous non-ephemeral address. `stop` kills the pid, waits up to 3s, removes state. `status`/`stop` treat dead-pid state as not running and delete the stale file. `status --json` omits the CSRF token. Liveness: Windows `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `GetExitCodeProcess == STILL_ACTIVE`; Unix `kill(pid, 0)`.
* **`gg models`:** all operations go through `daemon.ModelRegistry` (`list`/`add`/`edit`/`router`); `edit` applies only explicitly-set flags; `add` defaults `thinking.mode="off"`. `sync [provider] [--key]` opens the vault with `Unlock(nil)`, resolves an enabled vault key per provider (ambiguous keys require `--key`; provider mismatch/ambiguity is usage exit 2), and calls `SyncCatalog` (add-only, existing profiles preserved). `--json` supported on every subcommand.
* **`gg cost`:** reads `Store.ListLedgerEntries`; `--session` passes through, `--today`/`--month` filter on local-midnight/month-start against `CreatedAt`; mutual exclusion enforced. Aggregates per provider+model (cost desc, then names); human table columns `INPUT / OUTPUT / REASONING / CACHED (= cacheRead + cacheWrite) / COST / ENTRIES` plus a TOTAL row; JSON `{filter, totals, byProviderModel}`.
* **`gg checkpoints`:** `cwd` is the workspace; opens store + `NewCheckpointEngine`. `list` filters by project/conversation; `diff` calls `PreviewCheckpointDiff` (`(no changes)` when empty); `restore` maps `--code-only`→`code_only`, `--chat-only`→`chat_only`, default `code_and_chat` (nil summarizer); `gc` calls `Prune`. No `summarize_tail`/`summarize_prefix` CLI flags yet.
* **`gg conversations`:** `list` paginates via `PageSize`/`PageToken` (`--limit` default 20, `--all` includes archived, `--json`). `clean` deletes **only archived** conversations, `--dry-run` lists without deleting, `--json` `{dryRun, deleted}`. `compact <id> [--model <id>]` picks `--model` else `autoRouter.fast`, opens vault/registry, calls `ModelSummarizer.Summarize` on all transcript entries, and atomically replaces the transcript with one `role:"summary"` entry `{Index:0, SummaryRange:{0, len-1}}` mirroring `buildPrefixSummary`.
* **`-c`/`--continue`:** resolved after opening the store via `ListConversations{PageSize:1}` (most recently updated non-archived); never contacts a provider when the store is empty.

**Tests:**
* `servercmd_test.go` — live loopback server CSRF enforcement (403 without token, 200 with), state file shape/token length, status text + `--json` (token never printed), clean shutdown removes state; arg/loopback validation includes stale-state cleanup; end-to-end `start`/`status`/`restart`/`stop` against a real built `gg` binary (detached child pid replacement and log file).
* `modelscmd_test.go` — add/list/edit/router validation and JSON, sync against `httptest` catalog with vault key (ambiguous/disabled/mismatched errors, idempotent re-sync, multi-provider sync), secret never in output/models.json.
* `costcmd_test.go` — aggregation/sorting/JSON, session/today/month filters, mutual exclusion, empty report.
* `checkpointscmd_test.go` — list/diff/restore modes/gc, exit codes, JSON, transcript truncation.
* `conversationscmd_test.go` — pagination/filters/JSON, archived-only clean + dry-run, compact with fake provider + `autoRouter.fast` fallback, error cases.
* `agentcmd_test.go` — `-c` resumes most recent conversation, empty-store error, mutual exclusion with `--conversation`.

**Deferred / follow-ups / shortcuts (current state):**
* Landed in later slices: `--context-size`/`--auto-compact` + `GG_CONTEXT_SIZE`/`GG_AUTO_COMPACT` (`d13b966`).
* `gg server` does not yet inject `GG_LS_ADDRESS`/`GG_CSRF_TOKEN`/`GG_CONVERSATION_ID`/`GG_PROJECT_ID` into `run_command` child env, serve remote-control/web client, or attach CLI commands/TUI to the daemon; `start`/`stop` state writes are last-writer-wins across concurrent invocations (`shortcut:` add file lock if needed); `stop` kills only the direct server pid.
* `gg conversations clean` only removes archived threads (no age/empty-thread heuristics) and does not remove checkpoint rows/refs for deleted conversations (same PRD-CAP-005 cleanup gap).
* `gg conversations compact` relies on `ModelSummarizer` whose token usage is not recorded in the cost ledger; no partial range selection.
* `gg checkpoints restore` does not expose the two summarize modes or a diff preview; `gc` prunes only the current workspace's project.
* `gg models sync`/all model subcommands mutate `models.json` without cross-process locking (existing last-writer-wins shortcut).
* Not implemented yet: `gg acp`, TUI/Agent View, `gg blame`, `gg local`, `gg mcp`, `gg plugin`, `gg relay`, `gg remote-control`, `gg agents`, `gg install`, `gg update`, `gg changelog`, `gg mic-serve`, and the remaining startup flags (`--mode`, `--effort`, `--thinking-budget`, `--max-spend`, `--agent`, `--add-dir`, `--json-schema`, `--settings`, `--remote-control`, `--connect-host`/`--ssh-host`, `--server`/`--no-server`, `--project`/`--new-project`/`--log-file`).

### PRD-MOD-004 + PRD-MOD-002 — Auto Complexity Routing & Local GPU Concurrency Governor (2026-12-23, commit `33bac89`)

**Shipped:**
* `packages/daemon/agent.go` — `resolveModel`/`selectAutoProfile` now take the prompt + offline flag and classify Auto turns (`classifyPromptSlot`, deterministic keyword/length heuristic, no regex/network); local provider calls acquire the governor around `Chat`.
* `packages/daemon/gpu_governor.go` — exported `LocalGPUGovernor` (`NewLocalGPUGovernor`, `Acquire(ctx)`, `Release`) FIFO channel semaphore; process-wide default governor shared by agents without an override.
* `packages/daemon/auto_router_test.go`, `gpu_governor_test.go` — slot selection and concurrency/cancel tests.

**Design decisions & invariants (do not break without updating this file):**
* **Auto selection order:** (1) `offline` → `localPrivate` slot if it names a local provider, else first configured slot whose profile adapter is local, else legacy fallback so a purely-cloud config still returns `ErrOfflineBlocked`; (2) reasoning signals → `reasoning` slot; (3) coding signals → `coding` slot; (4) fast signals → `fast` slot; (5) no signal or chosen slot empty → exact legacy order (`fallbackOrder`, then `fast`, `coding`, `reasoning`, `localPrivate`). Attribution `Auto -> <profile id>` and conversation model `"auto"` unchanged.
* **Heuristic:** reasoning words (`why`, `debug`, traceback/panic, architecture/design, prove/algorithm, concurrency/deadlock/race, audit/analyze) + phrases (stack trace, root cause, security audit/review, race condition); coding tokens (backticks, paths with `/`, known file extensions, `()`, snake_case) + words (fix/implement/refactor/test/compile/build/function/bug/patch/diff/code/…); fast if ≤80 runes or ≤12 words, or greeting/translate/format/title. No config schema change.
* **Governor:** `AgentOptions.LocalMaxConcurrency`: `<0` → `ErrInvalidInput`; `0` → process-wide shared default capacity `1`; `1..32` → dedicated governor; `>32` → clamped to 32. Only calls whose resolved profile adapter is local (`ollama`, `lmstudio`, `vllm`, `litert-lm`) acquire a slot; `Acquire` blocks FIFO and returns `ctx.Err()` on cancellation; release runs on the same iteration after `Chat` returns (including errors). Non-local providers never touch the local governor.

**Tests:** `auto_router_test.go` covers reasoning/coding/fast/offline-local slot selection with four configured slots, offline fallback to another local slot, empty chosen-slot legacy fallback, and all-cloud offline `ErrOfflineBlocked`; `gpu_governor_test.go` covers max=1 serialization, max=2 overlap, cancelled waiter, cloud call unaffected while local slot busy, and option validation/clamping. Existing auto fallback test uses a neutral long prompt to exercise legacy order.

**Deferred / follow-ups / shortcuts (current state):**
* Heuristic is keyword/length based; it does not yet use transcript token length, slash commands, tool/diff presence, or error-stack context beyond prompt text (FSD §7.5); `openrouter/auto` delegation and `Orchestrator` are still unimplemented.
* Governor is per-process only (no cross-process local GPU coordination); the default shared governor is not injected from `settings.json` `localMaxConcurrency`, `GG_LOCAL_MAX_CONCURRENCY`, or CLI flags yet; explicit `LocalMaxConcurrency > 0` creates a per-agent governor rather than a shared one.
* `Chat` panic would not return the slot (no `defer` release); streaming/cancellation semantics of local requests are unchanged otherwise.

### PRD-MOD-003 — User-Controlled Context Ceiling, Compaction Policy & Pinned Global Rules (2026-12-23, commit `d13b966`)

**Shipped:**
* `packages/daemon/settings.go` — `CompactionConfig`, `DefaultCompactionConfig`, `Normalize`, `ParseAutoCompact`, `CLISettings`/`CLISettingsFile` reading `~/.gandhi-gravity/cli/settings.json`, and `loadPinnedGlobalRules` (`AGENTS.md` + `GANDHI.md`).
* `packages/daemon/context_policy.go` — `EstimateTokens`, request estimator, `effectiveContextCeiling`, `thresholdReached`, `compactionModelID`, `ErrCompactionPause`, `ErrCompactionFailed`.
* `packages/daemon/summarizer.go` — shared `summarizeViaChat` plus `ChatSummarizer` (works with any `ChatClient`; `ModelSummarizer` keeps its API).
* `packages/daemon/agent.go` — `AgentOptions.Compaction` + `GlobalRulesDir`; pre-call threshold check (off/ask/auto); per-turn pinned rules; `TurnResult.Compacted`.
* `packages/cli/internal/agentcmd/agent.go` — `--context-size <tokens>`, `--auto-compact <50-95%|ask|off>`, env `GG_CONTEXT_SIZE`/`GG_AUTO_COMPACT`, merged over `settings.json` (flags > env > settings).
* Tests: `settings_test.go`, `compaction_test.go`, plus CLI tests in `agentcmd_test.go`.

**Design decisions & invariants (do not break without updating this file):**
* **Defaults & validation:** `compactionMode="auto"`, `compactionThresholdPct=85`, `compactionModel=""`, `contextCeiling=0`, `maxRuleBytes=65536`. Zero/empty values normalize to defaults; validation requires mode ∈ `auto|ask|off`, threshold `50–95`, ceiling `0–10,000,000`, `maxRuleBytes` `1–16 MiB`, and a compaction model id with no whitespace/control chars. Settings file is sparse: missing file → defaults; unknown top-level keys (e.g. `trustedWorkspaces`) are ignored; malformed JSON/wrong types → `ErrCorrupt`, invalid values → `ErrInvalidInput`.
* **Ceiling precedence:** `conversation.contextCeiling` > `CompactionConfig.ContextCeiling` (settings / session flag / env) > `profile.EffectiveContextSize` > `profile.MaxHardwareContext`. `0` disables the threshold check for that level.
* **Token estimate:** deterministic local heuristic `ceil(UTF-8 runes / 4)` per text + 4 tokens per message + 4 + estimate of each tool definition JSON (`shortcut:` no provider tokenizer). Threshold triggers when `estimated*100 >= ceiling*thresholdPct`; checked before appending the prompt and only when the conversation already has transcript history (nothing to compact on an empty thread).
* **Modes:** `off` never auto-compacts. `ask` returns `ErrCompactionPause` before any provider call or transcript mutation (caller compacts manually with `gg conversations compact` or reruns with `off`). `auto` loads `models.json`, picks `compactionModel` else `autoRouter.fast` (error `ErrCompactionFailed` wrapping `ErrInvalidInput` if none), summarizes the entire existing transcript via `ChatSummarizer`, and atomically `ReplaceTranscript` with one `role:"summary"` entry `{Index:0, SummaryRange:{0, len(history)-1}}`; any summarizer/store error returns `ErrCompactionFailed` and leaves the transcript untouched. New conversation rows created earlier in the turn may remain when compaction fails.
* **Pinned global rules:** `AGENTS.md` then `GANDHI.md` are read from `~/.gandhi-gravity/config/` (or `AgentOptions.GlobalRulesDir`) on every turn, joined with `\n\n`, truncated to `maxRuleBytes` on a UTF-8 boundary with a `[global rules truncated at maxRuleBytes]` marker. They are prepended as the first `system` message of every model request, never written to the transcript or summarizer input, so transcript compaction cannot evict them. Read errors (other than missing) abort the turn. `AgentOptions.SystemPrompt` follows as a separate system message.
* **CLI:** parsing errors for flags or env values exit 2; corrupt/invalid `settings.json` exits 1. `--context-size 0` explicitly clears a settings ceiling for the session; flags override env which overrides settings.

**Tests:**
* `settings_test.go` — defaults on missing file, sparse real settings with unrelated keys, table of malformed/invalid values, `Normalize`, `ParseAutoCompact`, pinned-rule concat/truncation/rune safety.
* `compaction_test.go` — auto compaction replaces transcript, summary range, pinned rules injected on normal call and absent from summarizer/stored transcript; ask pauses with zero provider calls and unchanged transcript; off proceeds; summarizer error leaves transcript untouched; missing compaction model; ceiling precedence/estimate/threshold unit cases.
* `agentcmd_test.go` — invalid `--auto-compact`/`--context-size`/`GG_CONTEXT_SIZE` exit 2; ask pause through CLI with no provider call; off proceeds; auto via env + settings `compactionModel` compacts and returns `compacted: true`; secret scan.

**Deferred / follow-ups / shortcuts (current state):**
* `Ask` interactive prompt — landed in the A2 slice below (`CompactionAsker` + TTY prompt); non-TTY headless still returns `ErrCompactionPause` (exit 1) and callers can compact manually (`gg conversations compact`, `f5e7bea`) or rerun with `--auto-compact off`.
* `EstimateTokens` is a heuristic; no streaming token accounting or context/cost ring UI yet; request estimate ignores message tool calls and image parts.
* ~~Compaction summary token usage is still not recorded in the cost ledger (same gap as `ModelSummarizer`), and `conversation.state.summary` is not updated.~~ Resolved in the A2 slice below (agent auto/ask compaction + `gg conversations compact`).
* No `/compact` slash command or settings-write path (`settings.json` is read-only here; trust writes remain the only writer).
* Workspace `AGENTS.md` and other 5-tier customizations are not loaded yet; pinned global rules are a single concatenated cap with no per-file budget.
* Auto compaction only runs once per turn before the model call; tool-iteration growth can still exceed the ceiling mid-turn.

### Documentation Alignment — STATUS ↔ specs (2026-12-23, docs only, no code commit)

**Changed:**
* `STATUS.md` aligned row-by-row to the three spec files; ratings downgraded where a non-UI spec criterion is unmet (`PRD-CAP-001` orphan-checkpoint cleanup + child env, `PRD-MOD-003` interactive Ask choices, `PRD-MOD-004` classifier inputs/`openrouter/auto`, `--model` `orchestrator` value, `permissions` settings-key path).
* `STATUS.md` §5 rewritten as an ordered roadmap with testing-today, per-slice dependency table, and explicit **CLI MVP** (after A1–A7) and **UI MVP** (after B1–B5) definitions and test gates.
* Added missing FSD items: `GG_UPDATE_URL`, injected `GG_LS_ADDRESS`/`GG_CSRF_TOKEN`/`GG_CONVERSATION_ID`/`GG_PROJECT_ID`, desktop Settings `Projects`/`Report Issue`, Stitch tokens `sidebarStrong`/`cardBorderStrong`/`bg-muted`, filesystem-map missing paths.
* `docs/IMPLEMENTATION.md` stale "deferred" lists updated to show what landed in later slices.

**Open spec/implementation discrepancies (tracked in `STATUS.md`, not fixed here):**
* ~~FSD §5.2 places `permissions` in `~/.gandhi-gravity/cli/settings.json`; `packages/daemon/permissions.go` reads global rules from `~/.gandhi-gravity/config/settings.json`.~~ Resolved in A3: code now reads `cli/settings.json`.
* FSD heading counts are internally inconsistent with their own tables ("19" subcommands vs 20 rows; "57" slash commands vs 58; "27" flags vs 31 distinct flag names) — `STATUS.md` tracks the table rows verbatim.

### PRD-OSS-005 — Local Spend Circuit Breakers (2026-12-23, commit `2888477`)

**Shipped:**
* `packages/daemon/settings.go` — `SpendCaps{PerTurnUSD, PerSessionUSD, DailyUSD}` (`spendCaps.perTurnUsd/perSessionUsd/dailyUsd`), `SpendWarningPct = 80`, `Validate()`; loaded/validated from `cli/settings.json`.
* `packages/daemon/spend_caps.go` — `ErrSpendCapPaused`, `SpendCapPauseError{Scope, CapUSD, SpentUSD}` (unwraps to sentinel; message names scope/spent/cap and `--max-spend` resume hint), `SpendWarning`, evaluation against the cost ledger.
* `packages/daemon/agent.go` — `AgentOptions.SpendCaps`, `TurnResult.SpendWarnings`, pre-turn check before conversation creation/provider calls, pre-iteration check, post-usage check; pause before tool execution when a cap is reached.
* `packages/cli/internal/agentcmd/agent.go` — `--max-spend`, `GG_MAX_SPEND_USD`, text-mode stderr warning lines, JSON passes `spendWarnings` through; usage/env docs updated.
* Tests: `spend_caps_test.go`, `settings_test.go` additions, `agentcmd/agent_test.go` `TestHeadlessSpendCapsPauseWarnAndResume`.

**Design decisions & invariants (do not break without updating this file):**
* **Off by default:** all-zero `spendCaps` skips ledger reads entirely. Range validation: each cap finite and `0..1,000,000` USD; wrong JSON type is `ErrCorrupt`, out-of-range/negative is `ErrInvalidInput`; `NewAgent` validates too.
* **Scope semantics (USD):** `perTurnUsd` = cumulative `TurnResult.CostUSD` within one `RunTurn`; `perSessionUsd` = sum of ledger entries for the current conversation (including prior turns; empty/conversation-less session = 0); `dailyUsd` = sum of all ledger entries with `CreatedAt >= store.now() - 24h` (rolling 24h). Session = conversation (consistent with `gg cost --session`).
* **When checked:** (1) pre-turn after model resolution/offline validation, before creating a conversation, appending the prompt, checkpointing, or calling the provider; (2) top of each tool iteration before `Chat`; (3) after each `RecordUsage` — if a cap is reached and the reply asks for tools, the turn pauses before executing tools; a final plain-text reply is returned with warnings even if that call crossed the cap (the next turn pauses at check (1)). Pause is a clean error: conversation, prompt/transcript, and recorded ledger entries remain intact; raising the cap and rerunning resumes (never a lockout).
* **Warnings:** when spent is `>= 80%` of an active cap and `< cap`, a `SpendWarning{Scope, CapUSD, SpentUSD}` is appended once per scope per turn (deduped); headless text mode prints one stderr line per warning, JSON includes `spendWarnings`.
* **Ephemeral override:** `--max-spend` beats `GG_MAX_SPEND_USD`; either replaces `spendCaps.perSessionUsd` for that run (`0` turns the session cap off; other caps still come from settings). Negative, non-numeric, NaN/Inf, or > 1,000,000 exits 2 with usage error.
* **Error text formatting:** `formatUSD` shows cents (`$2.00`) for >= $1, 4 decimals below $1, 6 decimals below $0.01 so sub-cent test caps stay legible.
* **shortcut:** `checkSpendCaps` sums ledger entries in Go (`ListLedgerEntries`) on every check; switch to an indexed SQL `SUM` when ledgers grow large.
* **Check ordering with Compaction:** spend cap check happens before the context-compaction check, so a paused turn does not trigger compaction or checkpoints.

**Deferred / follow-ups:**
* PRD-OSS-005's rolling-monthly scope and token-ceiling option are not in the FSD §5.2 `spendCaps` schema; not implemented (would need schema update first).
* Interactive `Resume / Adjust Cap` (or `Resume (+$x)` / `Switch to Local Model`) banner (CMP-08) and `/cost cap <$>` / `reset-cap` slash are pending (UI and slash runtime not built); headless keeps the conversation intact and resumes when the user raises `--max-spend`/settings.
* Per-session resume extension is not persisted; raising the cap in settings/flag is required to continue.
* No session/daily token counters surfaced in `gg cost`.

**Verification:** `gofmt -l packages` clean; `go vet` clean; `go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...` pass; `CGO_ENABLED=1 go test -race -count=1 ./packages/daemon/... ./packages/cli/internal/agentcmd/...` pass. Live smoke with NeuralWatt key: first turn returned answer at $0.000021 with sub-cent cap; second turn paused `spend cap reached (perSessionUsd): $0.000020 used of $0.000001 cap` exit 1; resumed with `--max-spend 0.50` exit 0.

### A2 — Compaction Ask Choices, Summary Ledger/State, Auto Classifier Contexts (2026-12-23, commit `ef09f97`)

**Shipped:**
* `packages/daemon/summarizer.go` — `SummaryResult{Text, Usage, Provider, ModelID, Pricing, ReportedCostUSD}`, `SummarizeWithUsage` on `ChatSummarizer` and `ModelSummarizer` (`Summarize` kept as wrapper). `summarizeViaChat` returns usage with provider fallback to `profile.ProviderAdapter`.
* `packages/daemon/store.go` — `Store.UpdateConversationSummary(conversationID, summary)` (validates UTF-8/≤16 MiB, updates `summary` + `updated_at`/`update_time`, `ErrNotFound` when missing).
* `packages/daemon/context_policy.go` — `CompactionActionCompactNow` / `CompactionActionSummarizePartial` / `CompactionActionContinue`, `CompactionAskInfo`, `CompactionDecision`, `CompactionAsker`.
* `packages/daemon/agent.go`:
  * `compactRange` summarizes `history[from..to]`, records summary usage/cost in the ledger, adds cost/usage to `TurnResult`, atomically replaces transcript via `buildPartialSummaryEntries`, stores `state.summary`, and rebuilds base messages with `baseAgentMessages`.
  * `Ask` mode calls `CompactionAsker` when set; supports continue / compact now / summarize partial (inclusive range, validated against entry count); nil asker preserves `ErrCompactionPause`.
  * `AutoRouteContext` + `buildAutoRouteContext` (estimated tokens incl. prompt+history, leading slash command, tool history, diff markers, stack traces); `classifyTurnSlot` checks slash command (reasoning: review/security-review/plan/…, coding: diff/rewind/fork/blame/…, utility → fast), stack traces/reasoning words, diff/tool history/coding tokens, ≥32,000 estimated tokens → reasoning, then fast. `resolveModelWithContext` / `selectAutoProfileWithContext`; legacy prompt-only helpers delegate with empty context. `openrouter/auto` delegation works by mapping a slot to an `openrouter/auto` profile (no schema change).
* `packages/cli/internal/agentcmd/agent.go` — `promptCompactionChoice` prints `[1] Compact Now, [2] Summarize Partial Range, [3] Continue Without Compacting` on stderr and reads stdin (partial range `FROM-TO` validated); wired as `CompactionAsker` only when stdin is a TTY (`x/term`). Non-TTY keeps pause/exit 1.
* `packages/cli/internal/conversationscmd/conversations.go` — `compact` records summary usage via `RecordUsage` (with conversation aggregate) and updates `state.summary`; removed the old shortcut comment.
* Tests: `compaction_ask_test.go` (auto ledger + state summary; ask continue/compact-now/partial/invalid/asker error), `auto_router_context_test.go` (slash/diff/stack/tool/long-context classification, context builder, `openrouter/auto` slot), `agentcmd` `TestPromptCompactionChoice`, `conversationscmd` ledger + summary assertions.

**Design decisions & invariants:**
* Summary usage is recorded as one ledger entry (`ModelID` profile ID, provider from response or adapter, profile pricing/reported cost) before transcript replacement; a ledger failure aborts compaction leaving transcript untouched. `TurnResult` usage/cost include summary usage for agent compaction; the per-turn spend cap sees it via `res.CostUSD`.
* Partial compaction preserves entries outside `from..to` verbatim (reindexed 0..N-1) and inserts one `role:"summary"` entry with `SummaryRange{FromIndex, ToIndex}`; `state.summary` always holds the latest compaction summary.
* `CompactionAsker` is the surface hook for Ask choices (CLI TTY now; TUI/Desktop later). Returning an unknown action or invalid range is `ErrInvalidInput`; asker errors propagate.
* Auto classifier thresholds are deterministic: `autoLongContextTokens = 32000`, stack markers `panic:`, `Traceback (most recent call last)`, `goroutine `, `stack trace`; diff markers `diff --git`, `@@ -`, `--- a/` + `+++ b/`.
* **shortcut:** checkpoint `Rewind` summarize_tail/summarize_prefix (`TurnSummarizer`) still does not record usage in the ledger (only agent compaction and `gg conversations compact` do).
* **shortcut:** `/compact` slash and partial-range picker UI wait on the slash runtime/UI slices; TTY prompt is line-based with a single attempt (invalid input aborts with `ErrInvalidInput`).

**Deferred / follow-ups:**
* `/compact` slash command, UI slider/popover and partial range picker (A7/UI).
* Checkpoint engine summary modes ledger recording.
* `openrouter/auto` delegation requires a profile with slug `openrouter/auto` mapped to a slot; no dedicated `autoRouter` field in the schema.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `agentcmd`, `conversationscmd`. Live NeuralWatt check: `gg conversations compact` on a conversation added a second ledger entry (entries 1→2, cost $0.000063532→$0.00010782) and returned the summary.

### A3 (partial) — Settings & Flags Parity (2026-12-23, commit `e043bc2`)

**Shipped:**
* `packages/daemon/settings.go` — extended `CLISettings` with `agentMode`, `toolPermission`, `artifactReviewPolicy`, `enableTerminalSandbox`, `allowNonWorkspaceAccess`, `shell`, `offlineMode`, `model`, `localMaxConcurrency` (`0-32`), `orchestrator{planner,executor}`, `checkpoints{enabled,maxCount,retentionDays}` (enabled defaults true), `agentBlame{enabled,gitNotes}`, `sandboxProxy`; `Validate()` enforces enums/ranges/whitespace/control chars (bad type → `ErrCorrupt`, bad value → `ErrInvalidInput`).
* `packages/daemon/permissions.go` — default global rule file moved to `~/.gandhi-gravity/cli/settings.json` per FSD §5.2; legacy `config/settings.json` no longer read.
* `packages/daemon/tools.go` — `ToolExecutorOptions.PlanOnly` denies `write_file`/`edit_file`/`run_command` before permission evaluation (`Denied: true`, "plan mode: ...").
* `packages/daemon/agent.go` — `TurnInput.ReasoningEffort` and `ThinkingBudgetTokens *int` overrides (validated; budget must be `< maxOutputTokens`; `0` disables thinking and clears effort) applied in `buildAgentChatRequest`.
* `packages/cli/internal/agentcmd/agent.go` — `loadSessionSettings` (disk settings + ephemeral `--settings` inline JSON or file path merged, never persisted); wired `model` default, `agentMode`/`--mode`, `toolPermission` presets, `enableTerminalSandbox`, `shell`, `offlineMode`, `localMaxConcurrency`, `checkpoints` (enabled/maxCount/retentionDays); new flags `--mode`, `--effort`, `--thinking-budget`, `--settings`, `--project`, `--new-project`, `--json-schema`; approver matrix: strict denies Ask, always-proceed approves Ask, `skipPermissions` approves Ask, plan approves read_file and blocks mutating tools, proceed-in-sandbox only with sandbox, accept-edits approves write_file, auto only with sandbox; request-review default keeps nil approver so Ask fails closed.
* `packages/cli/internal/agentcmd/jsonschema.go` — minimal JSON Schema checker + `--json-schema` reply enforcement (`shortcut:` common subset only).
* Tests: `settings_test.go` extended keys/validation + default CLI permissions path; `a3_settings_test.go` effort/budget overrides + PlanOnly; `agentcmd` `TestHeadlessA3FlagsAndSettings` + `jsonschema_test.go`.

**Design decisions & invariants:**
* Settings merge: disk `cli/settings.json` → `--settings` override (unmarshal into loaded struct so absent keys keep disk values) → compaction `Normalize`/`Validate`; invalid override values exit 2, disk corruption exit 1. Overrides are ephemeral only.
* Mode precedence: `--mode` flag > `settings.agentMode` > `default`. Tool permission matrix runs inside the CLI approver; Deny rules and evaluation errors still block in every mode. Plan mode also blocks mutating tools inside `ToolExecutor` so sandbox/permission cannot be bypassed.
* `--project` verifies the project exists; `--new-project` creates a project named `filepath.Base(cwd)` with path cwd and binds new conversations (existing conversation keeps its project).
* `--json-schema`: appended as a system prompt instruction (JSON-only, no fences) and validated after the turn; output schema is condensed with `json.Compact`. `shortcut:` validator covers type/enum/const/required/properties/additionalProperties:false/items/minimum/maximum/minLength/maxLength; no `$ref`/`oneOf`/`anyOf`/`patternProperties`.
* `localMaxConcurrency` from settings passes into `AgentOptions` (0 = shared process default 1; >0 per-agent governor).
* Reserved keys (`artifactReviewPolicy`, `allowNonWorkspaceAccess`, `sandboxProxy`, `orchestrator`, `agentBlame`) are parsed/validated but have no runtime effect yet.

**Deferred / remaining A3:**
* Flags: `--agent` (custom agents loader), `--add-dir` (multi-root workspace boundary), `--log-file`, `--server`/`--no-server` (daemon attach), `stream-json` input/output formats.
* `GG_LOCAL_MAX_CONCURRENCY` env; `gg checkpoints`/`gg conversations compact` don't read `checkpoints` settings yet; settings writer / `/config` slash; TUI settings keys; permission key writer.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon` and `agentcmd`. Live NeuralWatt: `--json-schema` enforced JSON reply (`{"status":"ok"}`, exit 0); `--effort high --settings '{"checkpoints":{"enabled":false}}'` turn succeeded.

### A3 remainder — Agent Personas, Add-Dir, Log File, Stream-JSON Output (2026-12-23, commit `ab97962`)

**Shipped:**
* `packages/cli/internal/agentcmd/agent.go`:
  * `--agent <name>`: validates `[A-Za-z0-9_-]{1,64}`, loads `<workspace>/.agents/agents/<name>.md` only when the workspace is trusted, else `~/.gandhi-gravity/config/agents/<name>.md`; ≤64 KiB UTF-8, prepended to `SystemPrompt` (with schema instruction). Missing/invalid exits 1/2.
  * `--add-dir <path>` (repeatable): existing directories resolved to abs paths, passed as `ExtraWorkspaceRoots` to `PermissionEngine` and `ToolExecutor`; relative file rules also match inside extra roots and `run_command` cwd may target them. `shortcut:` OS sandbox (`--sandbox`) does not bind extra roots yet, so sandboxed commands cannot access them.
  * `--log-file <path>`: appends one line per run (`OK model=... conversation=... cost=... tokens in/out` or `ERROR ...`) with dir 0700/file 0600; prompts and secrets never logged.
  * `--no-server` accepted as no-op (embedded standalone is the only mode); `--server` still exits 2 "not implemented" (daemon attach A4).
  * `--output-format stream-json`: emits NDJSON `{"type":"system","subtype":"init",...}` then `{"type":"result","subtype":"success","result":<TurnResult+flags>}` after the turn (`shortcut:` no token-level streaming; errors still exit 1 on stderr).
* `packages/daemon/permissions.go`, `tools.go`, `tools_command.go` — `ExtraWorkspaceRoots` canonicalization, relative-rule matching inside mounted roots, root-aware command cwd.
* Tests: `agentcmd` `TestHeadlessA3Remainder` (stream-json events, log OK/ERROR without secrets, global agent prompt + missing agent, add-dir validation/run, --server errors no-server no-op); `daemon` `TestExtraWorkspaceRootsPermissionAndTools`.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon` and `agentcmd`.

**Remaining (tracked in STATUS):** `--server` attach, `--input-format json|stream-json`, `GG_LOCAL_MAX_CONCURRENCY`, enforcing reserved settings keys (`artifactReviewPolicy`, `allowNonWorkspaceAccess`, `sandboxProxy`, `orchestrator`, `agentBlame`), `gg checkpoints` honoring `checkpoints` settings, sandbox binding for `--add-dir`, settings writer/`/config`.

### A4 (partial) — Orphan Checkpoint Cleanup, `gg local`, Local Concurrency Env (2026-12-23, working tree)

**Shipped:**
* `packages/daemon/store.go` — `DeleteConversation` deletes the conversation and its `checkpoints` rows in one transaction, removes the brain dir, then best-effort removes each orphan `refs/checkpoints/<id>` from the project's private shadow git repo and runs `gc --prune=now` (sanitized git env, validated project component). Matches FSD §1.2.
* `packages/daemon/checkpoints.go` — `checkpointDirName = "checkpoints"` constant.
* `packages/cli/internal/localcmd/local.go` + `packages/cli/cmd/gg/main.go` — `gg local status [--json]` (hardware OS/arch/CPU, effective `localMaxConcurrency`, probed endpoints) and `gg local discover [--json]` (reachable Ollama `/api/tags`, LM Studio/vLLM/llama-server `/v1/models`; `OLLAMA_HOST` override; 600ms timeout, no redirects). `pull <model>`/`serve` exit 2 "not implemented yet".
* `packages/cli/internal/agentcmd/agent.go` — `GG_LOCAL_MAX_CONCURRENCY` (0-32) overrides `settings.localMaxConcurrency`; invalid exits 2.
* Tests: checkpoint test updated for orphan removal + new assertions; `localcmd` probe/discover/status/error tests; `agentcmd` `TestHeadlessLocalConcurrencyEnv`.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `localcmd`, `agentcmd`. Built `gg` and smoke-tested `gg local status` and `gg local discover` (exit 0).

**Still skipped (tracked in STATUS):**
* `gg server` attachment (`--server`) and child-env injection (`GG_LS_ADDRESS`, `GG_CSRF_TOKEN`, `GG_CONVERSATION_ID`, `GG_PROJECT_ID`).
* Live macOS Seatbelt / Linux bubblewrap verification and real OS keyring integration test (environment limit on this Windows host; backend/keyring remain fake/compile-checked only as previously documented).
* `gg local pull`/`serve`, RAM/VRAM fit badges; Restricted Mode gating for MCP/hooks/workflows/plugin binaries/repo env loaders (loaders not built yet).
* Deferred A3 leftovers: `--input-format json|stream-json`, reserved settings-key enforcement (`artifactReviewPolicy`, `allowNonWorkspaceAccess`, `sandboxProxy`, `orchestrator`, `agentBlame`), `gg checkpoints` honoring `checkpoints` settings, sandbox binding for `--add-dir`, settings writer/`/config`.

### A4 (continued) — Child Env Injection into `run_command` (2026-12-23, working tree)

**Shipped:**
* `packages/daemon/tools.go` — `ToolExecutorOptions.ChildEnv`, `WithToolEnv(ctx, map)` (context-scoped per-turn env), `mergedCommandEnv` overlay (os.Environ → ChildEnv → turn env, keys overridden not duplicated).
* `packages/daemon/tools_command.go` — sandboxed and unsandboxed `run_command` use `mergedCommandEnv(ctx)`.
* `packages/daemon/agent.go` — each tool call batch runs with `WithToolEnv(ctx, {"GG_CONVERSATION_ID": convID, "GG_PROJECT_ID": conv.ProjectID})`.
* `packages/cli/internal/agentcmd/agent.go` — `loadServerEnv()` reads `~/.gandhi-gravity/cli/daemon/server.json` and injects `GG_LS_ADDRESS` + `GG_CSRF_TOKEN` when valid (missing/corrupt state yields nil; length/control validated).
* Tests: `a4_env_test.go` overlay precedence + end-to-end turn with a `run_command` tool probe verifying conversation/project/server-address values; `agentcmd` `TestLoadServerEnv`.

**Design decisions & invariants:**
* Server address/CSRF token come from the `gg server` state file; stale state is injected as-is (no pid liveness check here).
* Per-turn values only apply to tool children; they are never written to transcripts or logs.
* `merge` drops inherited duplicates of overridden keys so child processes see one value per variable.

**Still skipped (tracked in STATUS):**
* `--server` attachment/daemon turn execution, 403 marker inside the terminal sandbox, `gg local pull`/`serve` + VRAM badges, live Unix sandbox / real OS keyring verification, Restricted Mode gating for remaining loaders, deferred A3 leftovers (`--input-format json|stream-json`, reserved settings-key enforcement, `gg checkpoints` settings, sandbox add-dir roots, settings writer).

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon` and `agentcmd`.

### A5 (partial) — Agent Blame Provenance Store, File Capture, `gg blame` (2026-12-23, working tree)

**Shipped:**
* `packages/daemon/provenance.go` — `ProvenanceStore` over `~/.gandhi-gravity/data/blame/provenance.sqlite` (`blame_hunks` table with FSD §7.3 fields, schema v1, WAL/busy_timeout via `openSQLite`). `OpenProvenance`, `RecordHunk` (validation: relative file inside workspace, line range, hash count/hex, excerpt ≤280 runes, digest ≤500 runes, field lengths/control chars), `ListHunks(filter)`, `LocateProvenance` (maps stored hunks onto current lines by normalized sha256 line-hash sequences), `CanonicalBlamePath`, `NormalizedLineHash`, `TruncateRunes`, `changedLineHunks`, `WithBlameContext` / `BlameContext`.
* `packages/daemon/tools_file.go` + `tools.go` — `ToolExecutorOptions.Provenance`; successful `write_file`/`edit_file` record changed hunks with normalized hashes; denied/failed writes record nothing; provenance failures are best-effort and never fail the applied write.
* `packages/daemon/agent.go` — each tool batch runs with `WithBlameContext` carrying conversation ID, turn index, provider/model, effective effort, `Auto` routing flag, prompt excerpt (≤280 runes from `TurnInput.Prompt`), and reasoning digest (≤500 runes from the response issuing the tool calls).
* `packages/cli/internal/blamecmd` + `cmd/gg/main.go` — `gg blame <file> [--lines L1-L2] [--json]`; text blocks (file:current-range, model/provider/turn/effort/auto, prompt, reasoning, conversation/hunk) or JSON array of `LocatedHunk`.
* `packages/cli/internal/agentcmd/agent.go` — opens the provenance store for `gg -p` runs and passes it to the tool executor.
* Tests: `provenance_test.go` (diff hunks, store validation/filter/locate shifted lines, agent write+edit end-to-end fields/turn index, denied write skipped, direct context write), `blamecmd_test.go` (text/JSON, shifted lines, line filter, no records, errors/help).

**Design decisions & invariants:**
* Hunk diff uses an O(n·m) LCS capped at 1200 lines / 2M cells; larger files record the whole new file as one hunk (`shortcut:`).
* Only inserted/changed new lines are recorded (deletion-only edits produce no hunk because there is no new authored line to blame).
* Line movement is matched by whitespace-normalized line-hash sequences against current file content; `git blame --porcelain -w -C` is not invoked yet (`shortcut:`).
* `store.agentBlame.enabled=false` does not yet disable capture; `gitNotes` is not yet written/read (`refs/notes/gandhi-blame` deferred to commit workflow).
* Provenance DB stores prompt/reasoning excerpts locally (0600 dir/DB via SQLite); no vault secrets.

**Deferred / remaining A5:**
* (Resolved in A5 continued below: `run_command` shell-patch capture + `agentBlame.enabled` gating.)
* `refs/notes/gandhi-blame` write/read integration.
* `git blame --porcelain -w -C` coordinate mapping for rebases.
* `/blame` slash command (A7 slash runtime), `MNU-27` provenance popover and editor gutter (UI).

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `blamecmd`, `agentcmd`. Live NeuralWatt check: `write_file` turn created `hello.py`; `gg blame hello.py` printed `hello.py:1-2 model=openai-compatible/deepseek-v4.1-flash …` with prompt/reasoning; `--lines 1-2 --json` returned the located hunk.

### A5 (continued) — Shell-Patch Capture & `agentBlame.enabled` Gating (2026-12-23, working tree)

**Shipped:**
* `packages/daemon/blame_shell.go` + `tools_command.go` — approved `run_command` executions snapshot regular workspace files before/after (Lstat walk skipping `.git`, symlinks/reparse points, binary files, files >2 MiB, capped at 2000 files / 32 MiB) and record provenance hunks for modified/created text files via the same `recordFileBlame` path; skipped for denied commands, timed-out commands, and when no blame context/provenance is attached.
* `packages/daemon/settings.go` — `AgentBlameSettings.BlameEnabled()` (defaults true).
* `packages/cli/internal/agentcmd/agent.go` — only opens/passes the provenance store when `agentBlame.enabled` is not false.
* Tests: `provenance_test.go` `TestRunCommandShellPatchProvenance` (modified + created files, denied command records nothing); `agentcmd` `TestHeadlessBlameDisabledSetting` (no hunks when disabled; hunk recorded when enabled).

**Design decisions & shortcuts:**
* Shell-patch capture is diff-based best-effort: content is held only in memory, only hashes/excerpts are persisted. `shortcut:` snapshots are workspace-only (extra `--add-dir` roots ignored), skip binaries/>2 MiB, and cap total size.
* `agentBlame.gitNotes` remains parsed-only; Git Notes sync waits on a commit workflow (A6/Review pane).

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `blamecmd`, `agentcmd`.

### A5 (finished backend) — Git Notes Sync, `git blame` Tie-Break (2026-12-23, commit `1c42abd`)

**Shipped:**
* `packages/daemon/gitnotes.go` — `WriteGitNotesForCommit(repoRoot, commit, records)` (validate hex commit, compact JSON ≤4 MiB, `git -C <root> notes --ref=refs/notes/gandhi-blame add -f -F - <commit>` with sanitized env; verifies commit exists; never touches index/HEAD), `ReadGitNotes(repoRoot)` (lists notes on `refs/notes/gandhi-blame`, merges/dedupes by `hunk_id`, corrupt JSON → `ErrCorrupt`), `GitBlameLines(repoRoot, relFile)` parsing `git blame --porcelain -w -C` into current→original line mappings, and `LocateProvenanceWithOrigins` (uses blame original-line overlap as a tie-breaker when a hash sequence matches multiple positions).
* `packages/cli/internal/blamecmd/blame.go` — `gg blame` merges `refs/notes/gandhi-blame` records with the local index (dedupe by hunk ID), uses git blame origins when available, and adds `--sync-notes <commit>` (requires `agentBlame.gitNotes=true` in `settings.json`; writes all repo records and prints the synced count).
* Tests: `gitnotes_test.go` (notes write/read/idempotent, unknown/invalid commit errors, index/HEAD untouched, non-repo empty, porcelain parser including 3-field single-line headers, tie-break overlap behavior); `blamecmd` `TestBlameSyncNotesAndReadFromNotes` (disabled sync refused, enabled sync writes notes, fresh HOME reads blame from Git Notes only).

**Design decisions & invariants:**
* Git Notes are written only through the explicit `--sync-notes <commit>` CLI hook until the Review-pane commit workflow exists (A6/UI); notes are compact JSON arrays of `BlameRecord`, containing no vault secrets or full transcripts.
* Commits are validated as hex refs before being passed to git; stdin is used for note bodies (no payload in argv).
* `git blame --porcelain -w -C` is used as a tie-breaker only; primary shifted-line matching remains normalized line hashes.
* `shortcut:` git notes are not auto-invalidated on later rewrites; latest `add -f` wins per commit.

**Remaining non-backend A5 items:** `/blame` slash (A7 slash runtime), `MNU-27` gutter/popover UI, automatic notes on Review-pane commit (A6/UI).

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `blamecmd`, `agentcmd`.

### A6 (partial) — `/review` & `/security-review` Engine, Finding Schema, Headless CLI (2026-12-23, commit `8fb3434`)

**Shipped:**
* `packages/proto/schemas/review_findings.schema.json` — FSD §7.4 finding report contract (`mode`, `summary`, `findings[]` with id/severity/category/cwe/owasp/file/startLine/endLine/title/explanation/suggestedReplacement).
* `packages/daemon/review.go` — `ReviewReport`/`ReviewFinding` types, review/security system prompts, `GatherReviewDiff` (default `HEAD` tracked staged+unstaged diff, path-filtered, `--branch` `base...HEAD`, unborn-HEAD fallback to staged+unstaged, 400 KiB truncation with marker, sanitized git env), `RunReview` (autoRouter.fast fallback model, strict JSON parse with optional single code fence, mode equality check, validation, security scope footer `SecurityReviewScopeFooter` always appended), `ParseReviewReport`, `ValidateReviewReport` (severity/category enums, unique IDs, relative workspace file paths/no `..`/absolute/slash-root, line bounds, length caps, unknown-field rejection, trailing-JSON rejection).
* `packages/cli/internal/reviewcmd/review.go` + `cmd/gg/main.go` — extra headless `gg review` / `gg security-review [path] [--branch <base>] [--model <id>] [--json]` until A7 slash runtime; text rendering shows severity/ID/file:lines/title/CWE/OWASP/category/explanation/suggestedReplacement; `--fix` and `--stack` exit 2 "not implemented yet"; usage errors exit 2, target/runtime errors exit 1/2.
* Tests: `daemon/review_test.go` (diff scopes/path escape/bad branch/non-git/truncation, review + security runs, fenced JSON, no-changes skips provider, mode mismatch, validation table, trailing/unknown JSON); `reviewcmd/review_test.go` (fake provider end-to-end text/JSON, security footer/CWE, no-changes zero provider hits, flag/arg errors, help, secret scan).
* Also fixed trailing-JSON detection in `agentcmd/jsonschema.go` (`dec.Decode` must return `io.EOF`).

**Design decisions & invariants:**
* Review output is untrusted model data: strict decode (`DisallowUnknownFields`), enum/range/path validation before display; findings with absolute or `..` paths rejected.
* Security reviews always carry the static-scope footer in `Summary` (model-provided footer not duplicated).
* No provider call when the diff is empty (`No changes to review.`).
* Only tracked working-tree changes are diffed (untracked files, `--stack`, PR targets, `--fix` not implemented yet); diff truncated at 400 KiB (`shortcut:`).

**Deferred / remaining A6:**
* `--fix` auto-apply of non-breaking suggested replacements (permission-gated, respecting mode/toolPermission).
* `--stack` stacked-branch sequential review, `<PR#>` target.
* `/review` & `/security-review` slash commands (A7) and UI CMP-10/CMP-11 report/finding cards + line-anchored gutters.
* Review token usage/cost not yet recorded in the ledger.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `reviewcmd`. Live NeuralWatt check: `gg security-review main.go --model openai-compatible/deepseek-v4.1-flash --json` returned a valid `security-review` report with `SEC-001` SQL-injection finding tagged `CWE-89` / `A03:2021-Injection` and the scope footer.

### A6 (continued) — Stacked Review & Permission-Gated `--fix` (2026-12-23, commit `6962b39`)

**Shipped:**
* `packages/daemon/review.go` — `ReviewTarget.Stack`, `GatherStackDiffs` (base merge-base resolution: explicit `--branch` base or auto `main`/`master`/`origin/main`/`origin/master`; `rev-list --reverse base..HEAD`, max 50 commits, per-commit `git show --format= --no-color --no-ext-diff` diffs, path filter), `RunReview` sequential per-commit loop with prior-summary context, per-report validation, unique merged finding IDs (`id-<shortsha>` suffix on collision), combined summary truncated to 4096 runes; extracted `resolveReviewModel`/`runReviewDiff`.
* `packages/daemon/review_fix.go` — `BuildReviewFixEdits` (findings with `suggestedReplacement` → exact `edit_file` oldText/newText using line spans preserving CRLF/LF, bottom-up ordering per file, overlap/out-of-bounds/identical skips), `ApplyReviewFixEdits` (executes through permission-gated `ToolExecutor` `edit_file`, returns applied IDs + skip reasons).
* `packages/cli/internal/reviewcmd/review.go` — `--stack` wired to `ReviewTarget.Stack`; `--fix` builds edits and applies them via a `ToolExecutor` honoring `settings.toolPermission` (strict denies, always-proceed approves, request-review default fails closed unless a rule allows), `settings.agentMode` (accept-edits approves write_file, plan blocks via `PlanOnly`), workspace trust; text prints `Applied N fix(es), skipped M.` + reasons, JSON keeps report on stdout and prints fix summary on stderr.
* Tests: daemon stack loop/merge/context + `BuildReviewFixEdits` (CRLF, ordering, overlap/OOB/identical skips) + `ApplyReviewFixEdits` end-to-end file result; CLI `--fix` strict deny / always-proceed apply / plan block and `--stack` two-commit run with unique IDs and commit context.

**Design decisions & shortcuts:**
* `--fix` applies only `suggestedReplacement` line-range replacements (non-breaking); overlapping or stale-range findings are skipped rather than guessed. All edits go through `edit_file` permission evaluation.
* Stacked review is commit-based on Git; Jujutsu (`jj`) stacks and `<PR#>` targets are not implemented; stack limited to 50 commits (`shortcut:`).

**Remaining A6:** PR# target, slash `/review`/`/security-review` (A7), UI CMP-10/CMP-11 cards/gutters, review usage/cost ledger recording.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `reviewcmd`.

### A7.1 + A7.2 — Shared Slash Runtime & Agent Turn Events (2026-12-23, working tree)

**Shipped:**
* `packages/daemon/store.go` — `Store.UpdateConversationContextCeiling(conversationID, ceiling)` (validates 0–10M, bumps timestamps, returns updated Conversation).
* `packages/cli/internal/slashcmd/slash.go` — `Parse` (aliases: code-review, sec-review, usage, keys, undo/checkpoint, quit, new), `Dispatch` with `Env{Cwd, Stdin/Stdout/Stderr, Store, Registry, ConversationID}`. Headless core commands: `/help`, `/model [id|router]`, `/context [size|k|m]`, `/compact`, `/resume`, `/cost`, `/vault`, `/rename` (locks title), `/rewind [id] [--code-only|--chat-only|--json]`, `/permissions` (read-only rule listing across admin/global/project/shared), `/diff [--stat]` (git, unborn-HEAD fallback), `/blame`, `/review`, `/security-review`, `/exit`, `/clear`; unknown commands exit 2; `/plan` is intercepted by the agent layer.
* `packages/cli/internal/agentcmd/agent.go` — leading `/` prompt dispatch before the agent turn when `--disable-slash-commands` is not set; `/plan <task>` forces read-only `plan` mode and strips the command; `--disable-slash-commands` passes `/...` literally.
* `packages/daemon/events.go` + `agent.go` — `AgentOptions.OnEvent AgentEventFunc`, `TurnEvent` types (`turn_started`, `model_call`, `tool_call`, `tool_result`, `checkpoint`, `compacted`, `spend_warning`, `paused`, `turn_finished`), `RunTurn` wrapper emits started/finished (including error string) around `runTurn`; mid-turn events emit at checkpoints, model call completion (usage/cost), tool call/result, compaction, warnings, and spends pauses. Nil callback is a no-op.
* Tests: `slashcmd/slash_test.go` (parse aliases, help/exit/clear, model, context set/show/clear/invalid, rename lock, resume/cost delegation, permissions listing, diff + stat + bad flag, rewind list/JSON, unknown command); `agentcmd` `TestHeadlessSlashCommandsAndPlan` (`/help`, unknown slash, `/model`, literal with `--disable-slash-commands`, `/plan` plan-mode tool block, empty `/plan` error); `daemon/events_test.go` (plain turn ordering/fields, tool+checkpoint sequence, spend warning and pre-turn pause events + finished error).

**Design decisions & shortcuts:**
* Headless slash commands write directly to stdout/stderr and reuse existing `gg` command packages; TUI (A7.3) will reuse the same registry with interactive pickers.
* `/plan` is read-only plan mode only; Implementation Plan artifact + `Proceed` gate remains PRD-CAP-008 UI work.
* `/rewind` headless supports list + restore code/chat; interactive 5-mode picker and summarize flags remain TUI/follow-up.
* `/cost cap`/`reset-cap` and `/permissions` editing not wired yet.
* Events are synchronous and must not block; output strings in `tool_result` are already tool-capped.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `slashcmd`, `agentcmd`.

### A7.3–A7.5 (partial) — Bubble Tea TUI, `gg acp`, cleanup (2026-12-23, working tree)

**Shipped:**
* `packages/cli/go.mod` — added `github.com/charmbracelet/bubbletea v1.2.4` (approved TUI dependency in A7 plan).
* `packages/cli/internal/tui/tui.go` — Bubble Tea `Model` + `Control` bridge:
  * chat view with turn output, receipt, tool/model/checkpoint/spend event lines, trajectory toggle (`Ctrl+O`), history (`Up`/`Down`), draft editing, `Ctrl+D` exit, `Ctrl+C` cancel running turn, `Esc` clear, `Shift+Tab` mode cycle (`default→accept-edits→auto→plan`, updates `ToolExecutor.SetPlanOnly`), `Alt+[`/`Alt+]` Agent View overlay (list, Enter switch, Esc back).
  * interactive approval prompts (`y`/`n`/`A` always for session), compaction Ask choices (`1` Compact Now, `2` + `FROM-TO` partial range, `3` Continue), `/exit`, `/clear`/`/new`, `/model <id>`, `/resume <id>`, `/plan <task>` (temporary plan mode), other `/` commands delegated to `slashcmd` with captured output; resumed conversations show last 12 transcript entries.
  * `Run(opts)` starts `tea.NewProgram` (optional alt-screen option); tests drive `Model.Update` directly (no PTY).
* `packages/cli/internal/agentcmd/agent.go` — `-i`/`--prompt-interactive` launches TUI with initial prompt; interactive approver matrix (permission preset + dynamic mode + UI fallback), `Control.CompactionAsker`, `Control.OnEvent`, `tui.Run` wiring; `-p`/`-i` mutual exclusion; TUI callback `SetMode` toggles `ToolExecutor.SetPlanOnly`.
* `packages/daemon/tools.go` — atomic `planOnly` + `SetPlanOnly` for runtime mode cycling.
* `packages/cli/internal/acpcmd/acp.go` — `gg acp` JSON-RPC 2.0 newline-delimited stdio server: `initialize`, `session/new` (cwd must match workspace, Auto/model), `session/load`, `session/fork` (ParentConversationID), `session/prompt` (text/blocks; returns stopReason, usage, costUsd, attribution, model), `session/cancel`, server→client `session/request_permission` (allow_once/allow_always/reject) routed over response IDs, `session/update` notifications (`tool_call`, `tool_call_update`, `agent_message_chunk`) from A7.2 events; stdout protocol-only; per-session Agent with OnEvent; tests use pipe client + fake provider.
* `packages/cli/cmd/gg/main.go` — `acp` dispatch + `gg help <subcommand>` forwarding (built binary checked for `help review` and `acp --help`).
* A7.5 partial:
  * `daemon/review.go` + `reviewcmd`: `ReviewOptions.Store` records review/security-review token usage + cost in ledger (empty conversation).
  * `checkpointscmd`: `list`/`diff`/`restore`/`gc` open engine with `settings.checkpoints` `maxCount`/`retentionDays` (and skip? enabled=false still opens; note).
  * `agentcmd`: `--input-format json` reads `{"prompt","model","conversationId"}` from stdin (flags win; rejected with `-i`); `stream-json` input still rejected.
* Tests: `tui/tui_test.go` (typing/turn/history/ctrl keys, slash commands/plan restore, approvals/compaction/agent view/events), `acpcmd/acp_test.go` (full protocol flow incl. permission round trip, fork/load/unknown/error, EOF shutdown), `slashcmd` + `agentcmd` updates, `daemon` events/review ledger tests.

**Design decisions & shortcuts:**
* TUI is line-oriented Bubble Tea chat (not full-screen transcript/split panes); alt-screen flag exists in `tui.Options` but `settings.altScreenMode`/CLI toggle is not wired yet; no markdown rendering/colors (plain lines) yet.
* Agent View is an in-TUI overlay only; `gg agentview` command, `--needs-you`, and search are pending.
* ACP protocolVersion=1, newline-delimited JSON-RPC; no token streaming (one final `agent_message_chunk`), MCP server pass-through deferred; session permission requests are synchronous; `session/cancel` cancels active turn and returns `/stopReason: cancelled`.
* `ReviewOptions.Store` ledger entry has empty conversation id (global usage); review reports/CLI still don't record `ReviewReport` usage fields.
* `checkpoints.enabled=false` still lets `checkpointscmd` open engine (only engine options wired; disable skip in `gg -p`).

**Verification:** `gofmt` clean, `go vet` clean, full `go test` passes, race tests pass for `daemon`, `tui`, `acpcmd`, `slashcmd`, `agentcmd`. Built `gg` and verified `gg help review` + `gg acp --help`; no live NeuralWatt TUI/ACP session (tests use fake providers).

**Remaining A7 (tracked in STATUS):** 5-mode rewind picker + summarize flags, full-screen pickers (`/resume`, `/model`, `/permissions` editor), `keybindings.json`, alt-screen setting wiring, standalone `gg agentview`, `--server` attach, sandbox 403 marker, `gg local pull`/`serve` + VRAM badges, `--input-format stream-json`, reserved settings-key enforcement, checkpoint summarize ledger usage, A7.6 full CLI MVP gate.

### A7 remainder — Pickers, Cap/Permission Slash Editing, Agent View, Stream-JSON Input, Checkpoint Ledger (2026-12-23, commit `8c1e8a6`)

**Shipped:**
* `packages/cli/internal/tui/tui.go` — `/model` and `/resume` numbered pickers; `/rewind` checkpoint picker → 5-mode picker (`code_and_chat`, `code_only`, `chat_only`, `summarize_tail`, `summarize_prefix`) through `Options.ListCheckpoints`/`Rewind` callbacks (agentcmd builds them with `CheckpointEngine` + `ChatSummarizer` for summarize modes); `--alt-screen` flag wired from `gg -i`.
* `packages/cli/internal/slashcmd/slash.go` — `/cost cap <usd>` / `/cost reset-cap` write `spendCaps.perSessionUsd` atomically (0600 temp+rename, preserving unrelated settings); `/permissions allow|ask|deny <rule>` / `remove <rule>` edit global `permissions` arrays (rules joined across spaces, deduped, validated, preserving keys); listing/read-only manager retained.
* `packages/daemon/checkpoints.go` — `summarizeForRewind` records usage/cost in the ledger when the summarizer implements `SummarizeWithUsage` (ModelSummarizer/ChatSummarizer), covering rewind summarize tail/prefix.
* `packages/cli/cmd/gg/main.go` + `packages/cli/internal/agentviewcmd` — `gg agentview [search] [--needs-you] [--json]` lists conversations from the store; `--needs-you` = last transcript entry role user; text/JSON; wired into main/help.
* `packages/cli/internal/agentcmd/agent.go` — `--input-format stream-json` reads NDJSON `user`/`prompt` messages (joins texts), optional model/conversationId; rejects `-i`; usage text updated.
* Tests: `tui` picker/rewind test; `slashcmd` cap/reset + permission add/remove preserve settings; `agentviewcmd` list/needs-you/search/JSON/errors; `agentcmd` stream-json input/bad lines/empty; `daemon` checkpoint summarize ledger test.
* Live NeuralWatt: `gg acp` initialize → session/new → prompt (`end_turn`, cost nonzero) → EOF exit 0; `gg agentview --json` found the ACP session; built `gg help review` / `acp --help` verified earlier.

**Design decisions & shortcuts:**
* TUI pickers are numbered-input loops (not full-screen list widgets); `keybindings.json` schema/loading and `altScreenMode` settings key remain unwired (`--alt-screen` flag only).
* Slash settings writes are atomic temp+rename; no cross-process lock (`shortcut:` last-writer-wins like trust/checkpoint settings).
* `gg agentview` is a headless list; full-screen attached view deferred.
* Checkpoint summarize ledger entries use the checkpoint's conversation ID and summarizer profile pricing; `summarize_tail/prefix` only record when the summarizer exposes usage.

**Still deferred (documented in STATUS):** `--server` attach, sandbox 403 marker, `gg local pull`/`serve` + RAM/VRAM fit badges, reserved settings-key enforcement (`artifactReviewPolicy`, `allowNonWorkspaceAccess`, `sandboxProxy`, `orchestrator`), `keybindings.json`, `altScreenMode` key, Ctrl+F/F2/F4 resume shortcuts, `/model <id> [prompt]` single-turn override, project/shared permission editing, full-screen `gg agentview` attachment, interactive TUI PTY gate.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `tui`, `acpcmd`, `slashcmd`, `agentcmd`, `agentviewcmd`.

### A7 polish — TUI Theme, Keybindings, altScreenMode, One-Shot /model, Workspace Boundary (2026-12-23, working tree)

**Shipped:**
* `packages/cli/internal/tui/tui.go` — design-system styling without new deps: obsidian surfaces (`#070708`/`#141417` backgrounds for header/composer), hairline dividers (`#232329`), cobalt accent `#2F71E3` for prompts/active elements, muted `#A1A1AA` for tools/events, amber warnings, red errors, violet checkpoints, emerald success; header bar (wordmark, conversation title, model, mode); home splash ("Ask anything, @ to mention, / for actions"); boxed Approval and Compaction cards; highlighted Agent View selection; composer card; footer key hint; `NO_COLOR` / `Options.NoColor` disables ANSI codes. Added `WindowSizeMsg` width capture for divider sizing.
* `packages/cli/internal/tui/tui.go` — `keybindings.json` loader (`~/.gandhi-gravity/cli/keybindings.json`, `{"bindings":{...}}`, actions `cli.exit`, `cli.cancel`, `cli.escape`, `cli.enter`, `mode.cycle`, `trajectory`, `agentView`; invalid/missing falls back to defaults); `/model <id> <prompt>` one-shot turn override without changing session default; conversation title tracking.
* `packages/daemon/settings.go` + `agentcmd` — `altScreenMode` key (`auto|always|never|on|off`) wired for `-i` TUI (`always`/`on` enable alt screen; `--alt-screen` flag overrides).
* `packages/daemon/tools.go` + `agentcmd`/`acpcmd` — `ToolExecutorOptions.AllowNonWorkspace` backed by `allowNonWorkspaceAccess` setting: file tools reject paths outside workspace/`--add-dir` roots unless true (clear error, permission still applies).
* `packages/cli/internal/slashcmd/slash.go` — `/keybindings` prints path and file content or defaults hint; help updated.
* Tests: TUI keybindings/one-shot model/NO_COLOR test; daemon workspace boundary test; `altScreenMode` validation case.

**Design decisions & shortcuts:**
* TUI styling uses direct truecolor ANSI sequences (no Lip Gloss dependency) and respects `NO_COLOR`; markdown/colors inside message bodies are still plain text.
* `keybindings.json` schema is a project convention (`bindings` map of action→key string) since FSD names the file and actions but no JSON schema; protected defaults are used when keys are missing/empty.
* Workspace boundary enforcement happens before permission evaluation in file tools; `run_command` cwd was already root-checked.

**Remaining A7 (unchanged):** `--server` attach, sandbox 403 marker, `gg local pull`/`serve` + RAM/VRAM badges, `/resume` Ctrl+F/F2/F4 shortcuts, project/shared permission editing, full-screen live `gg agentview`, `artifactReviewPolicy`/`sandboxProxy`/`orchestrator` enforcement (feature backends pending), A7.6 interactive TUI PTY gate.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for `daemon`, `tui`, `acpcmd`, `agentcmd`.

### Portability & Reliability P0 (partial) — TUI Hardening, Config Recovery, CI Matrix (2026-12-23, working tree)

**Shipped:**
* `packages/cli/internal/tui/tui.go`:
  * `sanitizeTerminal` strips ESC/C0/C1/DEL (tabs → spaces) from all rendered lines/headers/cards/events; `truncateDisplay` uses `go-runewidth` (CJK/emoji safe) with width from `WindowSizeMsg`; `NO_COLOR` disables styling.
  * Color capability levels via `detectColorLevel` (`NO_COLOR`/`TERM=dumb` → plain; `COLORTERM=truecolor|24bit`/`WT_SESSION` → truecolor; `*256color`/xterm → 256; fallback 16-color) with `color256`/`basicColors` mappings in `paint`.
  * `Update`/`View` panic recovery wrappers (`safeUpdate`, `View` defer) keep the TUI alive and show an error line instead of crashing the process.
  * `maxTUILines = 2000` scrollback cap enforced in the `Update` wrapper; width-aware header/composer/footer/approval/compaction cards and Agent View rows.
  * `shutdown()` cancels active turn, resolves pending approval (`false`) and compaction ask (`continue`) on quit; exit key works even while an approval card is pending.
  * Keybindings loader rejects duplicate/conflicting key assignments (first action wins); missing/invalid files fall back to defaults.
* `packages/daemon/tools.go` — `mergedCommandEnv` overlays env case-insensitively on Windows (canonical uppercase compare) preventing duplicate `Path`/`PATH`; workspace boundary enforcement `AllowNonWorkspace`.
* `packages/cli/internal/acpcmd/acp.go` — per-session `runMu` serializes concurrent `session/prompt` calls for the same session.
* `packages/cli/internal/slashcmd/slash.go` — corrupted `settings.json` is renamed to `settings.json.corrupted.<unix>` and replaced with an empty doc on next write (no silent overwrite).
* `.github/workflows/ci.yml` — ubuntu/macos/windows matrix: gofmt (non-Windows), `go vet`, full tests; Linux race suite and linux/darwin/windows cross-builds.
* Tests: TUI sanitizer/width/CJK/line-cap/color-level/quit-unblocks-approval-and-ask/NO_COLOR tests + `FuzzSanitizeTerminal`; slash settings corruption backup + `FuzzParseSlash`; review `FuzzParseReviewReport`; daemon env overlay/workspace boundary tests.

**Remaining from the plan (not yet implemented; tracked in STATUS):**
* ~~Process-tree termination (Unix process groups / Windows Job Objects) for `run_command` timeouts and cancellations.~~ Implemented: `procgroup_unix.go` (`Setpgid` + kill `-pgid`), `procgroup_windows.go` (Job Object `KILL_ON_JOB_CLOSE`, `TerminateJobObject`), manual start/wait select in unsandboxed `run_command`; tested with delayed child marker.
* One global advisory-locked atomic writer for settings/keybindings/trust/models (currently per-writer temp+rename; vault mtime lock unchanged, needs security review for vault change).
* Proxy env wiring in provider clients, retry/backoff/cancellation hardening.
* Sandbox: ~~env allowlist/scrub~~ implemented (`sandboxChildEnv`: OS allowlist + `GG_*` only; tested); `--add-dir` binding and live macOS/Linux sandbox CI jobs still open.
* TUI PTY integration tests (Unix pty / Windows ConPTY), ~~draft persistence~~ implemented (`~/.gandhi-gravity/cli/drafts/<conversation>.txt`, saved on input change/submit, restored on start), markdown rendering, `/resume` shortcuts, full-screen `gg agentview`.
* ACP backpressure/write-error handling, message-size limits, token streaming.
* Structured local crash/diagnostic logs, provider retries, portable RAM/VRAM probing, P2 polish.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes across all CLI/daemon packages.

### Slice 1 — Daemon Turn Endpoint, `--server` Attach, Sandbox API Isolation (2026-12-23, working tree)

**Shipped:**
* `packages/cli/internal/servercmd/turn.go` + `server.go` — `POST /v1/turn` on the loopback `gg server` mux alongside `ConversationService`: requires `X-Gandhi-CSRF-Token` (constant-time SHA-256 compare), `Content-Type: application/json`, ≤16 MiB body, strict JSON (`DisallowUnknownFields`), method check. Request: workspace (must match server cwd canonical path), conversation/project IDs, prompt, model, mode, offline, sandbox, skipPermissions. Runtime initializes lazily (registry/vault unlock/settings/compaction/trust/permissions/checkpoints/provenance), serializes turns; per request builds permission-matrix approver (strict/always-proceed/accept-edits/auto/plan/proceed-in-sandbox/skip), optional sandbox, shell, `AllowNonWorkspace`, provenance, checkpoints. Invalid/offline/spend/compaction errors map to 400, others 500; `turnRuntime.Close` closes provenance on server shutdown.
* `packages/cli/internal/agentcmd/agent.go` — `--server` sends `gg -p` turns to a running server via `server.json` (CSRF header, workspace match, timeout via request context), reusing shared `writeTurnOutput` (text/json/stream-json, warnings, receipts). Supports `/plan` and `/model <id> <prompt>`; other slash commands require running without `--server`; rejects `-i`.
* `packages/daemon/sandbox.go`, `tools_command.go`, `agentcmd` — `server.json` added to sandbox-sensitive masked paths; sandboxed commands omit `GG_LS_ADDRESS`/`GG_CSRF_TOKEN`; combined with env scrub, local API calls from the sandbox fail with HTTP 403 (missing CSRF).
* Tests: `servercmd/turn_test.go` (CSRF 403, content-type 415, workspace 409, successful turn + persisted conversation, empty prompt/bad mode/unknown field 400, GET 405); `agentcmd` `TestHeadlessServerAttach` (text/JSON forwarding, payload fields, server error propagation, slash rejection).
* Live NeuralWatt: `gg server start` → `gg -p "..." --server --model openai-compatible/deepseek-v4.1-flash` → `SERVER-LIVE` with cost receipt → `gg agentview --json` listed the server conversation → `gg server stop`.

**Design decisions & shortcuts:**
* `/v1/turn` is an internal loopback daemon API (not a protobuf Connect service) bound to the workspace where `gg server run` started.
* Client-local overrides not forwarded to the server: `--max-spend`, `--settings`, `--add-dir`, `--agent`, `--context-size`/`--auto-compact`, `--log-file`; server uses its stored settings. TUI `--server` attach and free-form slash commands over `--server` pending (`shortcut:`).
* Turns serialize per server; client cancellation uses request context; provider cancellation depends on provider honoring context.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for CLI and daemon packages.

### Slice 2 — Sandbox Parity: Process-Tree Kill, `--add-dir` Binding, Env/Mask Coverage (2026-12-23, working tree)

**Shipped:**
* `packages/daemon/sandbox.go` — `SandboxOptions.ExtraDirs` validated canonical directories; `sensitivePathsForRoots` scans workspace + extra roots for `.env*`/`.git-credentials` (skipping `.git`, symlinks/reparse points) while keeping `sensitivePaths` wrapper; `Sandbox` stores `extraDirs` for platforms.
* `packages/daemon/sandbox_profile.go` — Seatbelt `seatbeltProfileWithRoots` allows `file-write*` subpaths for extra dirs; bubblewrap `bwrapArgsWithRoots` adds `--bind extra extra`; `runOSCommand` now starts via `processGroup` (Unix `Setpgid`, Windows Job Object) and kills the whole process tree on context cancellation/timeout instead of `exec.CommandContext` direct-shell kill.
* `packages/daemon/sandbox_darwin.go`, `sandbox_linux.go` — carry extra dirs; recompute sensitive paths across all roots; use root-aware profile/bwrap args.
* `packages/daemon/sandbox_windows.go` — `windowsSandbox` carries extra dirs; `grantAccess` grants AppContainer SID full control on each extra dir; `maskHidden` checks any root; `ensureMasked` scans extra roots; AppContainer child assigned to kill-on-close Job Object (`attachJobToHandle` in `procgroup_windows.go`), timeout/cancel uses `TerminateJobObject` with `TerminateProcess` fallback.
* `packages/cli/internal/agentcmd/agent.go` — passes resolved `--add-dir` roots to `NewSandbox`.
* `.github/workflows/ci.yml` — installs `bubblewrap` on Ubuntu runners so Linux live sandbox tests run (skip visibly if namespaces unavailable).
* Tests: `TestSandboxExtraDirsProfilesAndSensitiveScan` (Seatbelt write subpath, bwrap bind args, extra `.env` masking, invalid extra dir), `TestSandboxExtraDirAccessLive` (live AppContainer reads file in extra dir on Windows; skips if unavailable).

**Design decisions & shortcuts:**
* Extra directories are writable in the sandbox (mirroring `--add-dir` boundary) and their `.env*` files are masked; home secrets still masked globally.
* Windows AppContainer ACL edits remain persistent on disk (documented earlier); unmask/cleanup helper still pending.
* `runOSCommand` shared by Seatbelt/bubblewrap; Windows AppContainer path uses its own Job Object assignment rather than `exec.Cmd`.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for CLI and daemon packages; live Windows AppContainer extra-dir test passes.

### Slice 3 — Locked Atomic Config Writes, Vault OS Locks, Ledger Reconciliation (2026-12-24, commits `c5047cc` + working tree)

**Shipped:**
* `packages/daemon/configio.go`, `configio_unix.go`, `configio_windows.go` — `WithFileLock` (OS advisory locks: `flock`/`LockFileEx`, 3s deadline returning `ErrConfigLocked`), `AtomicWriteFile` (0600 temp+fsync+rename), `UpdateJSONFile` (locked read-modify-write preserving unknown keys; corrupt JSON renamed to `path.corrupted.<unix>` and recreated).
* `packages/cli/internal/slashcmd/slash.go` — `/cost cap|reset-cap` and `/permissions` edits use `daemon.UpdateJSONFile` (removed local last-writer-wins writer).
* `packages/daemon/trust.go` — trust writes acquire the config lock and use atomic write; corrupt trust file still fails closed.
* `packages/daemon/models.go` — `saveLocked` uses lock + atomic write; `shortcut:` load-modify-save across separate processes can still lose updates.
* `packages/daemon/ledger.go` — `ReconcileConversationCost(id)` / `ReconcileCostSummaries()` recompute conversation cost aggregates from ledger rows (repair crash between ledger insert and conversation update).
* `packages/cli/internal/tui/tui.go` — corrupt `keybindings.json` backed up to `.corrupted.<unix>` and defaults used.
* `packages/vault/vault.go`, `lock_unix.go`, `lock_windows.go` — `acquireFileLock` now uses OS advisory locks (`flock`/`LockFileEx`) instead of lock-file mtime heuristic; kernel releases lock on process exit (security-sensitive change — **requires `/security-review` before merge**).
* Tests: `configio_test.go` (20 concurrent locked JSON increments, corrupt backup/recreate, ledger reconciliation); existing trust/models/vault/slash tests pass.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for daemon/tui/slashcmd.

**Remaining from plan (Slice 4+):** provider proxy env tests/docs + retry/backoff, ACP write-error/backpressure, TUI PTY harness/crash logs, portable RAM/VRAM probing, `/resume` shortcuts, full-screen agentview, sandbox CI live verification, UI B1+.

### Slice 4 — Provider Retries & ACP Hardening (2026-12-24, working tree)

**Shipped:**
* `packages/vault/chat.go`, `chat_openai.go`, `chat_anthropic.go` — `doChatRequest`: bounded retries (3 attempts) on 429/502/503/504 with exponential backoff (`chatRetryBaseDelay`, 200ms default), capped `Retry-After` (≤2s), request body replay via `GetBody`, context-aware waits; network errors are not retried (non-idempotent POST assumption). Proxy env note: default `http.Client` transport (`http.DefaultTransport`) already honors `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`; custom injected clients own their transport policy.
* `packages/cli/internal/acpcmd/acp.go` — 4 MiB max NDJSON message size (`maxACPMessageBytes`), bounded concurrent request handlers (32-slot semaphore with 5s busy timeout), write-error detection via `failed` flag (subsequent sends suppressed, Run exits 1), `WaitGroup` waits for handlers after EOF/cancel; `session/cancel` unchanged.
* Tests: `vault/chat_test.go` `TestChatRetriesTransientStatuses` (429→503→200 success and exhausted 3 attempts error); `acpcmd/acp_test.go` `TestACPOversizedMessageRejected` (oversized line exits 1).

**Verification:** `gofmt` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes for vault/acpcmd/daemon.

**Remaining from plan (not done in this turn):** Slice 5 (TUI PTY harness, structured local crash logs across surfaces, `/resume` Ctrl+F/F2/F4 shortcuts, project/shared permission editing, full-screen live `gg agentview`), explicit proxy env tests/docs, portable RAM/VRAM probing/local pull/serve, hosted macOS/Linux sandbox live verification, CLI MVP gate checklist, and UI MVP B1–B5.

### Slice 5 — TUI Markdown/Safe Rendering, Resume Shortcuts, Permission Scopes, Run State, Full Agent View, Crash Logs, PTY Test (2026-12-24, working tree)

**Shipped:**
* `packages/cli/internal/tui/markdown.go` — `renderMarkdown`: headings/bullets/quotes simplified, fenced code wrapped/indented, inline code backticks removed, HTML tags stripped, links rendered as `label (url)` only for http/https/mailto/relative (javascript/data blocked), all lines sanitized; integrated into assistant turn output and muted styling for code lines. Tests cover unsafe markdown/escape stripping/wrapping.
* `packages/cli/internal/tui/tui.go` — Agent View keys `F2` inline rename (locks title), `F4` delete with y/n confirm, `Ctrl+F` workspace/project grouping; keybindings actions `resume.rename`/`resume.delete`/`resume.group`; panic recover paths now write crash logs; `Options.Input/Output` allow injected TUI IO for PTY tests.
* `packages/cli/internal/slashcmd/slash.go` — `/permissions [global|project|shared] allow|ask|deny|remove <rule>` writes scoped files via `daemon.UpdateJSONFile` (workspace trust warning for project/shared); tests for project/shared add/remove and invalid scope.
* `packages/daemon/store.go` — `SetConversationRunState`; `Agent.RunTurn` marks conversation `running` and resets `idle` via defer (including pause/error paths); tests.
* `packages/cli/internal/agentviewcmd` — full-screen Bubble Tea Agent View when TTY (1s live poll, status `running`/`needs-you`, Up/Down, Enter launches `gg -i "" --conversation <id>` via `tea.ExecProcess`, F2/F4/Ctrl+F, Esc/q quit); `--plain`/non-TTY/`--json` keep headless behavior. Agentcmd now allows empty `-i ""` to open a conversation interactively without an initial prompt.
* `packages/cli/internal/diag` — structured redacted JSON-line crash log (`GG_CRASH_LOG` override or `~/.gandhi-gravity/cli/crash.log`, 0600, timestamp/component/panic/stack, sk-/Bearer redaction); wired into TUI Update/View recover, ACP request handler recover, server `/v1/turn` recover; test verifies redaction/appending.
* `packages/cli/internal/tui/pty_unix_test.go` — Unix-only PTY smoke test using `github.com/creack/pty` (test-only dependency; start TUI, type prompt, see rendered Markdown output, Ctrl+D exit); owned driver output in `Options.Input/Output`. Compile-checked for linux/amd64; skipped on Windows. CI cross-builds pass.
* `go.mod` — added `github.com/creack/pty v1.1.24` to CLI module for Unix test builds.

**Decisions:**
* Agent View Enter launches the real TUI on the shared store (approved choice); live in-turn updates come from polled `run_state`/transcript, not streaming.
* LiteRT artifacts/OS RAM/VRAM probes intentionally excluded per user decision; `gg local` remains status/discover only.
* Crash logs are local-only and contain no telemetry; secrets are pattern-redacted (sk-/Bearer).

**Remaining (tracked in STATUS):** automated Windows ConPTY test (manual checklist instead), UI MVP B1–B5, hosted Unix sandbox live verification.

**Verification:** `gofmt -l packages` clean; `go vet` clean; full `go test` passes; `CGO_ENABLED=1 go test -race` passes across CLI/daemon; Linux test binary for PTY smoke compiles; linux/amd64 + darwin/arm64 cross-builds pass.

---

## Final Verification Snapshot & Handoff (2026-12-23)

Verified on `dev` at commit `6b0b429` (Go 1.27.5, Git 2.47.1, Windows 11 with gcc 16.2 via w64devkit):

* `gofmt -l packages` → clean.
* `go vet ./packages/proto/... ./packages/vault/... ./packages/cli/... ./packages/daemon/...` → clean.
* `go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...` → all packages pass (vault, cli internal: agentcmd, checkpointscmd, conversationscmd, costcmd, modelscmd, servercmd, trustcmd, vaultcmd; daemon).
* `CGO_ENABLED=1 go test -race -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...` → all pass (no data races reported).
* `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ...`, `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ...`, `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ...` (all four modules) → all compile. Note: set `CGO_ENABLED=0` explicitly when cross-compiling from Windows; otherwise Go may try to invoke `gcc` for `runtime/cgo`.
* `go mod verify` inside `packages/proto`, `packages/vault`, `packages/cli`, `packages/daemon` → all modules verified.

**Handoff notes for the next agent:**
* Read `AGENTS.md` (rules) → `STATUS.md` (what is Done/On it/To do) → `docs/IMPLEMENTATION.md` §2 for the relevant slice's invariants and `shortcut:` items before editing.
* Setup/prerequisites are documented in `README.md` and `AGENTS.md` §1. Tests are hermetic (temp HOME, fakes); no credentials/network required. `go test ./packages/...` does not work from the root — name the module paths explicitly.
* Working tree is clean except untracked `.claude/` (local harness config, intentionally not committed).
* Known environment limits: live OS sandbox execution was only possible on Windows AppContainer (macOS Seatbelt / Linux bubblewrap need live runtime verification on those hosts); real OS keyring integration is untested (tests use a fake keyring).
* Next planned slices and MVP gates: see **`STATUS.md` §5** (source of truth for the roadmap) and §4 below. Next slice is PRD-OSS-005 spend circuit breakers; CLI MVP gate after A1–A7; UI MVP gate after B1–B5.

## 3. Conventions for New Slices

* One vertical slice / requirement ID per commit/PR, headlessly testable.
* Never leak secrets into metadata, errors, logs, output, fixtures, or disk; add a test that scans outputs/files when touching secrets.
* Security-sensitive packages (§3.5 of AGENTS.md) require `/security-review` before merge.
* After finishing a slice: update §2 of this file with the template above (PRD ID, date, commit, shipped, decisions/invariants, tests, deferred/shortcuts) and refresh AGENTS.md §2 status if needed.

## 4. Planned Next Order

1. ~~Daemon unified store + `ConversationService` (PRD-CAP-001)~~ — done (`0592cde`).
2. ~~Model registry + provider normalization adapters + token/cost ledger (PRD-MOD-001, PRD-OSS-004)~~ — done (`f9a1649`).
3. ~~Permission engine (`Deny > Ask > Allow`) (PRD-SEC-001)~~ — done (`2ebf10d`).
4. ~~Built-in tool loop (`read_file`, `write_file`, `edit_file`, `run_command` through the permission engine + configurable execution shell)~~ — done (`05edf38`).
5. ~~Shadow-tree 5-mode checkpoints (PRD-CAP-005)~~ — done (`cea9741`).
6. ~~CLI headless `gg -p` + provider tool-calling / agent turn loop~~ — done (commit `ff14703`).
7. ~~Workspace Trust (Restricted Mode) + OS kernel sandboxing (PRD-SEC-002)~~ — done (commit `deb26a3`).
8. ~~`gg server` + CLI management commands (`gg models`, `gg cost`, `gg checkpoints`, `gg conversations`, `-c` resume)~~ — done (`f5e7bea`); daemon attachment/env injection still deferred.
9. ~~`Auto` complexity routing + local GPU concurrency governor (PRD-MOD-002/004)~~ — done (`33bac89`, heuristic + per-process governor; settings/CLI wiring deferred).
10. ~~Context/compaction policy + pinned global rules (PRD-MOD-003)~~ — done (`d13b966`); interactive Ask prompt and `/compact` still deferred.
11. ~~**A1:** PRD-OSS-005 spend circuit breakers — `spendCaps`, `--max-spend`, `GG_MAX_SPEND_USD`, clean pause/resume~~ — done (`2888477`); monthly/token ceilings + banner remain open.
12. ~~**A2:** context/compaction/router gaps — Ask choices, summary usage in ledger + `state.summary`, Auto FSD §7.5 inputs + `openrouter/auto` slot delegation~~ — done (`ef09f97`; `/compact` slash waits on A7).
13. ~~**A3:** settings + flags parity~~ — done (`e043bc2`, `ab97962`); leftovers (`--server` attach, input formats, reserved-key enforcement, `GG_LOCAL_MAX_CONCURRENCY`, sandbox add-dir) moved to A4/backends.
14. ~~**A4:** daemon/security gaps~~ — partial committed (`10a0ba2`, `367fd44`, `b9bc442`); remaining — `gg server` attach (`--server`), sandbox 403 marker, `gg local pull`/`serve`/VRAM badges, Unix sandbox live + real keyring verification, Restricted Mode gating for remaining loaders.
15. ~~**A5:** Agent Blame provenance backend~~ — complete (`33b41f5`, `1c42abd`); remaining non-backend `/blame` slash (A7), UI popover + auto notes on commit.
16. ~~**A6:** `/review` & `/security-review` backend~~ — done (`8fb3434`, `6962b39`): engine, finding schema, uncommitted/path/`--branch`/`--stack`, permission-gated `--fix`, CLI text/JSON, security scope footer. Remaining — PR target, slash/UI rendering, review cost ledger.
17. ~~**A7:**~~ substantially complete (`9320eea`, `8c1e8a6`): slash runtime, events, Bubble Tea TUI + pickers + 5-mode rewind, `gg acp`, `gg agentview`, review/checkpoint ledger usage, JSON + stream-json input, help forwarding, slash cap/permission editing. Still deferred — `keybindings.json`/altScreenMode key, `--server` attach, sandbox 403 marker, `gg local pull`/`serve`/VRAM badges, reserved settings-key enforcement, full-screen agent view, interactive TUI PTY gate.
18. **UI MVP path:** B1 `packages/ui` theme tokens + `CMP-01..18` / `MNU-01..27` (may start in parallel) → B2 `packages/desktop` + `packages/web-remote` wired to `gg server` → B3 onboarding + dual-layout conversation workspace → B4 Settings catalog → B5 side panel (review/blame/files/artifacts) → **UI MVP test gate**.
19. **Post-MVP backlog:** multi-agent (`/swarm`, `/boost`, `/teamwork`, `/run-workflow`, `/goal`), Remote Control/`gg relay`/SSH/WSL, browser/voice/multimodal, customization ecosystem (`gg mcp`, `gg plugin`, skills/hooks/marketplaces), automations, generative UI, `/fork` + split panes + `/btw`, auto-updater/OTLP/MDM policy/CI, Standalone IDE + extensions + Python SDK.

Full slice details, dependencies, and gate definitions live in `STATUS.md` §5.1–§5.5.

---

## Post-Slice 5 Batch — Security Fixes, CLI MVP E2E Gate & TypeScript Toolchain (2026-12-24)

**Requirement refs:** PRD-SEC-001, PRD-SEC-002, FSD §1.2/§3.2/§5.2/§6.2, Stitch/design system (B1 theme tokens), AGENTS.md §6 Gate 2/4/6.

**Shipped:**
* **Security review fixes (both findings):**
  * `/v1/turn` on `gg server` no longer accepts the client-supplied `skipPermissions` field and only permits `mode` `default` or `plan`; the server approver is driven by server settings/preset only. `gg -p --server` rejects `--dangerously-skip-permissions` and non-default/plan `--mode` before any request is sent. Regression tests in `packages/cli/internal/servercmd/turn_test.go` and `packages/cli/internal/agentcmd/agent_test.go`.
  * Sandboxed `run_command` children now pass through an allowlist: required OS variables, the existing sandbox allowlist, and exactly four `GG_*` coordination vars (`GG_LS_ADDRESS`, `GG_CSRF_TOKEN`, `GG_CONVERSATION_ID`, `GG_PROJECT_ID`). `GG_VAULT_PASSPHRASE_FILE` and unknown/arbitrary `GG_*` values are scrubbed. `sensitivePathsForRoots` also masks the resolved passphrase file path when it is a regular non-reparse file. Regression tests in `packages/daemon/sandbox_profile_test.go`.
* **Slice 5G formal CLI MVP gate:** new standalone Go module `tests/e2e` (added to `go.work`) with hermetic `TestCLIMVPFlow`. The test builds `gg` to a temp dir, runs against an in-process fake OpenAI-compatible `httptest` provider (key never real; temp HOME/passphrase/git workspace), and walks: `vault add` → `models add`/`router` → headless JSON turn → trust + tool turn writing a file → `gg blame --json` provenance → `gg review --json` and `gg security-review --json` → `gg conversations list --json` → `gg cost --json` → `gg acp` initialize/session/new/prompt → `gg agentview --json` → `gg server start`/`-p --server`/`stop` → `--input-format stream-json`.
* **Explicit proxy env test + docs:** `packages/vault/TestChatHonorsProxyEnv` runs the check in a fresh subprocess (Go caches proxy env process-wide) and asserts an `HTTP_PROXY` request reaches the proxy for the provider URL. Documented `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY` behavior in README.
* **TypeScript toolchain ready for UI:** root `package.json` with npm workspaces (`packages/ui`, planned `desktop`/`web-remote`) and `ui:test`/`ui:typecheck` scripts; `tsconfig.base.json` (strict, ES2022/Bundler); `packages/ui` package (`@gandhi-gravity/ui`, React 18 peer, TypeScript 5.6, Vitest 2.1) with `src/theme/tokens.ts` semantic `ThemeTokens`, default obsidian/cobalt palette from `specs/gandhi_gravity_design_system.md`, `relativeLuminance`/`contrastRatio`, and `src/theme/tokens.test.ts` WCAG AA checks. `.gitignore` covers `node_modules/`, `dist/`, `*.log`; `package-lock.json` committed.

**Decisions:**
* Server turn endpoint authorization stays strictly server-side; remote/CLI callers cannot escalate permissions or skip approval modes.
* Proxy behavior relies on Go's default transport; custom injected clients still own transport policy.
* `packages/ui` starts with tokens + tests only (B1 scaffold); no primitives yet so design-system rules remain enforceable.

**Manual Windows TUI/ConPTY checklist (Automated Windows ConPTY test not run in CI):**
1. In Windows Terminal, `gg -i` starts the styled TUI with colored header/composer and wraps at terminal width.
2. `/model`, `/resume`, `/rewind` pickers navigate with arrows/Enter; Esc cancels; `/rewind` shows all 5 modes.
3. An approval card accepts `y`/`n`/`A`; pressing Ctrl+C while an approval is pending exits cleanly without hanging.
4. Agent View overlay/screen responds to F2 rename, F4 delete-confirm, Ctrl+F grouping; `/keybindings` lists actions; `--alt-screen` uses alternate screen.
5. Resizing the window redraws without panic; `NO_COLOR=1` disables ANSI color; forced panic writes a redacted line to `~/.gandhi-gravity/cli/crash.log`.
6. `gg agentview` Enter launches the TUI on the selected conversation; `gg agentview --plain` renders the headless table.

**Verification (2026-12-24):** `gofmt -l packages tests` clean · `go vet ./packages/proto/... ./packages/vault/... ./packages/cli/... ./packages/daemon/... ./tests/e2e/...` clean · `go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/... ./tests/e2e/...` pass · `CGO_ENABLED=1 go test -race -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...` pass · cross-builds linux/amd64, darwin/arm64, windows/amd64 for proto/vault/cli/daemon/tests-e2e pass · `npm run ui:test` 2/2 pass · `npm run ui:typecheck` pass.

**Deferred / remaining:** automated Windows ConPTY test, hosted macOS/Linux live sandbox verification, UI MVP B1 primitives/themes loader and B2–B5. `shortcut:` server/model load-modify-save remains advisory-locked at save only (pre-existing).
