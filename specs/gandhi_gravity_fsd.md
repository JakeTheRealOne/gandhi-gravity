# Gandhi Gravity — Functional Specification Document (FSD)

**Document Status:** v1.0 Open-Source Functional & Technical Specification (Apache-2.0)  
**Companion Documents:** [gandhi_gravity_prd.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/gandhi_gravity_prd.md) · [gandhi_gravity_stitch_ui_components.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/gandhi_gravity_stitch_ui_components.md)

---

## 1. Runtime Architecture, Local Vault, Routing & Remote Control Protocols

### 1.1 Turn Execution, Checkpointing, Routing & Security Lifecycle

```mermaid
sequenceDiagram
    participant U as User / Paired Remote Device
    participant UI as Surface (App / gg CLI / IDE / Web Client / SDK)
    participant RT as Gandhi Gravity Local Daemon (Language & Hub Server)
    participant CK as Git Shadow-Tree Checkpoint & Blame Engine
    participant HK as Lifecycle Hooks (hooks.json)
    participant PE as Permission Engine (Deny > Ask > Allow)
    participant SB as OS Sandbox / Browser / MCP
    participant MR as Smart Router ('Auto' / Orchestrator) & Provider Adapter
    participant LLM as Upstream BYOK Provider or Local Runtime (Ollama / LiteRT)

    U->>UI: Submit Prompt (@mentions, /commands, media)
    UI->>RT: Enqueue Turn + Verify Optional Local Spend Cap
    RT->>CK: Snapshot Pre-Turn Workspace Tree (private GIT_INDEX_FILE)
    RT->>HK: Fire SessionStart / PreInvocation
    RT->>MR: Resolve Model ('Auto' 4-Slot Classifier or Explicit Model + Context/Effort Params)
    loop Agentic Reasoning & Tool Loop
        MR->>LLM: Normalized Request (Context <= EffectiveContextSize, Thinking/Effort Config)
        LLM-->>MR: Stream Thoughts + Text + ToolCall Batch + Token Usage
        MR-->>RT: Record PAYG Token & Cost Delta in Local Ledger
        RT->>HK: Fire PreToolUse (regex matcher, 30s timeout)
        RT->>PE: Evaluate admin_settings.json + Global + Project + Shared Rules
        alt Rule = Deny
            PE-->>RT: Block Execution & Return Denial Error
        else Rule = Ask (or Uncovered Outside Sandbox)
            PE->>UI: Render Interactive Approval Card (Synced Across Paired Devices)
            U-->>PE: Approve (Once / Always) or Reject
        else Rule = Allow (or Auto Safe / Sandboxed)
            PE->>SB: Dispatch Tool (Seatbelt / Bubblewrap / AppContainer / Webview / MCP)
        end
        SB-->>RT: Tool Output / Background Task Handle / BROWSER_HOST_FACTS
        RT->>CK: Record Hunk Provenance for File Edits (Agent Blame Index)
        RT->>HK: Fire PostToolUse (optional overwriteResult)
    end
    RT->>HK: Fire PostInvocation & Stop Hook (e.g. /goal check)
    RT-->>UI: Update Unified Store, Artifacts, Cost Receipt & Compaction Threshold State
```

### 1.2 Local `ConversationService` Connect HTTP+JSON API & Unified Shared Store
All local surfaces (Desktop App, `gg` CLI, Standalone IDE, and ACP Extensions) read and write a **single unified local store** under `~/.gandhi-gravity/data/`, eliminating GUI-to-CLI state silos. The local daemon exposes `product.v1.ConversationService` over Connect HTTP+JSON:
* **Injected Shell Environment Variables:** `GG_LS_ADDRESS` (`host:port`), `GG_CSRF_TOKEN`, `GG_CONVERSATION_ID`, `GG_PROJECT_ID`.
* **Mandatory Headers:** `Content-Type: application/json`, `Connect-Protocol-Version: 1`, `x-gandhi-csrf-token: $GG_CSRF_TOKEN`. *(Blocked inside terminal sandbox with HTTP 403 unless run unsandboxed.)*

| RPC Method | Request Payload Fields | Response & Functional Behavior |
| :--- | :--- | :--- |
| **`CreateConversation`** | `projectId?`, `environmentId?`, `title?`, `titleLocked?: boolean`, `tags?: string[]`, `model?` (`"auto"` [default] \| `<provider>/<model-slug>`), `contextCeiling?: number`, `prompt?: [{"text": "..."}]` | Creates idle or active conversation in the unified local store; returns `{"conversation": <Conversation>}`. |
| **`ListConversations`** | `pageSize?` (default `20`, max `100`), `pageToken?`, `projectId?`, `parentConversationId?` (`""` = top-level), `tags?: string[]`, `includeArchived?: boolean` | Lists threads across both Desktop App and `gg` CLI ordered by `updateTime` descending. |
| **`GetConversation`** | `conversationId` *(required)* | Returns `id`, `metadata`, `annotations` (`title`, `titleLocked`, `tags`, `archived`, `pinned`, `starred`, `conversationGroupId`), `costSummary` (`inputTokens`, `outputTokens`, `cachedTokens`, `totalUsd`), and `state` (`summary`, `runState`, `checkpointCount`, `updateTime`). |
| **`UpdateConversation`** | `conversationId` *(required)*, `annotations` *(partial update; manual `title` edit sets `titleLocked: true` unless explicitly unlocked)* | Mutates user annotations atomically; returns updated `Conversation`. |
| **`DeleteConversation`** | `conversationId` *(required)* | Permanently deletes conversation, transcript `.jsonl`, artifacts, and orphaned shadow checkpoints. |

### 1.3 Encrypted Local Key Vault & Universal Provider Normalization Engine
* **Secret Storage Architecture (`VaultService`):**
  * **Primary Backend:** OS Native Keyring under service namespace `org.gandhi-gravity.vault` (macOS Keychain, Windows Credential Manager / DPAPI, Linux D-Bus Secret Service / KWallet).
  * **Headless / Portable Fallback:** `~/.gandhi-gravity/vault.enc` encrypted with **Argon2id** (`m=64MiB, t=3, p=4`) key derivation + **AES-256-GCM** authenticated encryption unlocked via master passphrase or `GG_VAULT_PASSPHRASE_FILE` (`0600` enforced).
  * **Zero Plaintext Invariant:** Raw secret strings NEVER appear in `settings.json`, `models.json`, transcripts, or outbound Remote Control payloads (only opaque `keyId` UUIDs and masked prefixes `sk-or-v1-...9f2a` cross UI boundaries).
* **Supported Provider Adapters (Hot-Swappable, Zero Restart Required):**
  1. `openrouter`: OpenRouter unified API (`https://openrouter.ai/api/v1`), auto-syncs `/api/v1/models` catalog (context length, pricing, tool/vision flags), supports `openrouter/auto` and provider routing preferences.
  2. `anthropic`: Anthropic Messages API (`https://api.anthropic.com/v1` or custom gateway), native prompt caching breakpoints & extended `thinking: { type: "enabled", budget_tokens }`.
  3. `openai`: OpenAI Responses / Chat Completions API (`https://api.openai.com/v1`), native `reasoning_effort` (`minimal`..`xhigh`) and Realtime voice.
  4. `google-genai` & `vertex-ai`: Gemini Developer API (`generativelanguage.googleapis.com`) and Vertex AI (`thinkingConfig` level/budget, multimodal files, Live Voice).
  5. `aws-bedrock` & `azure-foundry`: SigV4 / Entra / API-key enterprise cloud model endpoints.
  6. `openai-compatible`: Universal adapter for DeepSeek, Groq, Mistral, Together, Fireworks, xAI, LiteLLM proxies, Ollama (`127.0.0.1:11434/v1`), `llama-server`, LM Studio (`127.0.0.1:1234/v1`), and vLLM, supporting custom base URLs and custom HTTP headers.
  7. `litert-lm`: Direct in-process/local-socket on-device inference (GPU/CPU/NPU, TensorRT-RTX, MTP speculative decoding, KV prefix caching).

