# AGENTS.md — Gandhi Gravity

Authoritative engineering rules for all AI coding agents working on **Gandhi Gravity** (`gg` / `gandhi`). Read this file completely before planning, editing code, or running commands.

---

## 1. Project Identity & Core Invariants

**Gandhi Gravity** is an **open-source (Apache-2.0), locally runnable, accountless, universal BYOK & pure Pay-As-You-Go (PAYG)** agentic software engineering and knowledge-work platform.

Never violate these non-negotiable product invariants:

1. **Zero SaaS, Zero Subscriptions, Zero Platform Quotas:** Do not introduce mandatory sign-in, subscription tiers, 5-hour/weekly quota lockouts, prepaid credit systems, or feature gates. Every capability (`/swarm`, `/boost`, `/teamwork`, `/review`, `/security-review`, `/automation`) is unlocked for all users.
2. **Zero Default Telemetry:** Outbound telemetry and prompt logging must **never** be enabled by default. Observability is strictly opt-in via user-configured local logs or self-hosted OTLP (`GG_OTEL_EXPORTER_OTLP_ENDPOINT`).
3. **Local-First & Offline-Capable:** The app, CLI, and daemon must start and operate with **zero external network calls** when configured with local runtimes (`Ollama`, `LiteRT-LM`, `llama.cpp`, `LM Studio`, `vLLM`) or `--offline`.
4. **Universal BYOK, Never Single-Vendor Lock-In:** Never hardcode proprietary model IDs or single-vendor assumptions into core orchestration, `Auto` routing, compaction, or UI components. Route everything through the **Provider Normalization Adapter** and editable `models.json`.
5. **Native Mobile Apps Are Out of Scope:** Do not design, scaffold, or add code for native iOS or Android apps. Multi-device control is handled strictly via **Outbound E2EE Remote Control** across desktops, laptops, SSH hosts, and desktop web browsers.
6. **Unified Local Store:** Desktop App, `gg` CLI, Standalone IDE, and ACP extensions **must** share the single local store under `~/.gandhi-gravity/data/`—never create separate per-surface conversation databases.

### Development Environment & Bootstrap

Before editing, confirm the machine can build and test (full details in `README.md`):

* **Required:** Go `1.26+` (`go version`; tested with Go 1.27.5) and `git` on `PATH` (checkpoint shadow-git + tests shell out to git). First build/test needs network access or a populated `GOMODCACHE` to fetch Go modules.
* **Optional:** a C compiler for `CGO_ENABLED=1 go test -race`; `buf` + `protoc-gen-go` (`v1.36.11`) + `protoc-gen-connect-go` only when editing `.proto` files (generated bindings are committed); `bwrap` (Linux) / Windows 11 24H2+ for live sandbox tests (they skip if unavailable). No Node/TypeScript toolchain is required until UI packages are scaffolded.
* **Workspace rule:** the repo root is a `go.work` workspace, not a module. Always pass explicit package paths, e.g. `go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...`; `go test ./packages/...` fails. Build the CLI to a temp path (`go build -o <tmp>/gg ./packages/cli/cmd/gg`), never into the repo root.
* **Hermetic tests:** tests set temp `HOME`/`USERPROFILE`, use fake providers/keyrings and temp passphrase files; never put real secrets in tests or commit `~/.gandhi-gravity/` data.
* **Fresh checkout is enough:** proto/bindings and schemas are committed; no codegen, database seed, or configure step is required before running the verification gates in §6.

---

## 2. Monorepo Layout & Ownership Boundaries

When multiple agents work in parallel, assign **strictly disjoint directory ownership** (one Git worktree per worker):

