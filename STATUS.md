# Gandhi Gravity — Development Status Matrix

Read this file with `AGENTS.md` and `docs/IMPLEMENTATION.md`. `AGENTS.md` holds the non-negotiable rules and invariants; `docs/IMPLEMENTATION.md` holds the detailed per-slice decisions, tests, and `shortcut:` notes. This file is the quick status map of every requirement, feature, command, flag, tool, and UI component from `specs/`.

**Branch:** `dev` · **Last updated:** 2026-12-23 · **Latest verified code commit:** `6b0b429`

**Verification snapshot (2026-12-23):** `gofmt -l packages` clean · `go vet` clean on all modules · `go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...` pass · `CGO_ENABLED=1 go test -race ...` pass · `CGO_ENABLED=0` cross-builds for linux/amd64, darwin/arm64, windows/amd64 pass · `go mod verify` passes in all four modules. Sandbox live confinement is exercised on Windows AppContainer only; macOS/Linux backends are compile-checked + unit-tested (live sandbox tests skip when `sandbox-exec`/`bwrap` is unavailable).

## Status legend

| Status | Meaning |
| :--- | :--- |
| **Done** | Implemented and covered by headless Go tests (`go test ./packages/...` green). Remaining UI-only wiring is tracked separately in the UI sections. |
| **On it** | Partially implemented or active work: some code/tests exist but the spec acceptance criteria are not complete. Check `docs/IMPLEMENTATION.md` for the exact gap before starting. |
| **To do** | Not started. |

Stack: Go for `packages/proto`, `packages/vault`, `packages/daemon`, `packages/cli` (and planned `packages/relay`); TypeScript planned for `packages/ui`, `desktop`, `web-remote`, `extensions`. No native mobile apps (out of scope; desktop web browsers only).

When finishing a slice: update this file's affected rows **and** add an entry to `docs/IMPLEMENTATION.md` (AGENTS.md §6 Gate 6).

---

## 1. Packages / Repository Layout

| Package / Directory | Status | Notes |
| :--- | :--- | :--- |
| `packages/proto` | Done | Connect RPC protos for `VaultService` + `ConversationService`, generated Go + Connect bindings, `schemas/models.schema.json`, `schemas/permissions.schema.json`. Settings/ACP/Remote-Control protos not yet. |
| `packages/vault` | Done | Encrypted vault, keyring, masking, provider probes/catalog, OpenAI-family + Anthropic chat adapters with tool calling. Missing adapters listed under PRD-OSS-002/PRD-MOD-002. |
| `packages/daemon` | On it | Store, service, models, ledger, permissions, trust, sandbox, tools, checkpoints, agent, settings. Review engine, blame, MCP, cron sidecars, OTLP, etc. not started (see §7–§8). |
| `packages/cli` | On it | Working: `gg -p` (with `-c`), `vault`, `trust`, `server`, `models`, `cost`/`usage`, `checkpoints`, `conversations`. Remaining subcommands listed in §3.1. |
| `packages/relay` | To do | Stateless outbound E2EE relay daemon (`gg relay`). |
| `packages/ui` | To do | 18 canonical Stitch primitives + theme token system. |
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
| PRD-OSS-001 | Apache-2.0 open-source distribution & reproducible builds | On it | `LICENSE` (Apache-2.0), `go.work`, per-package modules. No CI pipeline, reproducible builds, or release checksums yet. |
| PRD-OSS-002 | Universal multi-provider BYOK connectivity | On it | Vault supports all listed providers (key storage/probes) with hot reload; chat adapters exist only for OpenAI-compatible family + Anthropic. Missing chat/catalog adapters: `google-genai`, `azure-foundry`, `vertex-ai`, `aws-bedrock`, `litert-lm`; no explicit Anthropic-compatible custom gateway type; UI key manager pending. |
| PRD-OSS-003 | Encrypted local key vault & full lifecycle | Done | `packages/vault` + `gg vault add/list/edit/test/rotate/remove/unlock/lock`. OS keyring unit-tested with fake; real keyring untested; Desktop/Web vault UI pending. |
| PRD-OSS-004 | Zero-quota PAY-AS-YOU-GO token ledger | Done | `cost_ledger.sqlite`, `ComputeCostUSD`, provider-reported cost diagnostics, `gg cost` (`usage`) breakdown. Non-USD currency conversion and UI ring pending. |
| PRD-OSS-005 | Optional local spend circuit breakers | To do | No `spendCaps` enforcement, `--max-spend`, `GG_MAX_SPEND_USD`, or pause/resume flow yet. |
| PRD-OSS-006 | Zero-default telemetry & self-hosted OTLP | On it | Invariant holds: no telemetry code exists and nothing is sent by default. Opt-in OTLP exporter (`GG_OTEL_EXPORTER_OTLP_ENDPOINT`) not implemented. |

