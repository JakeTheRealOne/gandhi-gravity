# Gandhi Gravity — Product Requirements Document (PRD)

**Document Status:** v1.0 Open-Source Reference Baseline  
**License & Distribution:** Open Source (**Apache-2.0**) · Local-First · Accountless · Universal BYOK & Pure Token Pay-As-You-Go  
**Surfaces Covered:** Gandhi Gravity Desktop App · Gandhi Gravity CLI (`gg` / `gandhi`) · Gandhi Gravity Standalone IDE · Official IDE Extensions (VS Code, Visual Studio, Eclipse, JetBrains, Android Studio, Zed, Xcode via `gg acp`) · Self-Hosted / Local Remote Control Web Client · Gandhi Gravity Python SDK (`gandhi-gravity`) *(Native mobile apps explicitly out of scope)*  
**Companion Specifications:** [gandhi_gravity_fsd.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/gandhi_gravity_fsd.md) · [gandhi_gravity_stitch_ui_components.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/gandhi_gravity_stitch_ui_components.md)

---

## 1. Executive Summary & Product Vision

**Gandhi Gravity** is a **100% open-source (Apache-2.0), locally runnable, provider-agnostic agentic development and knowledge-work platform**. Built around autonomous, verifiable multi-agent workflows—planning, multi-file editing, OS-sandboxed terminal execution, built-in Chromium browser automation, parallel `/swarm` orchestration, `/review` and `/security-review` verification, and cron sidecar automations—Gandhi Gravity eliminates cloud vendor lock-in, mandatory SaaS accounts, opaque backend context truncation, and artificial subscription quotas.

Users run Gandhi Gravity entirely on their own hardware using **local on-device models** (`Ollama`, `LiteRT-LM`, `llama.cpp`, `LM Studio`, `vLLM`) at `\$0.00`/token, or connect **any cloud provider via Universal Bring-Your-Own-Key (BYOK)** (`OpenRouter`, `Anthropic`, `OpenAI`, `Google Gemini / Vertex AI`, `DeepSeek`, `Groq`, `Mistral`, `xAI`, `AWS Bedrock`, `Azure Foundry`, or custom endpoints) stored in an **encrypted local vault** under pure direct-token **Pay-As-You-Go (PAYG)** economics.

> [!IMPORTANT]
> **Core Architectural Pillars of Gandhi Gravity:**
> 1. **Open-Source & Zero Vendor Lock-In:** Every runtime binary, UI surface, protocol adapter, and relay daemon is open source under Apache-2.0 with zero mandatory sign-in or default telemetry.
> 2. **Dual-Domain UX (`Software Engineering` & `Knowledge Work`):** Available to all users with instant hot-swapping—serving both deep developer workflows (Git worktrees, diffs, Agent Blame, terminals, MCP servers) and streamlined knowledge work (research, documents, artifacts, `/generative_ui`, folder outputs).
> 3. **Sovereign Model, Context & Cost Control:** Full user authority over API keys, model parameters, thinking/effort modes, effective context window ceilings, manual/threshold/partial compaction, `Auto` smart routing, and pure PAYG cost visibility.

### 1.1 Ecosystem Architecture Overview

