# Gandhi Gravity

**Build, verify and research with any AI agents — locally, with your own keys, without accounts or quotas.**

Gandhi Gravity is a local-first, open-source (Apache-2.0) agentic workspace. Store your own provider keys in an encrypted local vault (or use local models offline), run agent turns that can read/edit files and run commands under a permission engine and OS sandbox, checkpoint every turn, inspect AI-authored code provenance, and review/security-review diffs — all from your terminal.

> **Current status:** the Go CLI is the working surface today: an interactive Bubble Tea TUI (`gg -i`), a headless mode (`gg -p`) for scripting/CI, an ACP stdio server for editors (`gg acp`), and management commands. The TypeScript Desktop/Web UI is still planned. See [`STATUS.md`](STATUS.md) for the per-requirement map.

---

## Quick Start

### 1. Prerequisites

| Tool | Required? | Notes |
| :--- | :--- | :--- |
| **Go 1.26+** (tested with 1.27.5) | Required | `go version` must work. |
| **Git** | Required | Used by checkpoints and review/blame features; must be on `PATH`. |
| Network access on first build (or a populated `GOMODCACHE`) | Required once | Downloads Go modules. |
| A C compiler | Optional | Only for `-race` tests (`CGO_ENABLED=1`). |
| `buf` + `protoc-gen-go` + `protoc-gen-connect-go` | Optional | Only when editing `.proto` files; generated bindings are committed. |
| OS sandbox backend | Optional | Windows 11 24H2+ for AppContainer, macOS `sandbox-exec`, Linux `bwrap`. Live sandbox tests skip when unavailable. |

### 2. Build

```sh
git clone <repository-url>
cd gandhi-gravity

# Repo root is a Go workspace, not a module — name package paths explicitly.
# macOS / Linux / Git Bash:
go build -o /tmp/gg ./packages/cli/cmd/gg
```

On **Windows PowerShell/cmd**, build directly to an `.exe` on your `PATH` (Windows does not resolve extensionless binaries by command name, and `/tmp` is a Git Bash path):

```powershell
New-Item -ItemType Directory -Force "$env:USERPROFILE\bin" | Out-Null
go build -o "$env:USERPROFILE\bin\gg.exe" ./packages/cli/cmd/gg
[Environment]::SetEnvironmentVariable(
  "Path",
  "$env:USERPROFILE\bin;" + [Environment]::GetEnvironmentVariable("Path", "User"),
  "User"
)
# Open a new terminal, then:
gg help
```

Put the binary somewhere on your `PATH` (for example `~/bin/gg` or `%USERPROFILE%\bin\gg.exe`); the `gandhi` alias / `gg install` command is not implemented yet.

### 3. Add a provider key or use a local model

Keys are stored only in the encrypted local vault (`~/.gandhi-gravity/vault.enc`, backed by your OS keyring). Never pass secrets on the command line — `gg vault add` reads the key from stdin:

```sh
# Cloud example: any OpenAI-compatible gateway (base URL required for custom endpoints)
gg vault add openai-compatible --label "My provider" --base-url "https://api.example.com/v1"
# (paste API key when prompted, or pipe it: printf '%s' "$KEY" | gg vault add ...)

# Cloud examples: openrouter, anthropic, openai, deepseek, groq, mistral, together, fireworks, xai
gg vault add openrouter --label "OpenRouter"

# Local runtime examples (offline-capable)
gg vault add ollama       --label "Local Ollama"
gg vault add lmstudio     --label "LM Studio"
gg vault add vllm         --label "vLLM"

gg vault test             # probe key validity/latency
gg vault list             # show key IDs, masked keys, providers
```

Chat adapters exist for the OpenAI-compatible family (OpenAI, OpenRouter, DeepSeek, Groq, Mistral, Together, Fireworks, xAI, `openai-compatible`, Ollama, LM Studio, vLLM) and Anthropic. Some providers (`google-genai`, `azure-foundry`, `vertex-ai`, `aws-bedrock`, `litert-lm`) can be stored in the vault but do not have chat adapters yet.