```text
gandhi-gravity/
├── AGENTS.md                 # Global agent rules (this file)
├── specs/                    # PRD, FSD, Stitch DESIGN.md & UI component specs
├── packages/
│   ├── proto/                # Connect RPC, ACP, models.json & settings.json schemas (SOURCE OF TRUTH)
│   ├── daemon/               # Core runtime (`gg server`): unified store, agent loop, checkpoints,
│   │                         #   Agent Blame, /review engine, OS sandbox, cron sidecars
│   ├── vault/                # OS Keyring + Argon2id/AES-256-GCM vault.enc + provider adapters
│   ├── relay/                # Stateless outbound E2EE Remote Control relay (`gg relay`)
│   ├── cli/                  # `gg` / `gandhi` TUI, headless `-p`, `gg acp`, `gg mic-serve`
│   ├── ui/                   # The 18 canonical Stitch primitives (CMP-01..18) + theme token system
│   ├── desktop/              # Thin desktop shell wrapping `packages/ui` + daemon
│   ├── web-remote/           # Bundled static Remote Control web client (served by daemon/relay)
│   ├── extensions/           # VS Code / ACP IDE extension bridges
│   └── sdk-python/           # `gandhi-gravity` Python SDK (Apache-2.0)
└── tests/
    └── e2e/                  # Cross-surface integration, checkpoint, sandbox & security tests
```

### Contract-First Rule (`packages/proto/`)
* Treat `packages/proto/` as the **single source of truth** for `ConversationService`, `VaultService`, `models.json`, `settings.json`, `/review` finding JSON, Agent Blame records, and Remote Control E2EE messages.
* **Do not** silently alter existing schema fields or RPC signatures. Any contract change must update `packages/proto/`, regenerate bindings, and update dependent callers + tests in the same PR.

### Current Implementation Status
* **Stack:** Go modules for `packages/daemon`, `packages/cli`, and `packages/relay`; TypeScript for UI surfaces (`packages/ui`, `desktop`, `web-remote`, `extensions`); unified via root `go.work`.
* **Implemented so far:** `packages/proto` (`VaultService` + `ConversationService` contracts with generated Go and Connect bindings; `schemas/models.schema.json`), `packages/vault` (PRD-OSS-003 vault, normalized OpenAI-compatible/Anthropic chat + catalog adapters with tool-calling support), `packages/daemon` (PRD-CAP-001 unified SQLite/JSONL store + ConversationService handler, PRD-MOD-001 `models.json` registry, PRD-OSS-004 cost ledger, PRD-SEC-001 permission engine, PRD-SEC-002 Workspace Trust/Restricted Mode + Seatbelt/bubblewrap/AppContainer command sandbox, FSD §7.1 built-in tool loop with configurable shell, PRD-CAP-005 shadow-tree checkpoints + partial compaction, agent turn loop `Agent.RunTurn` with Auto complexity routing, the local GPU concurrency governor, and user-controlled context ceiling/compaction policy with pinned global rules), `packages/cli` (headless `gg vault`, `gg trust`, `gg -p` prompt execution with `-c` resume, `gg server` shared local daemon lifecycle, and `gg models`/`gg cost`/`gg checkpoints`/`gg conversations` management — no TUI/ACP/other commands yet). Everything else in the layout is still planned.
* **Commands, design decisions, deferred items, and the slice log live in `docs/IMPLEMENTATION.md`** — read it before starting a new slice, and update it after finishing one (see §6 Verification Gate 6).

---

## 3. Non-Negotiable Security & Cryptography Rules

1. **Zero Plaintext Secrets:**
   * API keys, OAuth tokens, and custom auth headers **must only** be stored via `VaultService`: OS Native Keyring (`org.gandhi-gravity.vault`) with **Argon2id (`m=64MiB, t=3, p=4`) + AES-256-GCM** encrypted `~/.gandhi-gravity/vault.enc` fallback.
   * **Never** write raw secrets to `settings.json`, `models.json`, SQLite transcripts, logs, crash bundles, test fixtures, or outbound Remote Control payloads. Expose only opaque `keyId` UUIDs and masked prefixes in UI/RPC responses.