### 1.4 Editable Model Registry Schema (`~/.gandhi-gravity/config/models.json`)
Every synced or manually created model profile is 100% user-editable in UI and JSON (`userOverrides` survive catalog re-syncs):

```json
{
  "autoRouter": {
    "enabled": true,
    "slots": {
      "fast": "ollama/qwen3-coder:14b",
      "coding": "openrouter/anthropic/claude-sonnet-5.5",
      "reasoning": "openrouter/google/gemini-4-neon",
      "localPrivate": "litert/gemma-4-26b-a4b"
    },
    "fallbackOrder": ["coding", "localPrivate"]
  },
  "models": [
    {
      "id": "openrouter/anthropic/claude-sonnet-5.5",
      "label": "Claude Sonnet 5.5 (OpenRouter)",
      "providerAdapter": "openrouter",
      "vaultKeyId": "key_01J9X8A2",
      "modelSlug": "anthropic/claude-sonnet-5.5",
      "maxHardwareContext": 1000000,
      "effectiveContextSize": 512000,
      "maxOutputTokens": 32768,
      "parameters": {
        "temperature": 0.2,
        "topP": 0.95,
        "topK": null,
        "customHeaders": {}
      },
      "thinking": {
        "mode": "token_budget",
        "defaultEffort": "high",
        "supportedEfforts": ["low", "medium", "high", "max"],
        "budgetTokens": 16000
      },
      "capabilities": {
        "tools": true,
        "vision": true,
        "promptCaching": true,
        "structuredOutputs": true
      },
      "pricingPer1MTokensUsd": {
        "input": 3.00,
        "output": 15.00,
        "cacheRead": 0.30,
        "cacheWrite": 3.75
      }
    }
  ]
}
```

### 1.5 Outbound Multi-Device Remote Control Protocol *(Claude Code Model; Mobile Out of Scope)*
* **Core Invariant — Zero Cloud Execution:** Remote Control is **not** a cloud VM. The repository, filesystem, Vault API keys, environment variables, MCP servers, and OS sandboxes stay and execute **100% on the primary host workstation** (`gg server` or Desktop App). Secondary laptops, desktops, or desktop web browsers act strictly as synchronized, encrypted interactive windows into the live host process.
* **Outbound-Only Network Topology (Zero Inbound Firewall Ports):**
  * The host daemon opens an outbound-only TLS 1.3 WebSocket / WebRTC channel and authenticates paired clients via **accountless Ed25519 identity keys + X25519 Noise `XX` E2EE session keys** (established once via a 1-time pairing URI `gandhi-gravity://pair?relay=...&pubkey=...&token=...` + host confirmation / optional passphrase).
  * **3 Pluggable Transport Modes:**
    1. **`direct-lan`** *(Offline/Zero-Server)*: Direct mDNS / LAN IP / Tailscale / WireGuard peer connection.
    2. **`community-relay`** *(Default Convenience)*: Stateless open-source blind ciphertext relay (`relay.gandhi-gravity.org`) forwarding E2EE frames without accounts or payload visibility.
    3. **`self-hosted-relay`**: Team-operated `gg relay --listen :8443` binary.
* **Multi-Device Synchronization Semantics:**
  * **Live Bidirectional Mirroring:** Prompts, streaming thoughts, subagent states, 5-mode checkpoints, and tool approval cards sync in real time across the host terminal/GUI and all connected secondary desktops/browsers (`Connected · Direct`, `Connected · Relayed`, `Reconnecting…`, `Locked`, `Offline`).
  * **Remote File & Screenshot Transfer:** Images pasted on a secondary device stream inline as multimodal payloads; non-image files transfer over the E2EE channel into `<workspace>/.gandhi-uploads/` on the host and resolve as local `@file` references.
  * **Sleep & Network Drop Resilience:** Exponential-backoff auto-reconnect seamlessly restores active remote streams when the host wakes from sleep or changes Wi-Fi networks.

---

## 2. Surface UI & Functional Layout Specifications

### 2.1 Gandhi Gravity Desktop App — Unrestricted Dual Layout Specification
Available to every user under **Settings > Preferences > General > Interface Layout** (hot-swaps live with zero restart):

| Functional Area | `Software Engineering` Layout | `Knowledge Work` Layout |
| :--- | :--- | :--- |
| **Projects & VCS** | Prompts **Local** vs. **New worktree** on Git repos; shows branch/worktree selector, GitHub PR pills, **Open in IDE**, and `/fork` into a new Git worktree copying uncommitted state. | Operates directly inside project folders; hides worktree/branch pickers, GitHub controls, and **Open in IDE**; `/fork` stays in current folder. |
| **Thread Activity & Approvals** | Expandable `Worked for` tool groups, inline code diffs, +/- line counts, `Auto -> <model>` + token/`\$` micro-receipts, subagent cards, and raw `action(target)` rule editors. | Single transient live progress line (`update_focus`) cleared on completion; plain-language permission cards. |
| **Overview & Side Panel** | Top-right **Overview** exposes **Review** (with `/review`, `/security-review` & **Agent Blame**), **Files**, **Terminal**, **Browser**, **Plugins**, **Customize Sections**, plus **Subagents**, **Background Tasks**, **Goals**, **Pull Requests**, **Artifacts**, **Modified Files**. | **Overview** stays hidden until output exists; omits **Review**, **Terminal**, **Customize Sections**; renames **Files** to **Folders**; surfaces **Documents**, **Artifacts**, **Links**, **Uploads**, **Background Tasks**. |
| **Plugins (`Installed` Tab)** | Exposes **Plugins**, **Skills & Rules**, **Custom Agents**, and **MCP Servers**. | Displays **Plugins** only (installed skills, rules, agents, and MCP tools remain active in background). |

### 2.2 Custom URI Schemes & Deep Links
* **External OS Deep Links:** `gandhi-gravity://open?prompt=...`, `gandhi-gravity://pair?...` (Remote Control device pairing), `gandhi-gravity://vault`, `gandhi-gravity://customizations/marketplaces`, `gandhi-gravity://plugin/<name>`.
* **In-Chat Internal Action Schemes:** `file:///path#L10-L20`, `conversation://<id>`, `checkpoint://<turn-index>`, `blame://<commit-or-turn>/<file>#L10`, `sidecar://dashboard`, `sidecar://<id>/<view>`, `customization://<dir>`, `<plugin-card catalog-id="..."></plugin-card>`.

### 2.3 Connect Over SSH, WSL & Standalone IDE
* **Connect Over SSH:** Targets 64-bit Linux (`x86_64`/`arm64`, `glibc >= 2.28`); honors `~/.ssh/config` (`ProxyJump`) and `--ssh-host=`; auto-provisions `~/.gandhi-gravity-server/`; resolves login shell via `$SHELL -l -i` (10s timeout); forwards remote Chrome DevTools; never copies host Vault plaintext keys to disk on remote machines (proxies LLM requests or holds session keys in daemon RAM only).
* **WSL Mode (Windows):** Selectable under **Settings > System > Environments > WSL**.
* **Standalone IDE & ACP Extensions:** Full open-source VS Code fork (unrestricted for all个人/commercial/team users) featuring Tab, Supercomplete, Tab-to-Jump, Tab-to-Import, `Cmd/Ctrl+I`, Task Groups, Code Lenses, Diagnostic Auto-Fix, **Agent Blame** editor gutter, and Strict Mode; third-party editors connect via native extensions or `gg acp`.

---