### 4. Register a model

```sh
# Replace <key-id> with the ID printed by `gg vault list`.
gg models add openai-compatible/my-model \
  --provider-adapter openai-compatible \
  --model-slug my-model \
  --vault-key-id <key-id> \
  --label "My Model"

gg models list
```

Model pricing, context limits, reasoning settings and capability flags live in `~/.gandhi-gravity/config/models.json`. For tool-calling agents set `"capabilities": { "tools": true, ... }`; set `pricingPer1MTokensUsd` if you want accurate PAYG cost tracking.

Point the Auto router at one or more profiles:

```sh
gg models router --enable \
  --fast openai-compatible/my-model \
  --coding openai-compatible/my-model \
  --reasoning openai-compatible/my-model
```

### 5. Run your first prompt (headless)

```sh
gg -p "Summarize this repository and suggest three improvements." --model auto
```

### 6. Launch the interactive TUI

```sh
gg -i "Explain what this project does"        # initial prompt, then stay interactive
gg -i "Continue where we left off" -c         # resume the most recent conversation
gg -i "Review the parser" --model my-profile  # explicit model profile
gg -i "Do the task" --mode accept-edits       # start in a specific permission mode
```

`-i` / `--prompt-interactive` opens the full-screen-capable terminal UI and keeps it open after the initial turn. Use `--alt-screen` (or `"altScreenMode": "always"` in settings) for the alternate terminal screen; inline mode is the default.

---

## Interactive TUI Guide

The TUI is built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and uses Gandhi Gravity's obsidian/cobalt design language (with automatic plain-text fallback).

### What you see

- **Header bar:** `Gandhi Gravity`, the current conversation title, active model, and permission mode.
- **Transcript:** user prompts, assistant answers, model/token/cost receipts, tool call/result lines, checkpoints, spend warnings and compaction notices.
- **Approval / compaction cards:** focused cards for tool approvals and context-compaction choices.
- **Composer card:** `[mode] > your draft` at the bottom; drafts are persisted per conversation under `~/.gandhi-gravity/cli/drafts/`.
- **Footer:** quick key hints for the active view.
- **Agent View overlay** (`Alt+[` / `Alt+]`): browse saved conversations, switch with `Enter`, return with `Esc`.

### Feature tour

**Chat & turns**
- `Enter` send · `Backspace` edit · `Esc` clear draft · `Up`/`Down` command history.
- `Ctrl+C` cancels the running turn (or clears input when idle).
- `Ctrl+D` exits on an empty input.
- `--mode` / `Shift+Tab` cycles execution modes: `default → accept-edits → auto → plan` (shown in the header). Plan mode blocks mutating tools and lets you explore read-only.
- `Ctrl+O` toggles the detailed tool/model trajectory lines.
- `/clear` (or `/new`) starts a fresh conversation view; `/exit` quits.

**Permissions & approvals**
- When a tool needs approval, the approval card shows the action and reason:
  - `y` approve once
  - `n` deny
  - `A` approve everything for this session
- `toolPermission` settings (`request-review`, `proceed-in-sandbox`, `always-proceed`, `strict`) and `agentMode` decide what runs automatically. `Deny` rules always win.
- `--dangerously-skip-permissions` auto-approves `Ask` requests in headless mode (Deny rules still block); use only in disposable sandboxes.
- `--sandbox` runs `run_command` inside Seatbelt / bubblewrap / AppContainer.

**Context, compaction & spend safety**
- Context ceiling: `--context-size <tokens>` or `/context [size]` (for example `/context 256k`).
- Compaction: `--auto-compact <50-95>%|ask|off`. In `ask` mode the TUI shows the three choices:
  1. Compact Now · 2. Summarize Partial Range (enter `FROM-TO`) · 3. Continue Without Compacting.
