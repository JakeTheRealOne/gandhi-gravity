# Google Antigravity — Functional Specification Document (FSD)

**Document Status:** Complete Functional & Technical Specification (v2.42 Ecosystem Baseline)  
**Companion Document:** [google_antigravity_prd.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/google_antigravity_prd.md)

---

## 1. Runtime Architecture, Protocols & Local Services

### 1.1 Turn Execution & Security Lifecycle

```mermaid
sequenceDiagram
    participant U as User / Trigger
    participant UI as Surface (App / CLI / IDE / Mobile / Web / SDK)
    participant RT as Antigravity Language Server / Harness
    participant HK as Lifecycle Hooks (hooks.json)
    participant PE as Permission Engine (Deny > Ask > Allow)
    participant SB as OS Sandbox / Browser / MCP
    participant LLM as Model Router (Gemini / Orchestrator / Claude / LiteRT)

    U->>UI: Submit Prompt (@mentions, /commands, media)
    UI->>RT: Enqueue Turn (Queue vs Send-Immediately)
    RT->>HK: Fire SessionStart / PreInvocation
    loop Agentic Reasoning & Tool Loop
        RT->>LLM: Stream Context + Progressive Customizations + Tool Declarations
        LLM-->>RT: Stream Thoughts + Text + ToolCall Batch
        RT->>HK: Fire PreToolUse (regex matcher, 30s timeout)
        RT->>PE: Evaluate Global + Project + Shared Rules & Preset
        alt Rule = Deny
            PE-->>RT: Block Execution & Return Denial Error
        else Rule = Ask (or Uncovered Outside Sandbox)
            PE->>UI: Render Interactive Approval Card (Plain or Raw Rule)
            U-->>PE: Approve (Once / Always) or Reject
        else Rule = Allow (or Auto Safe / Sandboxed)
            PE->>SB: Dispatch Tool (Seatbelt / Bubblewrap / AppContainer / Webview / MCP)
        end
        SB-->>RT: Tool Output / Background Task Handle / BROWSER_HOST_FACTS
        RT->>HK: Fire PostToolUse (optional overwriteResult)
    end
    RT->>HK: Fire PostInvocation & Stop Hook (e.g. /goal check)
    RT-->>UI: Update Artifacts, Transcript (.jsonl), Quota & Notifications
```

### 1.2 Local `ConversationService` Connect HTTP+JSON API
Every running Antigravity Language Server exposes `product.v1.ConversationService` over Connect HTTP+JSON to local child shells, plugins, and sidecar automations:
* **Injected Shell Environment Variables:**
  * `ANTIGRAVITY_LS_ADDRESS`: `host:port` (no scheme) of the local language server.
  * `ANTIGRAVITY_CSRF_TOKEN`: Per-instance CSRF secret token.
  * `ANTIGRAVITY_CONVERSATION_ID`: Active conversation UUID.
  * `ANTIGRAVITY_PROJECT_ID`: Active project UUID (present when bound to a project).
* **Mandatory HTTP Request Contract:** `POST http://$ANTIGRAVITY_LS_ADDRESS/product.v1.ConversationService/<Method>` with headers `Content-Type: application/json`, `Connect-Protocol-Version: 1`, and `x-antigravity-csrf-token: $ANTIGRAVITY_CSRF_TOKEN`. *(Note: Blocked inside the terminal sandbox with HTTP 403 / port refusal unless run unsandboxed.)*

| RPC Method | Request Payload Fields | Response & Functional Behavior |
| :--- | :--- | :--- |
| **`CreateConversation`** | `projectId?`, `environmentId?` *(requires `projectId`)*, `title?`, `tags?: string[]`, `model?` (`"flash_lite"` \| `"flash"` [default] \| `"pro"` \| model ID), `prompt?: [{"text": "..."}]` | Creates an idle conversation (if `prompt` omitted) or starts execution immediately; returns `{"conversation": <Conversation>}`. Does not auto-infer caller's `projectId`. |
| **`ListConversations`** | `pageSize?` (default `20`, max `100`), `pageToken?`, `projectId?`, `parentConversationId?` (`""` = top-level only), `tags?: string[]` (AND match), `includeArchived?: boolean` | Lists interactive conversations ordered by `updateTime` descending; omits archived and subagent child threads by default. Returns `{"conversations": [...], "nextPageToken": "..."}`. |
| **`GetConversation`** | `conversationId` *(required)* | Returns `Conversation`: `id`, `metadata` (`createTime`, `projectId`, `environmentId`, `parentConversationId`, `rootConversationId`, `tags`), `annotations` (`title`, `tags`, `archived`, `pinned`, `starred`, `conversationGroupId`), and `state` (`summary`, `runState`: `"RUN_STATE_IDLE"` \| `"RUN_STATE_RUNNING"` \| `"RUN_STATE_CANCELLING"`, `updateTime`). |
| **`UpdateConversation`** | `conversationId` *(required)*, `annotations` *(partial update: `title?`, `archived?`, `pinned?`, `starred?`, `tags?` [non-empty replaces], `conversationGroupId?` [`""` clears])* | Mutates user-editable annotations while preserving unset fields; returns updated `Conversation`. |
| **`DeleteConversation`** | `conversationId` *(required)* | Irreversibly deletes conversation and transcript/artifacts from disk. |

### 1.3 Transcript & Conversation Logging Engine
* Every conversation persists structured logs under `<appDataDir>/brain/<conversation-id>/.system_generated/logs/`:
  * `transcript.jsonl`: Compact turn-by-turn log; large tool outputs mark `truncated_fields`.
  * `transcript_full.jsonl`: Full untruncated line-indexed mirror for targeted line inspection.
* Cross-conversation URI scheme: `[<label>](conversation://<conversation-id>)`.

---

## 2. Surface UI & Functional Layout Specifications

### 2.1 Antigravity App (`v2.42.0`) — Dual Layout Specification
Switching **Settings > Preferences > General > Interface Layout** applies live across all open and new windows without restarting:

| Functional Area | `Software Engineering` Layout *(All Accounts; Mandatory on Business/Enterprise)* | `Knowledge Work` Layout *(Personal Google Accounts Only, `v2.30.0+`)* |
| :--- | :--- | :--- |
| **Projects & VCS** | Prompts **Local** vs. **New worktree** on Git repos; shows branch selector, GitHub actions, **Open in IDE**; `/fork` supports creating a new Git worktree copying dirty state. | Operates directly inside project folders; suppresses worktree/branch pickers, GitHub controls, and **Open in IDE**; `/fork` stays in current folder. |
| **Thread Activity & Prompts** | Displays expandable `Worked for` tool groups, inline code diffs, +/- line counts, subagent cards, and raw `action(target)` rule editors in permission prompts. | Displays a single transient live progress line (`update_focus`) that clears on completion; permission cards render plain-language summaries. |
| **Overview & Side Panel** | Top-right **Overview** shows **Review**, **Files**, **Terminal**, **Plugins**, **Customize Sections**, plus **Subagents**, **Background Tasks**, **Goals**, **Documents**, **Artifacts**, **Links**, **Modified Files**, **Uploads**. | **Overview** stays hidden until output exists; omits **Review**, **Terminal**, **Customize Sections**; renames **Files** tree to **Folders**; surfaces **Documents**, **Artifacts**, **Links**, **Uploads**, **Background Tasks**. |
| **Plugins (`Installed` Tab)** | Exposes 4 sub-tabs: **Plugins**, **Skills & Rules**, **Custom Agents**, **MCP Servers**. | Shows **Plugins** only (installed skills, rules, agents, and MCP tools continue executing silently in background). |
| **Settings Visibility** | Exposes **Terminal**, **Workspaces**, **Labs**, **Conversation Steps** toggle, syntax preview, and granular permission rule tables at top level. | Nests developer subsections and raw permission rules behind **Advanced Settings**; hides **Conversation Steps** and syntax preview. |

### 2.2 App Custom URI Schemes & Deep Links
* **External OS Deep Links:**
  * `antigravity://open?prompt=<url-encoded-prompt>` — Focuses App and pre-fills a new conversation prompt.
  * `antigravity://customizations/marketplaces` — Opens Marketplace browser.
  * `antigravity://plugin/<name>` — Opens specific plugin details view.
  * `antigravity://customizations/marketplaces/<marketplace>/skills/<skill-name>` — Opens specific Marketplace skill.
* **In-Chat Internal Action Schemes:**
  * `file:///absolute/path/to/file#L10-L20` — Opens file viewer/diff scrolled to line range.
  * `conversation://<conversation-id>` — Navigates to target parent/subagent conversation.
  * `sidecar://dashboard` — Opens the Automations dashboard.
  * `sidecar://<sidecar-id>/<view-path>` — Toggles an enabled, running UI plugin's `SIDECAR_UI_ENTRYPOINT_AUX_PANE` panel in the right side pane.
  * `customization://<dir>` — Opens local plugin configuration view.
  * `<plugin-card catalog-id="<marketplace>/plugin/<id>"></plugin-card>` — Renders interactive Marketplace install/auth card in chat.

### 2.3 Connect Over SSH (`v2.33.0+`) & WSL Functional Behavior
* **SSH Target Requirements:** 64-bit Linux (`x86_64` or `arm64`), `glibc >= 2.28` (`2.26+` fallback compatibility).
* **Connection Lifecycle:** Reads `~/.ssh/config` (including multi-hop `ProxyJump`); supports CLI launch flag `--ssh-host=<alias-or-host>`; provisions remote daemon under `~/.antigravity-hub-server/` and syncs config under `~/.gemini/`; resolves remote environment by executing `$SHELL -l -i` with a strict **10-second timeout**; keeps remote agent sessions alive across disconnects unless explicitly terminated via **Stop SSH Server...**; tunnels remote Chrome DevTools for browser subagent actuation.
* **WSL Mode (Windows):** Selectable under **Settings > System > Environments > WSL** to run workspace file I/O, shell tools, and language servers natively inside an installed WSL distro.