```mermaid
flowchart TD
    subgraph Surfaces["Open-Source User & Developer Surfaces (Mobile Out of Scope)"]
        App["Gandhi Gravity App (Desktop Electron/Webview Command Center)"]
        CLI["Gandhi Gravity CLI (gg / gandhi TUI, Headless -p & ACP Server)"]
        IDE["Gandhi Gravity Standalone IDE (Open-Source VS Code Fork)"]
        Ext["IDE Extensions (VS Code, VS, Eclipse + ACP: JetBrains, Android Studio, Zed, Xcode)"]
        Web["Remote Control Web Client (Localhost / Self-Hosted Browser UI)"]
        SDK["Python SDK (gandhi-gravity Apache-2.0)"]
    end

    subgraph ControlPlane["Local-First Execution & Multi-Device Control Plane"]
        LS["Unified Local Language/Hub Server & Shared SQLite/JSONL Store"]
        Daemon["Shared CLI Daemon (gg server)"]
        RC["Outbound E2EE Multi-Device Remote Control Bridge (LAN / Blind Relay / gg relay)"]
        SSH["Connect Over SSH Daemon (64-bit Linux Remote Workstations)"]
        WSL["WSL Native Runtime Bridge (Windows)"]
    end

    subgraph Subsystems["Core Agentic, Safety & Provenance Subsystems"]
        Tools["Built-in Tools (File, Shell, Web, Tasks, Questions)"]
        Ckpt["5-Mode Git Shadow-Tree Checkpoint & Partial Compaction Engine"]
        Blame["Agent Blame Causal Provenance Index (SQLite + Git Notes)"]
        Rev["Code & AppSec Audit Engine (/review --stack & /security-review)"]
        Art["Artifacts & Generative UI (Plans, Walkthroughs, Diffs, Widgets)"]
        Brw["Built-in Chromium Browser & Chrome DevTools MCP"]
        Multi["Multi-Agent Engine (Subagents, /boost, /swarm, /teamwork, /run-workflow)"]
        Auto["Local Cron Automations & UI Sidecars (CRON_TZ + agentapi)"]
        Cust["Customization Engine (Rules, Skills, Plugins, Hooks, MCP & MCP Apps, Themes)"]
        Sec["Security Boundary (Deny>Ask>Allow Engine, Seatbelt/Bubblewrap/AppContainer, Workspace Trust)"]
    end

    subgraph ModelLayer["Universal BYOK Vault, Local Runtimes & Smart Router"]
        Vault["Encrypted Local Key Vault (OS Keyring + Argon2id/AES-256-GCM vault.enc)"]
        Router["Model Registry, 'Auto' 4-Slot Smart Router & Multi-Provider Orchestrator"]
        Cloud["Any BYOK Cloud Provider (OpenRouter, Anthropic, OpenAI, Gemini, Bedrock, Vertex, Custom)"]
        Local["Local Runtimes (Ollama, LiteRT-LM, llama.cpp, LM Studio, vLLM + VRAM Governor)"]
    end

    Surfaces --> ControlPlane
    ControlPlane --> Subsystems
    Subsystems --> ModelLayer
```

---

## 2. Target Personas & User Segments

| Persona ID | Persona | Primary Surfaces | Core Needs & Value Proposition |
| :--- | :--- | :--- | :--- |
| **PER-01** | **Independent & Open-Source Software Engineer** | Desktop App (`Software Engineering`), `gg` CLI, Standalone IDE, VS Code / Zed / JetBrains Extensions | Multi-provider BYOK (e.g., OpenRouter + Anthropic + DeepSeek + local Ollama), `Auto` router to minimize token spend, isolated Git worktrees, 5-mode atomic checkpointing, `/review` & `/security-review` before PRs, seamless GUI <-> CLI shared conversation history. |
| **PER-02** | **Privacy-First / Air-Gapped / Offline Developer** | Desktop App, `gg` CLI, Standalone IDE, Python SDK | 100% offline local operation on flights or sensitive repositories using `Ollama`, `LiteRT-LM`, or `llama.cpp` with zero cloud accounts, zero outbound telemetry, and OS-level kernel sandboxing. |
| **PER-03** | **Knowledge Worker, Scientist, Designer & Analyst** | Desktop App (`Knowledge Work`), Remote Control Web Client | Clutter-free document/research canvas hiding Git/terminal internals, interactive HTML/Tailwind `/generative_ui` widgets, built-in browser research, and local recurring `/automation` reports billed purely per token used. |
| **PER-04** | **Multi-Workstation & Engineering Team Lead** | Desktop App, `gg` CLI, Remote Control Web Client, Self-Hosted `gg relay`, SSH | Steer a primary high-RAM desktop/Linux workstation remotely from a lightweight secondary laptop across rooms or networks via Claude-inspired outbound E2EE Remote Control; enforce shared team `.agents/` rules/skills/hooks in Git; inspect AI code lineage via **Agent Blame**. |
| **PER-05** | **AI Platform & CI/CD Automation Engineer** | Headless CLI (`gg -p`), ACP Server (`gg acp`), Python SDK (`gandhi-gravity`), Custom Plugins / MCP Apps | Deterministic CI/CD reviews (`gg -p "/security-review"` with `--json-schema`), OpenTelemetry (OTLP) token/cost export, custom SEP-1865 `ui://` MCP Apps, and programmable multi-agent Python workflows. |

---