- Spend circuit breakers (off by default): set `spendCaps` in `~/.gandhi-gravity/cli/settings.json`, or use `/cost cap <usd>` / `/cost reset-cap`; `--max-spend` / `GG_MAX_SPEND_USD` apply a per-run session cap. Warnings appear at 80% of a cap; hitting a cap pauses cleanly before further provider/tool calls.
- Cost breakdown: `gg cost` or `/cost --json` in the TUI.

**Checkpoints & rewind**
- Every turn automatically snapshots the workspace into a private shadow Git store (never touches your real `.git` index/history).
- `/rewind` opens a picker: choose a checkpoint, then one of the five atomic operations:
  1. Restore code & conversation · 2. Restore code only · 3. Restore conversation only · 4. Summarize from here to latest · 5. Summarize start up to here.
- Headless equivalents: `gg checkpoints list|diff|restore|gc`.

**Code review & blame**
- `/review` or `/security-review` in the TUI delegates to the review engine; headless: `gg review` / `gg security-review [path] [--branch <base>] [--stack] [--fix] [--json]`.
- `/blame <file> [--lines L1-L2] [--json]` shows which AI turn/model/prompt authored lines; provenance is stored locally in `~/.gandhi-gravity/data/blame/provenance.sqlite`.

**Pickers & slash commands**
Type `/` for commands. Core commands available from both headless `gg -p` and the TUI:

| Command | What it does |
| :--- | :--- |
| `/help` | List slash commands and tips |
| `/model [id] [prompt]` | Open model picker, validate/set session model, or run one turn with `<id>` without changing the default |
| `/resume [id]` | Pick a conversation (or switch by ID) |
| `/rewind [id]` | Checkpoint + 5-mode rewind picker (headless: list/restore) |
| `/plan <task>` | Run a read-only planning turn |
| `/compact [--model id]` | Compact the current conversation transcript |
| `/context [size]` | Show or set this conversation's context ceiling (`256k`, `1m`, `0`) |
| `/cost [cap <$> \| reset-cap]` | Cost report or spend-cap management |
| `/permissions [allow\|ask\|deny <rule> \| remove <rule>]` | List permission rules or edit global rules |
| `/rename <title>` | Rename and lock the current conversation title |
| `/diff [--stat]` | Working-tree diff |
| `/blame <file>` | Agent Blame lookup |
| `/review`, `/security-review` | Structured review workflows |
| `/vault <args>` | Vault management (`/vault list`, etc.) |
| `/keybindings` | Show keybindings file path and contents |
| `/clear`, `/exit` | Fresh conversation view / quit |

Other slash commands in the full catalog (multi-agent, browser, voice, plugins, automations, etc.) are not implemented yet.

**Keybindings**

Core bindings are configurable in `~/.gandhi-gravity/cli/keybindings.json`:

```json
{
  "bindings": {
    "cli.exit": "ctrl+d",
    "cli.cancel": "ctrl+c",
    "cli.escape": "esc",
    "cli.enter": "enter",
    "mode.cycle": "shift+tab",
    "trajectory": "ctrl+o",
    "agentView": "alt+["
  }
}
```

Missing or invalid files fall back to the defaults; conflicting duplicate keys keep the first action. Other fixed keys: `Up`/`Down` history, `Backspace`, `y`/`n`/`A` approvals, `1`/`2`/`3` in pickers, `Esc` to cancel a picker.

**Color and terminal support**
- Colors adapt to `NO_COLOR`, `TERM=dumb`, `TERM=*256color`, `COLORTERM=truecolor|24bit`, and Windows Terminal. Unsupported terminals get plain text.
- Model/tool/provider output is stripped of terminal escape sequences and control characters before rendering.
- Wide characters/CJK/emoji are measured with display width and truncated to the terminal width.
- `--alt-screen` (or `"altScreenMode": "always"|"on"`) enables the alternate screen; `"auto"`/`"never"` and the default are inline.

### Running the TUI without a real keyboard