### 2.4 Antigravity Mobile & Antigravity Web Functional Behavior
* **Adaptive Viewport Breakpoints (Mobile):**
  * **Compact (`< 600dp` Android / iPhone portrait):** Single-column thumb-reachable layout with modal bottom sheets (`All devices`, `Devices`, `Repository`, `Branch`).
  * **Expanded (`>= 600dp` Android Material 3 hinge-aware / iPadOS SwiftUI / unfolded 7.6" iPhone Duo):** Resizable two-pane split view (thread list + active conversation/artifact preview).
* **Remote Control WebRTC State Machine:**
  * States: `Available` -> `Connecting…` -> `Connected · Direct` (P2P STUN/ICE) or `Connected · Relayed` (encrypted TURN relay) -> `Reconnecting…` (transient drop) / `Locked` (awaiting host or mobile Face ID / Touch ID / Android biometric / passcode when `Require authentication` is ON) / `Offline`.
  * Interactive capabilities: Live browser frame stream with touch/mouse takeover; `localhost:<port>` HTTP proxy preview (request/response HTTP only; WebSocket and SSE streams unsupported over preview bridge); file upload limit **20 MiB** per attachment.
* **Hosted Remote Agents (Cloud Sandbox):**
  * Personal GitHub OAuth repo clone or `No project` / `Empty project` cloud workspace; attachment limit **10 files, max 8 MiB each**.
  * Cloud environment initialization reads `<repo>/.agents/environment.json` and executes `/home/antigravity/env-setup.sh` (configurable via `/env-setup`).
  * **Secret Isolation:** **Environment variables** are injected directly into container process `env`; **Network secrets** are held outside the container and injected exclusively by the egress HTTP proxy on requests matching allowed target hostnames, preventing container code from reading raw secret values.
* **Mobile OS Integrations:** Redacted lock-screen push notifications split into `Needs you` (inline approval/reply on Android) and `Finished runs` channels; Android floating **Bubbles**; Android Quick Settings tiles (**New run**, **Voice run**); system Share sheet target & `Ask Antigravity` text-selection action; Universal Links / App Links (`/r/`, `/remote/`).

### 2.5 Antigravity Standalone IDE (`v2.10.0`) & IDE Extensions
* **Antigravity Tab Engine (Standalone IDE):**
  * **Autocomplete:** Ghost-text insertion at cursor.
  * **Supercomplete:** Floating multi-line diff window proposing combined insertions, modifications, and deletions near cursor.
  * **Tab to Jump:** Predicts next edit coordinate across the file and jumps cursor on `Tab`.
  * **Tab to Import:** Auto-inserts missing module/package imports at file header when new symbols are accepted.
  * **Keystrokes:** `Tab` accept full suggestion, `Esc` dismiss, `Cmd+Right` (macOS) / `Ctrl+Right` (Linux/Windows) accept word-by-word; configurable **Tab Speed** (`Fast` / `Slow`) and optional clipboard context inclusion.
* **Inline Command (`Cmd/Ctrl+I`):** Selection-bounded edit/refactor or cursor-point net-new generation rendered as inline red/green editor diff decorations with accept/reject controls.
* **Task Groups (IDE Planning Mode):** Groups multi-part work into collapsible cards comprising **Overview** (goal summary + clickable edited-file pills), **Subtasks & progress updates** (collapsed step logs by default), and **Pending steps** (aggregated bottom queue of terminal/browser approvals).
* **ACP Extension Bridge (`agy acp`):** JetBrains (`2026.2.1+`), Android Studio, Zed (`0.140.0+`), and Xcode (`27 beta 6+` Intelligence panel) spawn `agy acp` over `stdio` JSON-RPC to delegate agent execution, tool permissions, and `/usage` reporting to the local `agy` binary.

---

## 3. Complete `agy` CLI Functional Specification

### 3.1 All 17 `agy` Subcommands

| Subcommand | Syntax & Sub-actions / Flags | Functional Behavior & Exit Codes |
| :--- | :--- | :--- |
| **`agy acp`** | `agy acp` | Starts the Agent Client Protocol (ACP) server over `stdin`/`stdout` (logs to `~/.gemini/antigravity-cli/log/acp-*.log`). |
| **`agy agents`** | `agy agents` *(alias: `agy agent`)* | Prints all discovered built-in, global, workspace, and plugin custom agents and exits. |
| **`agy agentview`** | `agy agentview [--needs-you] [--remote-agent] [search]` | Launches full-screen multi-conversation **Agent View** (`v1.6.0+`), attaching to or starting `agy server` (unless `--no-server` precedes subcommand). Filters by sessions awaiting approval (`--needs-you`), cloud runs (`--remote-agent`), or search substring. |
| **`agy changelog`** | `agy changelog` | Prints cached/fetched CLI release notes (`~/.gemini/antigravity-cli/cache/CHANGELOG.md`). |
| **`agy conversations`** | `agy conversations <list \| clean \| compact>` | Lists saved local conversations, purges stale/empty threads (`clean`), or compacts saved transcripts (`compact`). |
| **`agy help`** | `agy help [subcommand]` | Outputs CLI usage, flags, and subcommand documentation. |
| **`agy install`** | `agy install [--skip-aliases] [--skip-path]` | Configures shell `PATH` entries and shell aliases post-binary install. |
| **`agy login`** | `agy login [--no-browser] [--status]` | Performs OAuth/SSO/GCP login without launching TUI. `--no-browser` prints auth URL and prompts for pasted authorization code (SSH-friendly). `--status` exits `0` if authenticated, `1` if unauthenticated. |
| **`agy logout`** | `agy logout` | Revokes session and purges credentials from OS keyring. |
| **`agy mcp`** | `agy mcp <add \| remove \| list \| enable \| disable>` | Manages global/workspace `mcp_config.json` server entries from the shell. |
| **`agy mic-serve`** | `agy mic-serve [--addr 127.0.0.1:4713]` | Streams local host microphone audio over TCP (designed for SSH reverse port forwarding via `ANTIGRAVITY_MIC` on remote CLI host). |
| **`agy models`** | `agy models` | Lists all models and thinking levels available to the signed-in plan/API key. |
| **`agy plugin`** | `agy plugin <install \| uninstall \| list \| enable \| disable \| validate [--strict\|--json] \| import [claude\|gemini\|<path>\|--force]>` *(alias: `plugins`)* | Installs/manages Marketplace or local plugins, validates `plugin.json` manifests (`--strict`, `--json`), or imports Claude Code / Gemini CLI plugins. |
| **`agy remote-control`** | `agy remote-control <start \| status \| stop>` | Controls the background WebRTC Remote Control host daemon for mobile/web steering. |
| **`agy server`** | `agy server <start \| status \| stop \| restart \| run>` | Manages the shared local CLI background daemon (`v1.6.0+`, socket/state in `~/.gemini/antigravity-cli/daemon/`) enabling `/detach` and multi-terminal `Agent View`. |
| **`agy update`** | `agy update` | Immediately checks `antigravity-cli-auto-updater` and downloads/replaces `agy` binary from `storage.googleapis.com/antigravity-public/`. |
| **`agy usage`** | `agy usage [--json] [--output-format <text\|json\|stream-json>]` | Queries live model quota/credits without launching TUI (`v1.5.22+`). |

### 3.2 All 25 `agy` Command-Line Startup Flags

| Flag | Default | Type / Allowed Values | Functional Behavior |
| :--- | :--- | :--- | :--- |
| **`--mode`** | `""` | `accept-edits` \| `auto` \| `plan` | Overrides `agentMode` for the session. Falls back to `default` (`""`) if `auto` is unsupported on host OS or enterprise account. |
| **`--model`** | `""` | Model ID or display label | Overrides active reasoning model for the session without mutating `settings.json`. |
| **`--effort`** | — | `low` \| `medium` \| `high` \| `xhigh` \| `max` | Sets model reasoning effort for the session. |
| **`--agent`** | — | `<agent-name>` | Launches session bound to a specific custom agent persona. |
| **`--add-dir`** | `[]` | `<path>` *(repeatable)* | Mounts additional local directories into the allowed workspace boundary. |
| **`-c`, `--continue`** | `false` | boolean | Resumes the most recently modified conversation in the current scope. |
| **`--conversation`** | — | `<conversation-id>` | Resumes a specific conversation by ID. |
| **`-i`, `--prompt-interactive`** | — | `<prompt-string>` | Submits an initial prompt immediately and remains open in interactive TUI mode. |
| **`-p`, `--print`, `--prompt`** | — | `<prompt-string>` | Runs non-interactively in **headless mode**, prints result to `stdout`, and exits. |
| **`--output-format`** | `text` | `text` \| `json` \| `stream-json` | Sets headless `-p` stdout serialization (`stream-json` emits newline-delimited JSON events). |
| **`--input-format`** | `text` | `text` \| `stream-json` | Sets headless `-p` stdin parsing format for multi-turn streamed input. |
| **`--json-schema`** | — | Inline JSON string or file path | Enforces structured JSON output validation in headless `-p` mode. |
| **`--print-timeout`** | `0s` | Go duration (e.g., `5m`, `30s`) | Hard execution timeout for `-p` headless mode (`0s` = unbounded). |
| **`--disable-slash-commands`** | `false` | boolean | Sends leading `/...` text literally to the LLM in `-p` mode instead of expanding commands/skills. |
| **`--sandbox`** | `false` | boolean | Forces OS terminal sandboxing ON for the session (no-op if host OS lacks sandbox kernel primitives). |
| **`--settings`** | `""` | Inline `{...}` JSON or file path | Schema-validated ephemeral session override for any `settings.json` keys; never persisted to disk. |
| **`--dangerously-skip-permissions`** | `false` | boolean | Auto-approves all tool calls (`always-proceed` behavior) without interactive prompts. |
| **`--remote-control`** | `false` | boolean | Registers the interactive CLI session for WebRTC Remote Control on launch. |
| **`--server`** | `false` | boolean | Attaches to a running `agy server` daemon and fails immediately if none is running (mutually exclusive with `--no-server`). |
| **`--no-server`** | `false` | boolean | Forces an embedded in-process server instead of attaching to or auto-starting `agy server`. |
| **`--remote-agent`** | `false` | boolean | Executes session conversations inside hosted cloud **Remote Agents** instead of locally. |
| **`--project`** | — | `<project-id-or-name>` | Targets a specific local or Remote Agents project. |
| **`--new-project`** | `false` | boolean | Creates a fresh project for the session on startup. |
| **`--log-file`** | — | `<file-path>` | Redirects CLI diagnostic logging from `~/.gemini/antigravity-cli/cli.log` to custom path. |

### 3.3 Complete Environment Variable Specification (CLI, App & SDK)

| Environment Variable | Accepted Values | Scope & Functional Effect |
| :--- | :--- | :--- |
| **`AGY_CLI_GRAPHICS`** | `kitty`, `iterm2`, `off`, `none`, `false`, `0` | Forces terminal inline image/Mermaid protocol or disables graphics (replaces legacy `CLI_GRAPHICS`; required for opt-in `tmux 3.3+` Kitty passthrough with `set -g allow-passthrough on`). |
| **`AGY_CLI_OSC94`** | `on`, `off` | Overrides auto-detection for OSC `9;4` terminal tab/taskbar progress states (auto-enabled in Ghostty, iTerm2 `3.6.6+`, Windows Terminal, ConEmu; auto-skipped in `tmux`/`screen`/Zellij/`shpool`). |
| **`AGY_CLI_MAC_OPTION_AS_ALT`** | `0` (default enabled) | Setting `0` disables automatic macOS `Option`-to-`Alt` translation in the CLI TUI. |
| **`AGY_CLI_DISABLE_AUTO_UPDATE`** | `true` | Disables background 15-minute CLI auto-updater checks. |
| **`AGY_CLI_AUTO_COMPACT_OVERRIDE`** | Token count / threshold override | Overrides the default automatic context window compaction ceiling. |
| **`AGY_ADC_AUTH`** | `true` | Enables headless Google Cloud Application Default Credentials authentication (`gcloud auth application-default login`). |
| **`AGY_ACCOUNT`** | `<account-name>` | Selects a specific connected multi-account identity for a sandboxed plugin CLI invocation (`AGY_ACCOUNT=work <cmd>`). |
| **`GEMINI_API_KEY`** | API key string | Authenticates CLI (`modelProvider: "gemini"`) or Python SDK directly against Gemini Developer API. |
| **`GOOGLE_GEMINI_BASE_URL`** | HTTPS URL | Overrides Gemini Developer API base endpoint (used with `GEMINI_API_KEY` / enterprise gateways). |
| **`GOOGLE_CLOUD_PROJECT`** | GCP Project ID | Target GCP project for Vertex AI / Gemini Enterprise / ADC sessions. |
| **`GOOGLE_CLOUD_QUOTA_PROJECT`** | GCP Project ID | Overrides billing/quota project for ADC requests. |
| **`GOOGLE_CLOUD_LOCATION`** | `global`, `us`, `eu` | Regional endpoint selection for GCP / Gemini Enterprise sessions. |
| **`ANTIGRAVITY_MIC`** | `host:port` (e.g., `127.0.0.1:4713`) | Points remote SSH CLI session to forwarded `agy mic-serve` audio stream for voice dictation/live mode. |
| **`ANTIGRAVITY_PYTHON`** | Absolute Python binary path | Overrides Python interpreter (`>= 3.8`) used to execute `/run-workflow` orchestration scripts. |
| **`ANTIGRAVITY_EXECUTABLE_DATA_DIR`** | Directory path | Runtime state directory injected into executing sidecar processes (`~/.gemini/antigravity/sidecar_data/<id>/`). |
| **`ANTIGRAVITY_LS_ADDRESS`** / **`ANTIGRAVITY_CSRF_TOKEN`** / **`ANTIGRAVITY_CONVERSATION_ID`** / **`ANTIGRAVITY_PROJECT_ID`** | Runtime strings | Injected into agent-spawned shells for `ConversationService` Connect RPC calls. |
| **`GOOGLE_GENAI_USE_VERTEXAI`** / **`GOOGLE_GENAI_USE_ENTERPRISE`** | `true` / `1` | SDK flags routing `LocalAgentConfig` through Vertex AI or Gemini Enterprise endpoints. |
| **`ANTIGRAVITY_HARNESS_PATH`** | Binary path | Overrides bundled Go `localharness` binary path in the Python SDK. |
| **`ANTIGRAVITY_ALLOW_CPU`** | `1` | Permits Python SDK `LiteRTAgentConfig` on-device inference fallback when no supported GPU/NPU accelerator is detected. |
| **`CRON_TZ`** | IANA timezone (e.g., `Europe/Paris`) | Prefix inside scheduled automation `args[0]` governing cron evaluation timezone. |
| **`HTTPS_PROXY` / `NO_PROXY` / `EDITOR`** | Standard POSIX values | Outbound corporate proxy routing and fallback external text editor (`Ctrl+G`). |

---

## 4. Complete Slash Command & Prompt Prefix Specification

### 4.1 Prompt Input Prefixes
* **`/`**: Opens fuzzy typeahead menu of built-in slash commands and enabled Skills (`SKILL.md` without `disable-slash-command: true`). Multiple leading slash commands can be chained.
* **`@`**: Opens context mention menu for workspace files, directories, `@rules:<name>`, `@conversation:<id>`, custom subagents (at prompt start), terminal buffers, and MCP resources/tools.
* **`!`** *(CLI empty prompt)*: Enters direct **bash mode**; executes typed shell command and appends stdout/stderr directly into the conversation transcript (`Esc` exits bash mode).
* **`?`** *(CLI empty prompt)*: Opens live **Keyboard Shortcuts** inspection overlay reflecting active `keybindings.json` mappings.
* **`\` + `Enter`**: Universal multiline newline escape for terminals lacking `Shift+Enter` keycode reporting.

### 4.2 Exhaustive Catalog of All 55 Slash Commands Across Surfaces

| Slash Command & Arguments | Aliases | Surfaces | Functional Specification |
| :--- | :--- | :--- | :--- |
| **`/add-dir <path>`** | — | CLI | Dynamically mounts `<path>` into the active session's allowed workspace folders. |
| **`/agents`** | — | CLI | Opens interactive Agent Manager overlay to switch main custom agent or inspect/approve active subagents. |
| **`/agy-customizations [req]`** | — | App, CLI, Extensions | Loads `agy-customizations` reference skill to author, debug, or explain rules, skills, plugins, hooks, and MCP configs. |
| **`/antigravity-guide [q]`** | — | App, CLI | Loads `antigravity-guide` live documentation retrieval workflow (`learning-index.json` / `.md` mirrors) to answer product/billing/config questions accurately. |
| **`/artifact`** | — | CLI | Opens TUI Artifact Review viewer (`t` heading outline, inline Kitty Mermaid diagrams, comment submission). |
| **`/automation`** | — | App, Web | Triggers 5-turn interactive `automation` skill to author `<configDir>/sidecars/<id>/sidecar.json` (`"builtin": "schedule"`) or cloud automation and optionally test-run permissions. |
| **`/boost <task>`** | — | App, CLI, Extensions *(Paid plans)* | Launches 3-phase multi-agent deep reasoning (`DeepCoder` / `DeepInvestigator`) with adversarial challenge & re-verification loops. |
| **`/browser <task>`** | — | App, CLI, Extensions | Immediately delegates web UI navigation, testing, and scraping to the isolated `browser` subagent (defaults to `flash` model). |
| **`/btw <query>`** | — | App, CLI, Extensions | Spawns a read-only forked **Side Question** card/tab that answers `<query>` concurrently without interrupting an active turn, mutating history, or permitting write/command approvals. |
| **`/changelog`** | — | CLI | Opens interactive CLI release notes viewer (or prints raw notes in headless mode). |
| **`/clear`** | `/new` | CLI | Clears TUI viewport and resets into a fresh conversation context. |
| **`/codesearch`** *(Removed)* | `/cs`, `/search` | CLI | **Deprecated/Removed (`v1.5.28+`):** Prints removal notice instructing user to ask the agent directly to search workspace code. |
| **`/compact [message]`** | — | App, CLI | Compresses conversation history into a structured summary + deterministic state snapshot to reclaim context tokens; optionally continues immediately with `[message]`. |
| **`/config`** | `/settings` | CLI | Opens interactive TUI Settings Editor with instant search filter, `Left/Right` value cycling, and sparse `0600` save to `settings.json`. |
| **`/context`** | — | CLI | Opens visual Context Window token breakdown panel (system instructions, tools, conversation history, free headroom). |
| **`/copy [n \| btw]`** | — | CLI | Copies the latest agent reply, the `n`-th most recent reply, or the latest `/btw` side-question reply to system clipboard. |
| **`/credentials [list \| delete <id>]`** | `/creds` | CLI *(Remote Agents)* | Adds/rotates (masked prompt when no args), lists, or deletes cloud secrets in CLI Remote Agents sessions. |
| **`/credits`** | — | CLI *(Personal only)* | Displays personal Google One AI credit balance and purchase URLs (inapplicable/hidden for Workspace accounts). |
| **`/detach`** | — | CLI (`v1.6.0+`) | Detaches TUI from `agy server`, leaving active turns/subagents executing in the background for later reattachment. |
| **`/diff`** | — | CLI | Opens full-screen multi-VCS (`git`/`hg`/`jj`) diff inspector across `All Changes`, `Per Turn`, and `Commit Tree` with `C`/`D` line comments and `Y`/`N` batched feedback send on exit. |
| **`/effort [level]`** | — | CLI | Opens interactive effort gauge or sets reasoning level (`low`, `medium`, `high`, `xhigh`, `max`). |
| **`/env-setup`** | — | Web *(Remote Agents)* | Configures `/home/antigravity/env-setup.sh` and `.agents/environment.json` for cloud Remote Agent containers. |
| **`/exit`** | `/quit` | CLI | Terminates interactive TUI session and restores host terminal state. |
| **`/feedback`** | — | App, CLI | Opens product feedback submission dialog with optional server/CLI diagnostic log attachment. |
| **`/fork [project_id]`** | `/branch` | App, CLI | Branches current conversation transcript into an independent parallel session (optionally in another project or new Git worktree). |
| **`/generative_ui`** | — | App | Activates `generative_ui` skill to build interactive Tailwind-styled sandboxed HTML widgets inline (`<=500px`) or in the side panel. |
| **`/goal <objective>`** | — | App, CLI, Extensions | Activates autonomous goal mode with a completion-verification stop hook that blocks premature termination until evidence confirms `<objective>` is satisfied. |
| **`/grill-me [task]`** | — | App, CLI, Extensions | Conducts an interactive 1-question-at-a-time requirements & design alignment interview (with `(Recommended)` first options) prior to implementation. |
| **`/help`** | — | CLI | Displays TUI slash command and hotkey reference overlay. |
| **`/hooks`** | — | CLI | Opens interactive manager to inspect, create, edit, and toggle lifecycle hooks in `~/.gemini/config/hooks.json` or `.agents/hooks.json`. |
| **`/keybindings`** | — | CLI | Opens `~/.gemini/antigravity-cli/keybindings.json` in external editor (`editor` setting) for custom hotkey remapping. |
| **`/learn [instruction]`** | — | App, CLI, Extensions | Synthesizes session corrections into a reviewable `learning_proposal.md` artifact and writes persistent rules/skills only after explicit user approval. |
| **`/logout`** | — | CLI | Signs out active profile and wipes keyring tokens. |
| **`/mcp`** | — | CLI | Opens interactive MCP Server Manager (status, tool list, OAuth sign-in, enable/disable, add/remove). |
| **`/mcp-app-development`** | — | App | Loads `mcp-app-development` skill for building, theming, packaging, and debugging SEP-1865 `ui://` MCP Apps. |
| **`/migrate-agent-settings`** | — | App, CLI | Scans `~/.claude*`, `~/.codex*`, `~/.cursor*`, and Gemini CLI configs and packages discovered MCP servers, rules, skills, commands, and agents into `~/.gemini/config/plugins/<name>/` (default `migrated-settings`). |
| **`/migrate-workflows`** | — | App (`v2.12.0+`) | Converts legacy `.agents/workflows/*.md` and `~/.gemini/config/global_workflows/*.md` into modern `skills/<name>/SKILL.md` bundles and archives originals as `.bak`. |
| **`/model [<model> <prompt>]`** | — | CLI | Without args, opens persistent model picker; with `<model> <prompt>`, executes a single one-off turn on `<model>` without changing saved default. |
| **`/open <path>`** | — | CLI | Opens `<path>` inside configured system/external editor. |
| **`/permissions`** | — | CLI | Opens interactive permission rule editor across `Global`, `Project`, and `Shared` scopes (`allow`, `ask`, `deny`). |
| **`/plan [task]`** | — | App, CLI, Extensions | Explores workspace read-only, clarifies ambiguities, and produces a structured Implementation Plan artifact gated by review before code edits. |
| **`/plugin`** | `/plugins` | App, CLI, Extensions | Opens Marketplace & Installed Plugins Manager or executes inline `install`, `uninstall`, `enable`, `disable`, `list` actions. |
| **`/projects`** | — | CLI | Creates, edits, and switches local projects (or cloud projects in `--remote-agent` mode). |
| **`/remote-control [on\|off]`** | — | CLI | Enables or disables WebRTC Remote Control pairing for the active terminal session and displays pairing URL/QR. |
| **`/rename <name>`** | — | CLI | Updates `annotations.title` of the active conversation. |
| **`/resume`** | `/switch`, `/conversation` | CLI | Opens searchable conversation picker (`Ctrl+F` toggles flat vs. workspace-grouped view; `F2` rename; `F4` delete). |
| **`/rewind`** | `/undo` | App, CLI | Rolls conversation history back to a selected earlier user message. |
| **`/run-workflow`** | — | App, CLI | Loads `run-workflow` skill and executes Python multi-agent orchestration scripts (`parallel`, `pipeline`, `phase`, `agent`) via `run_workflow`. |
| **`/schedule <when> <task>`** | — | App, CLI, Extensions | Registers an in-session one-shot timer (`DurationSeconds` + `TimerCondition`) or recurring cron wakeup (`CronExpression`) inside the current conversation. |
| **`/skills [reload]`** | — | CLI | Lists active discovered skills and token budgets; `/skills reload` hot-reloads `SKILL.md` files from disk. |
| **`/statusline [on\|off\|cmd\|delete\|reset\|help]`** | — | CLI | Configures or toggles custom shell-script status bar rendering below the CLI prompt. |
| **`/swarm <task>`** / **`/swarm board`** | — | App, CLI, Web | Spawns a native multi-agent swarm (coordinator + named workers + `@verifier` + `@monitor`) on a shared message board; `/swarm board` (`Alt+S`) opens full-screen live board. |
| **`/tasks`** | — | CLI | Opens background shell & schedule Task Manager (`list`, `status`/logs, `send_input`, `kill`). |
| **`/teamwork <task>`** | — | App, CLI, Extensions *(Paid plans)* | Launches autonomous multi-agent engineering team (Sentinel, Orchestrator, Explorers, Workers, Critic/Challenger/Auditor) in `~/teamwork_projects/{PROJECT_NAME}`. |
| **`/theme [scheme\|import\|new\|delete]`** | — | App, CLI | In App: invokes `theme` skill to author/package JSONC UI + syntax + wallpaper theme plugins; in CLI: switches color scheme or imports/creates/deletes themes in `~/.gemini/antigravity-cli/themes/`. |
| **`/thinking [on\|off]`** | — | CLI | Toggles live streaming and persistent expansion of model reasoning traces (`showThinking` in `settings.json`). |
| **`/title [on\|off]`** | — | CLI | Toggles dynamic terminal window title updates or custom title script execution. |
| **`/usage`** | `/quota` | CLI, ACP Extensions | Displays live per-model quota bars, reset countdowns, or Workspace/Team quota summaries. |
| **`/voice [live \| dictate]`** | `/record` *(dictate)* | CLI | Starts two-way Gemini Live voice call (`/voice live`), prompt dictation (`/voice dictate` or `/record`), or follows `voice.voiceMode` (`auto` default). |

---

## 5. Exhaustive Settings & Configuration Schema Reference

### 5.1 Antigravity App Settings Catalog (`Cmd/Ctrl + ,` | Search: `Cmd+Option+,` / `Ctrl+Alt+,`)

| Sidebar Area | Sub-page | Setting Name | Options / Values & Default | Functional Behavior |
| :--- | :--- | :--- | :--- | :--- |
| **Preferences** | **General** | `Interface Layout` | `Software Engineering` *(default on Skip/dev roles)* \| `Knowledge Work` *(Personal accounts only)* | Hot-swaps UI complexity between full developer VCS/terminal controls and simplified document/folder view. |
| **Preferences** | **General** | `Input Box > Queued messages` | `Queue` *(default)* \| `Send Immediately` | `Queue` holds mid-turn user messages until turn completion; `Send Immediately` injects after current tool step. |
| **Preferences** | **General** | `Input Box > Send message` | `Enter` *(default)* \| `Cmd/Ctrl + Enter` | Sets composer submission keybinding. |
| **Preferences** | **General** | `Application > Prevent sleep` | Boolean toggle | Holds OS power-management assertion preventing system sleep while agent tasks run. |
| **Preferences** | **General** | `Application > Keep in menu bar` | Boolean toggle | Keeps background tray/menu-bar daemon alive when all desktop windows are closed. |
| **Preferences** | **General** | `Application > Automatic check for updates` | Boolean toggle *(default ON)* | Polls `antigravity-hub-auto-updater` and stages silent desktop updates. |
| **Preferences** | **Appearance** | `Chat > Conversation steps` | `Default` \| `Verbose` *(Hidden in Knowledge Work)* | Controls whether tool calls collapse into step summaries or stay expanded. |
| **Preferences** | **Appearance** | `Theme` & `Theme Presets` | `System` \| `Light` \| `Dark` + Built-in/Custom Theme Plugin picker | Sets light/dark mode and applies JSONC palette, syntax highlighting, and Home/Chat wallpapers (`v2.42.0+`). |
| **Preferences** | **Appearance** | `Contrast`, `Font`, `Font size` | Contrast level; Font family; `12px` \| `14px` \| `16px` | Controls UI contrast ratio and typography scaling. |
| **Preferences** | **Appearance > Advanced** | `Chat Layout > Context and quota indicator` *(or `Context window indicator` on Cloud ToS)* | Boolean toggle *(default OFF)* | Renders circular progress ring beside Send button after first turn; turns warning color at `>= 80%` context; click popover shows segmented breakdown (`Instructions and tools`, `Conversation`, `Free`) + model quota. |
| **Preferences** | **Appearance > Advanced** | `Conversation width` & `Markdown artifact width` | Constrained widths or `Fill` | Controls maximum reading measure for chat column and rendered Markdown artifacts. |
| **Preferences** | **Appearance > Advanced** | `Accessibility > Screen reader mode` | Boolean toggle | Optimizes DOM ARIA live regions and terminal output buffers for assistive screen readers. |
| **Preferences** | **Voice** | `Voice`, `Microphone`, `Volume`, `Playback speed` | 9 voices (`Fola`, `Arlo`, `Cleo`, `Finn`, `Gero`, `Lora`, `Neno`, `Olin`, `Tari`); input device; `0–100%`; `0.75x–2x` | Configures Gemini Live Voice and speech dictation audio pipeline. |
| **Preferences** | **Shortcuts** | `Keyboard Shortcuts` (`v2.29.0+`) | Interactive key recorder (`Recommended`, `Navigation`, `Conversation`, `Layout Controls`) | Records custom multi-key bindings, highlights conflicts before save, and resets to defaults. |
| **Preferences** | **Notifications** | `Enable notifications for agent`, `Enable sounds for agent`, `Volume` | Boolean toggles + audio slider | Triggers OS notifications and audio chimes on approval requests or turn completion. |
| **Agent** | **Usage (`Models & Usage`)** | Plan & Quota Cards + `Enable AI credit overages` | Auto-refreshes on window focus & every **5 seconds** while open (`v2.42.0+`) | Displays 5h/weekly bars (Personal/Team), Workspace AI Credits, or pooled quota; toggles Google One AI Credit overages on Paid Pro/Ultra. |
| **Agent** | **Usage (`Models & Usage`)** | `API Keys` (`v2.38.0+`) | Personal Gemini API Key string *(Personal accounts only)* | Enables BYOK local conversations billed directly to Google AI Studio. |
| **Agent** | **Usage (`Models & Usage`)** | `Orchestrator Settings` (`v2.40.0+`) | `Orchestrator Model` (Planner + thinking level) & `Executor Model` (Executor + thinking level) | Customizes the two models paired when `Orchestrator` is selected. |
| **Agent** | **Permissions** | `Permission preset` *(Global, Project override `Inherit Global`, Composer per-thread `From settings`)* | `Request Review` *(default, consolidated `v2.39.0`)* \| `Auto` \| `Turbo` *(GCP Console Enterprise shows split legacy controls instead)* | **`Request Review`**: Sandboxed commands auto-run (if sandbox available), unsandboxed commands & outside-workspace files prompt. **`Auto`**: Sandboxed auto-run + LLM safety evaluator auto-approves safe/reversible unsandboxed commands & safe outside-workspace VCS/non-replacing edits. **`Turbo`**: Unrestricted unsandboxed execution & full filesystem R/W. |
| **Agent** | **Permissions** | `Tool permissions` & `Network access rules` | Ordered `Allow` / `Ask` / `Deny` rule lists | Granular `action(target)` rules layered with strict precedence above the active Permission preset. |
| **Agent** | **Browser** (`v2.30.0+`) | `Built-in Browser`: `Open links in`, `Download location`, `Browsing history / data` | Built-in vs system browser; folder path; Clear data action | Manages integrated Chromium profile and download routing. |
| **Agent** | **Browser** (`v2.30.0+`) | `Browser Subagent`: `Browser JavaScript execution policy` & `Browser actuation rules` | JS policy: `Disabled` \| `Request review` \| `Allowed`; URL Allowlist/Denylist | Governs whether the `browser` subagent may execute page scripts and which origins it may visit/actuate. |
| **System** | **Environments** | `Remote Control`: `Enable Remote Control`, `Device name`, Pairing QR & URL | Toggle + workstation label + QR/link | Exposes local sessions over E2EE WebRTC to Mobile and Web clients. |
| **System** | **Environments** | `Network secrets` & `Environment variables` | Secret host-bound key-values & plain container env vars | Global credentials provisioned into cloud **Remote Agents** runs. |
| **System** | **Environments** | `Windows Subsystem for Linux (WSL)` *(Windows only)* | WSL distro selector or Local Windows | Switches workspace runtime target between native Windows and WSL. |
| **Bottom Sidebar** | **Account** & **Give Feedback** | `Switch plan / GCP project`, `Hide name and email`, `Enable Telemetry`, `Sign out`, `Give Feedback` | Toggles & modal actions | Privacy masking for demos/screenshots (`Hide name and email`), ML data collection opt-in/out (`Enable Telemetry`), and log-attached bug reporting. |

### 5.2 Antigravity Mobile, Web & Standalone IDE Surface-Specific Settings
* **Antigravity Mobile (Android & iOS/iPadOS):**
  * **Account & Usage:** Account switcher, subscription/upgrade link, per-model quota view.
  * **Connected Machines:** QR pairing scanner (`+` on iOS, inline header QR icon on Android), **`Require authentication`** (gates machine connection behind Face ID, Touch ID, Android biometrics, or device passcode), connection state (`Direct`, `Relayed`, `Offline`), `Reconnect` / `Retry`, authorized device revocation.
  * **Cloud Permissions & Environment:** Remote/Cloud preset (`Request Review` or `Turbo`), cloud Environment secrets/variables, **Manage plugins** (Remote plugins & per-computer plugins).
  * **Appearance & Notifications:** Theme scheme, **Logo finish** customization, granular push toggles (`Needs you` and `Finished runs`).
  * **Data & Privacy / About:** `Enable telemetry`, Terms of Service, `How Remote Agents work`, Version, Feedback, **Copy debug info**, Open-source licenses.
* **Antigravity Web (`antigravity.google.com`):** Mirrors App settings (`General`, `Appearance`, `Permissions`, `Usage`, `Account`) while adding cloud **Projects**, **Environments** (`Network secrets`, `Environment variables`), and **Devices** screens, and omitting local OS controls (`Prevent sleep`, `Keep in menu bar`, `Automatic check for updates`, `Built-in Browser`, `WSL`, personal `API Keys`, custom theme plugins, and host-side `Remote Control` toggles).
* **Antigravity Standalone IDE (`v2.10.0`):**
  * **Terminal Command Auto Execution:** `Request Review` (respects command allowlist) \| `Always Proceed` (respects command denylist).
  * **Agent Non-Workspace File Access:** Off by default (confines access to workspace + `~/.gemini/antigravity-ide/`).
  * **Terminal Sandboxing:** `Enable Terminal Sandbox` (macOS Seatbelt / Linux namespaces; off by default) + independent `Sandbox Allow Network` toggle.
  * **Strict Mode (Master Security Override):** Forces Terminal auto-execution = `Request Review` (**ignores terminal allowlist**), Browser JS = `Request Review`, Artifact review = `Request Review`, enforces `.gitignore` file hiding, disables non-workspace file access, gates external Markdown image rendering and `Read URL` auto-execution strictly to the Browser URL allowlist, and **forces Terminal Sandbox ON with `Sandbox Allow Network` = DENIED**.
  * **Update Control:** `Update: Mode` (`default` auto-update, `manual`, `none` version pin).

### 5.3 Antigravity CLI `settings.json` — All 41 Keys & Persistence Engine
* **File Path & Persistence Rules:** `~/.gemini/antigravity-cli/settings.json` (`$schema`: `https://antigravity.google/schemas/v1/settings.json`). Atomic write with **`0600`** permissions; **sparse persistence** (only non-default keys written; startup normalizer strips default-valued keys while preserving unknown future keys and `$schema`).
* **Startup `Settings Error` Recovery Screen:** Triggered on malformed JSON, invalid types, or unrecognized enum values before session start, presenting 3 atomic choices: (1) *Exit and fix manually*, (2) *Continue with defaults this session* (non-destructive), or (3) *Overwrite the file with defaults* (backs up broken file to `settings.json.corrupted.<timestamp>`).

| Key Name | Type | Default | Valid Values & Functional Behavior |
| :--- | :--- | :--- | :--- |
| **`agentMode`** | `string` | `"auto"` *(where supported, `v1.5.7+`)* else `""` | `""` (`default`: interactive file diff review + `toolPermission`), `"accept-edits"`, `"auto"` (sandboxed shell + LLM safe-command & safe-VCS outside-workspace auto-approval; personal & GCP PAYG only), `"plan"`. |
| **`agentViewOnStart`** | `boolean` | `false` | Launches bare `agy` invocations directly in full-screen `Agent View` (`v1.6.0+`) attached to `agy server`. |
| **`sharedServer`** | `string` | `"off"` | `"off"` \| `"attach"` \| `"auto-start"` — controls default connection to background `agy server` (`v1.6.0+`). |
| **`colorScheme`** | `string` | `"terminal"` | `"terminal"`, `"light"`, `"solarized light"`, `"colorblind-friendly light"`, `"dark"`, `"solarized dark"`, `"colorblind-friendly dark"`, `"tokyo night"`, `"adaptive"` (`v1.5.23+`), or custom theme filename in `~/.gemini/antigravity-cli/themes/`. |
| **`lightColorScheme`** | `string` | `"light"` | Light scheme used when `colorScheme` is `"adaptive"`. |
| **`darkColorScheme`** | `string` | `"dark"` | Dark scheme used when `colorScheme` is `"adaptive"`. |
| **`altScreenMode`** | `string` | `"default"` | `"default"` (inline chat + alt-screen overlays), `"always"` (full TUI in alt-screen), `"never"` (`settings.json`-only: keeps overlays inline too, except `Agent View`). |
| **`toolPermission`** | `string` | `"request-review"` | `"request-review"` \| `"proceed-in-sandbox"` \| `"always-proceed"` \| `"strict"` (`strict` prompts even on file reads & overrides `auto`). |
| **`artifactReviewPolicy`** | `string` | `"asks-for-review"` | `"asks-for-review"` \| `"agent-decides"` *(currently aliases `asks-for-review`)* \| `"always-proceed"`. |
| **`notifications`** | `boolean` | `false` | Emits terminal bell + OS desktop alert when approval is needed or turn ends. |
| **`showTips`** | `boolean` | `true` | Shows contextual CLI tips during model generation. |
| **`showFeedbackSurvey`** | `boolean` | `true` | Enables periodic post-task quality micro-surveys. |
| **`editor`** | `string` | `"auto"` | External editor for `Ctrl+G` / `/open` (`"auto"` checks `$EDITOR` -> `vim` on Unix / `edit` then `notepad` on Windows). |
| **`editorMode`** | `string` | `"default"` | `"default"` (standard editing) \| `"vim"` (modal `NORMAL`/`INSERT`/`VISUAL`/`V-LINE` across prompt, diff, and artifact editors; counts up to `9999`). |
| **`vimInsertFirst`** | `boolean` | `false` | When `editorMode == "vim"`, starts prompt in `INSERT` mode with bare `Enter` submitting. |
| **`allowNonWorkspaceAccess`** | `boolean` | `false` | Permits file R/W outside workspace directories (subject to `agentMode`, `toolPermission`, and `permissions` rules). |
| **`enableTerminalSandbox`** | `boolean` | `false` | Wraps local shell execution inside OS sandbox (auto-enabled in `auto` mode). |
| **`useG1Credits`** | `boolean` | `false` | Enables personal Google One AI credit spillover after plan quota exhaustion (hidden on business accounts). |
| **`verbosity`** | `string` | `"medium"` | `"high"` (all tools/commands/thoughts expanded) \| `"medium"` (grouped summaries, visible commands) \| `"low"` (responses + token summary only). |
| **`runningLightSpeed`** | `string` | `"medium"` | Progress indicator animation cadence: `"fast"` \| `"medium"` \| `"slow"` \| `"off"`. |
| **`copyOnSelect`** | `boolean` | `true` | Auto-copies mouse selections to clipboard in alt-screen mode. |
| **`usageIndicators`** | `string[]` | `[]` | Any subset of `["context", "quota", "reset"]` rendered on prompt divider and status line. |
| **`hideActiveItems`** | `boolean` | `false` | Hides active subagents and background tasks row beneath prompt (`Show Active Tasks` in `/config`). |
| **`pickerGrouping`** | `string` | `"none"` | `/resume` grouping: `"none"` (chronological) \| `"grouped"` (by workspace). |
| **`queuedMessages`** | `string` | `"queue"` | Mid-turn message handling: `"queue"` \| `"send-immediately"` (`Alt+M` inverts per message). |
| **`clearScrollbackOnResize`** | `boolean` | `true` | *(JSON-only)* Clears terminal scrollback buffer on inline redraw/resize. |
| **`disableSlashCommands`** | `boolean` | `false` | *(JSON-only)* Disables `/` expansion in headless `-p` runs. |
| **`historySize`** | `integer` | `2000` | *(JSON-only)* Persistent prompt history cap trimmed on exit (`-1` = unlimited, `0` = purge). |
| **`model`** | `string` | `""` | *(JSON-only)* Persisted `/model` display label (warns and falls back if unavailable). |
| **`modelProvider`** | `string` | `""` | *(JSON-only)* `"gemini"` routes directly to Gemini API using `GEMINI_API_KEY`. |
| **`showThinking`** | `boolean` | `false` | *(JSON-only / `/thinking`)* Streams and keeps model thinking blocks expanded. |
| **`trustedWorkspaces`** | `string[]` | `[]` | *(JSON-only)* Canonical paths trusted via Workspace Trust prompts. |
| **`useTerminalCursor`** | `boolean` | `false` | *(JSON-only)* Uses host terminal cursor shape instead of rendered TUI block cursor. |
| **`permissions`** | `object` | `{}` | `{ "allow": ["action(target)"], "ask": [...], "deny": [...] }` (Global scope). |
| **`statusLine`** | `object` | — | `{ "command": "...", "type": "command", "enabled": true, "padding": 0, "stack_with_default": false }`. Receives session JSON via `stdin`; **300ms** render throttle, **5s** execution timeout, auto-disables after **30 consecutive failures**. |
| **`title`** | `object` | — | `{ "command": "...", "type": "command", "enabled": true }` for dynamic terminal window title generation. |
| **`sandboxProxy`** | `object` | — | `{ "http": { "address": "host:port", "certFile": "/path/ca.pem", "username"?: "...", "password"?: "..." } }` (ignored if `address`+`certFile` or `username`+`password` pair is incomplete). |
| **`customModelsConfig`** | `object` | — | `{ "customModels": [{ "modelName": "gemini-api://<base>/models/<id>", "label": "..." }] }` (active only when `modelProvider == "gemini"` + `GEMINI_API_KEY`). |
| **`gcp`** | `object` | — | `{ "project": "<id>", "location": "global"\|"us"\|"eu" }` persisted from GCP sign-in flow. |
| **`orchestrator`** | `object` | — | `{ "planner": "<model>", "executor": "<model>" }` (`""` uses role default). |
| **`voice`** *(legacy `live`)* | `object` | — | `{ "voiceMode": "auto"\|"live"\|"dictation", "voice": "Fola", "fullDuplex": false, "volume": 80, "playbackSpeed": 1 }` (auto-migrates legacy `live` key on next save). |

*(Note: `Enable Telemetry` in `/config` is persisted server-side on the user's Google Account, never written to `settings.json`.)*

### 5.4 Enterprise Administrator Policies (Google Cloud Console, MDM & Gemini Admin Console)
* **Google Cloud Console (`Gemini Enterprise > Settings > AI developer tools`):**
  * `Outside of file access policy`: `Deny` *(default)* \| `Always ask` \| `Allow`.
  * `Terminal auto-execution mode`: `Require review` \| `Proceed in sandbox` \| `Always proceed`.
  * `Sandbox mode`: Organization-wide terminal sandbox enforcement.
  * `Browser access` (off by default), `Allowed URLs` allowlist, `Browser JavaScript auto-execution mode` (`Disabled` \| `Request review` \| `Allowed`).
  * `MCP servers` master toggle + `Allowed server configuration` JSON (`local_servers`, `remote_servers`).
  * `Enable agent plugins` & `Enable the plugin marketplace` (also manageable on managed endpoints via MDM `admin_settings.json`).
  * Multi-agent feature gates: `/boost command` toggle and `/teamwork command` toggle (which simultaneously governs `/swarm`).
  * Observability & Compliance: `Prompts and responses logging` and `Metadata logging` to Cloud Audit Logs (supports CMEK on Cloud Logging buckets).
* **Gemini Admin Console (`gemini.admin.google.com > Developer tools > Antigravity`, propagates within `<= 5 minutes`):**
  * `Permission preset` ceiling (`Request Review`, `Auto` [default], `Turbo`), `Browser access` + `Browser JavaScript` + `Allowed URLs`, `MCP servers` + `Allowed server configuration`, `Remote Control` *(off by default)*, `Hosted remote agents` *(off by default)* + `Remote agent permission preset`, `Allowed models` (`All Gemini models` \| `All models, including third-party models` \| `Only selected models` + thinking levels), and `Pay-as-you-go` prepaid credits + monthly auto-reload spending limit.

---

## 6. Complete Keyboard Shortcuts & Keybindings Specification

### 6.1 Antigravity App Desktop & PWA Keyboard Shortcuts

| Category | Action | macOS | Windows & Linux | Browser Tab Alternate *(non-PWA Web)* |
| :--- | :--- | :--- | :--- | :--- |
| **Search & Nav** | Search conversations | `Cmd + K` | `Ctrl + K` | Same |
| **Search & Nav** | Search files | `Cmd + P` | `Ctrl + P` | Same |
| **Search & Nav** | Search commands (Command Palette) | `Cmd + Shift + P` | `Ctrl + Shift + P` | Same |
| **Search & Nav** | Search projects | `Cmd + Shift + K` | `Ctrl + Shift + K` | Same |
| **Search & Nav** | Search across workspace code | `Cmd + Shift + F` | `Ctrl + Shift + F` | Same |
| **Search & Nav** | Find in conversation / file / Settings | `Cmd + F` | `Ctrl + F` | Browser Find |
| **Search & Nav** | Navigate Back / Forward | `Cmd + [` / `Cmd + ]` | `Ctrl + [` / `Ctrl + ]` | Browser Back/Forward |
| **Search & Nav** | Open Settings / Search Settings | `Cmd + ,` / `Cmd + Option + ,` | `Ctrl + ,` / `Ctrl + Alt + ,` | `Cmd/Ctrl + ,` |
| **Search & Nav** | Open Shortcuts Editor | `Cmd + Option + /` | `Ctrl + Shift + /` | — |
| **Conversations** | New conversation | `Cmd + N` | `Ctrl + N` | `Cmd/Ctrl + Shift + O` or `L` |
| **Conversations** | Previous / Next sidebar conversation | `Option + Up` / `Option + Down` | `Alt + Up` / `Alt + Down` | Same |
| **Conversations** | Jump to previous / next turn | `Cmd + Option + [` or `[` / `]` | `Ctrl + Alt + [` or `[` / `]` | Same |
| **Conversations** | Split conversation right / down | `Cmd + D` / `Cmd + Shift + D` | `Ctrl + D` / `Ctrl + Shift + D` | — |
| **Conversations** | Pin or unpin conversation | `Cmd + Option + P` | `Alt + Shift + P` | Same |
| **Conversations** | Archive conversation | `Cmd + Option + A` | `Ctrl + Alt + A` | Same |
| **Composer & Agent** | Focus message box (or quote selection) | `Cmd + L` / `Cmd + I` | `Ctrl + L` / `Ctrl + I` | `Cmd/Ctrl + I` |
| **Composer & Agent** | Send message / New line | `Enter` / `Shift + Enter` | `Enter` / `Shift + Enter` | Same |
| **Composer & Agent** | Cancel active agent response | `Ctrl + C` | `Ctrl + D` | Same |
| **Composer & Agent** | Accept / Reject waiting agent step | `Option + Enter` / `Option + Shift + Backspace` | `Alt + Enter` / `Alt + Shift + Backspace` | Same |
| **Composer & Agent** | Open Model / Project / Environment picker | `Cmd + /` · `Cmd + ;` · `Cmd + .` | `Ctrl + /` · `Ctrl + ;` · `Ctrl + .` | Same |
| **Composer & Agent** | Start/stop voice input · Mute mic · Mute speaker | `Ctrl + M` · `Option + M` · `Option + Shift + M` | `Ctrl + M` · `Alt + M` · `Alt + Shift + M` | Same |
| **Selected Text** | Comment on selected text | `c` or `Cmd + Option + M` | `c` or `Ctrl + Alt + M` | Same |
| **Selected Text** | Ask `/btw` side question on selection | `Cmd + E` | `Ctrl + E` | Same |
| **Panels & Layout** | Toggle left sidebar / right side panel | `Cmd + B` / `Cmd + Shift + B` | `Ctrl + B` / `Ctrl + Shift + B` | Side panel: `Cmd+Option+B` / `Ctrl+Alt+B` |
| **Panels & Layout** | Maximize or restore side panel | `Cmd + Shift + M` | `Ctrl + Shift + M` | Browser-managed |
| **Panels & Layout** | New / Reopen / Close side panel tab | `Cmd + T` / `Cmd + Shift + T` / `Cmd + W` | `Ctrl + T` / `Ctrl + Shift + T` / `Ctrl + W` | Browser-managed |
| **Panels & Layout** | Next / Previous side panel tab | `Ctrl + Tab` / `Ctrl + Shift + Tab` | `Ctrl + Tab` / `Ctrl + Shift + Tab` | `Cmd/Ctrl + Shift + .` / `,` |
| **Panels & Layout** | Toggle integrated Terminal / Overview | `Cmd + J` or `` Ctrl + ` `` / `Cmd + Option + O` | `Ctrl + J` or `` Ctrl + ` `` / `Ctrl + Alt + O` | Same |
| **Panels & Layout** | Zoom in / Zoom out / Reset zoom | `Cmd + =` / `Cmd + -` / `Cmd + 0` | `Ctrl + =` / `Ctrl + -` / `Ctrl + 0` | Browser zoom |

### 6.2 Antigravity CLI (`agy`) TUI Keybindings & `~/.gemini/antigravity-cli/keybindings.json`
* **Customization Schema:** JSON map `{ "<tui.command>": ["<key-combo>", ...] }`. Mapping an action to `[]` disables it. Malformed entries fall back per-action to defaults.
* **Protected Non-Disablable Actions:** `cli.exit` (`Ctrl+D` on empty prompt), `cli.escape` (`Esc`, `Esc Esc`, `Ctrl+C`), and `cli.enter` (`Enter`).

| Scope | Key Sequence | TUI Command ID | Functional Behavior |
| :--- | :--- | :--- | :--- |
| **Global** | `Esc` / `Esc` twice | `cli.escape` | Closes overlay, interrupts active stream, or clears text; `Esc` twice on empty idle prompt opens **Transcript Mode** (alt-screen) or chat-only rewind picker (inline, `v1.5.19+`). |
| **Global** | `Ctrl + C` | `cli.escape` | Interrupts active turn; pressed twice while idle exits CLI. |
| **Global** | `Ctrl + D` | `cli.exit` | Exits CLI when prompt is empty (performs forward-delete when non-empty). |
| **Global** | `Ctrl + L` / `Ctrl + Z` | `cli.clear_screen` / POSIX | Clears/redraws terminal buffer / suspends CLI process to background shell (`fg` resumes on Unix). |
| **Global** | `Alt + [` / `Alt + ]` | `agent_view.focus_left` / `focus_right` | Steps left into **Agent View** list layout or right toward single-conversation layout (`v1.6.0+`). |
| **Agent View List** | `n`, `p`, `u`, `s`, `F2`, `F3`, `z`, `F4` | Agent View list actions | New session (`n`), pin (`p`), unread filter (`u`), search (`s`), rename (`F2`), archive/group (`F3`/`z`), delete (`F4`). |
| **Prompt & Mid-Turn** | `Enter` / `Shift+Enter` (`Ctrl+J`, `Alt+Enter`) | `cli.enter` / `prompt.insert_newline` | Submits prompt / inserts newline without submitting. |
| **Prompt & Mid-Turn** | `Shift + Tab` | `cli.cycle_mode` | Cycles `default` -> `accept-edits` -> `auto` *(where supported)* -> `plan`. |
| **Prompt & Mid-Turn** | `Alt + M` | — | Sends message using the inverse of `queuedMessages` (`queue` <-> `send-immediately`). |
| **Prompt & Mid-Turn** | `Ctrl + B` twice | — | Backgrounds a currently running foreground shell command into `/tasks`. |
| **Prompt & Mid-Turn** | `Alt + J` / `Ctrl + K` | `subagent.jump_to_waiting` / `subagent.approve_fast` | Jumps focus to next subagent awaiting review / fast-approves pending subagent action from status alert. |
| **Prompt & Mid-Turn** | `Alt + S` / `Alt + X` | `swarm.board` / `swarm.dismiss` | Opens live full-screen Swarm Board / dismisses completed swarm status bar. |
| **Prompt Editing** | `Ctrl + V` (`Alt+V`, macOS `Cmd+V`) | `edit.paste` | Pastes clipboard image/video media or text blocks. |
| **Prompt Editing** | `Ctrl + G` | `edit.open_editor` | Edits current draft prompt in external `$EDITOR` (`editor` setting). |
| **Prompt Editing** | `Ctrl + O` / `Ctrl + R` | `view.toggle_trajectory` / `view.review_artifact` | Expands/collapses tool reasoning trajectories / opens Artifact Review panel. |
| **Prompt Editing** | `Ctrl + A` / `Ctrl + E` / `Ctrl + Y` | Readline motion/yank | Start of line / End of line / Yank from kill ring. |
| **Prompt Editing** | `Ctrl + _` (`Ctrl+Shift+-`) / `Ctrl + Shift + Z` | `edit.undo` / `edit.redo` | Undo / Redo prompt edit (including voice dictation undo). |
| **Voice** | `F5` · `F6` · `Shift + F6` · `F7` | `voice.start_dictation` · `live.toggle` · `live.mute` · `live.stop` | Toggle dictation · Start/mute Live Voice call · Mute-only toggle · End Live Voice call. |
| **Navigation & Confirm** | `Up/Down`, `Left/Right`, `PgUp/PgDn`, `Shift+Up/Down`, `Ctrl+Home/End`, `Tab` | `navigation.*` | List navigation, tab/page switching, full/half-page viewport scrolling, top/bottom jump, autofill accept. |
| **Confirmations** | `y` / `n` / `Shift + A` | `confirm.yes` / `confirm.no` / Approve All | Approves / rejects pending tool or artifact; `Shift+A` approves all pending artifacts in Review panel. |

---

## 7. Core Agent Tools, Subagents, Multi-Agent Engines & Automations

### 7.1 Built-in Agent Runtime Tools
* **File & Artifact I/O:**
  * `read_file`: Reads text, images, PDFs, audio, and video; enforces a strict **800-line** or **46,080-byte (45 KiB)** per-call read ceiling with `StartLine`, `EndLine`, and `ByteOffset` pagination.
  * `write_file`: Creates/overwrites/appends files; auto-creates parent folders; requires `ArtifactMetadata` (`Summary`, `UserFacing`, `RequestFeedback`) exclusively when writing inside `<appDataDir>/brain/<conversation-id>/`.
  * `edit_file`: Exact-match string replacement supporting single `Target`/`Replacement` or atomic non-overlapping `Edits` batches (all-or-nothing transaction).
* **Shell & Background Task Control:**
  * `run_command`: Executes commands in fresh shell sessions (`WaitMsBeforeAsync` `500–10000ms`); commands exceeding wait window transition automatically into reactive background tasks with optional `NotificationTimeoutSeconds` or indefinite `IsDaemon: true`.
  * `manage_task`: `list`, `status` (recent output), `send_input`, and `kill` on background commands and active `schedule` timers.
  * `schedule`: Reactive `DurationSeconds` one-shot timer (with `TimerCondition`: `'never'`, `'any'`, or specific sender ID early-cancel wakeup) or `CronExpression` (`MaxIterations`, `IsDaemon`, `ExactTiming` vs jittered default).
* **User Interaction, Status & Discovery:**
  * `ask_question`: Structured single/multi-select UI cards (auto-appends numbering and write-in *Other*; recommended choice prefixed `(Recommended)`).
  * `update_focus` & `update_steps`: Live collapsed-tool status phrase and 3–12 step live progress checklist (`pending`, `in_progress`, `done`, `skipped`, `failed`).
  * `search_web`: Domain-prioritized web retrieval with citations.
  * `search_marketplace` & `list_plugin_accounts`: Queries catalog (`plugin`, `skill`, `all`) returning install status for `<plugin-card>` rendering; inspects connected plugin auth providers and multi-account `AGY_ACCOUNT` names.

### 7.2 Subagent Sandbox Contracts & Custom Agent Frontmatter
* **Built-in Subagents (`invoke_subagent`, `send_message`, `manage_subagents`):**
  1. `self`: Full parent toolset, system prompt, and inherited model in an isolated context window.
  2. `research`: Read-only codebase/file exploration sandbox with **no network/write/shell access**.
  3. `browser`: Defaults to `Model: "flash"`; operates built-in webview/Chrome with **no shell** and strict file isolation limited to `<ArtifactDir>/browser_sandbox/uploads/<filename>` (write-only for `setInputFiles`, auto-wiped on cross-origin navigation & turn exit) and `<ArtifactDir>/browser_sandbox/references/<filename>` (for `read_file`). Emits trusted host-level `BROWSER_HOST_FACTS` (`visited_origins`, `blocked_origins`, `latest_screenshot`) so parent agents verify untrusted subagent claims and pause for user takeover on `PAYMENT_REQUIRED` or auth blocks.
  4. `image-generator`: Nano Banana–powered (`gemini-3.1-flash-lite-image`) image creation/editing returning saved artifact file paths.
* **Custom Subagent Markdown Schema (`.agents/agents/<name>.md` or `~/.gemini/config/agents/<name>.md`):**
  * YAML frontmatter keys: `name`, `description`, `tools` (allowlist), `excludeDefaultComponents`, `mainAgent` (boolean: selectable via `--agent` / `/agents`), `subagent` (boolean: invokable by parent agents), `model`, `commandExecutionPolicy`, `skills`, `inheritMcp`, `inheritCustomizations`.

### 7.3 Multi-Agent Orchestration Engines
* **Orchestrator (`gemini-pro-orchestrator`):** Planner drafts execution steps and delegates routine steps to Executor; automatically escalates control back to Planner upon encountering ambiguous/high-complexity steps or **2 consecutive Executor failures**.
* **Native Swarm (`/swarm` + `swarm` tool):**
  * Coordinator titles swarm (`action: "title"`), inspects models (`models`), and spawns single or sharded (`n` or `tasks[]`) workers (`add`) with public `@mention` briefs on the shared board (`fork` option branches history from `"coordinator"` or another member).
  * Workspace isolation modes: `inherit` (shared workspace for readers/verifiers), `share` (independent working copy sharing git object store for parallel authors), `branch` (full isolated clone).
  * Member states: `waiting` (asleep, zero token cost until `@mentioned`), `working`, `stopped` (revived when `@mentioned`), `killed` (permanent; deletes `share`/`branch` workspace). Includes `@monitor` stall-detection timer (`swarm_monitor` skill) and `swarm_pane` overview timeline.
* **Boost (`/boost`):** 3-phase adversarial deep-reasoning loop (`DeepCoder` / `DeepInvestigator`) for race conditions, subtle bugs, and algorithmic proofs.
* **Teamwork (`/teamwork`):** 2-phase scoping interview followed by 5-path autonomous execution in `~/teamwork_projects/{PROJECT_NAME}` enforcing exclusive per-worker file ownership and quality gates (`Sentinel`, `Project Orchestrator`, `Explorers`, `Workers`, `Critic`, `Challenger`, `Auditor`, `Success Auditor`) across `development`, `demo`, and `benchmark` integrity modes.
* **Dynamic Python Workflows (`/run-workflow` + `run_workflow` tool):** Executes Python (`>= 3.8`) orchestration scripts exposing `phase`, `log`, `agent(type_name, workspace, model, schema)`, `parallel`, `pipeline`, `trajectory`, `args` (validated against `workflow.json`), `CONVERSATION_ID`, `STEP_INDEX`, and `WORKSPACES` with automatic checkpoint resumption.

### 7.4 Generative UI & Scheduled Automations Specifications
* **Generative UI (`/generative_ui`):** Renders inside a strict CSP sandboxed `<iframe>` using **Tailwind CSS utility classes only**; inline chat widgets capped at **`<= 500px`** height, while complex interactive apps render full-height in the side panel with 1-click HTML export.
* **Scheduled Automations (`<configDir>/sidecars/<sidecar-id>/sidecar.json`):**
  * Required schema (`snake_case` only): `"builtin": "schedule"`, `"restart_policy": "always"`, `"display_name"`, `"description"`, `"args": ["CRON_TZ=<IANA_Zone> <5-field-cron>", "agentapi", "new-conversation", "--", "<self-contained-prompt>"]` (optional `"--reuse-conversation"` at `args[1]` substitutes `agentapi send-message --as-user` to continue latest unarchived thread; optional `"--model=<tier>"` before `"--"`), and `"agent_permissions": { "workspace_uris": [...], "access_grants": [...] }` (no wildcards like `command(*)`).
  * Agents MUST NEVER auto-enable automations in `user_config.json`; user enables via `[Open Automations Dashboard](sidecar://dashboard)`.
  * **4-Step Delivery Verification Protocol:** Because `agentapi` exits `0` upon enqueueing, missed deliveries are diagnosed in strict order: (1) Expected deliverable freshness -> (2) Dashboard **Runs** & transcript (`<appDataDir>/sidecar_data/<id>/events/`) for auto-denied permissions -> (3) Scheduler logs (`<appDataDir>/sidecar_data/<id>/logs/sidecar.log` & `<timestamp>_manual.log`) -> (4) Custom wrapper smoke test.

---

## 8. Security, Permission Grammar, OS Sandbox & Customization Schemas

### 8.1 Unified Permission Rule Grammar & Precedence
* **Evaluation Order:** Across merged **Enterprise Ceiling + Global + Project + Shared** rule sets, **`Deny > Ask > Allow`** always wins. Unparseable rules are ignored safely.
* **Canonical `action(target)` Syntax (no space before `(`):**
  * `read_file(<path-or-glob>)` · `write_file(<path-or-glob>)`
  * `read_url(<domain-or-url>)` · `execute_url(<domain-or-url>)` · `download_url(<domain-or-url>)`
  * `command(<binary-and-subcommand-prefix>)`
  * `mcp(<server-name>/<tool-name>)`
  * `unsandboxed(<prefix> | regex:<pattern>)` *(legacy Business/Enterprise configs)*
* **Shell Command Hardening:** `command(...)` matchers reject or escalate commands containing subshell expansions (`$(...)`, backticks), environment-hijacking prefixes (`LD_PRELOAD`, `DYLD_*`, `PATH=`, etc.), compound chaining tricks across POSIX shells and Windows `PowerShell`/`pwsh`/`cmd`, distinct `localhost:<port>` origins, and sensitive Google auth subdomains, while honoring pinned plugin **`trusted CLIs`** declared in `auth.json` (`additionalAllowedUnauthenticatedHTTPHosts`).

### 8.2 OS-Level Terminal Sandbox Matrix

| Host OS | Kernel / OS Primitive | Minimum OS Requirement | Enforced Filesystem & Network Boundaries |
| :--- | :--- | :--- | :--- |
| **macOS** | Apple Seatbelt (`sandbox-exec` SBPL profiles) | macOS 13 (Ventura)+ | Write access restricted to active workspace + temp dirs; blocks `~/.ssh`, `.env`, `.git-credentials`, keyring/user config paths; routes/filters outbound HTTP via built-in proxy or `sandboxProxy`. |
| **Linux** | `bubblewrap` (unprivileged user, mount & network namespaces) | 64-bit Linux (`glibc >= 2.28` with unprivileged userns enabled) | Read-only bind mounts outside workspace; masks `~/.ssh`, `.env`, `.git-credentials`, and user config roots; isolated network namespace gated by proxy rules. |
| **Windows** | Windows `AppContainer` capability SIDs | **Windows 11 24H2 (Aug 2026+ cumulative update)** *(gracefully disabled/hidden on Win 10 & older Win 11)* | Process-level ACL isolation confining writes to workspace ACLs and blocking user credential profiles and unauthorized network sockets. |

### 8.3 Workspace Trust (Restricted Mode) Specification
When opening an untrusted directory (tracked as `Trusted`, `Inherited`, or `Not trusted` with canonical symlink resolution):
* **Blocked in Restricted Mode:** Workspace `.agents/mcp_config.json`, `.agents/hooks.json`, workspace custom agents (`.agents/agents/`), `workflow.json` / Python workflows, repository plugin executables/sidecars, and repository `.gemini/config.json` environment variables.
* **Permitted in Restricted Mode:** Passive text Rules (`AGENTS.md`, `GEMINI.md`, `.agents/rules/*.md`), declarative `SKILL.md` instructions, and static Markdown workflows.

### 8.4 Customization Discovery, Budgets & Schemas
* **5-Tier Loading Precedence (Highest -> Lowest):**
  1. **Workspace Project** (hierarchical walk from CWD up to `.git`/`.jj` root across `.agents/`, `.agent/`, `_agents/`, `_agent/`, 1-level scan depth)
  2. **Workspace Declared Manifests** (`skills.json`, `rules.json`, `agents.json`, `plugins.json`, `workflows.json` with `entries` & `inherit`)
  3. **Global User Discovery** (`~/.gemini/config/`, plus surface skill dirs `~/.agents/skills/`, `~/.gemini/antigravity-cli/skills/`, `~/.gemini/skills/`, `~/.gemini/antigravity/skills/`)
  4. **Built-in Mounted Customizations** (`~/.gemini/antigravity/builtin/`)
  5. **Global Declared JSON Manifests**
* **Context Budgets & Deduplication:** Canonical path deduplication guarantees each file injects at most once per turn; **24 KB** per-file preloaded size cap; **20,000-token** aggregate customization budget.
* **Rules (`AGENTS.md`, `GEMINI.md`, `.agents/rules/*.md`):** Frontmatter `trigger`: `always_on`, `model_decision` (uses `description`), `glob` (comma-separated `globs`), or `manual` (`@<rule>`). Supports `@[label](path)` inline expansion and `@filename` path rewriting.
* **Skills (`skills/<name>/SKILL.md`, `agentskills.io` spec):** Frontmatter `name`, `description`, `disable-slash-command`, `disable-model-invocation`, `license`, `compatibility`, `metadata`; optional `scripts/`, `references/`, `assets/`.
* **Plugins (`plugin.json` / `.antigravity-plugin/plugin.json` & Agent Plugins Spec `1.0.0`/`1.1.0`):** Schema `https://antigravity.google/schemas/v1/plugin.json`; bundles `skills/`, `rules/`, `agents/`, `mcp_config.json` (or portable `mcp.json` + `com.google.antigravity/mcp_config.json` overlay), `hooks.json`, `themes/`, `sidecars/`, `scripts/`, `assets/`, `auth.json`; substitutes `${PLUGIN_ROOT}` and persistent `${PLUGIN_DATA}`.
* **Lifecycle Hooks (`hooks.json`):** Events `SessionStart`, `PreInvocation`, `PostInvocation` (portable alias `UserPromptSubmit`), `PreToolUse`, `PostToolUse` (receives tool `result` and supports `overwriteResult`), and `Stop`. Regex tool matchers; **30s** default timeout; **fail-open** for user/workspace hooks vs. **fail-closed** for enterprise hooks.
* **MCP (`mcp_config.json`) & SEP-1865 MCP Apps (`v2.34.0+`):**
  * Transports: `stdio` (`command`, `args`, `env`, `cwd`) and Streamable `http` (`serverUrl`/`url`, `headers`, `oauth`, `authProviderType`, `variables`, `tools`/`enabledTools`/`disabledTools`, `timeoutSeconds`, `disabled`). Supports OAuth 2.0 PKCE (`S256`), RFC 7591 DCR, and CIMD (`client-metadata.json`) with callbacks `https://antigravity.google/oauth-callback` (local) and `https://antigravity.google.com/oauth/callback` (Remote Agents).
  * **MCP Apps (`ui://` & `antigravity-file://`):** Metadata namespaces `io.modelcontextprotocol/ui` & `com.google.antigravity/ui` (`aux_pane`, `global`, `file`); strict default-deny CSP iframe; **800px** max inline height; **10 MiB** HTML bundle cap; **1 MiB** persisted tool result cap; max **4 concurrent `tools/call`** requests; **5 LRU** cached background frames.
* **Migration Importers (`/migrate-agent-settings`, `agy plugin import`, `/migrate-workflows`, Firebase Studio, Jules):** Non-destructively maps Claude Code (`~/.claude.json`, `.mcp.json`, `CLAUDE.md`, `~/.claude/plugins/`), Codex (`config.toml` bearer/header vars -> `variables`, `AGENTS.md`), Cursor (`mcp.json`, `.cursor/rules/*.mdc` `alwaysApply`/`globs`/`description`), Gemini CLI (`BeforeTool`/`AfterTool` -> `PreToolUse`/`PostToolUse`), legacy `.agents/workflows/*.md` (`.bak` archive), Firebase Studio (`npx firebase-tools@latest studio:export`), and Jules exports into standard Antigravity plugins/workspaces.

---

## 9. Discrete Lifecycle Mechanics: Auto-Update, Filesystem Map & Networking

### 9.1 Auto-Update Architecture & Failure Modes

| Component | Update Check Endpoint (TCP 443) | Binary Payload Storage | Cadence, Locking & Override Controls |
| :--- | :--- | :--- | :--- |
| **Antigravity App & Standalone IDE** | `antigravity-hub-auto-updater-974169037036.us-central1.run.app` | `storage.googleapis.com/antigravity-public/` | Enabled by default. Toggle via App **Settings > General > Automatic check for updates** or IDE `Update: Mode` (`default`, `manual`, `none`). If firewall-blocked, App silently skips updates without modal error spam. |
| **Antigravity CLI (`agy`)** | `antigravity-cli-auto-updater-974169037036.us-central1.run.app` | `storage.googleapis.com/antigravity-public/` | Background check throttled to a **15-minute TTL** via `last_check.timestamp` and serialized across concurrent CLI instances via `update.lock`. Manual trigger: `agy update` (fails with explicit connection error if blocked). Disable via `AGY_CLI_DISABLE_AUTO_UPDATE=true`. |

### 9.2 Complete Local Filesystem & Log Path Map

| Path | OS / Scope | Contents & Functional Role |
| :--- | :--- | :--- |
| `~/.gemini/config/` | All OS (Shared User Config) | `config.json` (`enableAdc`), `mcp_config.json`, `hooks.json`, `skills/`, `rules/`, `agents/`, `plugins/<name>/`, `sidecars/<id>/sidecar.json`. |
| `~/.gemini/antigravity/` | All OS (App & SDK Data) | `brain/<conversation-id>/` (artifacts, `scratch/`, `browser_sandbox/uploads/` & `references/`, `.system_generated/logs/transcript*.jsonl`), `sidecar_data/<id>/` (`events/`, `logs/sidecar.log`), `builtin/skills/`, `skills/`. |
| `~/.gemini/antigravity-cli/` | All OS (CLI Data) | `settings.json` (`0600`), `keybindings.json`, `themes/`, `skills/`, `cache/CHANGELOG.md`, `daemon/` (`agy server` state), `cli.log`, `log/acp-*.log`, `last_check.timestamp`, `update.lock`. |
| `~/.gemini/antigravity-ide/` | All OS (Standalone IDE) | Standalone IDE artifacts, knowledge items, and IDE-scoped agent state. |
| `~/.antigravity-hub-server/` | Remote Linux SSH Hosts | Auto-provisioned remote language/hub server binaries and state for **Connect over SSH**. |
| `~/Library/Logs/Antigravity/` *(macOS)* · `%APPDATA%\Antigravity\logs\` *(Windows)* · `~/.config/Antigravity/logs/` *(Linux)* | OS Native App Logs | `main.log`, `language_server.log`, crash & diagnostic bundles. |
| `~/.local/bin/agy` *(Unix)* · `%LOCALAPPDATA%\agy\bin\agy.exe` *(Windows)* | CLI Binary Install Paths | Default targets written by `install.sh` / `install.ps1` / `install.cmd`. |
| Apple Keychain · Windows Credential Manager · Linux D-Bus Secret Service | OS Secure Keyrings | Encrypted OAuth refresh/access tokens and plugin credentials. |

### 9.3 Corporate Firewall, mTLS, Personal-Account Blocklist & PSC Routing
* **Required Outbound TCP/443 Allowlist:**
  * **Identity & SSO:** `accounts.google.com`, `oauth2.googleapis.com`, `antigravity.google`, plus BYOID/WIF `auth.cloud.google` & `sts.googleapis.com`.
  * **Orchestration (HTTPS & mTLS):** `businessaicode.googleapis.com` *(mandatory even for `us`/`eu` license & catalog bootstrap)*, `businessaicode.us.rep.googleapis.com`, `businessaicode.eu.rep.googleapis.com`, `businessaicode.mtls.googleapis.com`.
  * **Gemini Platform / Vertex AI (HTTPS & mTLS):** `aiplatform.googleapis.com`, `*-aiplatform.googleapis.com`, `aiplatform.us.rep.googleapis.com`, `aiplatform.eu.rep.googleapis.com`, `aiplatform.mtls.googleapis.com`.
  * **Discovery Engine (HTTPS & mTLS):** `discoveryengine.googleapis.com`, `us-discoveryengine.googleapis.com`, `eu-discoveryengine.googleapis.com`, `discoveryengine.mtls.googleapis.com`, `us-discoveryengine.mtls.googleapis.com`, `eu-discoveryengine.mtls.googleapis.com`.
  * **Client & Project Discovery:** `cloudcode-pa.googleapis.com` *(mandatory global bootstrap)*, `cloudresourcemanager.googleapis.com`, `www.googleapis.com`.
  * **Auto-Updaters:** `antigravity-hub-auto-updater-974169037036.us-central1.run.app`, `antigravity-cli-auto-updater-974169037036.us-central1.run.app`, `storage.googleapis.com/antigravity-public/`.
* **Personal Consumer Account Blocklist (GCP Enterprise / GCP PAYG networks ONLY):** Block DNS or TLS SNI for `daily-cloudcode-pa.googleapis.com` and `aicode.googleapis.com`. *(Warning: Never block these if using Gemini Team or Workspace PAYG, which share the Antigravity ToS endpoints.)*
* **Regional Private Service Connect (PSC):** Because `private.googleapis.com` serves single-level `*.googleapis.com` certificates that do not match `*.<location>.rep.googleapis.com`, `us`/`eu` VPC-SC/PSC networks must provision **regional PSC endpoints** + private Cloud DNS `A` records for `businessaicode.<location>.rep.googleapis.com` and `aiplatform.<location>.rep.googleapis.com` while keeping global `businessaicode.googleapis.com` and `cloudcode-pa.googleapis.com` on the global PSC endpoint.

---

## 10. Antigravity Python SDK (`google-antigravity` `v0.1.24`) Specification

* **3-Layer Runtime Stack:** `Agent` (Layer 1 async context manager) -> `Conversation` (Layer 2 multi-turn state & streaming `response`, `response.thoughts`, `response.tool_calls`) -> `Connection` (Layer 3 local WebSocket JSON-serialized protobuf transport to bundled Go `localharness` binary).
* **Configuration Classes:**
  * `LocalAgentConfig` (presets `.lightweight()`, `.eval()`): Cloud inference via `GeminiAPIEndpoint` or `VertexEndpoint`, `ModelTarget`, `ModelType` (`TEXT`, `IMAGE`), `GeminiModelOptions`, `ThinkingLevel` (`MINIMAL`, `LOW`, `MEDIUM`, `HIGH`, `EXTRA_HIGH` -> `"xhigh"`), `ServiceTier` (`STANDARD`, `PRIORITY`, `FLEX`), `RetryConfig` (8 API retries, 4 output retries; `.benchmark()`).
  * `LiteRTAgentConfig`: 100% offline on-device `Gemma 4 26B A4B` via `LiteRT-LM` supporting GPU/CPU/NPU (`ANTIGRAVITY_ALLOW_CPU=1`), TensorRT-RTX preview, Multi-Token Prediction (MTP) speculative decoding, KV prefix caching, and on-device vision.
  * `LocalOpenAIAgentConfig`: Targets local OpenAI-compatible servers (Ollama, LM Studio, vLLM).
* **Capabilities & All 15 `BuiltinTools`:**
  * **Default 11:** `VIEW_FILE`, `CREATE_FILE`, `EDIT_FILE`, `RUN_COMMAND` *(auto-pairs `manage_task`)*, `INVOKE_SUBAGENT`, `RUN_WORKFLOW`, `GENERATE_IMAGE`, `SEARCH_WEB`, `READ_URL_CONTENT`, `SCHEDULE`, `FINISH`.
  * **Opt-in (1):** `ASK_QUESTION`.
  * **Deprecated (3):** `LIST_DIR`, `SEARCH_DIR`, `FIND_FILE`.
  * **Preset Factories:** `CapabilitiesConfig.default()`, `.read_only()` *(default when `CapabilitiesConfig` omitted)*, `.nondestructive()`, `.minimal()`, `.file_tools()`, `.all_tools()`, `.none()`, `.deprecated()`.
* **Policy-as-Code (`google.antigravity.policy`), Hooks & Budgets:**
  * **Policies:** `allow`, `deny`, `ask_user`, `auto` (pre-tool LLM safety classifier), `confirm_run_command` *(default)*, `safe_defaults`, `workspace_only`, `deny_all`, `allow_all`, `enforce` (hook factory) with typed Pydantic/dict/`ToolCall` `when` predicates; **fail-closed** on Python exceptions.
  * **10 Lifecycle Hook Decorators:** `@on_session_start`, `@on_session_end`, `@pre_turn`, `@post_turn`, `@pre_tool_call_decide`, `@post_tool_call`, `@on_tool_error`, `@on_interaction`, `@on_compaction`, `@stop` receiving `HookContext` (`StateStore`); plus reactive `@trigger` (`every`, `on_file_change`, `TriggerRunner`) and OpenTelemetry `get_otel_hooks()` (`google-antigravity[otel]`).
  * **Persistence, Compaction & Budgets:** `save_dir`, `conversation_id` (`>= 32` chars `[a-zA-Z0-9-]+`), `SessionContinuationMode` (`RESUME`, `CREATE_OR_RESUME`, `CREATE_ONLY`), `CompactionConfig(token_threshold=...)`, and `BudgetConfig` (`max_model_calls`, `max_tool_calls`, `max_input_tokens`, `max_output_tokens`, `max_total_tokens` across `BudgetScope.LIFETIME` or `BudgetScope.FORWARD_LOOKING`) terminating cleanly with typed `StopReason` and `UsageMetadata`.