## 3. Product Surfaces & Delivery Scope

> [!NOTE]
> **Explicit Out-of-Scope Boundary — Native Mobile Apps:** Native iOS/iPadOS and Android mobile applications are **out of scope** for Gandhi Gravity. Multi-device project management is delivered across Desktop workstations, laptops, SSH hosts, `gg` CLI terminals, and desktop/laptop web browsers via the **Outbound Multi-Device Remote Control** bridge.

| Surface ID | Product Surface | Supported Platforms & Minimum Requirements | Access & Licensing | Key Scope Boundaries |
| :--- | :--- | :--- | :--- | :--- |
| **SRF-APP** | **Gandhi Gravity App** (Desktop Command Center) | macOS 13 (Ventura)+ (Apple Silicon & Intel `.dmg` / Homebrew); Windows 10 64-bit+ (`x64` & `ARM64` `.exe` / Winget; Win 11 24H2 Aug 2026+ for `AppContainer` sandbox); Linux 64-bit (`x64` & `ARM64` `.tar.gz` / AppImage / Flatpak / `.deb` / `.rpm`, `glibc >= 2.28`); ChromeOS Linux (`--ozone-platform-hint=auto`) | Apache-2.0 Open Source; zero account required; all layouts & features unlocked globally | Multi-project command center, instant `Knowledge Work` <-> `Software Engineering` layout switcher, Local Vault & Model Parameter Editor, Local Runtime Manager, Built-in Chromium Browser, 5-mode Checkpoints, Agent Blame, `/review` & `/security-review`, SSH & WSL, Outbound Remote Control host & client, MCP Apps, JSONC Themes. |
| **SRF-CLI** | **Gandhi Gravity CLI (`gg` / `gandhi`)** | macOS, Linux, Windows, BSD (`install.sh` / `install.ps1` / package managers / `go install`) | Apache-2.0 Open Source; zero account required | Go TUI (inline & alt-screen) sharing the **exact same local conversation & vault store** as Desktop App; multi-session `Agent View`, shared local daemon (`gg server`), self-hosted Remote Control relay (`gg relay`), headless CI mode (`gg -p`), ACP server (`gg acp`), Vim modal editor, Live Voice & SSH `mic-serve`. |
| **SRF-WEB** | **Remote Control Web Client** | Modern desktop/laptop browsers connecting over `localhost`, LAN/Tailscale, or E2EE Remote Control relay URL | Apache-2.0 bundled static PWA served by `gg server` / `gg relay` | Browser-based interactive window into a paired user-owned host workstation running `gg server` or Desktop App. Zero cloud execution VMs—all files, keys, MCPs, and sandboxes remain on the user's host machine. |
| **SRF-IDE** | **Gandhi Gravity Standalone IDE** | macOS, Windows, Linux open-source VS Code–based desktop IDE | Apache-2.0 Open Source; unrestricted for个人, commercial, and enterprise teams | Native in-editor AI modalities powered by any Vault BYOK or Local model: Tab (Autocomplete, Supercomplete, Tab-to-Jump, Tab-to-Import), Inline Command (`Cmd/Ctrl+I`), Sidebar Agent with Task Groups, Agent Blame gutter, Code Lenses, Diagnostic Auto-Fix, Strict Mode. |
| **SRF-EXT** | **Official IDE Extensions** | **Native:** VS Code `1.90+` / VSCodium / Cursor, Visual Studio 2026 `17.8+`, Eclipse `2026-06+`. **ACP (`gg acp`):** JetBrains `2026.2.1+`, Android Studio, Zed `0.140.0+`, Xcode `27+`, Neovim/Emacs ACP plugins | Apache-2.0 Open Source; zero account walls | Connects third-party editors directly to the local Gandhi Gravity daemon, Vault models, permissions, Agent Blame, and 5-mode checkpoints. |
| **SRF-SDK** | **Gandhi Gravity Python SDK** (`gandhi-gravity`) | Python `3.10+` across macOS, Linux, Windows (`pip install gandhi-gravity`, optional `[otel]`) | Apache-2.0 Open Source | Programmatic agent orchestration over any BYOK provider or offline local `LiteRT-LM` / `Ollama` / OpenAI-compatible runtime, with policy-as-code hooks, token/USD budgets, and OTLP tracing. |

---