## 3. Complete `gg` (`gandhi`) CLI Functional Specification

### 3.1 All 19 `gg` Subcommands

| Subcommand | Syntax & Sub-actions / Flags | Functional Behavior & Exit Codes |
| :--- | :--- | :--- |
| **`gg acp`** | `gg acp` | Starts Agent Client Protocol (ACP) stdio server (supports `session/fork`, live PAYG cost metadata, and `Auto` mode). |
| **`gg agents`** | `gg agents` *(alias: `agent`)* | Lists all built-in, global, workspace, and plugin custom agents (zero quota multipliers). |
| **`gg agentview`** | `gg agentview [--needs-you] [search]` | Opens full-screen multi-conversation **Agent View** attached to `gg server`, sharing history live with Desktop App. |
| **`gg blame`** | `gg blame <file> [--lines L1-L2] [--json]` | Queries the **Agent Blame** causal provenance index & `refs/notes/gandhi-blame` for AI-authored hunks, printing prompt, model, turn ID, and reasoning digest. |
| **`gg changelog`** | `gg changelog` | Displays cached/release notes (`~/.gandhi-gravity/cli/cache/CHANGELOG.md`). |
| **`gg checkpoints`** | `gg checkpoints <list \| diff <id> \| restore <id> [--code-only\|--chat-only] \| gc>` | Inspects, diffs, restores, or garbage-collects Git shadow-tree workspace checkpoints from the shell. |
| **`gg cost`** | `gg cost [--session <id> \| --today \| --month] [--json]` *(alias: `usage`)* | Prints local PAYG token consumption (`input`, `output`, `reasoning`, `cached`) and USD cost breakdown by provider/model. |
| **`gg conversations`** | `gg conversations <list \| clean \| compact>` | Lists, cleans, or compacts threads in the unified shared local store. |
| **`gg help`** | `gg help [subcommand]` | Prints CLI usage and subcommand reference. |
| **`gg install`** | `gg install [--skip-aliases] [--skip-path]` | Configures shell `PATH` and `gg` / `gandhi` command aliases. |
| **`gg local`** | `gg local <status \| discover \| pull <model> \| serve>` | Probes local GPU/VRAM/Unified Memory, discovers running `Ollama`/`LM Studio`/`vLLM`/`llama-server` endpoints, or downloads/starts `LiteRT-LM` models offline. |
| **`gg mcp`** | `gg mcp <add \| remove \| list \| enable \| disable \| test>` | Manages global/workspace `mcp_config.json` servers. |
| **`gg mic-serve`** | `gg mic-serve [--addr 127.0.0.1:4713]` | Streams local host microphone audio over SSH reverse tunnel (`GG_MIC`). |
| **`gg models`** | `gg models <list \| add \| edit <id> \| sync [provider] \| router>` | Lists configured models, syncs provider catalogs (e.g., OpenRouter/Ollama), edits parameters/context/thinking, or configures `Auto` router slots. |
| **`gg plugin`** | `gg plugin <install \| uninstall \| list \| enable \| disable \| validate [--strict\|--json] \| import [claude\|codex\|cursor\|gemini\|<path>]>` | Manages open-source plugins/registries and imports competitor configs. |
| **`gg relay`** | `gg relay <--listen <addr> [--tls-cert ... --tls-key ...]>` | Runs the self-hosted stateless E2EE ciphertext relay daemon for team Multi-Device Remote Control. |
| **`gg remote-control`** | `gg remote-control <start \| pair \| devices \| revoke <id> \| status \| stop>` | Manages outbound Multi-Device Remote Control bridge, prints pairing URI/QR, lists paired workstations/browsers, or revokes device keys. |
| **`gg server`** | `gg server <start \| status \| stop \| restart \| run>` | Manages the shared local daemon powering Desktop App sync, `/detach`, `Agent View`, and Remote Control. |
| **`gg update`** | `gg update [--check \| --channel stable\|nightly]` | Verifies Ed25519-signed GitHub Release manifest and updates `gg` binary atomically. |
| **`gg vault`** | `gg vault <add <provider> \| list \| edit <key-id> \| test [key-id] \| rotate <key-id> \| remove <key-id> \| unlock \| lock>` | Manages encrypted API keys in OS Keyring or `~/.gandhi-gravity/vault.enc` with live endpoint health/latency checks. |

### 3.2 All 27 `gg` Command-Line Startup Flags

| Flag | Default | Type / Allowed Values | Functional Behavior |
| :--- | :--- | :--- | :--- |
| **`--mode`** | `"auto"` | `default` \| `accept-edits` \| `auto` \| `plan` | Session execution mode (`auto` available to all users when OS sandbox is supported). |
| **`--model`** | `"auto"` | `"auto"` \| `"orchestrator"` \| `<provider>/<slug>` | Selects `Auto` smart router, `Orchestrator`, or any Vault/Local model for the session. |
| **`--effort`** | — | `minimal` \| `low` \| `medium` \| `high` \| `xhigh` \| `max` | Overrides reasoning effort level for the session. |
| **`--thinking-budget`** | — | integer (`0` = off, or token count e.g. `16000`) | Explicit reasoning token budget override for models using `token_budget` thinking mode. |
| **`--context-size`** | model profile | integer (e.g., `32768`, `262144`, `1000000`) | Overrides the effective context window ceiling for the session. |
| **`--auto-compact`** | `"85%"` | `<50-95>%` \| `ask` \| `off` | Controls user-governed context compaction (`off` = manual `/compact` only, zero forced auto-compaction). |
| **`--max-spend`** | `0` *(off)* | USD float (e.g., `2.50`) | Sets an ephemeral hard-pause PAYG spend circuit breaker for the session. |
| **`--offline`** | `false` | boolean | Enforces 100% air-gapped local execution: blocks all outbound cloud LLM/web calls and routes exclusively to local runtimes. |
| **`--agent`** | — | `<agent-name>` | Launches session bound to a custom agent persona. |
| **`--add-dir`** | `[]` | `<path>` *(repeatable)* | Mounts additional directories into the allowed workspace boundary. |
| **`-c`, `--continue`** | `false` | boolean | Resumes the most recent conversation across the unified App + CLI store. |
| **`--conversation`** | — | `<conversation-id>` | Resumes a specific conversation by ID. |
| **`-i`, `--prompt-interactive`** | — | `<prompt-string>` | Runs initial prompt interactively and keeps TUI open. |
| **`-p`, `--print`, `--prompt`** | — | `<prompt-string>` | Runs single prompt non-interactively in headless CI mode. |
| **`--output-format`** / **`--input-format`** | `text` | `text` \| `json` \| `stream-json` | Structured headless I/O formats for scripting and CI pipelines. |
| **`--json-schema`** / **`--print-timeout`** | — / `0s` | JSON schema / Go duration | Enforces validated JSON output and optional execution timeout in `-p` mode. |
| **`--disable-slash-commands`** | `false` | boolean | Passes leading `/` prompts literally in `-p` mode. |
| **`--sandbox`** | `false` | boolean | Enables OS kernel terminal sandboxing (`Seatbelt` / `bubblewrap` / `AppContainer`). |
| **`--shell`** | `"auto"` | `pwsh` \| `powershell` \| `bash` \| `zsh` \| `wsl` \| `<path>` | Configurable command execution shell (eliminates hardcoded Windows PowerShell 5.1 limitation). |
| **`--settings`** | `""` | Inline `{...}` JSON or path | Ephemeral session override for `settings.json`. |
| **`--dangerously-skip-permissions`** | `false` | boolean | Auto-approves all tool executions without prompting (CI sandboxes only). |
| **`--remote-control`** | `false` | boolean | Exposes session over outbound E2EE Multi-Device Remote Control on launch. |
| **`--connect-host`** / **`--ssh-host`** | — | Paired device ID / SSH host | Connects TUI directly as a client to a paired Remote Control workstation or remote Linux SSH host. |
| **`--server`** / **`--no-server`** | `false` | boolean | Forces attachment to `gg server` or forces standalone embedded process. |
| **`--project`** / **`--new-project`** / **`--log-file`** | — | ID / boolean / path | Targets or creates a project, or overrides `~/.gandhi-gravity/cli/cli.log`. |