### 2.2 MOD — Models, Local Runtimes & Routing

| ID | Requirement | Status | Notes |
| :--- | :--- | :--- | :--- |
| PRD-MOD-001 | Editable model registry & full parameter control | Done | `models.json` schema + strict validation, catalog sync preserving edits, `gg models list/add/edit/sync/router`. Per-conversation composer overrides and UI editor pending. |
| PRD-MOD-002 | 100% locally runnable inference & hardware governor | On it | Local provider adapters (`ollama`, `lmstudio`, `vllm`, `litert-lm` store/probe), `--offline` blocking, process-wide `LocalGPUGovernor` (default 1). Missing: llama.cpp discovery, LiteRT specifics, RAM/VRAM detection badges, `settings.localMaxConcurrency`/`GG_LOCAL_MAX_CONCURRENCY` wiring, UI Local Runtimes manager. |
| PRD-MOD-003 | User-controlled context size & compaction policy | Done | Ceiling precedence, `auto`/`ask`/`off` modes (50–95%), dedicated `compactionModel`, pinned `AGENTS.md`/`GANDHI.md` never evicted, `--context-size`, `--auto-compact`, env vars, settings.json read. Remaining: interactive "Ask" choice UI (Compact Now / Partial Range / Continue), `/compact` slash, UI slider/popover, summary token ledger recording. |
| PRD-MOD-004 | `Auto` smart model router | Done | 4-slot mapping (`fast`, `coding`, `reasoning`, `localPrivate`), deterministic complexity heuristic, offline→local selection, `Auto -> <model>` attribution. Remaining: `openrouter/auto` delegation, UI model picker at top. |
| PRD-MOD-005 | Cross-provider `Orchestrator` pairing | To do | `--model orchestrator` currently returns `ErrUnsupportedModelRef`; planner/executor pairing + escalation not built. |
| PRD-MOD-006 | Pluggable multimodal adapters (voice/image/web search) | To do | Not started. |

### 2.3 CAP — Core Product Capabilities