The TUI is normally run in a terminal. For scripted checks, use `gg -p` (headless), `gg acp` (JSON-RPC over stdio), or the TUI model tests (`go test ./packages/cli/internal/tui/...`).

---

## Headless CLI & Management Cheat Sheet

```sh
# Headless one-shot turns (text / json / stream-json output)
gg -p "Summarize README.md" --output-format json
gg -p "Fix the failing test" --model auto --sandbox --shell pwsh
gg -p "Continue" -c                    # resume latest conversation
gg -p "Use JSON input" --input-format json < request.json
printf '{"type":"user","text":"hello"}\n' | gg -p --input-format stream-json

# Other surfaces
gg acp                                  # Agent Client Protocol stdio server
gg server start | status | stop         # local loopback daemon

# Review & Agent Blame
gg review [path] [--branch main] [--stack] [--fix] [--json]
gg security-review [path] [--fix] [--json]
gg blame file.go [--lines 10-20] [--json]

# Keys, models, cost, conversations
gg vault <add|list|edit|test|rotate|remove|unlock|lock>
gg models <list|add|edit <id>|sync [provider]|router>
gg cost [--session <id>|--today|--month] [--json]
gg conversations <list|clean|compact>
gg trust <status|add|remove|list>
gg local status | discover              # probe local runtimes
gg agentview [search] [--needs-you] [--json]
gg help <subcommand>
```

Useful flags for `gg -p` / `gg -i`: `--model`, `--mode`, `--effort`, `--thinking-budget`, `--context-size`, `--auto-compact`, `--max-spend`, `--offline`, `--sandbox`, `--shell`, `--settings '{...}'`, `--json-schema`, `--agent <name>`, `--add-dir <path>`, `--log-file <path>`, `--project <id>`, `--new-project`, `--alt-screen`. Run `gg -h` for the full list.

---

## Settings, Security & Privacy

- **Accountless & zero telemetry:** no login, no quotas, no outbound telemetry. `--offline` (or `GG_OFFLINE=1`) blocks non-local providers.
- **Secrets stay local:** vault keys never appear in `settings.json`, `models.json`, transcripts, logs, or Git Notes. `gg vault` prints only masked values.
- **Permissions:** `Deny > Ask > Allow` precedence across admin/global/project/shared rule files; edits to rule files apply immediately. Default is `Ask`. Untrusted workspaces open in Restricted Mode and ignore workspace `.agents` rules/agent personas until `gg trust add`.
- **Sandbox:** optional OS-level confinement for `run_command` (`--sandbox` or `"enableTerminalSandbox": true`). It masks `~/.ssh`, `.env*`, `.git-credentials`, and `vault.enc`; sandboxed commands receive only a minimal OS environment plus the four injected `GG_*` coordination variables (`GG_LS_ADDRESS`, `GG_CSRF_TOKEN`, `GG_CONVERSATION_ID`, `GG_PROJECT_ID`).
- **Network & proxies:** outbound provider calls honor `HTTP_PROXY`, `HTTPS_PROXY`, and `NO_PROXY` through Go's default HTTP transport (verified by `packages/vault/TestChatHonorsProxyEnv`). `--offline` still blocks non-local providers.
- **Settings file:** `~/.gandhi-gravity/cli/settings.json` (sparse JSON; unknown keys ignored). Common keys: `spendCaps`, `agentMode`, `toolPermission`, `shell`, `offlineMode`, `allowNonWorkspaceAccess`, `altScreenMode`, `checkpoints`, `agentBlame`, `contextCeiling`, `compactionMode`, `compactionThresholdPct`, `compactionModel`, `permissions`. A corrupt settings file is backed up as `settings.json.corrupted.<timestamp>` on next write.
- **Data layout:** everything lives under `~/.gandhi-gravity/` — `vault.enc`, `data/conversations.sqlite`, `data/cost_ledger.sqlite`, `data/checkpoints/<project>/`, `data/blame/provenance.sqlite`, `config/models.json`, `config/AGENTS.md`/`GANDHI.md`, `config/agents/<name>.md`, `cli/settings.json`, `cli/keybindings.json`, `cli/drafts/`.
- For headless vault unlocking set `GG_VAULT_PASSPHRASE_FILE` to a `0600` file containing your passphrase; otherwise the OS keyring is used.

