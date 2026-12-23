# Gandhi Gravity — Development Status Matrix

Read this file with `AGENTS.md` and `docs/IMPLEMENTATION.md`. **`specs/` is the single source of truth** (PRD `specs/gandhi_gravity_prd.md`, FSD `specs/gandhi_gravity_fsd.md`, UI components `specs/gandhi_gravity_stitch_ui_components.md`, design system `specs/gandhi_gravity_design_system.md`). `AGENTS.md` holds the non-negotiable rules and invariants; `docs/IMPLEMENTATION.md` holds the detailed per-slice decisions, tests, and `shortcut:` notes. This file maps implementation status onto every spec requirement, feature, command, flag, tool, and UI component, and carries the next-step roadmap and MVP gates in §5.

**Branch:** `dev` · **Last updated:** 2026-12-24 · **Latest verified code commit:** `fe1be78` + 2026-12-24 working tree batch (security fixes, 5G gate, TS scaffold)

**Verification snapshot (2026-12-24, latest):** `gofmt -l packages tests` clean · `go vet` clean across proto/vault/cli/daemon/tests-e2e · full `go test` passes incl. explicit proxy env test, security regression tests, and formal `tests/e2e` CLI MVP gate · `CGO_ENABLED=1 go test -race` passes across vault/cli/daemon · cross-builds linux/amd64, darwin/arm64, windows/amd64 ok for proto/vault/cli/daemon/tests-e2e · `npm run ui:test` (2 tests) and `npm run ui:typecheck` pass · 18/18 live NeuralWatt E2E checks pass (vault test, explicit/auto turns, tools, blame, review, security-review, spend pause/resume, json-schema, stream-json/log redaction, local status, server lifecycle). Earlier baseline: `gofmt -l packages` clean · `go vet` clean on all modules · `go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...` pass · `CGO_ENABLED=1 go test -race ...` pass · `CGO_ENABLED=0` cross-builds for linux/amd64, darwin/arm64, windows/amd64 pass · `go mod verify` passes in all four modules. Sandbox live confinement is exercised on Windows AppContainer only; macOS/Linux backends are compile-checked + unit-tested (live sandbox tests skip when `sandbox-exec`/`bwrap` is unavailable).

## Status legend

| Status | Meaning |
| :--- | :--- |
| **Done** | Every acceptance criterion in the spec is implemented and covered by headless Go tests (`go test` green). Remaining UI-only wiring is tracked separately in the UI sections. |
| **On it** | Partially implemented: some code/tests exist, but one or more **non-UI** acceptance criteria in the spec are not complete. The note names the exact gap. |
| **To do** | Not started. |

Status rows mirror the spec tables in order. Where a spec heading and its table disagree, the table rows are tracked here verbatim (see the footnotes under §3.3, §3.4, and §3.6).

Stack: Go for `packages/proto`, `packages/vault`, `packages/daemon`, `packages/cli` (and planned `packages/relay`); TypeScript toolchain scaffolded at the workspace root (`package.json`, `tsconfig.base.json`, npm workspaces, Vitest) with `packages/ui` theme tokens started; `packages/desktop`, `packages/web-remote`, `packages/extensions` still to do. `tests/e2e` is a standalone Go module for the CLI MVP gate. No native mobile apps (out of scope; desktop web browsers only).

When finishing a slice: update this file's affected rows **and** add an entry to `docs/IMPLEMENTATION.md` (AGENTS.md §6 Gate 6).

---

## 1. Packages / Repository Layout

| Package / Directory | Status | Notes |
| :--- | :--- | :--- |
| `packages/proto` | Done | Connect RPC protos for `VaultService` + `ConversationService`, generated Go + Connect bindings, `schemas/models.schema.json`, `schemas/permissions.schema.json`, `schemas/review_findings.schema.json`. Settings/ACP/Remote-Control protos not yet. |
| `packages/vault` | Done | Encrypted vault, keyring, masking, provider probes/catalog, OpenAI-family + Anthropic chat adapters with tool calling. Missing adapters listed under PRD-OSS-002/PRD-MOD-002. |
| `packages/daemon` | On it | Store, service, models, ledger, permissions, trust, sandbox, tools, checkpoints, agent, settings. Review engine, blame, MCP, cron sidecars, OTLP, etc. not started (see §7–§8). |
| `packages/cli` | On it | Working: `gg -p` (with `-c`), `vault`, `trust`, `server`, `models`, `cost`/`usage`, `checkpoints`, `conversations`. Remaining subcommands listed in §3.1. |
| `packages/relay` | To do | Stateless outbound E2EE relay daemon (`gg relay`). |
| `packages/ui` | On it | TS/Vitest workspace scaffold + semantic `ThemeTokens` (`src/theme/tokens.ts`, default obsidian/cobalt palette, luminance/contrast helpers, WCAG AA tests). 18 canonical primitives, themes loader, and menus still to do. |
| `packages/desktop` | To do | Thin desktop shell. |
| `packages/web-remote` | To do | Bundled static Remote Control web client. |
| `packages/extensions` | To do | VS Code / ACP IDE extension bridges. |
| `packages/sdk-python` | To do | `gandhi-gravity` Python SDK. |
| `tests/e2e` | To do | Cross-surface integration, checkpoint, sandbox & security tests (only package-level tests exist today). |

---

## 2. PRD Requirements (`specs/gandhi_gravity_prd.md`)

### 2.1 OSS — Governance, Vault & Economics

| ID | Requirement | Status | Notes |
| :--- | :--- | :--- | :--- |
| PRD-OSS-001 | Apache-2.0 open-source distribution & reproducible builds | On it | `LICENSE` (Apache-2.0), `go.work`, per-package modules, `.github/workflows/ci.yml` (ubuntu/macos/windows: gofmt, vet, tests; Linux race + cross-builds). Reproducible builds/release checksums/signed artifacts pending. |
| PRD-OSS-002 | Universal multi-provider BYOK connectivity | On it | Vault supports all listed providers (key storage/probes) with hot reload; chat adapters exist only for OpenAI-compatible family + Anthropic. Missing chat/catalog adapters: `google-genai`, `azure-foundry`, `vertex-ai`, `aws-bedrock`, `litert-lm`; no explicit Anthropic-compatible custom gateway type; UI key manager pending. |
| PRD-OSS-003 | Encrypted local key vault & full lifecycle | Done | `packages/vault` + `gg vault add/list/edit/test/rotate/remove/unlock/lock` (`edit` supports label, base URL, custom headers, and `--enable|--disable`; `test` reports validity and latency). OS keyring unit-tested with fake; real keyring untested; Desktop/Web vault UI pending. |
| PRD-OSS-004 | Zero-quota PAY-AS-YOU-GO token ledger | Done | `cost_ledger.sqlite` stores input/output/reasoning/cache-read/cache-write tokens, `ComputeCostUSD`, provider-reported cost diagnostics, `gg cost` (`usage`) prints INPUT/OUTPUT/REASONING/CACHED/USD/entries. Remaining: non-USD user-currency conversion and the Context & Cost Ring UI (PRD-CAP-006). |
| PRD-OSS-005 | Optional local spend circuit breakers | On it | Off by default. Implemented USD caps `spendCaps.{perTurnUsd, perSessionUsd, dailyUsd}` (FSD §5.2), `--max-spend` / `GG_MAX_SPEND_USD` ephemeral session-cap override, soft warnings at 80% (`spendWarnings` in `TurnResult` + stderr), hard pause before further provider calls/tools with `ErrSpendCapPaused` (`SpendCapPauseError`: scope, cap, spent, resume hint); per-turn, per-conversation (session), and rolling 24h scopes. Gaps: PRD's rolling-monthly scope and token-ceiling option are not in the FSD §5.2 schema/not implemented; interactive `Resume / Adjust Cap` banner (CMP-08) and `/cost cap|reset-cap` slash pending. |
| PRD-OSS-006 | Zero-default telemetry & self-hosted OTLP | On it | Invariant holds: no telemetry code exists and nothing is sent by default. Opt-in OTLP exporter (`GG_OTEL_EXPORTER_OTLP_ENDPOINT`) not implemented. |

### 2.2 MOD — Models, Local Runtimes & Routing