| ID | Requirement | Status | Notes |
| :--- | :--- | :--- | :--- |
| PRD-CAP-001 | Unified shared local store across App, CLI & extensions | Done | SQLite + JSONL under `~/.gandhi-gravity/data/`, `ConversationService`, `gg -c` resume. Desktop/IDE/ACP consumers still to build. |
| PRD-CAP-002 | Unrestricted dual interface layouts | To do | Desktop UI not started. |
| PRD-CAP-003 | Rich prompt prefixes, `@` mentions & lockable organization | On it | Lockable conversation titles (`titleLocked`) implemented in store/API. Missing: `/` commands, `@` mentions, media/zip attachments, `!` bash/`?` overlay, drafts, queued prompts. |
| PRD-CAP-004 | Universal search & command palette | To do | Not started. |
| PRD-CAP-005 | 5-mode atomic file + chat checkpointing & partial compaction | Done | Private shadow git store, auto pre-turn/pre-mutating-tool snapshots, 5 rewind modes (engine), diff preview, retention, `gg checkpoints list/diff/restore/gc`. Summarize modes are engine-level (not exposed as CLI flags yet); DeleteConversation checkpoint cleanup deferred; UI picker pending. |
| PRD-CAP-006 | Live context & cost ring + `/btw` side questions | To do | Not started. |
| PRD-CAP-007 | Conversation forking, split panes & Connect RPC | On it | CSRF-protected `ConversationService` Connect HTTP+JSON API implemented. Missing: `/fork`, worktree fork, split panes, composer pill. |
| PRD-CAP-008 | Structured artifacts, plan gates & inline feedback | On it | `brain/<id>/` directory lifecycle only. Missing: artifact CRUD, plan gates, comments, image region annotations. |
| PRD-CAP-009 | Generative UI (`/generative_ui`) | To do | Not started. |
| PRD-CAP-010 | Multi-VCS review pane & AI commit workflow | To do | Not started. |
| PRD-CAP-011 | `/review` & `/security-review` pipelines | To do | Not started (finding schema/tools/UI absent). |
| PRD-CAP-012 | Agent Blame causal provenance | To do | Not started. |
| PRD-CAP-013 | Jupyter notebook preview & output-stripped diffs | To do | Not started. |
| PRD-CAP-014 | Standalone IDE modalities | To do | Not started. |
| PRD-CAP-015 | Built-in browser & sandboxed browser subagent | To do | Not started. |
| PRD-CAP-016 | Two-way live voice & SSH dictation | To do | Not started. |
| PRD-CAP-017 | Unlocked multi-agent orchestration | To do | `/swarm`, `/boost`, `/teamwork`, `/run-workflow`, `/goal`, `/grill-me`, `/learn` not started. Agent turn loop is single-agent. |
| PRD-CAP-018 | Timers & local background automations | To do | Not started. |
| PRD-CAP-019 | Outbound multi-device remote control | To do | Local `gg server` loopback daemon exists; no Ed25519/X25519 E2EE bridge, pairing, relay transport, or web client. |
| PRD-CAP-020 | Connect over SSH, WSL & headless/ACP | On it | Headless `gg -p` with JSON output, tools, offline, sandbox, `--print-timeout`, `-c` resume. Missing: `--json-schema`, `gg acp`, SSH provisioning, WSL mode. |
| PRD-CAP-021 | Open customization ecosystem & importers | On it | Pinned global `~/.gandhi-gravity/config/AGENTS.md` / `GANDHI.md` rules loaded per turn. Missing: workspace `.agents/`, skills, plugins, hooks, MCP, themes, marketplaces, importers. |

### 2.4 LIFE / SEC / GOV / NFR

| ID | Requirement | Status | Notes |
| :--- | :--- | :--- | :--- |
| PRD-LIFE-001 | Zero-account local-first onboarding | To do | Desktop onboarding not started. |
| PRD-LIFE-002 | Transparent signed auto-update | To do | `gg update` and updater not implemented. |
| PRD-SEC-001 | `Deny > Ask > Allow` permission engine | Done | Admin/Shared/Project/Global scopes, shell analyzer hardening, file/URL/MCP evaluators, configurable execution shell. Approval UI/remote sync and `/permissions` manager pending. |
| PRD-SEC-002 | OS kernel sandboxing & workspace trust | On it | Windows AppContainer live-tested; macOS Seatbelt & Linux bubblewrap implemented/unit-tested but compile-checked only. Workspace Trust gates `.agents` permission files; `mcp_config.json`, `hooks.json`, custom agents, workflows, plugin binaries, repo env vars not gated yet (loaders not built). |
| PRD-GOV-001 | Self-hosted/MDM team governance | On it | `admin_settings.json` permission ceiling is loaded and enforced. Missing: allowed provider base URLs, mandatory sandbox, MCP allowlists, relay URL restriction, policy UI/tests. |
| PRD-NFR-001 | Accessibility & internationalization | To do | UI not started. |

---

## 3. FSD — Runtime, Surfaces, CLI, Settings, Agent Subsystems

### 3.1 Runtime Architecture & Protocols (FSD §1)