---

## Known Gaps (short list)

- Desktop/Web UI not built yet: `packages/ui` has the TypeScript/Vitest toolchain and semantic theme tokens (`src/theme/tokens.ts`, WCAG AA tests) only; `CMP-01..18`, `MNU-01..27`, `packages/desktop`, and `packages/web-remote` are next (UI MVP B1–B5).
- OS sandbox 403 marker and `gg local pull`/`serve` + RAM/VRAM fit badges not implemented (LiteRT/VRAM probes intentionally excluded).
- Multi-agent commands (`/swarm`, `/boost`, `/teamwork`, `/run-workflow`, `/goal`), built-in browser, voice, MCP/plugins/marketplaces, automations, generative UI, remote control relay/SSH/WSL, Standalone IDE, Python SDK are post-MVP.
- Some TUI interactions are covered by Unix PTY tests; Windows terminal behavior uses a manual checklist (see `docs/IMPLEMENTATION.md`). macOS Seatbelt / Linux bubblewrap live confinement is verified on hosted CI when available.
- Thick edge-case coverage lives in `STATUS.md` and `docs/IMPLEMENTATION.md`.

---

## Development Setup

### Build & verify

The repository root is a Go workspace (`go.work`), not a module, so always address modules explicitly:

```sh
go build ./packages/proto/... ./packages/vault/... ./packages/cli/... ./packages/daemon/...
go vet   ./packages/proto/... ./packages/vault/... ./packages/cli/... ./packages/daemon/...
gofmt -l packages tests                 # must print nothing

# Hermetic tests: temp HOME, fake providers, fake keyring; no network or real keys needed
go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/... ./tests/e2e/...

# Formal CLI MVP integration gate (builds gg to a temp dir, fake provider)
(cd tests/e2e && go test -count=1 -v)

# UI toolchain (Node 20+ / npm; workspace root)
npm install
npm run ui:test
npm run ui:typecheck

# Race tests (needs a C compiler on PATH)
CGO_ENABLED=1 go test -race ./packages/vault/... ./packages/cli/... ./packages/daemon/...
```

Do **not** run `go test ./packages/...` — it fails because the root is a workspace. `TestStartStopRestartWithBinary` shells out to `go build`, so `go` must be on `PATH` for tests.

### Optional: Proto regeneration

Only when changing `packages/proto/**/*.proto`:

```sh
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
go install connectrpc.com/connect/cmd/protoc-gen-connect-go@v1.21.1
go install github.com/bufbuild/buf/cmd/buf@latest
# Ensure $(go env GOPATH)/bin is on PATH, then from packages/proto:
cd packages/proto
buf lint && buf generate
```

Proto files must live at `packages/proto/<proto package path>/...` (e.g. `product/v1/conversation.proto`).

CI (`.github/workflows/ci.yml`) runs vet, tests, race (Linux), and cross-builds on Ubuntu, macOS, and Windows.

---

## Specifications & Project Docs

The files in `specs/` are the single source of truth for the product:

- `specs/gandhi_gravity_prd.md` — Product Requirements Document
- `specs/gandhi_gravity_fsd.md` — Functional Specification Document
- `specs/gandhi_gravity_stitch_ui_components.md` — UI components & menus catalog
- `specs/gandhi_gravity_design_system.md` — design tokens & visual system

Working docs:
- `AGENTS.md` — engineering rules, invariants, verification gates and slice workflow
- `STATUS.md` — Done / On it / To do status matrix + roadmap/MVP milestones
- `docs/IMPLEMENTATION.md` — per-slice decisions, tests, deferred items and `shortcut:` notes