| ID | Requirement | Status | Notes |
| :--- | :--- | :--- | :--- |
| PRD-MOD-001 | Editable model registry & full parameter control | Done | `models.json` schema + strict validation, catalog sync preserving edits, `gg models list/add/edit/sync/router`. Per-conversation composer overrides and the Settings "Models & Parameters" UI (FSD §5.1) pending. |
| PRD-MOD-002 | 100% locally runnable inference & hardware governor | On it | Local provider adapters (`ollama`, `lmstudio`, `vllm`, `litert-lm` store/probe), `--offline` blocking, process-wide `LocalGPUGovernor` (default 1), `settings.localMaxConcurrency` and `GG_LOCAL_MAX_CONCURRENCY` wired in `gg -p`; `gg local status|discover` probes Ollama/LM Studio/vLLM/llama-server. Missing: **`llama.cpp`/`llama-server`** runtime support, LiteRT specifics, RAM/VRAM detection badges (*Fits in VRAM* / *Partial Offload* / *Too Large*), `gg local pull`/`serve`, UI Local Runtimes manager. |
| PRD-MOD-003 | User-controlled context size & compaction policy | Done | Ceiling precedence, `auto`/`ask`/`off` modes (50–95%), dedicated `compactionModel`, pinned `AGENTS.md`/`GANDHI.md` never evicted, `--context-size`, `--auto-compact`, env vars, settings.json read, `gg conversations compact`. `Ask Before Compacting` now offers **Compact Now / Summarize Partial Range / Continue Without Compacting** via `CompactionAsker` (interactive on a `gg -p` TTY; non-TTY still pauses with `ErrCompactionPause`); summary usage is recorded in the cost ledger and `state.summary` is updated. Remaining: UI slider/popover and partial range picker UI (headless `/compact` slash works). |
| PRD-MOD-004 | `Auto` smart model router | Done | 4-slot mapping (`fast`, `coding`, `reasoning`, `localPrivate`), deterministic classifier using FSD §7.5 inputs (prompt signals, slash command, estimated token length, tool history, diff presence, stack traces), offline→local selection, `Auto -> <model>` attribution; `openrouter/auto` delegation is supported by mapping a slot to an `openrouter/auto` profile. Remaining: UI model picker at top (UI section). |
| PRD-MOD-005 | Cross-provider `Orchestrator` pairing | To do | `--model orchestrator` currently returns `ErrUnsupportedModelRef`; planner/executor pairing + escalation not built. |
| PRD-MOD-006 | Pluggable multimodal adapters (voice/image/web search) | To do | Not started. |

### 2.3 CAP — Core Product Capabilities

| ID | Requirement | Status | Notes |
| :--- | :--- | :--- | :--- |
| PRD-CAP-001 | Unified shared local store across App, CLI & extensions | On it | SQLite + JSONL under `~/.gandhi-gravity/data/`, `ConversationService`, `gg -c` resume. `DeleteConversation` now removes checkpoint rows and best-effort deletes orphan shadow refs (`ab97962`+A4). Child env (`GG_LS_ADDRESS`, `GG_CSRF_TOKEN` from server state; `GG_CONVERSATION_ID`, `GG_PROJECT_ID` per turn) is injected into `run_command` children. Gaps vs FSD §1.2: 403 inside terminal sandbox (marker) pending; Desktop/IDE/ACP consumers still to build. |
| PRD-CAP-002 | Unrestricted dual interface layouts | To do | Desktop UI not started. |
| PRD-CAP-003 | Rich prompt prefixes, `@` mentions & lockable organization | On it | Lockable conversation titles (`titleLocked`) implemented in store/API. Missing: `/` commands, `@` mentions, media/zip attachments, `!` bash/`?` overlay, drafts, queued prompts. |
| PRD-CAP-004 | Universal search & command palette | To do | Not started. |
| PRD-CAP-005 | 5-mode atomic file + chat checkpointing & partial compaction | Done | Private shadow git store, auto pre-turn/pre-mutating-tool snapshots, all 5 rewind modes + diff preview + retention (engine), `gg checkpoints list/diff/restore/gc` matching FSD §3.1. Remaining: summarize modes (4)/(5) have no CLI/slash entry point yet (FSD exposes them via `/rewind` and `MNU-26`); UI picker pending. Delete cleanup landed (checkpoint rows removed, best-effort shadow ref delete/GC). |
| PRD-CAP-006 | Live context & cost ring + `/btw` side questions | To do | Not started. |
| PRD-CAP-007 | Conversation forking, split panes & Connect RPC | On it | CSRF-protected `ConversationService` Connect HTTP+JSON API implemented. Missing: `/fork`, worktree fork, split panes, composer pill. |
| PRD-CAP-008 | Structured artifacts, plan gates & inline feedback | On it | `brain/<id>/` directory lifecycle only. Missing: artifact CRUD, plan gates, comments, image region annotations. |
| PRD-CAP-009 | Generative UI (`/generative_ui`) | To do | Not started. |
| PRD-CAP-010 | Multi-VCS review pane & AI commit workflow | To do | Not started. |
| PRD-CAP-011 | `/review` & `/security-review` pipelines | On it | `packages/proto/schemas/review_findings.schema.json`, `daemon.RunReview`/`GatherReviewDiff`/`ParseReviewReport`/`ValidateReviewReport` (finding schema + bounds, mode match, security scope footer), headless `gg review` / `gg security-review [path] [--branch <base>] [--model <id>] [--json]` (default uncommitted + path + branch scopes). `--stack` sequential `base..HEAD` commit review (unique IDs, prior summaries context), `--fix` permission-gated edit_file application of `suggestedReplacement` (respects toolPermission/agentMode/plan); slash bridge live in headless `gg -p` (`/review`, `/security-review`). Remaining: `<PR#>` target, interactive slash/TUI rendering, line-anchored gutter cards + in-thread report card (CMP-10/11 UI), review usage/cost ledger recording. |
| PRD-CAP-012 | Agent Blame causal provenance | On it | `data/blame/provenance.sqlite` store, `write_file`/`edit_file`/approved `run_command` shell-patch hunk capture with normalized line hashes + prompt excerpt (≤280) / reasoning digest (≤500), shifted-line matching, `agentBlame.enabled` gating, and `gg blame <file> [--lines L1-L2] [--json]`. `refs/notes/gandhi-blame` sync/read (`gg blame --sync-notes <commit>` when `agentBlame.gitNotes=true`; `gg blame` merges notes) and `git blame --porcelain -w -C` orig-line tie-break integrated. Slash `/blame` works headless. Remaining: automatic notes write during Review-pane commit (A6/UI), interactive `/blame` TUI, `MNU-27` UI gutter/popover. |
| PRD-CAP-013 | Jupyter notebook preview & output-stripped diffs | To do | Not started. |
| PRD-CAP-014 | Standalone IDE modalities | To do | Not started. |
| PRD-CAP-015 | Built-in browser & sandboxed browser subagent | To do | Not started. |
| PRD-CAP-016 | Two-way live voice & SSH dictation | To do | Not started. |
| PRD-CAP-017 | Unlocked multi-agent orchestration | To do | `/swarm`, `/boost`, `/teamwork`, `/run-workflow`, `/goal`, `/grill-me`, `/learn` not started. Agent turn loop is single-agent. |
| PRD-CAP-018 | Timers & local background automations | To do | Not started. |
| PRD-CAP-019 | Outbound multi-device remote control | To do | Local `gg server` loopback daemon exists; no Ed25519/X25519 E2EE bridge, pairing, relay transport, or web client. |
| PRD-CAP-020 | Connect over SSH, WSL & headless/ACP | On it | Headless `gg -p` with JSON/`--json-schema`/stream-json output, JSON input, tools, offline, sandbox, `-c` resume; `gg acp` stdio server (initialize, session/new|load|fork|prompt|cancel, permission requests, PAYG usage/cost metadata, Auto mode); `-i` interactive Bubble Tea TUI. Missing: SSH provisioning, WSL mode, ACP streaming/MCP servers. |
| PRD-CAP-021 | Open customization ecosystem & importers | On it | Pinned global `~/.gandhi-gravity/config/AGENTS.md` / `GANDHI.md` rules loaded per turn. Missing: workspace `.agents/`, skills, plugins, hooks, MCP, themes, marketplaces, importers. |

### 2.4 LIFE / SEC / GOV / NFR

| ID | Requirement | Status | Notes |
| :--- | :--- | :--- | :--- |
| PRD-LIFE-001 | Zero-account local-first onboarding | To do | Desktop onboarding not started. |
| PRD-LIFE-002 | Transparent signed auto-update | To do | `gg update` and updater not implemented. |
| PRD-SEC-001 | `Deny > Ask > Allow` permission engine | Done | Admin/Shared/Project/Global scopes, shell analyzer hardening, file/URL/MCP evaluators, configurable execution shell. The shell analyzer is conservative, not a full AST: uninspectable forms (scripts, opaque PowerShell, unresolved vars) force Ask. Approval UI/remote sync and `/permissions` manager pending. |
| PRD-SEC-002 | OS kernel sandboxing & workspace trust | On it | Windows AppContainer live-tested; macOS Seatbelt & Linux bubblewrap implemented/unit-tested but compile-checked only. Workspace Trust gates `.agents` permission files; `mcp_config.json`, `hooks.json`, custom agents, workflows, plugin binaries, repo env vars not gated yet (loaders not built). |
| PRD-GOV-001 | Self-hosted/MDM team governance | On it | `admin_settings.json` permission ceiling is loaded and enforced. Missing: allowed provider base URLs, mandatory sandbox, MCP allowlists, relay URL restriction, policy UI/tests. |
| PRD-NFR-001 | Accessibility & internationalization | To do | UI not started. |

---

## 3. FSD — Runtime, Surfaces, CLI, Settings, Agent Subsystems

### 3.1 Runtime Architecture & Protocols (FSD §1)