| Component | Status | Notes |
| :--- | :--- | :--- |
| §1.1 Turn execution, checkpointing, routing & security lifecycle | On it | Turn loop, checkpoints, auto routing, permissions, sandbox wired. Streaming responses, approval UI, spend pause, orchestrator pending. |
| §1.2 `ConversationService` Connect HTTP+JSON API | Done | `Create/List/Get/Update/Delete`, CSRF/protocol/content-type enforcement, error mapping. Child-env injection (`GG_LS_ADDRESS`, `GG_CSRF_TOKEN`, `GG_CONVERSATION_ID`, `GG_PROJECT_ID`) into sandboxed tools pending. |
| §1.3 Encrypted local key vault & provider normalization | On it | See PRD-OSS-002/003. |
| §1.4 Editable model registry schema (`models.json`) | Done | Schema + validation + catalog sync. |
| §1.5 Outbound multi-device remote control protocol | To do | Not started. |

### 3.2 Surface UI & Layouts (FSD §2)

| Component | Status | Notes |
| :--- | :--- | :--- |
| §2.1 Desktop dual layout (`Software Engineering` / `Knowledge Work`) | To do | Not started. |
| §2.2 Custom URI schemes & deep links | To do | Not started. |
| §2.3 SSH connect, WSL mode, standalone IDE & ACP extensions | To do | Not started. |

### 3.3 CLI Subcommands (FSD §3.1 — 19 subcommands)

| Subcommand | Status | Notes |
| :--- | :--- | :--- |
| `gg acp` | To do | ACP stdio server not started. |
| `gg agents` (`agent`) | To do | Not started. |
| `gg agentview` | To do | Not started. |
| `gg blame` | To do | Not started. |
| `gg changelog` | To do | Not started. |
| `gg checkpoints` | Done | `list`, `diff <id>`, `restore <id> [--code-only\|--chat-only]`, `gc`, `--json`. |
| `gg cost` (`usage`) | Done | `--session/--today/--month/--json`; alias `usage` wired. |
| `gg conversations` | Done | `list`, `clean` (archived-only, `--dry-run`), `compact <id> [--model]`. |
| `gg help [subcommand]` | On it | Top-level `gg help` works; `gg help <subcommand>` does not forward to subcommand help. |
| `gg install` | To do | Not started. |
| `gg local` | To do | Not started. |
| `gg mcp` | To do | Not started. |
| `gg mic-serve` | To do | Not started. |
| `gg models` | Done | `list`, `add`, `edit`, `sync`, `router`, `--json`. |
| `gg plugin` | To do | Not started. |
| `gg relay` | To do | Not started. |
| `gg remote-control` | To do | Not started. |
| `gg server` | Done | `start`, `status`, `stop`, `restart`, `run`; loopback-only, state 0600, detached child. Attach/env injection/remote bridge pending. |
| `gg update` | To do | Not started. |
| `gg vault` | Done | `add`, `list`, `edit`, `test`, `rotate`, `remove`, `unlock`, `lock`. |
| `gg trust` *(extra)* | Done | `status`, `add`, `remove`, `list` (beyond FSD list; supports Restricted Mode). |

### 3.4 CLI Startup Flags (FSD §3.2 — 27 flags)