## 4. Open-Source Governance, Encrypted Local Vault & Pure PAYG Economics (`PRD-OSS-*`)

> [!IMPORTANT]
> **Complete Elimination of Subscriptions & Artificial Quotas:** Gandhi Gravity has **no subscription plans, no 5-hour or weekly usage quotas, no hidden subagent multipliers, no prepaid platform credits, and no geographic or age gates**. Every multi-agent capability (`/swarm`, `/boost`, `/teamwork`, `/automation`, `/review`, `/security-review`) is available out of the box. Users pay upstream model providers directly per token via their own API keys—or pay `\$0.00` when running local models.

| Requirement ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-OSS-001** | P0 | **Apache-2.0 Open-Source Distribution & Reproducible Builds** | All client, daemon, CLI, IDE extension, SDK, and `gg relay` source code must be published under **Apache-2.0** with reproducible CI binaries, checksums, and zero proprietary cloud dependencies required to build or run. |
| **PRD-OSS-002** | P0 | **Universal Multi-Provider BYOK Connectivity** | Users must be able to connect API keys and endpoints from **any** LLM provider simultaneously, including **OpenRouter**, **Anthropic**, **OpenAI**, **Google Gemini AI Studio**, **Google Cloud Vertex AI**, **DeepSeek**, **Groq**, **Mistral**, **Together AI**, **Fireworks**, **xAI**, **AWS Bedrock**, **Azure AI Foundry**, and arbitrary **Custom OpenAI-Compatible / Anthropic-Compatible HTTP Gateways** (with custom base URLs and custom HTTP headers). Adding or editing keys must apply **hot without restarting the app** and allow mixing different providers in the same conversation, `/swarm`, or `Orchestrator` pair. |
| **PRD-OSS-003** | P0 | **Encrypted Local Key Vault & Full Key Lifecycle Management** | Secret API keys, OAuth tokens, and custom auth headers must never be stored in plaintext config files. Keys must reside in the **OS Native Secure Keyring** (macOS Keychain, Windows Credential Manager / DPAPI, Linux D-Bus Secret Service) with an **Argon2id + AES-256-GCM passphrase-encrypted local vault (`~/.gandhi-gravity/vault.enc`)** fallback for headless SSH servers. Users must be able to add, label, inspect metadata, test connectivity/latency, edit base URLs/headers, rotate, enable/disable, and delete keys from both the UI and `gg vault`. |
| **PRD-OSS-004** | P0 | **Zero-Quota Pure Pay-As-You-Go Token Ledger** | Replace all platform quota meters with a deterministic local **Token & Cost Ledger** tracking `input_tokens`, `output_tokens`, `reasoning_tokens`, `cache_read_tokens`, `cache_write_tokens`, and live estimated cost (`USD` or user currency) computed from editable per-model token pricing (or provider-returned usage cost headers such as OpenRouter's cost metadata). |
| **PRD-OSS-005** | P1 | **User-Owned Optional Local Spend Circuit Breakers** | To protect users from accidental API balance drain during autonomous `/goal`, `/swarm`, or `Turbo` runs, provide **100% local, user-configurable soft warnings and hard-pause circuit breakers** (off by default) scoped per turn, per conversation, or rolling 24-hour/monthly USD or token ceilings. Hitting a user-set cap pauses the turn cleanly with a `Resume / Adjust Cap` prompt—never locking the user out. |
| **PRD-OSS-006** | P0 | **Zero-Default Telemetry & Self-Hosted OTLP Observability** | Outbound product telemetry and model-training collection must be **non-existent / strictly OFF by default**. Users and teams may optionally configure their own **OpenTelemetry (OTLP)** endpoint to export token, cost, cache-hit, and tool-latency metrics to self-hosted Grafana, Prometheus, or Datadog instances. |

---

## 5. Open Model Registry, Local Execution & Smart Routing Requirements (`PRD-MOD-*`)

| Requirement ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-MOD-001** | P0 | **Editable Model Registry & Full Parameter Control** | Every cloud or local model entry must expose full user-editable configuration (globally in `models.json` / Settings and overridable per conversation in the Composer): **Display Name**, **Provider Key Binding**, **Model Slug**, **Max Hardware Context Size** & **Effective Context Ceiling** (`4K` – `2M+`), **Max Output Tokens**, **Sampling Parameters** (`temperature`, `top_p`, `top_k`, stop sequences), **Thinking Mode** (`off`, `effort_level`, or explicit `thinking_budget_tokens`), **Enabled Effort Levels** (`minimal`, `low`, `medium`, `high`, `xhigh`, `max`), **Capability Flags** (`tools`, `vision`, `prompt_caching`, `structured_outputs`), and **Per-1M Token Pricing**. Must support 1-click catalog discovery (e.g., OpenRouter `/api/v1/models`, Ollama `/api/tags`, OpenAI `/v1/models`) while preserving user edits across syncs. |
| **PRD-MOD-002** | P0 | **100% Locally Runnable Inference Engine & Hardware Governor** | Desktop App, `gg` CLI, Standalone IDE, and SDK must work **completely offline** against local runtimes: **Ollama**, **LiteRT-LM** (on-device GPU/CPU/NPU, TensorRT-RTX, MTP speculative decoding, KV prefix caching, on-device vision), **llama.cpp (`llama-server`)**, **LM Studio**, and **vLLM**. Include hardware RAM/VRAM detection badges (*Fits in VRAM*, *Partial Offload*, *Too Large*) and a **Local GPU Concurrency Queue Governor** that serializes or bounds parallel subagent requests so `/swarm` never crashes local VRAM. |
| **PRD-MOD-003** | P0 | **User-Controlled Context Size & Compaction Policy** | Users must never experience unconfigurable backend auto-compaction. Expose an explicit **Effective Context Ceiling** slider and **3 Compaction Modes**: (1) **`Auto at X%`** (user-set slider `50%–95%`, default `85%`), (2) **`Ask Before Compacting`** (pauses at `X%` offering `Compact Now`, `Summarize Partial Range`, or `Continue Without Compacting`), and (3) **`Manual Only (Off)`** (`--auto-compact off`, zero automatic summarization up to the full 512K/1M/2M window). Allow choosing a dedicated **Compaction Summarizer Model** (e.g., fast/cheap or local model) and guarantee `always_on` global rules (`~/.gandhi-gravity/config/AGENTS.md` / `GANDHI.md`) are never silently evicted. |
| **PRD-MOD-004** | P0 | **`Auto` Smart Model Router** | Provide a first-class **`Auto`** option at the top of the Model Picker (`--model auto`) that dynamically routes each turn across **4 user-mapped capability slots**—**`Fast / Utility`** (titles, simple Q&A, formatting), **`Balanced Coding`** (standard file edits & tool loops), **`Deep Reasoning`** (architecture, subtle bugs, security audits), and **`Local / Private`** (sensitive/offline repos)—or delegates to `openrouter/auto` when configured. Every routed turn must display a transparent attribution badge (`Auto -> <provider>/<model>`). |
| **PRD-MOD-005** | P1 | **Cross-Provider `Orchestrator` Pairing** | Allow pairing *any* two configured models (cloud + cloud, or cloud Planner + local zero-cost Executor) in **`Orchestrator`** mode, with automatic escalation back to the Planner on high-complexity steps or after 2 consecutive Executor failures. |
| **PRD-MOD-006** | P1 | **Pluggable Multimodal Adapters (Voice, Image & Web Search)** | Decouple multimodal tools from single-vendor lock-in: support cloud speech/live-voice APIs (Gemini Live, OpenAI Realtime) *and* local offline STT/TTS (`Whisper.cpp` / `Piper`); support BYOK image generation (OpenRouter, Gemini, OpenAI, Flux) or local ComfyUI/SD endpoints; support BYOK web search (Tavily, Brave, Exa, Perplexity/OpenRouter) or self-hosted **SearXNG**. |

---

## 6. Core Product Capabilities & Functional Requirements Matrix (`PRD-CAP-*`)

### 6.1 Conversational UX, Unified Local Store, Checkpointing & Context Control

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-001** | P0 | **Unified Shared Local Store Across App, CLI & Extensions** | Desktop App, `gg` CLI, Standalone IDE, and ACP Extensions must read and write a **single shared local SQLite + JSONL conversation, project, and artifact store** (`~/.gandhi-gravity/data/`) so any thread started in the GUI can be immediately resumed or forked in `gg` CLI (`gg -c`) without manual handoff files. |
| **PRD-CAP-002** | P0 | **Unrestricted Dual Interface Layouts (`Software Engineering` vs. `Knowledge Work`)** | Any user may hot-swap live (zero restart) between `Software Engineering` (Git worktrees, diffs, Agent Blame, terminals, MCP server tabs, raw permission rule editors) and `Knowledge Work` (simplified folder tree, 1-line progress indicator, plain-language approvals, focus on documents/artifacts/widgets). |
| **PRD-CAP-003** | P0 | **Rich Prompt Prefixes, `@` Mentions & Lockable Thread Organization** | Support `/` (slash commands & skills), `@` (files, folders, `@rules:`, `@conversation:`, subagents, terminals, MCP resources), media/`.zip` attachments, CLI `!` bash mode & `?` shortcut overlay, persistent per-tab draft preservation, drag-to-reorder queued mid-turn prompts, and **lockable manual conversation titles** (never overwritten by auto-summaries). |
| **PRD-CAP-004** | P0 | **Universal Search & Command Palette** | Instant keyboard search across Conversations (`Cmd/Ctrl+K` with `Only Unread`, `Archived`, `Automations` filters), Files (`Cmd/Ctrl+P`), Workspace Code (`Cmd/Ctrl+Shift+F`), Projects (`Cmd/Ctrl+Shift+K`), Commands (`Cmd/Ctrl+Shift+P`), Settings (`Cmd+Option+,` / `Ctrl+Alt+,`), and in-thread Regex Find. |
| **PRD-CAP-005** | P0 | **5-Mode Atomic File + Chat Checkpointing & Partial Compaction** *(Claude Code Model)* | Automatically snapshot tracked and untracked workspace file edits into a private Git shadow-tree store (`~/.gandhi-gravity/data/checkpoints/<project-id>/`, default rolling 100 checkpoints / 30 days) on every prompt turn without polluting real `.git` history. Rewinding any turn (`/rewind` or turn `↺` menu) must offer **5 distinct atomic operations** with a file-diff preview: **(1) Restore code & conversation**, **(2) Restore code only**, **(3) Restore conversation only**, **(4) Summarize from here to latest** (partial tail compaction), and **(5) Summarize start up to here** (partial prefix compaction). |
| **PRD-CAP-006** | P0 | **Live Context & PAYG Cost Ring + Read-Only Side Questions (`/btw`)** | Render a live **Context & Cost Ring** beside the Send button tracking `%` of the user's configured Context Ceiling (with 1-click popover for Context Size slider, Compaction Mode, `Compact Now`, and session token/`\$` cost breakdown), plus concurrent read-only `/btw` side questions (`Cmd/Ctrl+E` on selection) that never mutate main history or trigger write approvals. |
| **PRD-CAP-007** | P1 | **Conversation Forking (`/fork`), Split-Pane Multi-Tasking & Connect RPC API** | Support horizontal/vertical split panes (`Cmd/Ctrl+D`, `Cmd/Ctrl+Shift+D`), **Fork Conversation** into current folder or a fresh Git worktree copying uncommitted edits, maximized side-panel floating composer pill, and the local CSRF-protected `ConversationService` Connect HTTP+JSON API. |

### 6.2 Artifacts, Code Review, `/review`, `/security-review`, Agent Blame & Generative UI

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-008** | P0 | **Structured Artifacts, Plan Gates & Inline Text/Image Region Feedback** | Author persistent artifacts in `~/.gandhi-gravity/data/brain/<conversation-id>/` (Implementation Plans with `Proceed` gate, Walkthroughs, Markdown reports, PDFs, media, HTML widgets) supporting text-span comments (`c`) and dragged bounding-box image region annotations queued into a unified `N Comments` composer chip. |
| **PRD-CAP-009** | P1 | **Generative UI (`/generative_ui`)** | Render interactive, CSP-sandboxed HTML/Tailwind CSS widgets inline (`<= 500px`) or full-height in the Side Panel with 1-click HTML export. |
| **PRD-CAP-010** | P0 | **Multi-VCS Review Pane & AI Commit Workflow** | Integrated diff review across Git, Mercurial (`hg`), and Jujutsu (`jj`) (`Uncommitted`, `Branch`, `Agent Edits`, `For Turn`, `Commit Tree`) with word/char diffs, stage/unstage/discard, and AI-drafted commit messages. |
| **PRD-CAP-011** | P0 | **Dedicated Code Review (`/review`) & Security Audit (`/security-review`)** | Provide built-in **`/review [target \| --stack \| --fix]`** (correctness, logic bugs, edge cases, architecture, stacked-branch cross-PR checks) and **`/security-review [target \| --fix]`** (semantic multi-file taint & intent analysis for injection, XSS/CSRF, authn/authz bypass, SSRF, TOCTOU/race conditions, secrets, and supply-chain configs tagged with CWE/OWASP IDs). Findings must render both as an structured in-thread summary card and as **line-anchored gutter cards** in the `Review` pane with 1-click **`Apply Fix`**. |
| **PRD-CAP-012** | P0 | **Agent Blame — Causal Code-to-Conversation Lineage** *(Zed / Delta Model)* | Record lightweight causal provenance (`conversation_id`, `turn_index`, `provider/model`, `prompt_excerpt`, `reasoning_digest`, `hunk_hash`) in a local SQLite index + optional portable **Git Notes (`refs/notes/gandhi-blame`)**. Toggling **Agent Blame** in `Review`, `Files`, Standalone IDE, or `gg` CLI (`/blame`) highlights AI-authored lines and opens a provenance popover linking straight to the original turn or launching a contextual *"Ask `/btw` why this was written"* query. |
| **PRD-CAP-013** | P1 | **Jupyter Notebook Native Preview & Output-Stripped Diffs** | Render `.ipynb` (`nbformat` v3/v4) with `Preview \| Raw` toggle, cell comments, and output-stripped diffs. |

### 6.3 In-Editor Modalities, Browser Automation, Multi-Agent & Remote Control

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-014** | P0 | **Standalone IDE Modalities (Tab, Supercomplete, `Cmd/Ctrl+I`, Code Lenses)** | Standalone IDE must support single-keystroke `Tab` (Autocomplete, Supercomplete floating diffs, Tab-to-Jump, Tab-to-Import), `Cmd/Ctrl+I` inline diff edits, Planning Task Groups, Code Lenses, and Problems-pane Diagnostic Auto-Fix using fast configured BYOK or local models. |
| **PRD-CAP-015** | P0 | **Built-in Browser & Sandboxed Browser Subagent (`/browser`)** | Integrated isolated Chromium panel (`Cmd/Ctrl+Shift+B`) with Element Picker (**Add to Chat** & page comments), staged `uploads/` & `references/` sandboxes, host-verified `BROWSER_HOST_FACTS`, `PAYMENT_REQUIRED` human takeover, and Chrome DevTools MCP WebM recording. |
| **PRD-CAP-016** | P1 | **Two-Way Live Voice & Offline/SSH Speech Dictation** | Support full-duplex Live Voice calls and composer dictation (`Ctrl+M` App / `F5` CLI) over cloud realtime providers or local offline Whisper/Piper engines, plus SSH microphone tunneling (`gg mic-serve`). |
| **PRD-CAP-017** | P0 | **Unlocked Multi-Agent Orchestration (`/swarm`, `/boost`, `/teamwork`, `/run-workflow`)** | All multi-agent modes unlocked with zero plan gates: built-in & custom `.md` Subagents, **`/swarm`** (shared message board + `inherit`/`share`/`branch` workspaces + cross-provider `@verifier` + live Board/Members/Graph UI), **`/boost`** (3-phase adversarial deep reasoning), **`/teamwork`** (5-path autonomous multi-agent project execution), **`/run-workflow`** (resumable Python pipelines), **`/goal`** (stop-hook verification loop), **`/grill-me`**, and **`/learn`**. |
| **PRD-CAP-018** | P1 | **In-Session Timers (`/schedule`) & Local Background Automations (`/automation`)** | Reactive in-thread timers/cron (`/schedule`) and persistent local cron sidecars (`~/.gandhi-gravity/config/sidecars/<id>/sidecar.json` with `CRON_TZ`, `--reuse-conversation`, interactive test-run permission capture, and 4-step delivery diagnostics). |
| **PRD-CAP-019** | P0 | **Outbound Multi-Device Remote Control** *(Claude Code Model; Mobile Out of Scope)* | Allow managing local projects seamlessly from multiple desktops, laptops, or desktop web browsers **without cloud execution containers or inbound firewall ports**. Code, filesystem, Vault API keys, MCP servers, and OS sandboxes stay 100% on the host workstation (`gg server` / Desktop App), which establishes an **outbound-only E2EE session bridge** paired via accountless Ed25519/X25519 device keys over **(1) Direct LAN / Tailscale / WireGuard**, **(2) Stateless Blind E2EE Community Relay**, or **(3) Self-Hosted `gg relay` daemon**, with automatic sleep/network drop reconnection and remote file attachment transfer. |
| **PRD-CAP-020** | P1 | **Connect Over SSH, WSL & Headless / ACP Integration** | Native 64-bit Linux SSH remote server provisioning (`~/.gandhi-gravity-server/`, OpenSSH `ProxyJump`), Windows WSL runtime mode, scriptable headless CLI (`gg -p` with `--json-schema`), and ACP stdio server (`gg acp`). |
| **PRD-CAP-021** | P0 | **Open Customization Ecosystem, Community Registry & Migration Importers** | 5-tier discovery across `.agents/` and `~/.gandhi-gravity/config/` for Rules (`AGENTS.md`/`GANDHI.md`), `agentskills.io` Skills (`SKILL.md`), Plugins (`plugin.json` & Agent Plugins Spec `1.1.0`), Lifecycle Hooks (`hooks.json`), MCP & SEP-1865 **MCP Apps** (`ui://`), JSONC **Custom Themes**, decentralized Git-backed Plugin Marketplaces, and 1-click importers (`/migrate-agent-settings`) from Claude Code, Codex, Cursor, and Gemini CLI. |

---

## 7. Discrete System Lifecycle, Security & Self-Hosted Governance Requirements

* **PRD-LIFE-001 (Zero-Account Local-First Onboarding):** First launch requires **no login**. Step 1 offers **1-click Local Runtime detection** (`Ollama` / `LiteRT-LM` / `LM Studio`) *or* **Add Provider Key to Local Vault** (`OpenRouter`, `Anthropic`, `OpenAI`, `Gemini`, etc., with instant model sync) *or* `Skip to Offline Workspace`; Step 2 offers the 6-role layout picker (`Software Engineering` vs. `Knowledge Work`) and 1-click competitor settings import.
* **PRD-LIFE-002 (Transparent Open-Source Auto-Update & Pinning):** Desktop App, Standalone IDE, and `gg` CLI check signed GitHub Releases / community CDN manifests (or a custom self-hosted enterprise mirror URL) with SHA-256 + Ed25519 signature verification, displaying the unobtrusive titlebar **`Restart to update`** pill (`Automatic check for updates` toggle, IDE `Update: Mode`, CLI 15-min TTL + `GG_DISABLE_AUTO_UPDATE=true`).
* **PRD-SEC-001 (Deterministic `Deny > Ask > Allow` Permission Engine):** Strict `action(target)` evaluation across `admin_settings.json` ceiling + Global + Project + Shared scopes, shell AST/subshell/env-hijack hardening, `localhost:<port>` isolation, and configurable Windows execution shell (`pwsh` 7, `powershell`, `bash`, `wsl`).
* **PRD-SEC-002 (Kernel/OS-Level Terminal Sandboxing & Workspace Trust):** Native containment via **macOS Seatbelt** (`sandbox-exec`), **Linux `bubblewrap`**, and **Windows 11 24H2+ `AppContainer`** blocking `~/.ssh`, `.env`, `.git-credentials`, and `~/.gandhi-gravity/vault.enc`, paired with automatic **Restricted Mode** on untrusted repositories.
* **PRD-GOV-001 (Self-Hosted & MDM File-Based Team Governance):** Organizations wanting central guardrails deploy a read-only MDM/system policy file (`/etc/gandhi-gravity/admin_settings.json` or `%ProgramData%\GandhiGravity\admin_settings.json`) enforcing allowed gateway base URLs (e.g., internal LiteLLM / Vertex / Bedrock proxy), sandbox requirements, MCP allowlists, and Remote Control relay restrictions—requiring zero proprietary cloud admin console.
* **PRD-NFR-001 (Accessibility & Internationalization):** Full keyboard-only navigation, Screen Reader ARIA mode, colorblind-friendly & high-contrast themes, configurable typography/width scaling, and RTL text support.