| Component | Status | Notes |
| :--- | :--- | :--- |
| §1.1 Turn execution, checkpointing, routing & security lifecycle | On it | Turn loop, checkpoints, auto routing, permissions, sandbox, spend-cap checks/warnings/hard pause wired. Pending: streaming responses, approval UI/remote sync, spend-cap pause banner UI, `Orchestrator`, lifecycle hooks (`SessionStart`/`PreInvocation`/`PreToolUse`/`PostToolUse`/`PostInvocation`/`Stop` — `hooks.json` not started), Agent Blame hunk provenance. |
| §1.2 `ConversationService` Connect HTTP+JSON API | On it | `Create/List/Get/Update/Delete`, CSRF/protocol/content-type enforcement, error mapping. `DeleteConversation` removes orphan checkpoint rows and best-effort shadow refs. Child env (`GG_LS_ADDRESS`, `GG_CSRF_TOKEN`, `GG_CONVERSATION_ID`, `GG_PROJECT_ID`) is injected into unsandboxed `run_command` children; sandboxed children omit server env and `server.json` is masked, so local API calls fail with HTTP 403 (missing CSRF). |
| §1.3 Encrypted local key vault & provider normalization | On it | See PRD-OSS-002/003. |
| §1.4 Editable model registry schema (`models.json`) | Done | Schema + validation + catalog sync. |
| §1.5 Outbound multi-device remote control protocol | To do | Not started. |

### 3.2 Surface UI & Layouts (FSD §2)

| Component | Status | Notes |
| :--- | :--- | :--- |
| §2.1 Desktop dual layout (`Software Engineering` / `Knowledge Work`) | To do | Not started. |
| §2.2 Custom URI schemes & deep links | To do | Not started. |
| §2.3 SSH connect, WSL mode, standalone IDE & ACP extensions | To do | Not started. |

### 3.3 CLI Subcommands (FSD §3.1)

> The FSD §3.1 heading says "All 19 `gg` Subcommands" but its table lists **20** rows; every row is tracked below, plus the extra `gg trust` surface.

| Subcommand | Status | Notes |
| :--- | :--- | :--- |
| `gg acp` | Done | JSON-RPC 2.0 stdio: `initialize`, `session/new`, `session/load`, `session/fork`, `session/prompt`, `session/cancel`, `session/request_permission`, `session/update` notifications (tool calls/chunks), usage+cost metadata; tests with fake provider. MCP servers + token-level stream updates deferred. |
| `gg agents` (`agent`) | To do | Not started. |
| `gg agentview` | On it | Headless `gg agentview [search] [--needs-you] [--json]` lists conversations (needs-you = last transcript entry is user); TUI overlay toggle (`Alt+[`/`Alt+]`) exists. Full-screen live daemon attachment pending. |
| `gg blame` | Done | `gg blame <file> [--lines L1-L2] [--json]` queries provenance + `refs/notes/gandhi-blame`, maps shifted/duplicate hunks via normalized hashes + `git blame --porcelain -w -C` orig-line tie-break; extra `--sync-notes <commit>` writes notes when `agentBlame.gitNotes=true`. |
| `gg changelog` | To do | Not started. |
| `gg checkpoints` | Done | `list`, `diff <id>`, `restore <id> [--code-only\|--chat-only]`, `gc`, `--json`. |
| `gg cost` (`usage`) | Done | `--session/--today/--month/--json`; alias `usage` wired; prints INPUT/OUTPUT/REASONING/CACHED/USD/entries per provider/model. |
| `gg conversations` | Done | `list`, `clean` (archived-only, `--dry-run`), `compact <id> [--model]`. |
| `gg help [subcommand]` | Done | Top-level `gg help` and `gg help <subcommand>` forward to subcommand help (tested via built binary). |
| `gg install` | To do | Not started. |
| `gg local` | On it | `status` (hardware OS/arch/CPU, concurrency, probed runtimes) and `discover` (reachable Ollama/LM Studio/vLLM/llama-server endpoints, `--json`) implemented; `pull <model>` and `serve` still exit 2 not implemented. |
| `gg mcp` | To do | Not started. |
| `gg mic-serve` | To do | Not started. |
| `gg models` | Done | `list`, `add`, `edit`, `sync`, `router`, `--json`. |
| `gg plugin` | To do | Not started. |
| `gg relay` | To do | Not started. |
| `gg remote-control` | To do | Not started. |
| `gg server` | Done | `start`, `status`, `stop`, `restart`, `run`; loopback-only, state 0600, detached child; serves `ConversationService` + CSRF-protected `/v1/turn` turn endpoint (workspace-bound, serialized). Server env injected into `gg -p` tool children (omitted when sandboxed); `/detach`/Agent View attach/remote bridge pending. |
| `gg update` | To do | Not started. |
| `gg vault` | Done | `add`, `list`, `edit` (incl. `--enable`/`--disable`, base URL, custom headers), `test` (validity + latency), `rotate`, `remove`, `unlock`, `lock`. |
| `gg trust` *(extra)* | Done | `status`, `add`, `remove`, `list` (beyond FSD list; supports Restricted Mode). |

### 3.4 CLI Startup Flags (FSD §3.2)

> The FSD §3.2 heading says "All 27 `gg` Command-Line Startup Flags"; its table has 27 rows but several rows group flags (`--output-format`/`--input-format`, `--connect-host`/`--ssh-host`, `--server`/`--no-server`, `--project`/`--new-project`/`--log-file`), so 31 individual flags are specified. Rows below mirror the FSD table.

| Flag | Status | Notes |
| :--- | :--- | :--- |
| `--mode` | Done | `default`, `accept-edits`, `auto`, `plan` (plan blocks mutating tools and auto-approves read-only Ask; accept-edits approves write/edit; auto approves only when sandbox enabled); defaults from `settings.agentMode`. |
| `--model` | On it | Profile ID and `auto` (default) work; FSD's third allowed value `orchestrator` is rejected as unsupported (PRD-MOD-005 not started). |
| `--effort` | Done | Overrides profile reasoning effort for the turn (`minimal`..`max`); invalid exits 2. |
| `--thinking-budget` | Done | `0` disables thinking/effort; `>0` sets budget (must be < max output tokens); invalid exits 2. |
| `--context-size` | Done | 0 = model profile; merged over settings/env. |
| `--auto-compact` | Done | `<50-95>%` \| `ask` \| `off`; merged over settings/env. |
| `--max-spend` | Done | USD float; ephemeral session-cap override of `spendCaps.perSessionUsd` (0 disables the session cap for the run); invalid/negative exits 2. |
| `--offline` | Done | Blocks non-local providers; env `GG_OFFLINE=1` too. |
| `--agent` | Done | Loads custom `.md` persona from `<workspace>/.agents/agents/<name>.md` (only when trusted) or `~/.gandhi-gravity/config/agents/<name>.md`; prepended to system prompt; invalid names exit 2. |
| `--add-dir` | Done | Repeatable existing-directory mounts added to permission/tool boundary (relative rules match, `run_command` cwd allowed); mounted read/write in OS sandbox (Seatbelt write subpaths, bwrap binds, AppContainer ACL grants + sensitive-path masking). Live-tested on Windows AppContainer. |
| `-c`, `--continue` | Done | Resumes most recent conversation; mutually exclusive with `--conversation`. |
| `--conversation` | Done | Continue by ID. |
| `-i`, `--prompt-interactive` | Done | Launches the interactive Bubble Tea TUI with the initial prompt (mutually exclusive with `-p`); `--mode`/`--model`/`-c`/`--conversation`/`--alt-screen` apply; TUI has `/model`, `/resume`, and 5-mode `/rewind` pickers. |
| `-p`, `--print`, `--prompt` | Done | Headless single prompt. |
| `--output-format` | Done | `text`, `json`, and `stream-json` (NDJSON `system/init` + `result` events emitted after the turn; `shortcut:` no token-level streaming). |
| `--input-format` | Done | `text`, `json` (`{"prompt","model"?,"conversationId"?}`), and `stream-json` (NDJSON `user`/`prompt` messages) on stdin; bad lines exit 2. |
| `--json-schema` | Done | Inline schema prompts for JSON-only reply and validates it (`type`, `enum`, `const`, `required`, `properties`, `additionalProperties:false`, `items`, numeric/length bounds; `shortcut:` common subset, no `$ref`/`oneOf`). Mismatch exits 1, bad schema exits 2. |
| `--print-timeout` | Done | Whole-turn timeout. |
| `--disable-slash-commands` | Done | Disables the rope slash dispatcher; leading `/` prompts passed literally to the model. |
| `--sandbox` | Done | Seatbelt/bubblewrap/AppContainer route for `run_command` (live Windows test; Unix compile-checked). |
| `--shell` | Done | `auto`, `pwsh`, `powershell`, `bash`, `zsh`, `sh`, `cmd`, `wsl`, or path. |
| `--settings` | Done | Ephemeral inline JSON object or file path merged over disk `cli/settings.json` (never persisted); validation errors exit 2. |
| `--dangerously-skip-permissions` | Done | Approves `Ask` only; `Deny`/errors still block. |
| `--remote-control` | To do | Not started. |
| `--connect-host` / `--ssh-host` | To do | Not started. |
| `--server` / `--no-server` | On it | `--server` attaches `gg -p` turns to a running `gg server` (`/v1/turn`, CSRF, workspace match; forwards model/mode/offline/sandbox/skip-permissions, accepts `/plan` and `/model <id> <prompt>`); `-i` TUI attach pending. `--no-server` accepted (embedded default). Mutually exclusive. |
| `--project` / `--new-project` / `--log-file` | Done | `--project <id>` validates/binds a project; `--new-project` creates/workspace project and binds new conversations; `--log-file` appends timestamped OK/ERROR run summaries (no prompt/secrets). |