### 3.3 Environment Variable Specification
* **Provider Keys (Optional Env Overrides when not using Vault):** `OPENROUTER_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`, `DEEPSEEK_API_KEY`, `GROQ_API_KEY`, `OLLAMA_HOST`, `GG_CUSTOM_BASE_URL`, `GG_VAULT_PASSPHRASE_FILE`.
* **Context, Cost & Offline Controls:** `GG_CONTEXT_SIZE`, `GG_AUTO_COMPACT` (`85%` \| `ask` \| `off`), `GG_MAX_SPEND_USD`, `GG_OFFLINE=1`, `GG_LOCAL_MAX_CONCURRENCY` (VRAM queue governor, default `1` for local GPUs), `GG_OTEL_EXPORTER_OTLP_ENDPOINT`.
* **Terminal, Audio & Daemon:** `GG_CLI_GRAPHICS` (`kitty`, `iterm2`, `off`), `GG_CLI_OSC94` (`on`, `off`), `GG_CLI_MAC_OPTION_AS_ALT`, `GG_DISABLE_AUTO_UPDATE=true`, `GG_MIC`, `GG_PYTHON`, `GG_REMOTE_RELAY_URL`, `CRON_TZ`, `HTTPS_PROXY`, `NO_PROXY`, `EDITOR`.

---

## 4. Complete Slash Command Catalog (All 57 Commands Across Surfaces)

| Slash Command & Arguments | Aliases | Surfaces | Functional Specification |
| :--- | :--- | :--- | :--- |
| **`/add-dir <path>`** | — | CLI | Mounts `<path>` into the active session workspace. |
| **`/agents`** | — | CLI | Opens Agent Manager overlay to switch custom agents or monitor active subagents. |
| **`/automation`** | — | App, Web Client | Interactive 5-turn creator for local `sidecar.json` (`"builtin": "schedule"`) cron automations. |
| **`/blame [file[:L1-L2]]`** | — | App, CLI, IDE, Extensions | Toggles **Agent Blame** gutter annotations in `Review`/`Files` (App/IDE) or prints causal prompt/model provenance for lines in CLI. |
| **`/boost <task>`** | — | All Surfaces | 3-phase adversarial deep reasoning (`DeepCoder` / `DeepInvestigator`), unlocked for all models/users. |
| **`/browser <task>`** | — | App, CLI, Extensions | Delegates web UI testing/automation to the isolated `browser` subagent (uses `Auto` fast/vision slot by default). |
| **`/btw <query>`** | — | All Surfaces | Concurrent read-only forked **Side Question** (`Cmd/Ctrl+E` on selection or from Agent Blame) without mutating history. |
| **`/changelog`** / **`/clear`** (`/new`) | — | CLI | Opens release notes viewer / clears TUI into a fresh conversation. |
| **`/compact [mode \| message]`** | — | All Surfaces | Runs full or range-targeted context compaction using configured Compaction Summarizer Model, or sets threshold (`/compact 85% \| ask \| off`). |
| **`/config`** | `/settings` | CLI | Opens interactive TUI Settings Editor (`0600` sparse save to `settings.json`). |
| **`/context [size]`** | — | App, CLI | Opens Context Window breakdown & allows live adjustment of the session's **Effective Context Size** (e.g., `/context 256k` or `/context 1m`). |
| **`/copy [n \| btw]`** | — | CLI | Copies latest reply, `n`-th reply, or `/btw` answer to clipboard. |
| **`/cost [reset-cap \| cap <$>]`** | `/usage` | All Surfaces | Displays live PAYG token breakdown (`in`/`out`/`cached`/`reasoning`), USD cost receipt, and manages optional local spend circuit breakers. |
| **`/customizations [req]`** | — | All Surfaces | Loads built-in customization guide for rules, skills, plugins, hooks, and MCP servers. |
| **`/detach`** | — | CLI | Detaches TUI from `gg server` while leaving background turns running. |
| **`/diff`** | — | CLI | Full-screen `git`/`hg`/`jj` diff inspector (`All Changes`, `Per Turn`, `Commit Tree`, Agent Blame toggle `b`, line comments `C`/`D`). |
| **`/effort [level \| budget <tok>]`** | — | All Surfaces | Sets reasoning effort level (`minimal`..`max`) or explicit `thinking_budget_tokens` for the active model. |
| **`/exit`** (`/quit`) / **`/feedback`** | — | CLI / App, CLI | Exits TUI / opens open-source GitHub Issue & diagnostic bundle generator. |
| **`/fork [project_id]`** | `/branch` | App, CLI, ACP | Branches conversation into an independent thread (current folder or new Git worktree copying uncommitted state). |
| **`/generative_ui`** | — | App | Builds CSP-sandboxed Tailwind HTML interactive widgets inline (`<=500px`) or in Side Panel. |
| **`/goal <objective>`** | — | All Surfaces | Autonomous verification loop via stop hook until objective evidence confirms completion (respects permissions & optional spend caps). |
| **`/grill-me [task]`** | — | All Surfaces | 1-question-at-a-time design & scoping interview with `(Recommended)` options prior to coding. |
| **`/guide [question]`** | — | App, CLI | Answers Gandhi Gravity configuration, CLI, Vault, and SDK documentation questions offline/online. |
| **`/help`** / **`/hooks`** / **`/keybindings`** | — | CLI | Shortcut reference / lifecycle hooks manager / `keybindings.json` editor. |
| **`/learn [instruction]`** | — | All Surfaces | Captures session corrections into a reviewable `learning_proposal.md` rule/skill proposal. |
| **`/local-models`** | `/local` | App, CLI | Opens Hardware-Aware Local Runtimes manager (`Ollama`, `LiteRT-LM`, `llama.cpp`, `LM Studio`, `vLLM`) with VRAM fit indicators. |
| **`/mcp`** / **`/mcp-app-development`** | — | CLI / App | Interactive MCP manager / SEP-1865 `ui://` MCP App development guide. |
| **`/migrate-agent-settings`** / **`/migrate-workflows`** | — | App, CLI | Imports Claude Code, Codex, Cursor, and Gemini CLI configs into `~/.gandhi-gravity/config/plugins/` / migrates legacy workflows. |
| **`/model [auto \| <id> [prompt]]`** | — | All Surfaces | Opens multi-provider + local Model Picker (with **`Auto`** at top) or runs a single turn on `<id>` without changing default. |
| **`/open <path>`** / **`/permissions`** | — | CLI | Opens path in `$EDITOR` / manages `Global`, `Project`, and `Shared` `action(target)` rules. |
| **`/plan [task]`** | — | All Surfaces | Read-only exploration + reviewable Implementation Plan artifact gated by `Proceed`. |
| **`/plugin`** (`/plugins`) / **`/projects`** | — | All / CLI | Community Plugin Marketplace & installed manager / local & SSH project switcher. |
| **`/remote-control [on \| off \| pair \| devices]`** | — | App, CLI | Starts/stops outbound E2EE Multi-Device Remote Control bridge, shows pairing URI/QR, or lists/revokes connected devices. |
| **`/rename <name>`** | — | App, CLI | Renames thread and sets `titleLocked: true` so auto-summaries never overwrite it. |
| **`/resume`** | `/switch`, `/conversation` | CLI | Opens unified App + CLI conversation picker (`Ctrl+F` workspace grouping, `F2` rename, `F4` delete). |
| **`/review [target \| --stack \| --fix]`** | `/code-review` | All Surfaces | **Dedicated Code Review Workflow:** Audits uncommitted diff, current branch, stacked branches (`--stack`), or target path/PR for logic bugs, edge cases, architecture drift, and missing tests; outputs severity-ranked cards + inline `Review` gutter annotations with 1-click **`Apply Fix`** (`--fix`). |
| **`/rewind [turn]`** | `/undo`, `/checkpoint` | All Surfaces | **5-Mode Atomic Checkpoint & Partial Compaction Picker:** Opens turn selector offering *(1) Restore code & chat, (2) Restore code only, (3) Restore chat only, (4) Summarize from here -> end, (5) Summarize start -> up to here*. |
| **`/run-workflow`** / **`/schedule <when> <task>`** | — | App, CLI, Ext | Python multi-agent pipeline execution / reactive in-conversation one-shot timer or cron wakeup. |
| **`/security-review [target \| --fix]`** | `/sec-review` | All Surfaces | **Dedicated AppSec Audit Workflow:** Performs semantic multi-file taint & logic analysis over current diff/target (SQLi/cmd injection, XSS/CSRF, broken authn/authz, SSRF, TOCTOU/race conditions, secret leaks, insecure configs/dependencies) tagged with **CWE / OWASP** IDs and remediation diffs. |
| **`/skills [reload]`** / **`/statusline`** / **`/tasks`** | — | CLI | Skill inspector & hot-reload / custom status bar script manager / background process manager. |
| **`/swarm <task>`** / **`/swarm board`** | — | App, CLI, Web | Parallel multi-agent swarm on shared message board (`Alt+S` full-screen board; supports mixing BYOK + Local workers). |
| **`/teamwork <task>`** | — | All Surfaces | 5-path autonomous multi-agent project execution with Critic/Auditor gates (unlocked for all users). |
| **`/theme`** / **`/thinking [on\|off]`** / **`/title`** | — | App, CLI | JSONC UI/TUI theme creator & switcher / expanded reasoning trace toggle / terminal window title toggle. |
| **`/vault [add \| list \| test]`** | `/keys` | App, CLI | Opens Encrypted Local Key Vault manager to add, edit, rotate, test, or remove provider API keys. |
| **`/voice [live \| dictate]`** | `/record` | App, CLI | Starts full-duplex Live Voice call or speech dictation (cloud provider or offline local Whisper/Piper). |