| Flag | Status | Notes |
| :--- | :--- | :--- |
| `--mode` | To do | Not accepted/implemented. |
| `--model` | Done | Profile ID, `auto` (default); `orchestrator` rejected as unsupported. |
| `--effort` | To do | Uses profile thinking defaults only. |
| `--thinking-budget` | To do | Uses profile config only. |
| `--context-size` | Done | 0 = model profile; merged over settings/env. |
| `--auto-compact` | Done | `<50-95>%` \| `ask` \| `off`; merged over settings/env. |
| `--max-spend` | To do | Spend caps not implemented. |
| `--offline` | Done | Blocks non-local providers; env `GG_OFFLINE=1` too. |
| `--agent` | To do | Not started. |
| `--add-dir` | To do | Not started. |
| `-c`, `--continue` | Done | Resumes most recent conversation; mutually exclusive with `--conversation`. |
| `--conversation` | Done | Continue by ID. |
| `-i`, `--prompt-interactive` | To do | No TUI yet. |
| `-p`, `--print`, `--prompt` | Done | Headless single prompt. |
| `--output-format` | On it | `text` and `json` done; `stream-json` rejected as not implemented. |
| `--input-format` | On it | `text` only; `json`/`stream-json` rejected. |
| `--json-schema` | To do | Not started. |
| `--print-timeout` | Done | Whole-turn timeout. |
| `--disable-slash-commands` | On it | Flag accepted; slash runtime not implemented so leading `/` is always literal. |
| `--sandbox` | Done | Seatbelt/bubblewrap/AppContainer route for `run_command` (live Windows test; Unix compile-checked). |
| `--shell` | Done | `auto`, `pwsh`, `powershell`, `bash`, `zsh`, `sh`, `cmd`, `wsl`, or path. |
| `--settings` | To do | Inline/path settings override not implemented. |
| `--dangerously-skip-permissions` | Done | Approves `Ask` only; `Deny`/errors still block. |
| `--remote-control` | To do | Not started. |
| `--connect-host` / `--ssh-host` | To do | Not started. |
| `--server` / `--no-server` | To do | Daemon attachment mode not implemented. |
| `--project` / `--new-project` / `--log-file` | To do | Not implemented. |

### 3.5 Environment Variables (FSD §3.3)

| Variable(s) | Status | Notes |
| :--- | :--- | :--- |
| `GG_VAULT_PASSPHRASE_FILE` | Done | Argon2id vault passphrase file. |
| `GG_OFFLINE` | Done | `1`/`true`/`yes`. |
| `GG_CONTEXT_SIZE` | Done | Merged over settings; flags win. |
| `GG_AUTO_COMPACT` | Done | `85%`/`ask`/`off`; flags win. |
| `OPENROUTER_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`, `DEEPSEEK_API_KEY`, `GROQ_API_KEY`, `OLLAMA_HOST`, `GG_CUSTOM_BASE_URL` | To do | Provider env overrides not implemented (keys must be in vault). |
| `GG_MAX_SPEND_USD` | To do | Spend caps not implemented. |
| `GG_LOCAL_MAX_CONCURRENCY` | To do | `AgentOptions.LocalMaxConcurrency` exists; env not wired. |
| `GG_OTEL_EXPORTER_OTLP_ENDPOINT` | To do | OTLP export not implemented. |
| `GG_CLI_GRAPHICS`, `GG_CLI_OSC94`, `GG_CLI_MAC_OPTION_AS_ALT`, `GG_DISABLE_AUTO_UPDATE` | To do | No TUI/updater yet. |
| `GG_MIC`, `GG_PYTHON`, `GG_REMOTE_RELAY_URL`, `CRON_TZ`, `HTTPS_PROXY`, `NO_PROXY`, `EDITOR` | To do | Not implemented. |

### 3.6 Slash Commands (FSD §4 — catalog of 57 commands)

> No slash-command runtime exists yet: in `gg -p` a leading `/` prompt is always passed literally. Rows marked **On it** have underlying daemon/CLI primitives that the slash command would front, but the command itself is not wired.