### 3.5 Environment Variables (FSD §3.3)

| Variable(s) | Status | Notes |
| :--- | :--- | :--- |
| `GG_VAULT_PASSPHRASE_FILE` | Done | Argon2id vault passphrase file. |
| `GG_OFFLINE` | Done | `1`/`true`/`yes`. |
| `GG_CONTEXT_SIZE` | Done | Merged over settings; flags win. |
| `GG_AUTO_COMPACT` | Done | `85%`/`ask`/`off`; flags win. |
| `OPENROUTER_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`, `DEEPSEEK_API_KEY`, `GROQ_API_KEY`, `OLLAMA_HOST`, `GG_CUSTOM_BASE_URL` | To do | Provider env overrides not implemented (keys must be in vault). |
| `GG_MAX_SPEND_USD` | Done | Session-cap override; `--max-spend` flag wins; invalid exits 2. |
| `GG_LOCAL_MAX_CONCURRENCY` | Done | `0-32`; overrides `settings.localMaxConcurrency` in `gg -p`; invalid exits 2. |
| `GG_OTEL_EXPORTER_OTLP_ENDPOINT` | To do | OTLP export not implemented. |
| `GG_CLI_GRAPHICS`, `GG_CLI_OSC94`, `GG_CLI_MAC_OPTION_AS_ALT`, `GG_DISABLE_AUTO_UPDATE` | To do | No TUI/updater yet. |
| `GG_UPDATE_URL` | To do | FSD §9.1 enterprise update-feed override; no updater yet (PRD-LIFE-002). |
| `GG_MIC`, `GG_PYTHON`, `GG_REMOTE_RELAY_URL`, `CRON_TZ`, `HTTPS_PROXY`, `NO_PROXY`, `EDITOR` | To do | Not implemented. |
| `GG_LS_ADDRESS`, `GG_CSRF_TOKEN`, `GG_CONVERSATION_ID`, `GG_PROJECT_ID` | Done | Injected into `run_command` child env: address/token read from `~/.gandhi-gravity/cli/daemon/server.json` when present; conversation/project IDs attached per turn (`WithToolEnv`). Sandbox blocks HTTP 403 marker still pending. |

### 3.6 Slash Commands (FSD §4)

> The FSD §4 heading says "All 57 Commands" but its table expands to **58** distinct slash commands (rows group aliases/variants); every command is tracked below.
>
> Shared slash dispatcher (`packages/cli/internal/slashcmd`) is live for headless `gg -p` and the Bubble Tea TUI (`-i`): TUI intercepts `/exit`, `/clear`, `/model <id>`, `/resume <id>`, `/plan <task>` and delegates the rest. Full-screen pickers and remaining catalog entries are still pending.

| Slash command | Status | Notes |
| :--- | :--- | :--- |
| `/add-dir` | To do | |
| `/agents` | To do | |
| `/automation` | To do | |
| `/blame` | Done | Forwards to `gg blame` (headless); TUI gutter/popover pending UI. |
| `/boost` | To do | |
| `/browser` | To do | |
| `/btw` | To do | |
| `/changelog` | To do | |
| `/clear` (`/new`) | On it | Headless dispatch accepted; TUI screen clear pending A7.3. |
| `/compact` | On it | Compaction engine, `gg conversations compact`, and Ask choices (`CompactionAsker` / TTY prompt) exist; slash runtime absent. |
| `/config` (`/settings`) | To do | Settings file is read-only today. |
| `/context` | Done | Headless `/context [size]` shows/sets conversation ceiling (`k`/`m` suffixes) via store; TUI popover pending. |
| `/copy` | To do | |
| `/cost` (`/usage`) | Done | `/cost` forwards to `gg cost`; `/cost cap <$>` / `/cost reset-cap` update global `spendCaps.perSessionUsd` atomically preserving settings; UI popover pending (UI section). |
| `/customizations` | To do | |
| `/detach` | To do | |
| `/diff` | Done | Headless `/diff [--stat]` prints working-tree diff (git); TUI inspector pending. |
| `/effort` | To do | |
| `/exit` (`/quit`) | On it | Headless dispatch exits 0; TUI loop exit pending A7.3. |
| `/feedback` | To do | |
| `/fork` (`/branch`) | To do | |
| `/generative_ui` | To do | |
| `/goal` | To do | |
| `/grill-me` | To do | |
| `/guide` | To do | |
| `/help` | Done | Headless `/help` prints slash command help; TUI overlay pending. |
| `/hooks` | To do | |
| `/keybindings` | On it | `/keybindings` prints path/file contents; interactive editor pending. |
| `/learn` | To do | |
| `/local-models` (`/local`) | To do | |
| `/mcp` | To do | |
| `/mcp-app-development` | To do | |
| `/migrate-agent-settings` | To do | |
| `/migrate-workflows` | To do | |
| `/model` | On it | Headless `/model` lists models/router and validates an id; interactive picker and single-turn override pending. |
| `/open` | To do | |
| `/permissions` | On it | `/permissions` lists rule files/rules across scopes; `/permissions allow|ask|deny <rule>` and `remove <rule>` edit global settings (preserving unrelated keys). Project/shared scoped editing pending. |
| `/plan` | On it | Headless `/plan <task>` runs a read-only plan-mode turn; Implementation Plan artifact + Proceed gate UI pending (PRD-CAP-008). |
| `/plugin` (`/plugins`) | To do | |
| `/projects` | To do | |
| `/remote-control` | To do | |
| `/rename` | Done | Headless `/rename <title>` renames current/latest conversation and locks title. |
| `/resume` (`/switch`, `/conversation`) | On it | Headless `/resume` lists conversations; interactive picker (Ctrl+F/F2/F4) pending A7.3. |
| `/review` (`/code-review`) | On it | Slash bridge forwards to review engine headless (`--branch`, `--stack`, `--fix`, path, `--json`); PR# target and TUI/UI cards pending. |
| `/rewind` (`/undo`, `/checkpoint`) | Done | TUI `/rewind` opens checkpoint picker then 5-mode picker (restore code/chat, summarize tail/prefix via summarizer); headless `/rewind [id]` lists/restores code/chat; checkpoint summarize modes now record usage in ledger. |
| `/run-workflow` | To do | |
| `/schedule` | To do | |
| `/security-review` (`/sec-review`) | On it | Slash bridge forwards to security-review engine headless with scope footer, `--branch`/`--stack`/`--fix`; PR# target and TUI/UI cards pending. |
| `/skills` | To do | |
| `/statusline` | To do | |
| `/tasks` | To do | |
| `/swarm` | To do | |
| `/teamwork` | To do | |
| `/theme` | To do | |
| `/thinking` | To do | |
| `/title` | To do | |
| `/vault` (`/keys`) | On it | Headless `/vault <args>` forwards to `gg vault` (e.g. list); TUI vault manager pending. |
| `/voice` (`/record`) | To do | |

### 3.7 Settings Schemas (FSD §5)

#### §5.1 Desktop Settings Catalog (`Cmd/Ctrl+,`)