---

## 5. Exhaustive Settings & Configuration Schema Reference

### 5.1 Gandhi Gravity Desktop App Settings Catalog (`Cmd/Ctrl + ,` | Search: `Cmd+Option+,` / `Ctrl+Alt+,`)

| Sidebar Area | Sub-page | Setting Name | Options / Values & Default | Functional Behavior |
| :--- | :--- | :--- | :--- | :--- |
| **Preferences** | **General** | `Interface Layout` | `Software Engineering` *(default)* \| `Knowledge Work` *(Unrestricted for all users)* | Live hot-swap between full developer VCS/terminal/Blame UI and simplified document/folder workspace. |
| **Preferences** | **General** | `Input Box` | `Queued messages` (`Queue` \| `Send Immediately` + drag-to-reorder queue); `Send message` (`Enter` \| `Cmd/Ctrl+Enter`); `Preserve drafts across tabs` *(default ON)* | Controls composer submission, queue reordering, and zero-loss draft persistence. |
| **Preferences** | **General** | `Application & Shell` | `Default Shell` (`Auto`, `pwsh 7`, `bash`, `zsh`, `wsl`, custom); `Prevent sleep`; `Keep in menu bar`; `Automatic check for updates` + `Update Feed URL` | Configures cross-platform execution shell, power assertions, tray persistence, and GitHub/custom signed auto-updater. |
| **Preferences** | **Appearance** | `Theme, Typography & Layout` | `Conversation steps` (`Default` \| `Verbose`), `Theme` (`System`\|`Light`\|`Dark`), `Theme Presets`, `Contrast`, `Font`, `Font size` (`12/14/16px`), `Context & Cost Ring` *(default ON)*, `Conversation/Artifact width`, `Screen reader mode` | Visual theming, JSONC wallpaper presets, live context/cost ring toggle, and ARIA screen reader optimization. |
| **Preferences** | **Voice, Shortcuts & Alerts** | `Voice Engine`, `Keyboard Shortcuts`, `Notifications` | Voice provider (`Local Whisper/Piper` \| `OpenAI Realtime` \| `Gemini Live`), 9+ voices, Mic, Volume; Conflict-checked Shortcut Recorder; Desktop alerts & chimes | Configures offline/cloud speech pipeline, custom hotkeys, and completion notifications. |
| **Agent** | **Local Vault & Providers** | `Encrypted Key Vault` | Provider cards (`OpenRouter`, `Anthropic`, `OpenAI`, `Gemini`, `Vertex`, `Bedrock`, `Foundry`, `DeepSeek`, `Groq`, `Custom HTTP`); Storage backend (`OS Keyring` \| `Encrypted vault.enc`); `+ Add Key`, `Edit Base URL / Headers`, `Test Latency`, `Rotate`, `Delete` | Hot-swappable local credential management with zero app restart required. |
| **Agent** | **Models & Parameters** | `Model Registry` (`models.json`) | `Sync Catalog` button + per-model editor drawer: `Effective Context Size` (`4K–2M`), `Max Output`, `Temperature`, `Top-P`, `Thinking Mode` (`Off` \| `Effort Level` \| `Token Budget`), `Supported Efforts`, `Capabilities`, `Token Pricing ($/1M)` | Full granular override of every parameter sent to any upstream model. |
| **Agent** | **Local Runtimes** | `Offline & Local Engines` | Auto-discovered `Ollama`, `LiteRT-LM`, `llama.cpp`, `LM Studio`, `vLLM` endpoints; Hardware GPU/VRAM probe; `Max Concurrent Local Requests` *(default `1`)*; `Air-Gapped Offline Mode` toggle | Enables 100% local execution and prevents GPU VRAM thrashing during multi-agent runs. |
| **Agent** | **Router, Context & Cost** | `Smart Routing, Compaction & Spend Guards` | **`Auto` Router 4-Slot Mapping** (`Fast`, `Coding`, `Reasoning`, `Local/Private`); **`Orchestrator`** (`Planner` + `Executor`); **`Compaction Mode`** (`Auto at 50–95%` [default `85%`] \| `Ask` \| `Manual Off`) + `Compaction Model`; **`Pinned Global Rules Budget`**; **`Optional Spend Circuit Breakers`** (Per-turn / Session / Daily USD or Token pause thresholds, default OFF) | Gives users complete authority over routing, context summarization, and PAYG cost safety. |
| **Agent** | **Checkpoints & Blame** | `Safety & Provenance` | `Enable Atomic File Checkpoints` *(default ON, max `100` / `30 days`)*; `Record Agent Blame Provenance` *(default ON)*; `Write Portable Git Notes (refs/notes/gandhi-blame)` *(default OFF, opt-in per repo)* | Governs shadow-tree snapshot retention and Git Notes sharing for Agent Blame. |
| **Agent** | **Permissions & Browser** | `Autonomy & Built-in Browser` | Preset (`Request Review` [default], `Auto`, `Turbo`); `Tool permissions` & `Network rules` (`Deny > Ask > Allow`); Built-in Browser downloads/history + Browser Subagent JS policy & URL actuation allow/deny lists | Controls sandboxed execution boundaries and webview security. |
| **System** | **Remote Control & SSH** | `Multi-Device Bridge, SSH & Observability` | `Enable Outbound Remote Control` toggle; `Transport` (`Direct LAN/Tailscale` \| `Community Blind E2EE Relay` \| `Self-Hosted Relay URL`); `Workstation Name`; Pairing URI/QR; **Authorized Devices List** (status + `Revoke`); `WSL` selector; optional `OTLP Telemetry Endpoint` *(default OFF)* | Configures Claude-style outbound multi-device workstation access (desktop/laptop/browser) and optional self-hosted OTLP metrics. |