| Slash command | Status | Notes |
| :--- | :--- | :--- |
| `/add-dir` | To do | |
| `/agents` | To do | |
| `/automation` | To do | |
| `/blame` | To do | Agent Blame not started. |
| `/boost` | To do | |
| `/browser` | To do | |
| `/btw` | To do | |
| `/changelog` | To do | |
| `/clear` (`/new`) | To do | |
| `/compact` | On it | Compaction engine + `gg conversations compact` exist; slash runtime absent. |
| `/config` (`/settings`) | To do | Settings file is read-only today. |
| `/context` | On it | Ceiling config + `--context-size` exist; slash/UI absent. |
| `/copy` | To do | |
| `/cost` (`/usage`) | On it | Ledger + `gg cost` exist; slash runtime absent. |
| `/customizations` | To do | |
| `/detach` | To do | |
| `/diff` | To do | |
| `/effort` | To do | |
| `/exit` (`/quit`) | To do | |
| `/feedback` | To do | |
| `/fork` (`/branch`) | To do | |
| `/generative_ui` | To do | |
| `/goal` | To do | |
| `/grill-me` | To do | |
| `/guide` | To do | |
| `/help` | On it | CLI help text exists; slash runtime absent. |
| `/hooks` | To do | |
| `/keybindings` | To do | |
| `/learn` | To do | |
| `/local-models` (`/local`) | To do | |
| `/mcp` | To do | |
| `/mcp-app-development` | To do | |
| `/migrate-agent-settings` | To do | |
| `/migrate-workflows` | To do | |
| `/model` | On it | Registry + `--model`/Auto exist; slash picker absent. |
| `/open` | To do | |
| `/permissions` | On it | Permission engine + rule files exist; slash manager absent. |
| `/plan` | To do | |
| `/plugin` (`/plugins`) | To do | |
| `/projects` | To do | |
| `/remote-control` | To do | |
| `/rename` | On it | Title lock implemented in store; slash absent. |
| `/resume` (`/switch`, `/conversation`) | On it | `gg -c` resumes latest; interactive picker absent. |
| `/review` (`/code-review`) | To do | |
| `/rewind` (`/undo`, `/checkpoint`) | On it | 5-mode engine + `gg checkpoints` exist; slash picker absent. |
| `/run-workflow` | To do | |
| `/schedule` | To do | |
| `/security-review` (`/sec-review`) | To do | |
| `/skills` | To do | |
| `/statusline` | To do | |
| `/tasks` | To do | |
| `/swarm` | To do | |
| `/teamwork` | To do | |
| `/theme` | To do | |
| `/thinking` | To do | |
| `/title` | To do | |
| `/vault` (`/keys`) | On it | Vault lib + `gg vault` CLI exist; slash TUI absent. |
| `/voice` (`/record`) | To do | |

### 3.7 Settings Schemas (FSD §5)

#### §5.1 Desktop Settings Catalog (`Cmd/Ctrl+,`)

| Category | Status | Notes |
| :--- | :--- | :--- |
| Preferences: General / Appearance / Voice & Shortcuts & Alerts | To do | Desktop UI not started. |
| Agent: Local Vault & Providers | To do | Vault backend exists; UI cards pending. |
| Agent: Model Registry (`models.json`) | To do | Registry backend exists; UI editor drawer pending. |
| Agent: Local Runtimes & Offline | To do | Partial backend (local adapters, offline gate, governor); UI manager pending. |
| Agent: Router, Context & Cost (Auto slots, Compaction, Spend Guards) | To do | Backend for Auto slots + compaction exists; settings UI + spend caps pending. |
| Agent: Checkpoints & Blame | To do | Checkpoint engine exists; Agent Blame not started; settings UI pending. |
| Agent: Permissions & Browser | To do | Permission engine backend exists; UI + browser pending. |
| System: Remote Control & SSH / OTLP | To do | Not started. |

#### §5.2 CLI `~/.gandhi-gravity/cli/settings.json` Keys