| Category | Status | Notes |
| :--- | :--- | :--- |
| Preferences: General / Appearance / Voice & Shortcuts & Alerts | To do | Desktop UI not started. |
| Agent: Local Vault & Providers | To do | Vault backend exists; UI cards pending. |
| Agent: Models & Parameters (`models.json`) | To do | Registry backend exists; UI editor drawer pending. |
| Agent: Local Runtimes & Offline | To do | Partial backend (local adapters, offline gate, governor); UI manager pending. |
| Agent: Router, Context & Cost (Auto slots, Compaction, Spend Guards) | To do | Backend for Auto slots + compaction exists; settings UI + spend caps pending. |
| Agent: Checkpoints & Blame | To do | Checkpoint engine exists; Agent Blame not started; settings UI pending. |
| Agent: Permissions & Browser | To do | Permission engine backend exists; UI + browser pending. |
| System: Remote Control & SSH / OTLP | To do | Not started. |
| Sidebar extras: `Projects > <name>`, `Report Issue / Logs` footer | To do | Part of Settings modal (FSD §5.1, CMP-17 #2). |

#### §5.2 CLI `~/.gandhi-gravity/cli/settings.json` Keys

| Keys | Status | Notes |
| :--- | :--- | :--- |
| `permissions` | Done | Global deny/ask/allow rules now read from `~/.gandhi-gravity/cli/settings.json` per FSD §5.2 (legacy `config/settings.json` no longer read). No `/permissions` writer/manage command yet. |
| `trustedWorkspaces` | Done | Read/written by `gg trust` (atomic 0600, preserves other keys). |
| `contextCeiling`, `compactionMode`, `compactionThresholdPct`, `compactionModel`, `maxRuleBytes` | Done | Read by `daemon.OpenCLISettings`; consumed by agent/CLI. |
| `model`, `agentMode`, `toolPermission`, `artifactReviewPolicy`, `enableTerminalSandbox`, `allowNonWorkspaceAccess`, `shell`, `offlineMode`, `sandboxProxy` | On it | Wired: `model` default, `agentMode`/`--mode`, `toolPermission` presets, `enableTerminalSandbox`, `shell`, `offlineMode`, `allowNonWorkspaceAccess` (file tools reject paths outside workspace/mounted roots unless true). Parsed/validated but not enforced yet: `artifactReviewPolicy`, `sandboxProxy` (features pending). |
| `spendCaps` (`perTurnUsd`, `perSessionUsd`, `dailyUsd`) | Done | Parsed/validated (`0`–`1,000,000`, finite; bad type = corrupt, bad value = invalid) and enforced by `Agent.RunTurn`; soft warning at 80%. Interactive Resume/Adjust Cap UI, monthly and token ceilings remain open (see PRD-OSS-005). |
| `localMaxConcurrency` | Done | Passed from settings into `AgentOptions.LocalMaxConcurrency` (0 = process-wide default 1; explicit >0 creates a per-agent governor). `GG_LOCAL_MAX_CONCURRENCY` env wired in `gg -p`. |
| `orchestrator` (`planner`, `executor`) | On it | Key parsed/validated; Orchestrator execution still not implemented (PRD-MOD-005). |
| `checkpoints` (`enabled`, `maxCount`, `retentionDays`) | On it | `gg -p` honors `enabled` (false skips engine) and passes `maxCount`/`retentionDays` to the engine; `gg checkpoints` subcommand still uses defaults. |
| `agentBlame` (`enabled`, `gitNotes`) | Done | `enabled=false` skips provenance capture in `gg -p`; `gitNotes=true` gates `gg blame --sync-notes <commit>` writing `refs/notes/gandhi-blame` (Review-pane auto-commit note hook waits on A6/UI). |
| TUI/theme/voice/remote/OTLP keys (`agentViewOnStart`, `sharedServer`, `colorScheme`, `lightColorScheme`, `darkColorScheme`, `altScreenMode`, `editor`, `editorMode`, `vimInsertFirst`, `verbosity`, `runningLightSpeed`, `copyOnSelect`, `usageIndicators`, `hideActiveItems`, `pickerGrouping`, `queuedMessages`, `clearScrollbackOnResize`, `disableSlashCommands`, `historySize`, `showThinking`, `useTerminalCursor`, `statusLine`, `title`, `voice`, `remoteControl`, `otel`) | On it | `altScreenMode` (`auto|always|never|on|off`) wired for `-i` TUI (with `--alt-screen` override); remaining TUI/theme/voice/remote/OTLP keys not read/written yet. `$schema`/corrupt-recovery flow not implemented. |

### 3.8 Keyboard Shortcuts (FSD §6)

| Area | Status |
| :--- | :--- |
| §6.1 Desktop & Remote Control Web Client shortcuts | To do |
| §6.2 CLI TUI keybindings (`keybindings.json`) | On it | Loader for `~/.gandhi-gravity/cli/keybindings.json` (bindings `cli.exit`, `cli.cancel`, `cli.escape`, `cli.enter`, `mode.cycle`, `trajectory`, `agentView`; duplicate keys keep first; invalid/missing falls back), `/keybindings` display, plus core keys/pickers/approvals. Voice/swarm/background-task bindings wait on those features. |

### 3.9 Agent Subsystems (FSD §7)

#### §7.1 Built-in Agent Runtime Tools

| Tool | Status | Notes |
| :--- | :--- | :--- |
| `read_file` | Done | Paginated (800 lines / 45 KiB ceiling), 1 MiB line cap shortcut. |
| `write_file` | Done | Atomic write; `ArtifactMetadata` in `brain/<id>/` not yet supported. |
| `edit_file` | Done | Exact-once multi-hunk atomic replacement. |
| `run_command` | On it | Configurable shell, workspace-confined cwd, timeouts, output caps, sandbox routing, injected `GG_LS_ADDRESS`/`GG_CSRF_TOKEN`/`GG_CONVERSATION_ID`/`GG_PROJECT_ID` child env. Missing: `WaitMsBeforeAsync`, `NotificationTimeoutSeconds`, `IsDaemon`/background tasks, process-group cleanup. |
| `manage_task` | To do | |
| `schedule` | To do | |
| `ask_question` | To do | |
| `update_focus` | To do | |
| `update_steps` | To do | |
| `search_web` | To do | |
| `search_marketplace` | To do | |
| `list_plugin_accounts` | To do | |
| LSP queries (`go_to_definition`, `find_references`, `get_diagnostics`) | To do | |

#### §7.2 Checkpointing & Partial Compaction

| Feature | Status | Notes |
| :--- | :--- | :--- |
| Private shadow-tree snapshots (pre-turn, pre-first-mutating-tool, `.gitignore`, >50 MiB skip, symlink/reparse exclusion) | Done | Never touches real `.git`; zero `.git` pollution tested. |
| Retention (100 checkpoints / 30 days, `Prune`/`gc`) | Done | Per project; cross-project sweep pending. |
| Diff preview | Done | `PreviewCheckpointDiff` + `gg checkpoints diff`. |
| (1) Restore code & conversation | Done | Engine + `gg checkpoints restore <id>` default. |
| (2) Restore code only | Done | Engine + `--code-only`. |
| (3) Restore conversation only | Done | Engine + `--chat-only`. |
| (4) Summarize from here to latest (tail compaction) | Done | Engine (`Rewind` summarize_tail) + `summarizer.go`; no CLI flag/slash yet. |
| (5) Summarize start up to here (prefix compaction) | Done | Engine (`Rewind` summarize_prefix); no CLI flag/slash yet. |

#### §7.3–7.5 Blame, Review, Subagents & Automation

| Feature | Status | Notes |
| :--- | :--- | :--- |
| §7.3 Agent Blame provenance (`provenance.sqlite`, git blame mapping, `refs/notes/gandhi-blame`, popover) | On it | `provenance.sqlite` (hunks table fields per §7.3), write/edit/shell-patch hunk capture, normalized hash shifted-line matching + `git blame --porcelain -w -C` orig-line tie-break, `agentBlame.enabled` gating, `refs/notes/gandhi-blame` write/read + `gg blame` CLI done. Pending: automatic note write in Review-pane commit (A6/UI), UI gutter + `MNU-27` popover. |
| §7.4 `/review` pipeline (targets `--branch`/`--stack`/PR/path, `--fix`, finding schema) | On it | Finding schema, engine + validation, uncommitted/path/`--branch`/`--stack` targets, permission-gated `--fix`, `gg review` CLI rendering (text/JSON) done. Remaining: PR targets, slash/UI rendering, review cost ledger. |
| §7.4 `/security-review` pipeline (taint analysis, CWE/OWASP, scope footer, `--fix`) | On it | Security system prompt (taint, CWE/OWASP tags), always-appended static scope footer, schema validation, `--fix`, `gg security-review` text/JSON output done. Remaining: PR targets, slash/UI cards/gutters, review cost ledger. |
| Built-in subagents (`self`, `research`, `browser`, `image-generator`) | To do | Not started. |
| `Auto` router complexity selection (<5 ms) | Done | Deterministic heuristic over prompt + FSD §7.5 turn context (slash command, estimated token length ≥32k, tool history, diff markers, stack traces) in `<5ms`; `openrouter/auto` delegation via a slot mapped to an `openrouter/auto` profile. |
| `Orchestrator` (planner/executor pairing + escalation) | To do | Explicitly unsupported today. |
| Local GPU Concurrency Queue Governor | Done | Process-wide default limit 1 (`LocalMaxConcurrency` option, cap 32); `settings.localMaxConcurrency` / `GG_LOCAL_MAX_CONCURRENCY` wired in `gg -p` (explicit >0 creates a per-agent governor, not shared across processes). |
| `/swarm`, `/boost`, `/teamwork`, `/run-workflow` | To do | Not started. |
| Scheduled automations / cron sidecars (`sidecars/<id>/sidecar.json`) | To do | Not started. |

### 3.10 Security, Customizations & MDM (FSD §8)

| Component | Status | Notes |
| :--- | :--- | :--- |
| `Deny > Ask > Allow` permission engine (admin/global/project/shared + hardening) | Done | See PRD-SEC-001. |
| OS kernel sandboxes (Seatbelt / bubblewrap / AppContainer) | On it | Windows AppContainer live-tested (including `--add-dir` roots and process-tree kill); Unix backends compile-checked + profile-arg unit tests; CI installs bubblewrap on Ubuntu for live runs (macOS sandbox-exec available on macOS runners). |
| Workspace Trust / Restricted Mode gating | On it | Gates workspace `.agents` permission rule files and workspace custom agent personas (`--agent`). `mcp_config.json`, `hooks.json`, Python workflows, plugin binaries, repo env vars not loaded/gated yet. |
| 5-tier customizations & pinned `always_on` rules | On it | Pinned global `AGENTS.md`/`GANDHI.md` rules loading + `maxRuleBytes` cap done. Workspace rules/tiers, skills, plugins, hooks, MCP, JSONC themes, marketplaces not started. |
| Self-hosted team policy (`admin_settings.json`) | On it | Permission ceiling enforced; allowed base URLs, sandbox requirement, MCP allowlists, relay URL not implemented. |

### 3.11 Lifecycle, Filesystem Map, Networking & SDK (FSD §9–§10)

| Component | Status | Notes |
| :--- | :--- | :--- |
| §9.1 Signed auto-updater (`Ed25519` manifest, `Restart to update`) | To do | Not started. |
| §9.2 Unified local filesystem & log path map | On it | Implemented paths: `~/.gandhi-gravity/vault.enc`, `data/conversations.sqlite`, `data/cost_ledger.sqlite`, `data/checkpoints/<project>/` + `shadow.index`/`shadow.git`, `data/brain/<id>/` + transcript, `data/blame/provenance.sqlite`, `config/models.json`, `config/AGENTS.md`/`GANDHI.md` (read), `config/agents/<name>.md`, `cli/settings.json`, `cli/keybindings.json` (read), `cli/daemon/server.json`+`server.log`. Missing: `config/config.json`, `mcp_config.json`, `hooks.json`, `skills/`/`rules/`/`agents/`/`plugins/` dirs, `data/sidecar_data/<id>/`, `cli/themes/`, `cli/cli.log`, `cli/log/acp-*.log`, `cli/cache/CHANGELOG.md`, OS native logs (`~/Library/Logs/GandhiGravity/`, `%APPDATA%\GandhiGravity\logs\`, `~/.local/state/gandhi-gravity/logs/`), artifacts beyond dir lifecycle, restoration maps, SSH remote `~/.gandhi-gravity-server/`. |
| §9.3 Network egress footprint (zero mandatory cloud calls, loopback only) | Done | Local-first/offline behavior enforced; no telemetry calls; provider adapters only on explicit turns; `--offline` blocks non-local providers. |
| §10 Python SDK (`gandhi-gravity`) | To do | Not started. |

---

## 4. UI Components & Menus (`specs/gandhi_gravity_stitch_ui_components.md`)

> TypeScript UI layer is **To do except the B1 scaffold** (`packages/ui` has tokens + test toolchain; no primitives or desktop/web clients yet). Do not create one-off styles; all components must use these primitives and semantic theme tokens (`gandhi_gravity_design_system.md`).

### 4.1 Theme Engine & Design System Tokens

| Component | Status | Notes |
| :--- | :--- | :--- |
| Semantic token system (`background`, `foreground`, `sidebar`, `sidebarStrong`, `card`, `cardBorder`, `cardBorderStrong`, `primary`, `primaryForeground`, `codeForeground`, `bg-muted`, `link`, `success`, `warning`, `error`, `homeGlow`, `wallpapers` (`home`, `chat`, `chatColumn`)) + WCAG AA contrast | On it | `packages/ui/src/theme/tokens.ts` defines `ThemeTokens`, dark obsidian/cobalt defaults, contrast helpers; Vitest AA checks pass. `themes/<id>.json` loader, light/high-contrast themes, wallpapers still to do. |
| Design system styling (obsidian palette, typography, spacing, elevation, shapes, motion, voice/content) | To do | Reference spec only until UI starts. |

### 4.2 Canonical Components (`CMP-01` – `CMP-18`)

| ID | Component | Status |
| :--- | :--- | :--- |
| CMP-01 | App Shell Frame, Wallpaper Canvas & Split-Pane Dividers | To do |
| CMP-02 | Top Window Chrome, Update Pill & Multi-Device Remote Status Bar | To do |
| CMP-03 | Unified Action Button Primitive (6 variants) | To do |
| CMP-04 | Status Badge, Context Chip & Selector Trigger Pill (4 variants) | To do |
| CMP-05 | Form Input, Parameter Slider & Segmented Control Primitive (4 variants) | To do |
| CMP-06 | Conversation History Bar & Hierarchical List Row Primitive | To do |
| CMP-07 | Composer Dock, Context/Cost Ring & Floating Maximized Pill | To do |
| CMP-08 | Inline System, Compaction & Spend Circuit-Breaker Banner Strip | To do |
| CMP-09 | Conversational Turn, `Auto` Badge, Cost Micro-Receipt & Checkpoint Trigger | To do |
| CMP-10 | In-Thread Action, Approval & Code/Security Review Card (9 uses) | To do |
| CMP-11 | Tabbed Side-Panel Workspace: Diff, Agent Blame, Inline Review, Code & Artifacts | To do |
| CMP-12 | Contextual Selection Toolbar & Region/Line Comment Composer | To do |
| CMP-13 | Specialty Tool Viewports: Browser, Terminal, Swarm, `/btw` & MCP Apps | To do |
| CMP-14 | Media Overlay Chrome: PDF Floating Toolbar & Full-Screen Lightbox | To do |
| CMP-15 | Vault, Model Registry, Local Runtime, Store & Settings Cards/Tables | To do |
| CMP-16 | Floating HUDs: Live Voice Call Dock & Collapsible Toast Stack | To do |
| CMP-17 | Unified Modal Dialog & Command Palette Shell (14 shared dialogs) | To do |
| CMP-18 | Unified Floating Menu, Rich Popover & Tooltip Primitive | To do |

### 4.3 Menus & Popovers (`MNU-01` – `MNU-27`)

| ID | Menu / Popover | Status |
| :--- | :--- | :--- |
| MNU-01 | Application Menu Bar & OS System Tray Menu | To do |
| MNU-02 | Customize Sidebar Menu | To do |
| MNU-03 | Conversation Header Overflow Menu (`⋮`) | To do |
| MNU-04 | Sidebar Conversation Row Context Menu | To do |
| MNU-05 | Sidebar Project Header `+` & `⋮` Menus | To do |
| MNU-06 | Host & Multi-Device Switcher Menu | To do |
| MNU-07 | Project Selector Menu | To do |
| MNU-08 | Combined Git Branch & Worktree Menu | To do |
| MNU-09 | Composer `+` Attachment Menu | To do |
| MNU-10 | `@` Context Mention Autocomplete Menu | To do |
| MNU-11 | `/` Slash Command & Skill Menu | To do |
| MNU-12 | Universal Model, `Auto` Router & Parameter Quick-Menu | To do |
| MNU-13 | Permission Preset Picker Menu | To do |
| MNU-14 | Context Ceiling, Compaction & PAYG Cost Rich Popover | To do |
| MNU-15 | Queued Review Comments Hover Popover | To do |
| MNU-16 | Overview `Customize Sections` Menu | To do |
| MNU-17 | GitHub Pull Request Hover Card | To do |
| MNU-18 | Artifact Viewer `⋮` Export Menu | To do |
| MNU-19 | File / Micro-Editor / Notebook `⋮` Menu | To do |
| MNU-20 | Built-in Browser Tab & Toolbar `⋮` Menus | To do |
| MNU-21 | Browser Element Picker Action Popover | To do |
| MNU-22 | Image & Media Context Menu | To do |
| MNU-23 | Command Palette Category & Sort/Filter Menus | To do |
| MNU-24 | Installed Plugin & MCP Server `⋮` Menus | To do |
| MNU-25 | Automations Schedule Pickers & Row `⋮` Menu | To do |
| MNU-26 | 5-Mode Turn Checkpoint & Partial Compaction Menu | To do (backend engine done) |
| MNU-27 | Agent Blame Causal Provenance Popover | To do (backend store/capture/notes + `gg blame` done; UI popover pending) |

### 4.4 Stitch Artboards

| Artboards | Status |
| :--- | :--- |
| Ten-artboard master composition matrix (Artboards 01–10) | To do |

---

## 5. Next Steps, Testing Today & MVP Milestones

Timing is stated as slice counts and test gates, not calendar dates — the repo has no velocity history to project dates from. Planned order is mirrored in `docs/IMPLEMENTATION.md` §4.

### 5.1 What you can test today (headless CLI alpha)

Yes, today — through the terminal, without a TUI or any UI:
* `gg -p "<prompt>"` end-to-end turns with tools (`read_file`, `write_file`, `edit_file`, `run_command`), permission engine, optional `--sandbox`, configurable `--shell`, `--model`/`auto` routing with FSD §7.5 complexity inputs, `--offline`, checkpoints, `--context-size`, `--auto-compact` (interactive Ask choices on a TTY), spend caps (`spendCaps` in settings, `--max-spend`, `GG_MAX_SPEND_USD`), `--print-timeout`, `-c`/`--conversation` resume, text/`json`/`stream-json` output (incl. `spendWarnings`), `--mode`/`--effort`/`--thinking-budget`, `--settings` override, `--json-schema`, `--agent`, `--add-dir`, `--log-file`, `--project`/`--new-project`, `--no-server`.
* Management/workflow commands: `gg vault`, `gg models`, `gg cost` (`usage`), `gg checkpoints`, `gg conversations`, `gg trust`, `gg server`, `gg local status|discover`, `gg blame <file> [--lines L1-L2] [--json]` (write/edit/shell turns), `gg review` / `gg security-review [path] [--branch <base>] [--model <id>] [--json]`.

Also testable today: interactive TUI (`gg -i`: slash commands, pickers, 5-mode `/rewind`, approvals, compaction asks, Agent View overlay, keybindings, drafts, safe markdown), full-screen live `gg agentview`, `gg acp` over stdio, `gg -p --server` attached to `gg server` (default/plan modes only), `--input-format json|stream-json`, `/review` and `/security-review` slash commands, and `gg blame` (write/edit/shell turns). The formal hermetic CLI MVP gate lives in `tests/e2e` (`TestCLIMVPFlow`): vault + models/router → headless JSON turn → tool turn with trust + provenance/blame → review/security-review → cost/conversations → ACP → agentview → server start/attach/stop → stream-json input.

Not testable by a user yet: Desktop App / Remote Control Web UI, spend-cap pause banner UI, review/security-review UI cards, Agent Blame UI popover, multi-agent, browser, voice/remote.

### 5.2 Immediate next slice

* **Latest batch (working tree, 2026-12-24):** (1) fixed both `/security-review` findings — `/v1/turn` no longer accepts client `skipPermissions` and only allows `default`/`plan` modes (CLI `--server` rejects skip/privileged modes), and sandboxed commands now receive only an allowlisted OS env + four `GG_*` coordination vars (no `GG_VAULT_PASSPHRASE_FILE` leak; passphrase file path masked by sandbox sensitive-path scan); regression tests added. (2) Formal 5G CLI MVP gate: `tests/e2e` module + hermetic `TestCLIMVPFlow`, explicit proxy-env subprocess test (`TestChatHonorsProxyEnv`), manual Windows ConPTY/TUI checklist in `docs/IMPLEMENTATION.md`. (3) TypeScript toolchain ready for UI: root npm workspaces + `tsconfig.base.json`, `packages/ui` React 18/TS 5.6/Vitest + `ThemeTokens`/contrast tests. **Still open:** automated Windows ConPTY test, hosted Unix live sandbox verification, UI MVP B1–B5.
**A1** (`2888477`), **A2** (`ef09f97`), **A3** (`e043bc2`, `ab97962`), **A4** (`10a0ba2`, `367fd44`, `b9bc442`) and **A5** committed (`33b41f5`, `1c42abd`) and **A6 (backend complete, committed):** review/security-review engine + finding schema + `gg review` / `gg security-review` headless commands done. **Next / still skipped**:
* A6 backend done (committed `8fb3434`, `6962b39`) incl. `--fix` and `--stack`; remaining: PR# target, slash `/review` & `/security-review` (A7), UI report cards/gutter annotations, review cost ledger; A5 non-backend `/blame` slash + `MNU-27` + review-pane auto notes.
* **Slice 1 done (working tree):** daemon `/v1/turn` endpoint on `gg server` (workspace-bound, serialized, CSRF/content-type/body checks, settings-driven approver/sandbox/provenance), `gg -p --server` attach (text/json/stream-json, timeout/cancel), sandbox API isolation (server env omitted + `server.json` masked). Live NeuralWatt `server start → -p --server → agentview → stop` verified.
* **A7 (in progress, working tree):** A7.1 slash runtime, A7.2 agent events, A7.3 Bubble Tea TUI (styled inline; approvals y/n/A, compaction Ask, 5-mode `/rewind` picker, mode cycle, Agent View overlay, pickers, drafts), A7.4 `gg acp`, A7.5 cleanup (review/checkpoint ledger, checkpoints settings, JSON+stream-json input, `gg help`, slash cap/permissions, keybindings/alt-screen, `allowNonWorkspaceAccess`).
* **A7 done since:** TUI `/model` `/resume` `/rewind` pickers (5-mode rewind + summarize via ChatSummarizer), `--alt-screen` flag, `/cost cap|reset-cap`, `/permissions allow|ask|deny|remove`, `--input-format stream-json`, `gg agentview [search] [--needs-you] [--json]`, checkpoint summarize ledger usage; live NeuralWatt `gg acp` session + `gg agentview` verified.
* **Reliability/portability polish (working tree):** TUI ANSI/control sanitization, rune/width truncation (`go-runewidth`), 2000-line scrollback cap, `Update`/`View` panic recovery, pending approval/compaction shutdown on quit, color capability levels (truecolor/256/16/plain via `NO_COLOR`/`TERM`/`COLORTERM`/Windows Terminal), keybinding conflict handling, `allowNonWorkspaceAccess` boundary enforcement, Windows case-insensitive command env overlay, ACP per-session prompt serialization, corrupted `settings.json` backup (`.corrupted.<ts>`), CI workflow + fuzz seeds, process-tree kill on `run_command` timeout/cancel (Unix process groups, Windows Job Objects with kill-on-close), sandbox command env scrub (only required OS vars + `GG_*` injected), TUI per-conversation draft persistence. **Slice 2 sandbox parity (working tree):** sandboxed `run_command` paths now kill process trees on timeout/cancel (Unix pgroup, Windows Job Object for AppContainer), `--add-dir` roots bound into Seatbelt/bwrap/AppContainer (ACL grant + masked `.env`), sensitive scan covers extra roots, bubblewrap installed in Linux CI. **Slice 3 storage hardening (working tree):** shared advisory-locked atomic JSON writer (`daemon.UpdateJSONFile`: flock/LockFileEx, corrupt-file backup `.corrupted.<ts>`), used by settings slash edits, trust, and models save; vault lock replaced with OS advisory locks (flock/LockFileEx); TUI keybindings corrupt backup; `Store.ReconcileConversationCost(s)` ledger cost-summary reconciliation with tests. Model load-modify-save still advisory-locked only at save (`shortcut:`). **Slice 4 network/ACP resilience (working tree):** provider chat calls retry transient 429/502/503/504 up to 3 attempts with exponential backoff and capped Retry-After; proxy env is honored by Go's default transport (`HTTP(S)_PROXY`/`NO_PROXY`); ACP stdio server now caps messages at 4 MiB, limits concurrent handlers (32-slot semaphore), detects write failures and waits for handlers on shutdown. **Slice 5 TUI finish & diagnostics (working tree):** safe markdown renderer (headings/bullets/quotes/wrapped fenced code, HTML stripped, only http(s)/mailto/relative links), TUI `F2` rename / `F4` delete-confirm / `Ctrl+F` workspace grouping in Agent View (keybinding actions `resume.rename`/`resume.delete`/`resume.group`), slash `/permissions [global|project|shared] allow|ask|deny|remove`, `Conversation.RunState` (`running`/`idle`) lifecycle updates, full-screen live `gg agentview` (Bubble Tea, 1s poll, Enter launches `gg -i --conversation <id>`, `--plain` preserves headless table), redacted JSON-line crash log `~/.gandhi-gravity/cli/crash.log` wired into TUI/ACP/server panics, Unix PTY smoke test (`creack/pty`, test-only; Windows uses manual checklist), CI cross-builds. **Still open:** explicit proxy-env test, automated Windows ConPTY test, formal `tests/e2e` CLI MVP suite + full live gate checklist, UI MVP B1–B5; macOS/Linux live sandbox verification rides hosted CI.
* **TUI polish done since (`8c1e8a6`+):** obsidian/cobalt design-system styling (header bar, hairline dividers, composer card, approval/compaction cards, styled event lines, home splash, Agent View highlight, `NO_COLOR` support), `keybindings.json` loader + `/keybindings`, `altScreenMode` setting + `--alt-screen`, `/model <id> [prompt]` one-shot override, `allowNonWorkspaceAccess` enforcement in file tools.
* **Still open / deferred:** TUI `--server` attach, `/resume` Ctrl+F/F2/F4 shortcuts, project/shared permission editing, full-screen live `gg agentview` attachment, `gg local pull`/`serve` + RAM/VRAM badges, `artifactReviewPolicy`/`sandboxProxy`/`orchestrator` enforcement (features pending), A7.6 interactive TUI PTY gate (TUI covered by tests; headless + ACP + server-attach live run passed).
* A4 cleanup still open (items below).
* `gg server` attachment (`--server` flag); sandbox 403 marker blocking local-API calls from inside the terminal sandbox.
* Requires non-Windows hosts/real environments: live macOS Seatbelt + Linux bubblewrap verification, real OS keyring integration test (fake only today).
* `gg local pull`/`serve` + RAM/VRAM fit badges; Restricted Mode gating for MCP/hooks/workflows/plugin binaries/repo env loaders once those loaders exist.
* Deferred A3 leftovers: reserved settings-key enforcement (`artifactReviewPolicy`, `sandboxProxy`, `orchestrator`), settings writer/`/config`; (`--input-format json|stream-json`, `allowNonWorkspaceAccess`, `gg checkpoints` settings, sandbox `--add-dir` binding done).

### 5.3 Roadmap to CLI MVP (ordered slices)

**CLI MVP definition:** a user can run `gg` from a terminal as their daily driver for the core loop: connect BYOK or local models, use `Auto` routing, run agent turns with tools under permissions + OS sandbox, control context/compaction and spend caps, resume/fork/compact conversations, 5-mode checkpoints from CLI, Agent Blame, `/review` + `/security-review`, TUI slash commands, and headless/ACP integration. Excludes post-MVP surfaces in §5.5.

| Step | Slice | Spec refs | Depends on |
| :--- | :--- | :--- | :--- |
| **A1** | Spend circuit breakers (USD caps, 80% warnings, clean pause/resume; monthly/token ceilings + banner open) | PRD-OSS-005, FSD §3.2/§5.2 | — done (`2888477`) |
| **A2** | Finish context/compaction/router gaps: Ask choices, summary usage in ledger + `state.summary`, Auto FSD §7.5 inputs + `openrouter/auto` slot delegation (committed `ef09f97`; `/compact` slash waits on A7) | PRD-MOD-003, PRD-MOD-004, FSD §7.5 | — implemented |
| **A3** | Settings + flags parity: permissions path, wired settings keys, `--mode`, `--effort`, `--thinking-budget`, `--settings`, `--json-schema`, `--project`/`--new-project`/`--log-file`, `--agent`, `--add-dir`, `--output-format stream-json`, `--no-server` (implemented; `--server` attach/input formats and reserved-key enforcement moved to A4/backends) | FSD §3.2, §5.2 | — implemented |
| **A4** | Daemon/security gaps (working tree): done — `DeleteConversation` orphan checkpoint cleanup, `gg local status|discover`, `GG_LOCAL_MAX_CONCURRENCY`, child-env injection (`GG_LS_ADDRESS`/`GG_CSRF_TOKEN`/`GG_CONVERSATION_ID`/`GG_PROJECT_ID`). Remaining — `gg server` attach (`--server`), sandbox 403 marker, `gg local pull`/`serve` + VRAM badges, Unix sandbox live verification (macOS/Linux hosts), real OS keyring test, Restricted Mode gating for remaining loaders | PRD-CAP-001, PRD-SEC-002, PRD-MOD-002, FSD §1.2, §3.1 | A3 for settings — in progress |
| **A5** | Agent Blame provenance backend + `gg blame` (backend complete, working tree): provenance store, write/edit/shell-patch capture, gating, shifted-line + git blame tie-break, Git Notes sync/read, `gg blame` CLI. Remaining non-backend: `/blame` slash (A7), UI popover + automatic notes on commit | PRD-CAP-012, FSD §3.1 `gg blame`, §7.3 | A4 (store/transcript) — backend done |
| **A6** | `/review` & `/security-review` (backend complete): finding schema, engine/validation, uncommitted/path/`--branch`/`--stack` scopes, permission-gated `--fix`, headless text+JSON, security scope footer. Remaining: PR target, slash/UI rendering, review cost ledger | PRD-CAP-011, FSD §7.4 | Agent runtime — backend done |
| **A7** | Go TUI (Bubble Tea, styled, inline + `--alt-screen`/`altScreenMode`, keybindings.json, pickers), slash runtime, `gg acp`, `gg agentview`, `gg help` forwarding, JSON/stream-json input, review/checkpoint ledger, slash cap/permission editing. **Remaining:** `--server` attach, sandbox 403 marker, `gg local pull`/`serve`/VRAM badges, pending-feature settings (`artifactReviewPolicy`/`sandboxProxy`/`orchestrator`), `/resume` shortcuts, full-screen agentview attach, A7.6 PTY gate | PRD-CAP-020, FSD §3.1/§4/§6.2, §1.1 | A1–A6 — substantially complete |

**CLI MVP test gate (after A7, ~7 slices from now):** a user installs/builds `gg`, unlocks the vault, adds a key or local runtime, runs one headless CI prompt and one interactive TUI session exercising Auto routing, tools + approval, sandbox, context/spend controls, 5-mode rewind, `/review`, `/security-review`, Agent Blame, and `gg acp`. Beyond this point the CLI is "MVP testable"; slices A1–A3 are each independently user-testable as they land (spend caps at A1 is the first new user-facing CLI capability).

### 5.4 Roadmap to UI MVP (ordered slices)

**UI MVP definition:** a user can open the Desktop App or the bundled Remote Control Web Client, onboard with zero accounts, add a vault key or detect a local runtime, run conversations in both layouts (hot-swap), see `Auto ->` attribution and cost/context rings, control spend/compaction, use the 5-mode checkpoint picker, see approvals, manage Settings (vault, models, runtimes, router/context/cost, checkpoints/blame, permissions), and use the side panel for diff/review/blame/files/artifacts — sharing the store live with the CLI through `gg server`. Excludes browser/swarm/voice/plugins/automations/generative UI (post-MVP, §5.5).

| Step | Slice | Spec refs | Depends on |
| :--- | :--- | :--- | :--- |
| **B1** | Scaffold `packages/ui`: theme engine (`themes/<id>.json`, semantic tokens, wallpapers, WCAG AA checks), all 18 `CMP-*` + 27 `MNU-*` primitives with component tests | Stitch §1–§3, design system | — (can start in parallel with A-series) |
| **B2** | `packages/desktop` shell + `packages/web-remote` static client; TypeScript proto bindings; Connect `ConversationService` client with CSRF bootstrap from `gg server` | PRD-CAP-001, FSD §1.2, §9.2 | A4 (server env/attach), B1 |
| **B3** | Onboarding (local runtime detection / add vault key / skip; layout picker) + core conversation workspace: dual layouts with live hot-swap, sidebar/history, composer with context + PAYG ring, `Auto` badge + cost receipt, compaction/spend banners, 5-mode checkpoint modal/menu, approval cards, permission preset, zero-loss drafts, locked titles | PRD-LIFE-001, PRD-CAP-002, PRD-CAP-003, PRD-MOD-001/003/004, PRD-OSS-005, FSD §2.1, Stitch CMP-01/02/06/07/08/09/10/17/18, MNU-03/04/05/07/09/10/11/12/13/14/26 | A1–A3, B2 |
| **B4** | Settings catalog (two-pane modal, `CMP-15` cards/tables): Vault & Providers, Models & Parameters, Local Runtimes + hardware badges, Router/Context/Cost, Checkpoints & Blame, Permissions & Browser, Remote Control & SSH/OTLP, Projects / Report Issue footer | FSD §5.1, Stitch CMP-15, CMP-17 #1/#2/#4, MNU-12/14 | B3 |
| **B5** | Side panel MVP: Review diff + `/review` & `/security-review` finding cards, Agent Blame gutter + popover, Files/Folders tree + micro-editor, Artifact reader/outline, selection/comment toolbar, remote web client parity + keyboard shortcuts | PRD-CAP-008, PRD-CAP-010–012, FSD §6.1, Stitch CMP-11/12/17#7#8/18, MNU-18/19/27 | A5, A6, B3 |

**UI MVP test gate (after B5):** launch the Desktop App or open the bundled web client in a browser; onboard without an account; chat in both layouts; confirm context ring, spend-cap pause banner, 5-mode rewind with diff preview, settings edits, review/blame side panel, and a conversation started in the UI resuming in `gg -c` (and vice versa). UI MVP starts in earnest after the CLI core (B1 can begin earlier; testable desktop UI expected roughly 5 UI slices after the CLI MVP gate, subject to B1 progress in parallel).

### 5.5 Post-MVP backlog (remaining specs, not in either MVP)

* **Multi-agent & workflows:** `/swarm`, `/boost`, `/teamwork`, `/run-workflow`, `/goal`, `/grill-me`, `/learn`, subagents, `Orchestrator` (PRD-CAP-017, PRD-MOD-005).
* **Remote & connectivity:** outbound E2EE Remote Control, `gg relay`, `gg remote-control`, pairing (`packages/relay`), SSH provisioning, WSL mode, `--remote-control`/`--connect-host`/`--ssh-host` (PRD-CAP-019/020, FSD §1.5/§2.3).
* **Browser, voice, multimodal:** built-in Chromium + browser subagent, web search/image/voice adapters, `gg mic-serve` (PRD-CAP-015/016, PRD-MOD-006, PRD-CAP-021's search tool).
* **Customization ecosystem:** `gg mcp`, `gg plugin`, `gg agents`, skills/rules/plugins/hooks/MCP Apps/marketplaces/importers, themes (PRD-CAP-021, FSD §8).
* **Automations & generative UI:** `/schedule`, `/automation` cron sidecars, `/generative_ui`, plan gates/comments (PRD-CAP-018/009/008).
* **Conversation UX extras:** `/fork` + worktree fork, split panes, `/btw` side questions (PRD-CAP-007/006).
* **Lifecycle & governance:** signed auto-updater + `gg update`/`gg install`/`gg changelog`, OTLP exporter, `admin_settings.json` remaining policy fields, CI/reproducible builds (PRD-LIFE-002, PRD-OSS-006, PRD-GOV-001, PRD-OSS-001).
* **Surfaces:** Standalone IDE + VS Code/ACP extensions, Python SDK, Remote Control web parity extras, accessibility/RTL polish (PRD-CAP-014, FSD §10, PRD-NFR-001).

**Do not duplicate work already recorded as Done** — read the matching section in `docs/IMPLEMENTATION.md` first for invariants and `shortcut:` notes.