### 5.2 CLI `~/.gandhi-gravity/cli/settings.json` Schema Keys
Atomic `0600` sparse JSON persistence (`$schema`: `https://gandhi-gravity.org/schemas/v1/settings.json`) with startup `Settings Error` recovery (`settings.json.corrupted.<timestamp>`):
* **Execution, Shell & Safety:** `agentMode` (`"auto"` \| `""` \| `"accept-edits"` \| `"plan"`), `toolPermission` (`"request-review"` \| `"proceed-in-sandbox"` \| `"always-proceed"` \| `"strict"`), `artifactReviewPolicy`, `enableTerminalSandbox`, `allowNonWorkspaceAccess`, `shell` (`"auto"` \| `"pwsh"` \| `"bash"` \| `"zsh"` \| `"wsl"`), `offlineMode` (`false`), `permissions` (`allow`/`ask`/`deny`), `trustedWorkspaces`, `sandboxProxy`.
* **Models, Context, Compaction & Cost:** `model` (`"auto"` default), `contextCeiling` (`0` = use model profile), `compactionMode` (`"auto"` \| `"ask"` \| `"off"`), `compactionThresholdPct` (`85`), `compactionModel` (`""` = `autoRouter.fast`), `maxRuleBytes` (`65536`), `spendCaps` (`{ "perTurnUsd": 0, "perSessionUsd": 0, "dailyUsd": 0 }`), `localMaxConcurrency` (`1`), `orchestrator` (`{ "planner": "", "executor": "" }`).
* **Checkpoints & Blame:** `checkpoints` (`{ "enabled": true, "maxCount": 100, "retentionDays": 30 }`), `agentBlame` (`{ "enabled": true, "gitNotes": false }`).
* **TUI, Multi-Device & Observability:** `agentViewOnStart`, `sharedServer` (`"auto-start"` default so App & CLI stay live-synced), `colorScheme`, `lightColorScheme`, `darkColorScheme`, `altScreenMode`, `editor`, `editorMode` (`"default"` \| `"vim"`), `vimInsertFirst`, `verbosity`, `runningLightSpeed`, `copyOnSelect`, `usageIndicators` (`["context", "cost"]`), `hideActiveItems`, `pickerGrouping`, `queuedMessages`, `clearScrollbackOnResize`, `disableSlashCommands`, `historySize`, `showThinking`, `useTerminalCursor`, `statusLine`, `title`, `voice`, `remoteControl` (`{ "enabled": false, "transport": "community-relay", "relayUrl": "" }`), `otel` (`{ "enabled": false, "endpoint": "" }`).

---

## 6. Complete Keyboard Shortcuts & Keybindings Specification

### 6.1 Gandhi Gravity Desktop App & Remote Control Web Client Shortcuts

| Category | Action | macOS | Windows & Linux | Browser Tab Alternate *(Remote Web Client)* |
| :--- | :--- | :--- | :--- | :--- |
| **Search & Nav** | Search conversations | `Cmd + K` | `Ctrl + K` | Same |
| **Search & Nav** | Search files | `Cmd + P` | `Ctrl + P` | Same |
| **Search & Nav** | Search commands (Command Palette) | `Cmd + Shift + P` | `Ctrl + Shift + P` | Same |
| **Search & Nav** | Search projects / Search workspace code | `Cmd + Shift + K` / `Cmd + Shift + F` | `Ctrl + Shift + K` / `Ctrl + Shift + F` | Same |
| **Search & Nav** | Find in conversation / file / Settings | `Cmd + F` | `Ctrl + F` | Browser Find |
| **Search & Nav** | Navigate Back / Forward | `Cmd + [` / `Cmd + ]` | `Ctrl + [` / `Ctrl + ]` | Browser Back/Forward |
| **Search & Nav** | Open Settings / Search Settings / Shortcuts | `Cmd + ,` · `Cmd + Opt + ,` · `Cmd + Opt + /` | `Ctrl + ,` · `Ctrl + Alt + ,` · `Ctrl + Shift + /` | `Cmd/Ctrl + ,` |
| **Conversations** | New conversation | `Cmd + N` | `Ctrl + N` | `Cmd/Ctrl + Shift + O` or `L` |
| **Conversations** | Previous / Next sidebar conversation | `Option + Up` / `Option + Down` | `Alt + Up` / `Alt + Down` | Same |
| **Conversations** | Jump to previous / next turn | `Cmd + Opt + [` (`[`) / `]` | `Ctrl + Alt + [` (`[`) / `]` | Same |
| **Conversations** | Open 5-Mode Checkpoint Rewind on focused turn | `Cmd + Shift + Z` *(outside input)* | `Ctrl + Shift + Z` *(outside input)* | Same |
| **Conversations** | Split conversation right / down | `Cmd + D` / `Cmd + Shift + D` | `Ctrl + D` / `Ctrl + Shift + D` | — |
| **Conversations** | Pin / Archive conversation | `Cmd + Opt + P` / `Cmd + Opt + A` | `Alt + Shift + P` / `Ctrl + Alt + A` | Same |
| **Composer & Agent** | Focus message box (or quote selection) | `Cmd + L` / `Cmd + I` | `Ctrl + L` / `Ctrl + I` | `Cmd/Ctrl + I` |
| **Composer & Agent** | Send message / New line / Cancel active run | `Enter` · `Shift + Enter` · `Ctrl + C` | `Enter` · `Shift + Enter` · `Ctrl + D` | Same |
| **Composer & Agent** | Accept / Reject waiting agent step | `Option + Enter` / `Option + Shift + Backspace` | `Alt + Enter` / `Alt + Shift + Backspace` | Same |
| **Composer & Agent** | Open Model+Router / Project / Host picker | `Cmd + /` · `Cmd + ;` · `Cmd + .` | `Ctrl + /` · `Ctrl + ;` · `Ctrl + .` | Same |
| **Composer & Agent** | Voice input · Mute mic · Mute speaker | `Ctrl + M` · `Option + M` · `Option + Shift + M` | `Ctrl + M` · `Alt + M` · `Alt + Shift + M` | Same |
| **Text & Provenance** | Comment (`c`) · Ask `/btw` (`Cmd/Ctrl+E`) · Toggle **Agent Blame** (`Cmd/Ctrl+Shift+G`) | `c` · `Cmd + E` · `Cmd + Shift + G` | `c` · `Ctrl + E` · `Ctrl + Shift + G` | Same |
| **Panels & Layout** | Toggle sidebar / side panel / Maximize panel | `Cmd + B` · `Cmd + Shift + B` · `Cmd + Shift + M` | `Ctrl + B` · `Ctrl + Shift + B` · `Ctrl + Shift + M` | `Cmd+Opt+B` / `Ctrl+Alt+B` |
| **Panels & Layout** | New / Reopen / Close / Cycle side panel tab | `Cmd+T` · `Cmd+Shift+T` · `Cmd+W` · `Ctrl+[Shift+]Tab` | `Ctrl+T` · `Ctrl+Shift+T` · `Ctrl+W` · `Ctrl+[Shift+]Tab` | `Cmd/Ctrl+Shift+./,` |
| **Panels & Layout** | Toggle Terminal / Overview / Zoom `+`/`-`/`0` | `Cmd+J` (`` Ctrl+` ``) · `Cmd+Opt+O` · `Cmd +=/-/0` | `Ctrl+J` (`` Ctrl+` ``) · `Ctrl+Alt+O` · `Ctrl +=/-/0` | Same / Browser zoom |