| Keys | Status | Notes |
| :--- | :--- | :--- |
| `permissions` | Done | Read by permission engine (deny/ask/allow rules). No `/permissions` writer yet. |
| `trustedWorkspaces` | Done | Read/written by `gg trust` (atomic 0600, preserves other keys). |
| `contextCeiling`, `compactionMode`, `compactionThresholdPct`, `compactionModel`, `maxRuleBytes` | Done | Read by `daemon.OpenCLISettings`; consumed by agent/CLI. |
| `model`, `agentMode`, `toolPermission`, `artifactReviewPolicy`, `enableTerminalSandbox`, `allowNonWorkspaceAccess`, `shell`, `offlineMode`, `sandboxProxy` | To do | Not read from settings yet (equivalent CLI flags where noted: `--shell`, `--offline`, `--sandbox`). |
| `spendCaps` (`perTurnUsd`, `perSessionUsd`, `dailyUsd`) | To do | Spend caps not implemented. |
| `localMaxConcurrency` | On it | `AgentOptions.LocalMaxConcurrency` implemented; settings key not wired. |
| `orchestrator` (`planner`, `executor`) | To do | Orchestrator not implemented. |
| `checkpoints` (`enabled`, `maxCount`, `retentionDays`) | To do | Engine defaults 100/30d exist; settings key not wired. |
| `agentBlame` (`enabled`, `gitNotes`) | To do | Not started. |
| TUI/theme/voice/remote/OTLP keys (`agentViewOnStart`, `sharedServer`, `colorScheme`, `lightColorScheme`, `darkColorScheme`, `altScreenMode`, `editor`, `editorMode`, `vimInsertFirst`, `verbosity`, `runningLightSpeed`, `copyOnSelect`, `usageIndicators`, `hideActiveItems`, `pickerGrouping`, `queuedMessages`, `clearScrollbackOnResize`, `disableSlashCommands`, `historySize`, `showThinking`, `useTerminalCursor`, `statusLine`, `title`, `voice`, `remoteControl`, `otel`) | To do | Not read/written yet. No settings persistence path other than trust writes; `$schema`/corrupt-recovery flow not implemented. |

### 3.8 Keyboard Shortcuts (FSD §6)

| Area | Status |
| :--- | :--- |
| §6.1 Desktop & Remote Control Web Client shortcuts | To do |
| §6.2 CLI TUI keybindings (`keybindings.json`) | To do |

### 3.9 Agent Subsystems (FSD §7)

#### §7.1 Built-in Agent Runtime Tools

| Tool | Status | Notes |
| :--- | :--- | :--- |
| `read_file` | Done | Paginated (800 lines / 45 KiB ceiling), 1 MiB line cap shortcut. |
| `write_file` | Done | Atomic write; `ArtifactMetadata` in `brain/<id>/` not yet supported. |
| `edit_file` | Done | Exact-once multi-hunk atomic replacement. |
| `run_command` | On it | Configurable shell, workspace-confined cwd, timeouts, output caps, sandbox routing. Missing: `WaitMsBeforeAsync`, `NotificationTimeoutSeconds`, `IsDaemon`/background tasks, process-group cleanup. |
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
| §7.3 Agent Blame provenance (`provenance.sqlite`, git blame mapping, `refs/notes/gandhi-blame`, popover) | To do | Not started. |
| §7.4 `/review` pipeline (targets `--branch`/`--stack`/PR/path, `--fix`, finding schema) | To do | Not started. |
| §7.4 `/security-review` pipeline (taint analysis, CWE/OWASP, scope footer, `--fix`) | To do | Not started. |
| Built-in subagents (`self`, `research`, `browser`, `image-generator`) | To do | Not started. |
| `Auto` router complexity selection (<5 ms) | Done | Keyword/length heuristic; no `openrouter/auto` delegation; does not yet consider transcript token length/tool/diff presence beyond prompt text. |
| `Orchestrator` (planner/executor pairing + escalation) | To do | Explicitly unsupported today. |
| Local GPU Concurrency Queue Governor | Done | Process-wide default limit 1 (`LocalMaxConcurrency` option, cap 32); settings/env wiring pending. |
| `/swarm`, `/boost`, `/teamwork`, `/run-workflow` | To do | Not started. |
| Scheduled automations / cron sidecars (`sidecars/<id>/sidecar.json`) | To do | Not started. |

### 3.10 Security, Customizations & MDM (FSD §8)