2. **Permission Engine (`Deny > Ask > Allow`):**
   * Always enforce strict **`Deny > Ask > Allow`** precedence across `admin_settings.json` ceiling + Global + Project + Shared rule scopes.
   * Harden `command(...)` matchers against subshells (`$(...)`, backticks), env-hijacking vars (`LD_PRELOAD`, `DYLD_*`, `PATH=`), compound shell chaining, and cross-platform shells (`pwsh`, `powershell`, `cmd`, `bash`, `zsh`).
3. **OS Kernel Sandbox & Restricted Mode:**
   * Confine writes to workspace + temp directories via macOS Seatbelt (`sandbox-exec`), Linux `bubblewrap`, and Windows 11 24H2+ `AppContainer`. Always mask `~/.ssh`, `.env`, `.git-credentials`, and `~/.gandhi-gravity/vault.enc`.
   * Untrusted repositories must open in **Restricted Mode**, blocking workspace `mcp_config.json`, `hooks.json`, custom agents, Python workflows, plugin binaries, and repo env vars until explicitly trusted.
4. **Outbound-Only Remote Control:**
   * Remote Control must **never** open inbound firewall ports or execute user code on a cloud server. All files, Vault keys, MCPs, and sandboxes remain on the host workstation; authenticate paired devices with accountless **Ed25519 / X25519 Noise `XX` E2EE** keys.
5. **Security Review Gate:**
   * Any PR modifying `packages/vault/`, `packages/relay/`, OS sandboxing, permission matching, shell spawning, SSH provisioning, or MCP OAuth **must** pass `/security-review` before merging.

---

## 4. Core Subsystem Engineering Rules

* **5-Mode Atomic Checkpointing (`/rewind`):**
  * Snapshot working trees strictly via a **private Git plumbing index** (`GIT_INDEX_FILE=~/.gandhi-gravity/data/checkpoints/<project-id>/shadow.index`). **Never** mutate the user's real `.git/index`, `.git/HEAD`, stash stack, or reflog.
  * Respect `.gitignore`, skip blobs `> 50 MiB`, and enforce rolling retention (`100` checkpoints / `30 days`).
  * All 5 operations must remain atomic and previewable: *(1) Restore code & chat, (2) Restore code only, (3) Restore chat only, (4) Summarize from here to latest, (5) Summarize start up to here*.
* **User-Controlled Context & Compaction:**
  * Never hardcode hidden backend auto-compaction thresholds. Honor user settings for `effectiveContextSize`, `compactionMode` (`auto` | `ask` | `off`), `compactionThresholdPct` (`50–95%`), and `compactionModel`.
  * Pinned global `always_on` rules (`~/.gandhi-gravity/config/AGENTS.md` / `GANDHI.md`) must never be silently evicted.
* **`Auto` Router & Local GPU Governor:**
  * `Auto` routes across **4 user-mapped capability slots** (`fast`, `coding`, `reasoning`, `localPrivate`) and must emit an attribution badge (`Auto -> <provider>/<model>`) plus PAYG token/USD receipt on every turn.
  * All requests targeting local GPU runtimes must pass through the **Local GPU Concurrency Queue Governor** (`localMaxConcurrency`, default `1`) to prevent VRAM thrashing during `/swarm` or `/boost`.
* **Agent Blame Provenance:**
  * Write compact hunk provenance records to `provenance.sqlite` (and optionally `refs/notes/gandhi-blame` only when explicitly enabled per repo). Never dump full transcripts into Git Notes.
* **Configurable Execution Shell:**
  * Never hardcode Windows PowerShell 5.1. Always resolve commands through the user's configured `shell` setting (`auto`, `pwsh`, `powershell`, `bash`, `zsh`, `wsl`).
* **Local-First Cost Guardrails:**
  * Support optional user-set soft/hard spend caps (`perTurnUsd`, `perSessionUsd`, `dailyUsd`, default `0` / off). Reaching a cap pauses the turn cleanly—never fails destructively.

---