### 6.2 `gg` CLI TUI Keybindings (`~/.gandhi-gravity/cli/keybindings.json`)
* **Protected Non-Disablable Actions:** `cli.exit` (`Ctrl+D` empty prompt), `cli.escape` (`Esc`, `Esc Esc` -> opens **5-Mode Checkpoint Rewind & Transcript Picker**, `Ctrl+C`), and `cli.enter` (`Enter`).
* **Core Bindings:** `Alt+[` / `Alt+]` (`Agent View` layouts; list keys `n`, `p`, `u`, `s`, `F2`, `F3`, `z`, `F4`), `Shift+Tab` (cycle `default` -> `accept-edits` -> `auto` -> `plan`), `Alt+M` (invert queue/immediate), `Ctrl+B`x2 (background shell task), `Alt+J` / `Ctrl+K` (jump/fast-approve subagent), `Alt+S` / `Alt+X` (Swarm board / dismiss), `Ctrl+G` (`$EDITOR`), `Ctrl+O` (toggle trajectory), `Ctrl+R` (review artifact), `b` *(inside `/diff`)* (toggle **Agent Blame** overlay), `F5` / `F6` / `Shift+F6` / `F7` (voice dictation & live call), `y` / `n` / `Shift+A` (confirmations).

---

## 7. Core Agent Subsystems, Checkpointing, Agent Blame, Code Review & Multi-Agent Engines