| Component | Status | Notes |
| :--- | :--- | :--- |
| `Deny > Ask > Allow` permission engine (admin/global/project/shared + hardening) | Done | See PRD-SEC-001. |
| OS kernel sandboxes (Seatbelt / bubblewrap / AppContainer) | On it | Windows AppContainer live-tested; Unix backends compile-checked + profile-arg unit tests only. |
| Workspace Trust / Restricted Mode gating | On it | Gates `.agents` permission rule files only. `mcp_config.json`, `hooks.json`, custom agents, workflows, plugin binaries, repo env vars not loaded/gated yet. |
| 5-tier customizations & pinned `always_on` rules | On it | Pinned global `AGENTS.md`/`GANDHI.md` rules loading + `maxRuleBytes` cap done. Workspace rules/tiers, skills, plugins, hooks, MCP, JSONC themes, marketplaces not started. |
| Self-hosted team policy (`admin_settings.json`) | On it | Permission ceiling enforced; allowed base URLs, sandbox requirement, MCP allowlists, relay URL not implemented. |

### 3.11 Lifecycle, Filesystem Map, Networking & SDK (FSD §9–§10)

| Component | Status | Notes |
| :--- | :--- | :--- |
| §9.1 Signed auto-updater (`Ed25519` manifest, `Restart to update`) | To do | Not started. |
| §9.2 Unified local filesystem & log path map | On it | Implemented paths: `~/.gandhi-gravity/vault.enc`, `data/conversations.sqlite`, `data/cost_ledger.sqlite`, `data/checkpoints/<project>/`, `data/brain/<id>/`, `config/models.json`, `config/AGENTS.md`/`GANDHI.md` (read), `cli/settings.json`, `cli/daemon/server.json`+`server.log`. Missing: sidecars, CLI logs, themes, keybindings, artifacts beyond dir lifecycle, restoration maps. |
| §9.3 Network egress footprint (zero mandatory cloud calls, loopback only) | Done | Local-first/offline behavior enforced; no telemetry calls; provider adapters only on explicit turns; `--offline` blocks non-local providers. |
| §10 Python SDK (`gandhi-gravity`) | To do | Not started. |

---

## 4. UI Components & Menus (`specs/gandhi_gravity_stitch_ui_components.md`)

> Entire TypeScript UI layer is **To do** (no `packages/ui`, `desktop`, `web-remote` yet). Do not create one-off styles; all components must use these primitives and semantic theme tokens (`gandhi_gravity_design_system.md`).

### 4.1 Theme Engine & Design System Tokens

| Component | Status | Notes |
| :--- | :--- | :--- |
| Semantic token system (`background`, `foreground`, `sidebar`, `card`, `cardBorder`, `primary`, `primaryForeground`, `codeForeground`, `link`, `success`, `warning`, `error`, `homeGlow`, wallpapers) + WCAG AA contrast | To do | No theme engine or `themes/<id>.json` loader yet. |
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
| MNU-27 | Agent Blame Causal Provenance Popover | To do (Agent Blame backend not started) |

### 4.4 Stitch Artboards

| Artboards | Status |
| :--- | :--- |
| Ten-artboard master composition matrix (Artboards 01–10) | To do |

---

## 5. What to Pick Next

Planned order lives in `docs/IMPLEMENTATION.md` §4. Current front of the queue:

1. **PRD-OSS-005** — spend circuit breakers (`spendCaps`, `--max-spend`, `GG_MAX_SPEND_USD`, clean pause/resume).
2. Remaining CLI surfaces: `gg acp`, TUI/Agent View, `gg blame`, `gg local`, `gg mcp`, `gg plugin`, `gg relay`/`remote-control`.
3. Finish partial daemon gaps where needed by upcoming features: Unix sandbox live verification, Restricted Mode gating for workspace configs, settings read/write wiring (`localMaxConcurrency`, `checkpoints`, `shell`, `offlineMode`), `gg server` tool env injection.
4. TypeScript side: theme tokens + `CMP-01..18`, `MNU-01..27`, Desktop shell, Remote Control web client.

**Do not duplicate work already recorded as Done** — read the matching section in `docs/IMPLEMENTATION.md` first for invariants and `shortcut:` notes.