## 5. UI & Design System Rules (`packages/ui/`)

1. **Reuse the 18 Canonical Primitives:** All Desktop and Remote Control Web UI must be built exclusively from **`CMP-01` – `CMP-18`** and **`MNU-01` – `MNU-27`** (defined in `specs/gandhi_gravity_stitch_ui_components.md`). **Do not** create one-off ad-hoc button, pill, modal, or menu styles.
2. **Bind to Theme Tokens:** Never hardcode hex colors inside components. Use semantic theme tokens (`background`, `foreground`, `sidebar`, `card`, `cardBorder`, `primary`, `primaryForeground`, `codeForeground`, `link`, `success`, `warning`, `error`, `homeGlow`) and maintain WCAG AA contrast (`>= 4.5:1` body/primary controls, `>= 3:1` accents/comments).
3. **Dual Layouts Must Stay Equivalent Under the Hood:** Both `Software Engineering` and `Knowledge Work` layouts run the **exact same agent runtime** and hot-swap live without restarting.
4. **Zero-Loss Drafts & Locked Titles:** Switching tabs/files must never clear unsent composer text. Manual conversation renames must set `titleLocked: true` so auto-summaries never overwrite them.
5. **Accessibility & RTL:** Preserve full keyboard-only navigation, Screen Reader ARIA announcements, and RTL alignment for interactive cards and file viewers.

---

## 6. Agent Workflow, Branching & Definition of Done

### Before Coding
* Read the relevant requirement IDs in `specs/gandhi_gravity_prd.md` and `specs/gandhi_gravity_fsd.md`.
* For multi-file or cross-package work, write a brief plan (files touched, schema impact, tests to add) before editing.
* Keep each PR scoped to **one vertical slice / requirement ID** (e.g., `feat(daemon): 5-mode shadow-tree checkpoint engine (PRD-CAP-005)`).

### Verification Gates (Required Before Completing Any Task)
1. **Unit & Integration Tests:** Every new daemon, vault, router, checkpoint, blame, or CLI feature must be testable headlessly (no manual GUI clicking required to prove correctness).
2. **Build, Typecheck & Lint:** Run the affected package's build, typecheck, and linter; fix all errors before reporting done.
3. **No `.git` / Secret / Scope Leaks:** Verify no plaintext keys, no telemetry calls added, no mobile app code added, and no unintended changes outside your assigned package scope.
4. **Code & Security Review:** Run `/review` on non-trivial diffs and `/security-review` on security-sensitive packages.
5. **Update Docs & Schemas:** Keep CLI `--help`, JSON schemas, and `specs/` aligned with implemented behavior.
6. **Record Implementation Notes (Required After Every Feature):** When a feature/slice is done, add an entry to `docs/IMPLEMENTATION.md`: PRD/requirement ID, commit, what shipped, key design decisions, new contracts/commands, deferred items and any `shortcut:` notes, and the verification commands actually run. Also update the §2 "Current Implementation Status" summary if package layout, stack, or build commands changed. Keep `AGENTS.md` concise — details belong in `docs/IMPLEMENTATION.md`.

### When Blocked or Ambiguous
* Prefer asking the user over guessing on schema-breaking changes, cryptographic protocol choices, or new external dependencies.
* Never bypass failing tests, disable linters, or weaken sandbox/permission checks to make a build pass.

---

## 7. Specification Index

* **Product Requirements (PRD):** `specs/gandhi_gravity_prd.md`
* **Functional Specification (FSD):** `specs/gandhi_gravity_fsd.md`
* **UI Components & Menus (Google Stitch):** `specs/gandhi_gravity_stitch_ui_components.md`
* **Design system:** `specs/gandhi_gravity_design_system.md`
* **Implementation Notes (living slice log & decisions):** `docs/IMPLEMENTATION.md`
* **Development Status Matrix (Done / On it / To do per spec item):** `STATUS.md`
* **Local Development Setup (prerequisites, build/test commands):** `README.md`