### 7.1 Built-in Agent Runtime Tools
* **File, Artifact & LSP Tools:** `read_file` (800-line / 45 KiB paginated ceiling), `write_file` (`ArtifactMetadata` inside `brain/<id>/`), `edit_file` (atomic multi-hunk exact replacement), plus optional workspace LSP queries (`go_to_definition`, `find_references`, `get_diagnostics`) when a language server is active.
* **Shell, Tasks & Scheduling:** `run_command` (respecting user `shell` setting, `WaitMsBeforeAsync` `500–10000ms`, `NotificationTimeoutSeconds`, `IsDaemon`), `manage_task`, `schedule` (one-shot `DurationSeconds` + `TimerCondition`, or `CronExpression`).
* **Interaction & Discovery:** `ask_question`, `update_focus`, `update_steps`, `search_web` (routed through user's configured BYOK search provider or local SearXNG), `search_marketplace`, `list_plugin_accounts`.

### 7.2 5-Mode Atomic File Checkpointing & Partial Compaction Engine *(Claude Code Model)*
* **Shadow Snapshot Mechanism:**
  * Prior to every user turn and before the first file-mutating tool in a turn, the daemon executes `git add -A` against a **dedicated private index file** (`GIT_INDEX_FILE=~/.gandhi-gravity/data/checkpoints/<project-id>/shadow.index`) pointing at a private object store (respecting `.gitignore` and skipping blobs `> 50 MiB`), recording the resulting root tree SHA alongside the turn's message index in SQLite.
  * **Zero `.git` Pollution:** Never alters the user's real `.git/index`, `.git/HEAD`, stash stack, or reflog. Retention defaults to `100` most recent checkpoints per project or `30 days` (pruned via `gg checkpoints gc`).
* **The 5 Atomic Operations (`MNU-26` / `/rewind`):**
  1. **`Restore code & conversation`:** Checks out the selected turn's shadow tree into the working directory (after displaying a file-diff preview) AND rewinds the conversation transcript to that turn.
  2. **`Restore code only`:** Reverts workspace files to the selected shadow tree while keeping the full conversation transcript intact (preserving lessons learned from a failed implementation attempt).
  3. **`Restore conversation only`:** Leaves all current workspace file edits untouched while truncating conversation turns after the selected point.
  4. **`Summarize from here to latest` *(Partial Tail Compaction)*:** Keeps all turns *before* turn `N` verbatim and compresses turns `N..latest` into a single structured summary checkpoint using `compactionModel`.
  5. **`Summarize start up to here` *(Partial Prefix Compaction)*:** Compresses early exploratory turns `1..N` into a compact summary checkpoint while keeping turns `(N+1)..latest` completely verbatim.

### 7.3 Agent Blame Causal Provenance Engine *(Zed / Delta Model)*
* **Capture Pipeline:** Whenever `write_file`, `edit_file`, or an approved shell patch modifies lines `[L_start..L_end]` in `<file>`, the daemon writes a provenance record to `~/.gandhi-gravity/data/blame/provenance.sqlite`:
  * Fields: `hunk_id`, `repo_root`, `file_path`, `line_start`, `line_end`, `normalized_line_hashes[]`, `conversation_id`, `turn_index`, `provider_id`, `model_id`, `effort`, `routed_via_auto`, `user_prompt_excerpt` (`<= 280 chars`), `reasoning_digest` (`<= 500 chars`), `created_at`.
* **Line-Movement Tracking & Optional Git Notes:**
  * On subsequent human edits or rebases, `git blame --porcelain -w -C` maps shifted line coordinates back to the recorded commit or dirty-tree content hash.
  * When `agentBlame.gitNotes` is enabled for a repo, committing via the `Review` pane (or post-commit hook) serializes compact JSON provenance records onto `refs/notes/gandhi-blame` so teammates sharing the repository can inspect AI provenance without sharing full private local chat databases.
* **Interactive Query UX:** Clicking an **Agent Blame** gutter bar opens `MNU-27`, displaying the authoring prompt, model, timestamp, and reasoning digest with two 1-click actions: **`Open Original Turn`** (`conversation://<id>#turn-<n>`) and **`Ask /btw Why`** (pre-loads the historical prompt + diff + current file context into a read-only `/btw` side question).

### 7.4 `/review` and `/security-review` Functional Pipelines
* **Target Scopes:** Default = uncommitted working tree + staged changes; `--branch` = diff against base branch; `--stack` = iterates sequentially across stacked Git/Jujutsu (`jj`) branches verifying cross-branch contracts; `<path>` or `<PR#>` = targeted audit; `--fix` = auto-applies non-breaking fixes (respecting `agentMode` / `toolPermission`).
* **Structured Finding Schema (rendered in `CMP-10` & `CMP-11` diff gutters):**
  ```json
  {
    "mode": "review | security-review",
    "summary": "Found 1 high-severity SQL injection vector and 2 edge-case bugs.",
    "findings": [
      {
        "id": "SEC-001",
        "severity": "critical | high | medium | low | nit",
        "category": "injection | authz | xss | ssrf | toctou | secrets | logic | perf | tests",
        "cwe": "CWE-89",
        "owasp": "A03:2021-Injection",
        "file": "src/db/queries.ts",
        "startLine": 42,
        "endLine": 49,
        "title": "Unparameterized user filter interpolated into raw SQL query",
        "explanation": "Taint flows from req.query.sort directly into sql.raw() without allowlist validation.",
        "suggestedReplacement": "..."
      }
    ]
  }
  ```
* **Scope Disclosure:** `/security-review` always appends a concise scope footer noting that analysis covers static repository code/configs and lockfiles, not live cloud IAM/bucket runtime state.

### 7.5 Subagents, Multi-Agent Engines & Local Scheduled Automations
* **Built-in Subagents:** `self`, `research` (read-only no-network sandbox), `browser` (`uploads/` & `references/` sandbox + trusted `BROWSER_HOST_FACTS` + `PAYMENT_REQUIRED` takeover), and `image-generator` (pluggable BYOK/local image adapter).
* **Multi-Agent Orchestration:**
  * **`Auto` Router (`PRD-MOD-004`):** Evaluates turn complexity (token length, slash command, tool/diff presence, error stack traces) to pick `fast`, `coding`, `reasoning`, or `localPrivate` slot in `< 5ms` (or delegates to `openrouter/auto`).
  * **`Orchestrator`:** Pairs any configured `Planner` + `Executor` (e.g., `Claude Opus 5.5` Planner + local `Ollama Qwen3-Coder` Executor), escalating back to Planner after 2 Executor failures.
  * **`/swarm`, `/boost`, `/teamwork`, `/run-workflow`:** Fully unlocked; when any worker targets a local GPU runtime, requests pass through the **Local GPU Concurrency Queue Governor** (`localMaxConcurrency`) to prevent out-of-memory crashes.
* **Scheduled Automations (`~/.gandhi-gravity/config/sidecars/<id>/sidecar.json`):** Local `"builtin": "schedule"` cron daemon (`CRON_TZ=<IANA> <cron>`, `--reuse-conversation`, `agentapi new-conversation`, explicit `agent_permissions`, user-enabled in `[Open Automations Dashboard](sidecar://dashboard)`, 4-step delivery verification).

---

## 8. Security, Permission Grammar, OS Sandboxes, Customizations & MDM Policies

* **`Deny > Ask > Allow` Permission Engine:** Evaluates `action(target)` rules (`read_file`, `write_file`, `read_url`, `execute_url`, `download_url`, `command`, `mcp`) across `admin_settings.json` ceiling + Global + Project + Shared scopes with shell AST/subshell/env-hijack inspection and `localhost:<port>` origin isolation.
* **OS Kernel Sandboxes:** **macOS Seatbelt** (`sandbox-exec`), **Linux `bubblewrap`**, and **Windows 11 24H2+ `AppContainer`** restricting writes to workspace + temp dirs and masking `~/.ssh`, `.env`, `.git-credentials`, and **`~/.gandhi-gravity/vault.enc`**.
* **Workspace Trust (Restricted Mode):** Untrusted repos block workspace `mcp_config.json`, `hooks.json`, workspace custom agents, Python workflows, repo plugin executables, and repo env vars until explicitly trusted.
* **5-Tier Open Customizations:** Workspace `.agents/` -> Workspace JSON manifests -> Global `~/.gandhi-gravity/config/` (plus cross-tool `~/.agents/skills/`) -> Built-in skills -> Global JSON manifests. Pinned `always_on` global rules (`AGENTS.md` / `GANDHI.md`) are protected from auto-eviction (`maxRuleBytes` configurable, default `64 KiB`). Supports `agentskills.io` `SKILL.md`, Agent Plugins Spec `1.1.0`, `hooks.json` (6 lifecycle events + `overwriteResult`), `mcp_config.json` + SEP-1865 `ui://` MCP Apps, and JSONC Custom Themes.
* **Self-Hosted Team Policy (`admin_settings.json`):** Optional system-level read-only JSON policy (`/etc/gandhi-gravity/admin_settings.json` or `%ProgramData%\GandhiGravity\admin_settings.json`) allowing security teams to lock allowed provider base URLs, enforce sandbox mode, restrict MCP servers, and mandate a self-hosted `gg relay` URL without any cloud SaaS dependency.

---

## 9. Discrete Lifecycle Mechanics: Signed Auto-Update, Filesystem Map & Networking

### 9.1 Open-Source Signed Auto-Updater
* **Default Feed:** Signed GitHub Releases / community CDN `releases.json` manifest verified against compiled-in **Ed25519 release public keys** + SHA-256 binary digests (overridable via `Update Feed URL` or `GG_UPDATE_URL` for air-gapped enterprise mirrors).
* **Controls:** Desktop App `Automatic check for updates` (stages update silently and shows titlebar **`Restart to update`** pill); Standalone IDE `Update: Mode` (`default`, `manual`, `none`); CLI 15-minute TTL (`last_check.timestamp` + `update.lock`), manual `gg update`, or `GG_DISABLE_AUTO_UPDATE=true`.

### 9.2 Unified Local Filesystem & Log Path Map

| Path | Scope | Contents & Functional Role |
| :--- | :--- | :--- |
| `~/.gandhi-gravity/vault.enc` *(+ OS Keyring)* | Encrypted Secrets | Argon2id + AES-256-GCM fallback vault when OS Keyring (`org.gandhi-gravity.vault`) is unavailable. |
| `~/.gandhi-gravity/config/` | Shared User Config | `config.json`, `models.json` (editable model registry & `Auto` router), `mcp_config.json`, `hooks.json`, `skills/`, `rules/`, `agents/`, `plugins/`, `sidecars/`. |
| `~/.gandhi-gravity/data/` | **Unified App + CLI + IDE Store** | `conversations.sqlite`, `cost_ledger.sqlite`, `brain/<conversation-id>/` (artifacts, `scratch/`, `browser_sandbox/`, `.system_generated/logs/transcript*.jsonl`), `checkpoints/<project-id>/` (Git shadow-tree store), `blame/provenance.sqlite`, `sidecar_data/<id>/`. |
| `~/.gandhi-gravity/cli/` | CLI TUI Preferences | `settings.json` (`0600`), `keybindings.json`, `themes/`, `daemon/` (`gg server` socket), `cli.log`, `log/acp-*.log`. |
| `~/.gandhi-gravity-server/` | Remote Linux SSH Hosts | Auto-provisioned remote daemon for **Connect over SSH** (zero plaintext Vault keys on disk). |
| `~/Library/Logs/GandhiGravity/` · `%APPDATA%\GandhiGravity\logs\` · `~/.local/state/gandhi-gravity/logs/` | OS Native Logs | `main.log`, `daemon.log`, `relay.log`, crash & diagnostic archives. |

### 9.3 Network Egress Footprint (Zero Mandatory Cloud Calls)
* **Offline / Local Mode (`--offline` / `Air-Gapped Mode`):** **`0` external network connections** (loopback `127.0.0.1` only to local `gg server` and local `Ollama`/`LiteRT-LM`/`vLLM`).
* **Online BYOK Mode:** Connects *exclusively* over TCP `443` to the specific provider endpoints the user explicitly configured in `Vault` (e.g., `openrouter.ai`, `api.anthropic.com`, `api.openai.com`, `generativelanguage.googleapis.com`), optional user-configured `gg relay` URL, and optional GitHub Release update feed (when auto-update is left enabled).

---

## 10. Gandhi Gravity Python SDK (`gandhi-gravity`) Specification

* **Installation & Architecture:** `pip install gandhi-gravity` (optional `[otel]`, Apache-2.0, Python `3.10+`). 3-layer stack: `Agent` -> `Conversation` -> `Connection` (WebSocket protobuf to local `gandhi-harness` Go binary, sharing the user's local Vault & `models.json` when desired).
* **Provider-Agnostic & Offline Configs:**
  * `ProviderAgentConfig`: Connects to any Vault `key_id` or raw API key across `openrouter`, `anthropic`, `openai`, `google-genai`, `vertex`, `bedrock`, or `openai-compatible`, exposing full `context_size`, `compaction`, `thinking`, and `effort` controls plus `model="auto"`.
  * `LiteRTAgentConfig` & `LocalOpenAIAgentConfig`: 100% offline local execution (`Gemma 4`, `Qwen`, `Llama`, `DeepSeek`) via `LiteRT-LM`, `Ollama`, `LM Studio`, or `vLLM`.
* **Built-in Tools, Policies, Checkpoints & Budgets:** All 15 `BuiltinTools` + `CapabilitiesConfig` presets (`read_only()` default), `gandhi_gravity.policy` (`allow`, `deny`, `ask_user`, `auto`, `workspace_only`), 10 lifecycle hook decorators, programmatic `agent.checkpoints` (5-mode restore/compact) & `agent.review()` / `agent.security_review()`, `CompactionConfig`, `BudgetConfig` (token, call, and USD spend caps), and OpenTelemetry `get_otel_hooks()`.
