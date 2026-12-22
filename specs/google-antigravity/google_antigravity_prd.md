# Google Antigravity — Product Requirements Document (PRD)

**Document Status:** Complete Reference Baseline (v2.42 Ecosystem Release)  
**Baseline Versions Covered:** Antigravity App `v2.42.0` · Antigravity CLI (`agy`) `v1.6.2` (`v1.5.30+` feature train) · Antigravity Standalone IDE `v2.10.0` · IDE Extensions (`v1.14.0` VS Code / `v1.5.0` ACP train) · Antigravity Mobile (Android & iOS/iPadOS) · Antigravity Web PWA · Antigravity Python SDK `v0.1.24`  
**Companion Specification:** [google_antigravity_fsd.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/google_antigravity_fsd.md)

---

## 1. Executive Summary & Product Vision

**Google Antigravity (AGY)** is Google's AI-first agentic development and knowledge-work platform. Unlike traditional single-window code assistants bolted onto legacy text editors, Antigravity re-architects software creation and complex digital work around **autonomous, verifiable, multi-surface AI agents** capable of planning, editing files, executing sandboxed terminal commands, operating live web browsers, orchestrating parallel subagent swarms, running recurring scheduled automations, and synchronizing seamlessly across desktop, terminal, IDE, web, mobile, and programmatic SDK environments.

> [!IMPORTANT]
> **Dual-Domain Scope:** Starting with the Antigravity 2.x platform evolution (`v2.30.0+`), Antigravity serves both **Software Engineering** (full VCS worktrees, diff review, terminals, subagent orchestration, and IDE integrations) and **Knowledge Work** (simplified research, document/artifact authoring, generative UI, and folder workflows without Git/terminal complexity) on top of a single unified agent runtime.

### 1.1 Ecosystem Architecture Overview

```mermaid
flowchart TD
    subgraph Surfaces["User & Developer Surfaces"]
        App["Antigravity App (Desktop Electron v2.42)"]
        CLI["Antigravity CLI (agy TUI / Headless / ACP v1.6)"]
        IDE["Antigravity Standalone IDE (VS Code Fork v2.10)"]
        Ext["Official IDE Extensions (VS Code, VS, Eclipse, JetBrains, Android Studio, Zed, Xcode)"]
        Web["Antigravity Web PWA (antigravity.google.com)"]
        Mob["Antigravity Mobile (Android 14+, iOS/iPadOS 26+, Googlebook)"]
        SDK["Python SDK (google-antigravity v0.1.24)"]
    end

    subgraph ControlPlane["Local & Remote Execution Runtimes"]
        LS["Local Language Server / Hub Server & Shared CLI Daemon"]
        SSH["SSH Hub Server (64-bit Linux Remote Hosts)"]
        WSL["WSL Bridge (Windows Subsystem for Linux)"]
        RC["WebRTC Remote Control Daemon (E2EE Direct / Relayed)"]
        RA["Hosted Remote Agents (Cloud Sandbox Containers)"]
        LH["SDK localharness Binary (WebSocket Protobuf)"]
    end

    subgraph Capabilities["Core Agentic Subsystems"]
        Tools["Built-in Tools (File, Shell, Web, Tasks, Questions)"]
        Art["Artifacts & Generative UI (Plans, Walkthroughs, Diffs, Widgets)"]
        Brw["Built-in Chromium Browser & Chrome DevTools MCP"]
        Multi["Multi-Agent Engine (Subagents, /boost, /swarm, /teamwork, /run-workflow)"]
        Auto["Scheduled Automations & Sidecars (CRON_TZ + agentapi)"]
        Cust["Customization Engine (Rules, Skills, Plugins, Hooks, MCP & MCP Apps, Themes)"]
        Sec["Security Boundary (Deny>Ask>Allow Engine, OS Sandbox, Workspace Trust)"]
    end

    subgraph ModelsAndGov["Models, Identity & Governance"]
        Gem["First-Party Gemini Models (Neon, Carbon, Helium, Hydrogen, Orchestrator, Argon, Flash)"]
        Partner["Partner & Local Models (Claude Sonnet/Opus 5.5, LiteRT-LM Gemma 4 26B, OpenAI-compat)"]
        Auth["Identity & Billing (Google OAuth, Workspace, BYOID/WIF, ADC, API Key / BYOK)"]
        Admin["Admin Consoles (Gemini Admin Console & Google Cloud Console / VPC-SC / CMEK)"]
    end

    Surfaces --> ControlPlane
    ControlPlane --> Capabilities
    Capabilities --> ModelsAndGov
```

---

## 2. Target Personas & User Segments

| Persona ID | Persona | Primary Surfaces | Core Needs & Value Proposition |
| :--- | :--- | :--- | :--- |
| **PER-01** | **Individual Software Developer** | Antigravity App (`Software Engineering`), `agy` CLI, Antigravity IDE, VS Code / Zed / JetBrains Extensions, Mobile | Parallel feature development in isolated Git worktrees, fast terminal workflows, Tab/Supercomplete in-editor coding, mobile monitoring/approvals away from desk, personal BYOK or Google AI Pro/Ultra quotas. |
| **PER-02** | **Knowledge Worker, Scientist, Designer & Analyst** | Antigravity App (`Knowledge Work`), Web PWA, Mobile | Frictionless research, writing, data analysis, interactive HTML visualizations (`/generative_ui`), browser automation, and scheduled recurring digests (`/automation`) without Git/terminal clutter or raw command-rule syntax. |
| **PER-03** | **Startup & SMB Engineering Team (1–200 Seats)** | Antigravity App, `agy` CLI, IDE Extensions, Web/Mobile (admin-enabled) | Predictable per-seat billing (`Gemini Team Standard` / `Team Premium`) or zero-seat-fee `Workspace PAYG`, shared team `.agents/` rules/skills/plugins in VCS, centralized policy guardrails in `gemini.admin.google.com` without GCP overhead. |
| **PER-04** | **Regulated Enterprise Developer & CISO / Cloud Admin** | Antigravity App, `agy` CLI, IDE Extensions, Google Cloud Console | Unlimited seats, 7-day pooled quotas, Workforce Identity Federation (Okta/Entra/Ping SSO), regional data residency (`us`/`eu`), VPC Service Controls, Private Service Connect, mTLS, Cloud Audit Logs with CMEK, HIPAA eligibility, MDM `admin_settings.json`, and zero model-training retention. |
| **PER-05** | **AI Platform & Automation Engineer** | Headless CLI (`agy -p`), ACP Server (`agy acp`), Python SDK (`google-antigravity`), Plugin/MCP Authoring | CI/CD headless JSON pipelines with JSON Schema enforcement, programmatic multi-agent orchestration, custom SEP-1865 MCP Apps (`ui://`), lifecycle hooks, and offline/air-gapped execution via on-device LiteRT-LM (`Gemma 4 26B A4B`). |

---

## 3. Product Surfaces & Delivery Scope

| Surface ID | Product Surface | Supported Platforms & Minimum Requirements | Account Eligibility | Key Scope Boundaries |
| :--- | :--- | :--- | :--- | :--- |
| **SRF-APP** | **Antigravity App** (Desktop Agent Manager, `v2.42.0`) | macOS 13 (Ventura)+ (Apple Silicon & Intel `.dmg`); Windows 10 64-bit+ (`x64` & `ARM64` `.exe`; Win 11 24H2 Aug 2026+ required for `AppContainer` sandbox); Linux 64-bit (`x64` & `ARM64` `.tar.gz`, `glibc >= 2.28`, `glibcxx >= 3.4.25`); ChromeOS Linux container (`--ozone-platform-hint=auto`) | All account types (Personal, Team, Workspace PAYG, GCP PAYG, Enterprise) | Full multi-project command center, `Knowledge Work` & `Software Engineering` layouts (layout toggle on personal accounts only), built-in Chromium browser, SSH remote hosts, WSL integration, local sidecar automations, MCP Apps, custom JSONC themes. |
| **SRF-CLI** | **Antigravity CLI (`agy`)** (`v1.6.2` / `v1.5.30+`) | macOS, Linux, Windows, Googlebook (`install.sh` / `install.ps1` / `install.cmd`) | All account types + Gemini API key (`GEMINI_API_KEY`) + Headless ADC | Full-featured Go TUI (inline & alt-screen), multi-session `Agent View`, shared local daemon (`agy server`), headless print mode (`agy -p`), Agent Client Protocol server (`agy acp`), Vim modal editor, Live Voice & SSH `mic-serve`, Remote Control host. |
| **SRF-MOB** | **Antigravity Mobile** | Android 14+ (API 34+: phones, foldables, tablets, Googlebook via `com.google.android.apps.antigravity`); iOS 26+ & iPadOS 26+ (iPhone, iPhone Duo 7.6", iPad via `id6825611661`) | Personal accounts; Team & Workspace PAYG when admin-enabled. **Not supported** on Google Cloud–managed Gemini Enterprise. **Excluded** in EEA, UK, and Switzerland. | Cloud **Remote Agents** and E2EE WebRTC **Remote Control** of paired desktop/CLI hosts; adaptive phone/tablet/foldable layouts; biometric machine lock; voice dictation (no two-way Live Voice); live browser stream & takeover; push notification approvals. |
| **SRF-WEB** | **Antigravity Web** (`antigravity.google.com`) | Modern desktop browsers & installable Desktop PWA (primary ChromeOS zero-install client) | Personal accounts; Team & Workspace PAYG when admin-enabled. **Not supported** on Google Cloud–managed Gemini Enterprise. | Hosted **Remote Agents**, cloud scheduled **Automations**, and browser-based **Remote Control** client; cloud environment builder (`.agents/environment.json`, `env-setup.sh`, proxy-injected Network Secrets). Omits local OS/desktop-only settings. |
| **SRF-IDE** | **Antigravity Standalone IDE** (`v2.10.0`) | macOS, Windows, Linux standalone VS Code–based desktop IDE | **Personal Google Accounts only** (not available on Workspace, Team, GCP PAYG, or Gemini Enterprise) | Native in-editor AI modalities: Antigravity Tab (Autocomplete, Supercomplete, Tab-to-Jump, Tab-to-Import), Inline Command (`Cmd/Ctrl+I`), Sidebar Agent with Task Groups, Code Lenses, Diagnostic Auto-Fix, Chrome DevTools MCP browser recordings, Strict Mode. |
| **SRF-EXT** | **Official IDE Extensions** | **Native Extensions:** VS Code `1.90+` / Insiders / Cursor (`v1.14.0`), Visual Studio 2026 `17.8+` (`v1.0.261130.0`), Eclipse `2026-06+` (`v1.2.1`). **ACP Extensions (`v1.5.0`, via `agy acp`):** JetBrains `2026.2.1+`, Android Studio (no WIF/BYOID), Zed `0.140.0+`, Xcode `27 beta 6+` Intelligence panel | All account types (JetBrains, Zed, Xcode in Enterprise Preview; Android Studio excludes WIF/BYOID) | Brings Antigravity agent chat, slash commands, permissions, customizations, and file/diff workflows into third-party host editors using host editor keymaps. |
| **SRF-SDK** | **Antigravity Python SDK** (`google-antigravity` `v0.1.24`) | Python `3.10+` across macOS, Linux, Windows (`pip install google-antigravity`, optional `[otel]`) | Gemini Developer API key, Vertex AI / GCP PAYG, Gemini Enterprise, or **100% offline local models** (`LiteRT-LM` / OpenAI-compatible local servers) | Apache-2.0 programmatic agent leasing, typed tool exposure, policy-as-code hooks, token/call budgets, OpenTelemetry tracing, multi-agent Python workflows, and on-device `Gemma 4 26B A4B` GPU/NPU/CPU inference. |

---

## 4. Monetization, Plans, Quotas, Billing & Eligibility Requirements

> [!WARNING]
> **Strict Consumer vs. Workspace/Enterprise Separation:** Consumer Google One billing (`one.google.com/ai/credits`, family credit sharing, CLI `/credits`) and consumer quota UI assumptions MUST NEVER be cross-applied to Google Workspace or Gemini Enterprise accounts. Workspace/Team credits and policies live exclusively in `gemini.admin.google.com` (with domain/seat management in `admin.google.com`), while Google Cloud Enterprise billing lives in `console.cloud.google.com`.

### 4.1 Complete Plan & Tier Matrix (`PRD-PLAN-001` – `PRD-PLAN-010`)

| Requirement ID | Plan / Tier | Target Audience & Price Baseline | Quota Architecture & Reset Cadence | Model Entitlements | Cloud / Remote & Overage Rules |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **PRD-PLAN-001** | **Individual (Free)** | Personal `@gmail.com` accounts (£0 / \$0) | Weekly baseline quota refresh (`Antigravity Starter Quota`); unlimited IDE Tab completions. | `Gemini Helium` (default), `Gemini Hydrogen`. No Neon/Carbon/Orchestrator/3P. | Includes App, CLI, Standalone IDE, Extensions, Mobile & Web (Remote Control + Remote Agents). **No** cloud scheduled Automations or AI Credit overages. |
| **PRD-PLAN-002** | **Google AI Plus** | Personal Google One AI Plus subscribers | Weekly baseline quota refresh. | `Gemini Helium` (default), `Gemini Hydrogen`. | Includes Remote Control + Remote Agents; **no** cloud scheduled Automations. |
| **PRD-PLAN-003** | **Google AI Pro** *(Paid vs. Trial)* | Personal subscribers (£18.99/mo UK baseline) | **Paid Pro:** Independent **5-hour** + **weekly** quota windows. **Pro Trial:** Lower quota cap, restricted model set. | **Paid Pro:** `Gemini Neon` (default), `Gemini Carbon`, `Gemini Helium`, `Gemini Hydrogen`, `Orchestrator`, plus `Claude Sonnet 5.5` & `Claude Opus 5.5` (thinking). **Trial:** Excludes 3P models and paid-tier caps. | **Paid Pro:** Cloud scheduled Automations, `/boost`, `/teamwork`, and opt-in **Google One AI Credit** overages (shareable across Google One family group). |
| **PRD-PLAN-004** | **Google AI Ultra** | High-volume personal power users (from £79.99/mo UK baseline) | Highest **5-hour** + **weekly** quota limits and priority capacity. | Full consumer model portfolio (`Neon`, `Carbon`, `Helium`, `Hydrogen`, `Orchestrator`, `Claude Sonnet 5.5`, `Claude Opus 5.5`). | Full Remote Agents, cloud Automations, `/boost`, `/teamwork`, and Google One AI Credit overages. |
| **PRD-PLAN-005** | **Workspace Starter Quota** *(Unlicensed)* | Signed-in `@company.com` Workspace users without a paid Team seat or PAYG | Limited starter quota enabled by default (unless admin disables individual access). | `Gemini Hydrogen` / `Gemini Helium` baseline only; no Neon/Carbon/3P. | Local App/CLI/Extensions only; prompts **Request access** / **Request upgrade** for full tiers. |
| **PRD-PLAN-006** | **Gemini Team Standard** *(Gemini for Business)* | Teams 1–200 seats (£15/seat/mo annual; £19/seat/mo monthly); no existing Workspace or GCP project required | Per-seat (~1x Google AI Pro), **not pooled** across users; independent 5h & weekly windows starting on first prompt, shared across Gemini agent & Antigravity. *(Standalone free trials without paid Workspace get Starter Quota until paid upgrade, updating in ~15 min.)* | Base quota covers 1P Gemini (`Neon`, `Carbon`, `Helium`, `Hydrogen`, `Orchestrator`). 3P models (`Claude 5.5`) require admin-enabled **prepaid PAYG credits**. | Managed in `gemini.admin.google.com`. Optional prepaid PAYG credits (expire after 1 year; optional auto-reload & monthly spend cap). Remote Control & Remote Agents off by default (admin opt-in; excluded on standalone free trials). Company data excluded from model training by default. |
| **PRD-PLAN-007** | **Gemini Team Premium** *(Gemini for Business)* | High-volume teams 1–200 seats (£75/seat/mo annual; £94/seat/mo monthly); mix-and-match with Standard up to 200 combined seats | **5x usage quota** per user vs. Team Standard (not pooled across users). | Same 1P Gemini base + 3P via prepaid PAYG credits. | Same governance, PAYG overage spillover, and remote opt-in rules as Team Standard. |
| **PRD-PLAN-008** | **Google Workspace Pay-As-You-Go (PAYG)** | Eligible Workspace Business, Enterprise & Expanded Access editions (£0/seat/mo; excludes Education, Nonprofit, Frontline, Essentials) | No included baseline quota; 100% token-metered consumption drawn from organization prepaid AI credits. | All 1P Gemini models. **3P models (`Claude 5.5`) excluded on Workspace Business Starter & Enterprise Starter** even with PAYG enabled; available on non-Starter editions. | Supports Remote Control & Hosted Remote Agents (`v2.40.0+` App / `v1.5.28+` CLI) when admin-enabled in `gemini.admin.google.com`. |
| **PRD-PLAN-009** | **Gemini Enterprise** *(Standard / Plus / PAYG)* | Mid-market & enterprise organizations with unlimited seats (from \$30 USD/seat/mo annual, or \$0/seat PAYG) under Google Cloud ToS | **Standard/Plus:** **7-day rolling pooled quota** across all licensed seats (1P Gemini models) + optional single-user weekly caps + API-priced PAYG overages. **PAYG Edition:** \$0 seat fee, pure token billing. | **Admin Console path:** `Neon`, `Carbon`, `Helium`, `Hydrogen`, `Orchestrator` on `global`. **GCP Console path:** Adds **`Gemini Argon`**, **`Gemini 3.8/3.7/3.6 Flash`**, **`Gemini 3.1 Pro`**, and opt-in **`Claude Sonnet/Opus 5.5`** (requires PAYG above quota enabled). | **Two deployment modes:** (1) `gemini.admin.google.com` (zero-GCP setup, `global` only, CDPA voice dictation) or (2) `console.cloud.google.com` (`global`/`us`/`eu` residency, BYOID/WIF, VPC-SC, PSC, mTLS, CMEK Audit Logs, HIPAA; **no** Remote Agents, Web, or Mobile). Cannot mix both licenses in one session. |
| **PRD-PLAN-010** | **Developer API Key (BYOK) & GCP Project PAYG** | Individual developers (`GEMINI_API_KEY`) or GCP Vertex AI / Gemini Platform API users (`roles/aiplatform.user`) | Metered directly against AI Studio / Cloud Billing account; no included seat quota. | Personal BYOK (`Settings > Models > API Keys` or `modelProvider: "gemini"` + `customModelsConfig`) supported on **personal accounts only** (blocked on Workspace/Team/Enterprise). GCP Project PAYG accesses 1P + Model Garden–enabled 3P models under Cloud ToS. | Local App/CLI/SDK execution; telemetry off on GCP Project PAYG. |

### 4.2 Geographic & Age Eligibility Requirements (`PRD-ELIG-001` – `PRD-ELIG-002`)
* **PRD-ELIG-001 (Age Gate):** Users must be **18 years of age or older** across all consumer and business plans.
* **PRD-ELIG-002 (Regional Availability):** Desktop/CLI/Web/IDE/SDK must operate across **225 supported countries and territories** (51 Americas, 47 Europe, 56 Africa, 44 Asia, 27 Oceania). **Antigravity Mobile** distribution and runtime eligibility explicitly **exclude the European Economic Area (EEA), the United Kingdom, and Switzerland**.

---

## 5. Model Portfolio & Reasoning Requirements (`PRD-MOD-*`)

| Requirement ID | Model Name | Canonical ID | Context Window | Supported Thinking / Effort Levels | Plan Availability & Role |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **PRD-MOD-001** | **Gemini Neon** *(Gemini 4 Neon)* | `gemini-4-neon` | 512K tokens | `low`, `medium` *(default)*, `high`, `xhigh` | Flagship reasoning model; default on Google AI Pro & Ultra. Included on Paid Pro, Ultra, Team Standard/Premium, Workspace PAYG, GCP PAYG, Enterprise. |
| **PRD-MOD-002** | **Gemini Carbon** *(Gemini 4 Carbon)* | `gemini-4-carbon` | Frontier tier | `low`, `medium` *(default)*, `high` | Frontier coding & engineering model on Paid Pro, Ultra, Team, Workspace PAYG, GCP PAYG, Enterprise. |
| **PRD-MOD-003** | **Gemini Helium** | `gemini-helium` | 512K tokens | `low`, `medium`, `high` *(default)*, `xhigh` | Default model on Free & Google AI Plus; available across all plans (Enterprise `us`/`global` requires App `v2.41.1+` / CLI `v1.5.32+`). Default Orchestrator executor option. |
| **PRD-MOD-004** | **Gemini Hydrogen** *(Gemini 4 Hydrogen)* | `gemini-4-hydrogen` | High-speed tier | `low`, `medium` *(default)*, `high`, `xhigh` | Available on all plans (including Free, Plus, Pro trials, Starter Quota); Python SDK `DEFAULT_MODEL`; fast subagent & executor tier. |
| **PRD-MOD-005** | **Orchestrator** | `gemini-pro-orchestrator` | Dynamic | Configurable per Planner & Executor (`App v2.40.0+`, `CLI v1.5.28+`) | Composite meta-model pairing a high-reasoning **Planner** (default `Gemini Neon High`) with a high-speed **Executor** (default `Gemini Helium High` or `Hydrogen High`), auto-escalating back to the Planner on complex steps or after 2 consecutive execution failures. |
| **PRD-MOD-006** | **Gemini Argon** *(Gemini 4 Argon)* | `gemini-4-argon` | Frontier Enterprise | Enterprise configurable | Exclusive to Google Cloud–managed **Gemini Enterprise** and Gemini Platform API. |
| **PRD-MOD-007** | **Gemini Flash Series & 3.1 Pro** | `gemini-3.8-flash`, `gemini-3.7-flash`, `gemini-3.6-flash`, `gemini-3.1-pro-preview` | Fast / Preview | Model-dependent | Selectable in Google Cloud–managed Gemini Enterprise; Flash models also power default background Browser Subagent (`flash`) and Scheduled Automations (`Flash` / `Flash Lite`). |
| **PRD-MOD-008** | **Anthropic Claude 5.5 Partner Models** | `claude-sonnet-5-5-<level>`, `claude-opus-5-5-<level>` | Frontier Partner | `low`, `medium` *(default)*, `high`, `max` | Hybrid runtime (background Gemini handles summarization/compaction). Available on Paid non-trial Pro/Ultra (requires **Telemetry ON**; 30-day safety retention, no ZDR), Team/Workspace non-Starter PAYG credits, and opt-in GCP Enterprise / Model Garden. |
| **PRD-MOD-009** | **Image Generation Model** | `gemini-3.1-flash-lite-image` | Multimodal | N/A | Powers built-in `image-generator` subagent / Nano Banana & SDK `GENERATE_IMAGE`. **Restricted strictly to `global` regional endpoints** (unavailable in `us` or `eu`). |
| **PRD-MOD-010** | **Offline & Local OpenAI Models** *(SDK)* | `Gemma 4 26B A4B` (`LiteRT-LM`) / Custom OpenAI IDs | Local hardware dependent | Configurable | Zero-network on-device execution via `LiteRTAgentConfig` (GPU/CPU/NPU, TensorRT-RTX preview, MTP speculative decoding, KV prefix caching, on-device vision) or `LocalOpenAIAgentConfig` (Ollama, LM Studio, vLLM). |

---

## 6. Core Product Capabilities & Functional Requirements Matrix (`PRD-CAP-*`)

### 6.1 Conversational UX, Context Management & Workspace Navigation

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-001** | P0 | **Multi-Project & Scratch Conversations** | Users must be able to organize work into multi-folder **Projects** (supporting direct **Local** folder execution or isolated **Git Worktree** creation per conversation) or launch standalone **Scratch Conversations** outside any project. |
| **PRD-CAP-002** | P0 | **Dual Interface Layouts (`Knowledge Work` vs. `Software Engineering`)** | Personal Google Accounts on Antigravity App (`v2.30.0+`) must be able to switch live (without app restart) between `Software Engineering` (full Git worktrees, diffs, terminals, MCP UI, raw permission rules) and `Knowledge Work` (simplified folder tree, 1-line progress, plain-language permission prompts, hidden VCS/terminal clutter). Business/Enterprise accounts must lock to `Software Engineering`. |
| **PRD-CAP-003** | P0 | **Rich Prompt Prefixes & `@` Context Mentions** | Composers across App, Web, Mobile, CLI, and IDEs must support `/` (slash commands & skills), `@` (fuzzy-matched files, folders, `@rules:`, `@conversation:`, subagents, terminal sessions, and MCP tools), drag-and-drop/clipboard media & `.zip` uploads (up to 20 MiB inline; 8 MiB x 10 on Mobile Remote Agents), plus CLI `!` (bash passthrough) and `?` (live keybinding overlay). |
| **PRD-CAP-004** | P0 | **Universal Search & Command Palette** | Provide instant keyboard-driven search across Conversations (`Cmd/Ctrl+K` with filters for `Only Unread`, `Archived`, `Automations`), Files (`Cmd/Ctrl+P`), Workspace Code (`Cmd/Ctrl+Shift+F`), Projects (`Cmd/Ctrl+Shift+K`), Commands (`Cmd/Ctrl+Shift+P`), Settings (`Cmd+Option+,` / `Ctrl+Alt+,`), and in-thread Find (`Match Case`, `Whole Word`, `Regex`). |
| **PRD-CAP-005** | P1 | **Selection Quoting, Forking, Rewind & Chapter Navigation** | Support line-range quoting (`Cmd/Ctrl+L` or `I`), AI-generated conversation chapter navigation, non-destructive chat rewind (`/rewind` / `Esc Esc` transcript mode), and **Fork Conversation** (`v2.36.0+` / `/fork`) into either the current folder or a fresh Git worktree copying uncommitted state. |
| **PRD-CAP-006** | P1 | **Context Compaction & Side Questions (`/compact`, `/btw`)** | Provide explicit `/compact [message]` and automatic threshold compaction producing structured summaries + deterministic snapshots, an opt-in live Context & Quota Ring (warning at `>=80%`), and read-only `/btw <query>` side questions (`Cmd/Ctrl+E` on selection) that never pollute conversation history or trigger write approvals. |
| **PRD-CAP-007** | P1 | **Split-Pane Multi-Tasking & Local Conversation API** | Support horizontal/vertical conversation splitting (`Cmd/Ctrl+D`, `Cmd/Ctrl+Shift+D`), RTL text toggle, side-panel maximize with floating composer pill, and a CSRF-protected local `ConversationService` Connect HTTP+JSON API for programmatic create/list/get/update/delete operations. |

### 6.2 Artifacts, Code Review, Notebooks & Generative UI

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-008** | P0 | **Structured Artifact System & Plan Approval Gates** | Agents must author persistent artifacts in `<appDataDir>/brain/<conversation-id>/` including Implementation Plans (with `Proceed` gate governed by `Always Ask` vs. `Always Proceed` policy), Task Lists, Walkthroughs (with embedded screenshots/recordings), Markdown reports, PDFs, and Audio/Video (up to 200 MiB), with 1-click PDF/file export. |
| **PRD-CAP-009** | P0 | **Inline Text & Visual Region Artifact Feedback** | Users must be able to highlight text spans in plans, walkthroughs, files, or diffs (`c` / `Cmd+Option+M` / `Ctrl+Alt+M`)—and draw bounding-box region annotations on image/screenshot artifacts—to submit batched contextual revision feedback directly to the agent (including CLI `/artifact` and `/diff` line comments `C`/`D`). |
| **PRD-CAP-010** | P1 | **Generative UI (`/generative_ui`)** | Agents in Antigravity App must be able to render interactive, sandboxed HTML/Tailwind CSS widgets either inline in chat (`<= 500px` height) or as full-height standalone side-panel artifacts for charts, architecture explorers, simulations, and interactive controls. |
| **PRD-CAP-011** | P0 | **VCS Review Pane & AI Commit Workflow** | Provide an integrated VCS Review workflow (App Side Panel & CLI `/diff` supporting Git, Mercurial `hg`, and Jujutsu `jj`) across scopes (`Uncommitted`, `Branch`, `Agent Edits`, `For Turn`, `Commit Tree`) with `M`/`A`/`U`/`D`/`R` badges, split/stacked diffs, stage/unstage/discard, and AI-generated commit messages. |
| **PRD-CAP-012** | P1 | **Jupyter Notebook Native Editing & Diffing** | Render `.ipynb` (`nbformat` v3/v4) with Preview/Raw fallback, cell-level inline comments, and output-stripped turn diffs to prevent noisy base64/execution-count diff churn. |

### 6.3 In-Editor AI Modalities (Standalone IDE & Extensions)

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-013** | P0 | **Antigravity Tab (Autocomplete, Supercomplete, Jump & Import)** | Standalone IDE must provide single-keystroke `Tab` next-intent predictions covering cursor insertions, floating multi-line deletion/edit diffs (**Supercomplete**), predictive cursor navigation (**Tab to Jump**), automatic top-of-file dependency injection (**Tab to Import**), word-by-word acceptance (`Cmd/Ctrl+Right`), and configurable Fast/Slow Tab speed. |
| **PRD-CAP-014** | P0 | **Inline Command (`Cmd/Ctrl+I`), Code Lenses & Diagnostic Auto-Fix** | Support selection-scoped inline refactoring/generation (`Cmd/Ctrl+I`) with visual red/green diff overlays, symbol-level Code Lenses (*Refactor*, *Write Tests*, *Explain Code*), **Task Groups** in Planning Mode, and 1-click **Diagnostic Auto-Fix** from compiler/linter Problems pane entries. |

### 6.4 Browser Automation, Multimodal Voice & Media

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-015** | P0 | **Built-in Browser & Sandboxed Browser Subagent (`/browser`)** | Embed an isolated Chromium browser panel (`v2.30.0+`, `Cmd/Ctrl+Shift+B`) with persistent separate cookie storage, parallel tabs, interactive element picker (**Add to Chat**, `v2.42.0+`), staged upload/reference sandboxes, host-verified `BROWSER_HOST_FACTS` anti-prompt-injection telemetry, payment-page human takeover (`PAYMENT_REQUIRED`), and IDE Chrome DevTools MCP (`v144+`) WebM session recording (`recording.webm`). |
| **PRD-CAP-016** | P1 | **Live Two-Way Voice Mode & Remote SSH Dictation** | Support low-latency two-way Gemini Live voice conversations (App & CLI `F6`/`Shift+F6`/`F7`) with 9 selectable voices, full-duplex option, `0.5x–3x` playback speed, spoken tool approvals, composer voice dictation (`Ctrl+M` App / `F5` CLI), SSH microphone forwarding (`agy mic-serve` + `ANTIGRAVITY_MIC`), and CDPA-compliant zero-retention enterprise dictation (5-min cap). |

### 6.5 Multi-Agent Orchestration, Autonomous Loops & Background Automations

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-017** | P0 | **Hierarchical Subagents & Custom Agent Personas** | Provide built-in subagents (`self`, `research`, `browser`, `image-generator`), dynamic runtime `define_subagent`, and declarative `.md` custom agents with isolated toolsets, model overrides, skill mounts, and CLI fast-jump/approve (`Alt+J`, `Ctrl+K`). |
| **PRD-CAP-018** | P1 | **Native Multi-Agent Modes (`/swarm`, `/boost`, `/teamwork`, `/run-workflow`)** | Support: (1) **`/swarm`** (all plans: coordinator + named workers + cross-model `@verifier` + `@monitor` on a shared message board with `inherit`/`share`/`branch` workspaces and live Board/Members/Graph UI); (2) **`/boost`** (paid plans: 3-phase `DeepCoder`/`DeepInvestigator` adversarial verification); (3) **`/teamwork`** (paid plans: 5-path autonomous multi-day project teams with Sentinel/Critic/Auditor gates and exclusive file ownership); and (4) **`/run-workflow`** (all plans: resumable Python multi-agent pipelines). |
| **PRD-CAP-019** | P1 | **Autonomous Goal Loops (`/goal`), Scoping (`/grill-me`) & Learning (`/learn`)** | `/goal` must install a completion-verification stop hook preventing premature exit until objective evidence is verified (while respecting all security permissions); `/grill-me` must conduct single-question interactive alignment interviews with recommended defaults; `/learn` must convert user corrections into reviewable `learning_proposal.md` rules or skills. |
| **PRD-CAP-020** | P1 | **In-Session Timers (`/schedule`) & Persistent Automations (`/automation`)** | Support reactive in-conversation one-shot timers and cron wakeups (`/schedule`), plus persistent background **Automations** (`/automation`) running locally via `sidecar.json` (`"builtin": "schedule"`) or in the cloud (Pro/Ultra/eligible work) with `CRON_TZ` IANA timezones, `+/-10%` (max 15m) load-smoothing jitter, `--reuse-conversation` option, interactive test-run permission capture, and Runs/log delivery diagnostics. |

### 6.6 Remote Execution, Cross-Device Mobility & Headless Integration

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-021** | P1 | **Hosted Remote Agents & E2EE WebRTC Remote Control** | Allow users to run cloud-sandboxed sessions (**Remote Agents** with GitHub OAuth repos, `.agents/environment.json`, `env-setup.sh`, and proxy-injected Network Secrets) or steer their own desktop/CLI workstation over encrypted WebRTC (**Remote Control** via QR pairing, biometric unlock, live browser takeover, and `localhost` HTTP preview). |
| **PRD-CAP-022** | P1 | **Connect Over SSH & Windows WSL Integration** | Antigravity App (`v2.33.0+`) must connect natively to 64-bit Linux SSH hosts (respecting OpenSSH `ProxyJump`, auto-provisioning `~/.antigravity-hub-server/`, supporting persistent remote agents and remote Chrome tunneling) and attach natively to Windows WSL distributions. |
| **PRD-CAP-023** | P0 | **Headless CLI (`agy -p`), Shared Daemon (`agy server`) & ACP (`agy acp`)** | Support scriptable CI/CD runs (`text`, `json`, `stream-json` I/O, `--json-schema` structured output, `--print-timeout`), detachable multi-session local server (`agy server` + `/detach` + `agy agentview`), and standardized Agent Client Protocol stdio integration (`agy acp`). |

### 6.7 Extensibility, Marketplace & Competitor Migration

| ID | Priority | Requirement Title | Product Requirement Description & Acceptance Criteria |
| :--- | :--- | :--- | :--- |
| **PRD-CAP-024** | P0 | **Unified Customization Hierarchy (Rules, Skills, Plugins, Hooks, MCP, Themes)** | Support 5-tier hierarchical discovery across `.agents/` and `~/.gemini/config/` with progressive disclosure (24 KB per-file cap, 20K-token aggregate budget) for Rules (`AGENTS.md`/`GEMINI.md`), open `agentskills.io` Skills (`SKILL.md`), Plugins (`plugin.json` & Agent Plugins Spec `1.0.0`/`1.1.0`), Lifecycle Hooks (`hooks.json`), MCP Servers (`mcp_config.json` with PKCE/DCR/CIMD OAuth), SEP-1865 **MCP Apps** (`ui://` interactive panels), UI Sidecars (`sidecar://` pills), and JSONC **Custom Themes** (with App wallpapers & live CLI reload). |
| **PRD-CAP-025** | P1 | **Curated Agent Marketplace & 1-Click Migration Importers** | Provide an integrated Marketplace (`antigravity-plugins-official` & 140+ `antigravity-plugins-partners` plugins synced across App and CLI) and non-destructive migration tools (`/migrate-agent-settings`, `agy plugin import`, `/migrate-workflows`, `@fbs-to-agy-export`) for **Claude Code**, **Codex**, **Cursor**, **Gemini CLI**, legacy workflows, **Firebase Studio**, and **Jules**. |

---

## 7. Discrete System Lifecycle, Non-Functional, Security & Governance Requirements

### 7.1 Discrete Lifecycle & Operational Requirements (`PRD-LIFE-*`)
* **PRD-LIFE-001 (Guided Onboarding):** First launch on personal accounts must present a 6-role onboarding selector (*Software Engineering*, *Data & Analytics* -> `Software Engineering` layout; *Knowledge Work*, *Science*, *Design*, *Other* -> `Knowledge Work` layout; *Skip* -> `Software Engineering`), starter prompts, competitor migration shortcut, and automatic plan selection when only a single eligible plan exists (`v2.42.0+`).
* **PRD-LIFE-002 (Silent Auto-Update & Version Pinning):**
  * **Antigravity App & Standalone IDE** must auto-update in the background by default via `antigravity-hub-auto-updater-974169037036.us-central1.run.app` and `storage.googleapis.com/antigravity-public/`, controllable via App `Automatic check for updates` and IDE `Update: Mode` (`default`, `manual`, `none`).
  * **Antigravity CLI (`agy`)** must check `antigravity-cli-auto-updater-974169037036.us-central1.run.app` on a **15-minute TTL** (`last_check.timestamp`) serialized by `update.lock`, support manual `agy update`, and honor `AGY_CLI_DISABLE_AUTO_UPDATE=true` for immutable CI/container images.
* **PRD-LIFE-003 (Credential Storage & Keyring Security):** OAuth tokens and secrets must be stored exclusively in OS-native secure keyrings (macOS Keychain, Windows Credential Manager, Linux D-Bus Secret Service) and CLI `settings.json` must enforce atomic `0600` user-only POSIX permissions with corruption backup recovery (`settings.json.corrupted.<timestamp>`).
* **PRD-LIFE-004 (Diagnostics, Feedback & Log Packaging):** Every surface must expose in-product feedback (`/feedback`, **Give Feedback** with optional server log attachment, IDE **Antigravity: Download Logs for Support**, Mobile **Copy debug info**) writing structured logs to OS-standard log paths.

### 7.2 Security, Containment & Enterprise Governance Requirements (`PRD-SEC-*` & `PRD-GOV-*`)
* **PRD-SEC-001 (Deterministic `Deny > Ask > Allow` Permission Engine):** All tool invocations across Global, Project, and Shared scopes must evaluate `action(target)` rules under strict **`Deny > Ask > Allow`** precedence, inspecting shell ASTs/metacharacters (`$(...)`, backticks, env-hijacking variables, PowerShell/cmd chaining), isolating `localhost:<port>` origins, and enforcing anti-CAPTCHA / anti-access-control-bypass behavioral guardrails.
* **PRD-SEC-002 (Kernel/OS-Level Terminal Sandboxing):** Agent shell execution must support OS-native containment via **macOS Seatbelt** (`sandbox-exec`), **Linux `bubblewrap`** (unprivileged user/mount/network namespaces), and **Windows 11 24H2 (Aug 2026+) `AppContainer`**, denying writes outside the workspace and blocking sensitive credential paths (`~/.ssh`, `.env`, `.git-credentials`) while supporting enterprise `sandboxProxy` inspection.
* **PRD-SEC-003 (Workspace Trust / Restricted Mode):** Opening an untrusted repository must automatically engage **Restricted Mode**, blocking workspace `mcp_config.json`, `hooks.json`, workspace custom agents, Python workflows, repo plugin binaries, and repo `.gemini/config.json` environment variables until explicitly trusted (with symlink canonicalization).
* **PRD-GOV-001 (Centralized Admin Policies & Propagation SLA):** Enterprise administrators must be able to enforce organization-wide ceilings on permission presets, non-workspace file access, sandbox enforcement, browser access/JS/URL allowlists, MCP server JSON allowlists (`local_servers`, `remote_servers`), plugin/marketplace enablement (including MDM `admin_settings.json`), `/boost` & `/teamwork`/`/swarm` toggles, Remote Control/Hosted Remote Agents (fail-closed off by default), and allowed models, propagating to active clients within **5 minutes** (or immediately on restart).
* **PRD-GOV-002 (Cloud Compliance, Residency & Network Isolation):** Google Cloud–managed Gemini Enterprise deployments must support `global`, `us`, and `eu` regional endpoints, Workforce Identity Federation (BYOID), VPC Service Controls, regional Private Service Connect (PSC), mTLS endpoints, Cloud Audit Logs with customer-managed encryption keys (CMEK on Cloud Logging buckets), HIPAA BAA eligibility, and DNS/TLS-SNI blocking of consumer endpoints (`daily-cloudcode-pa.googleapis.com`, `aicode.googleapis.com`).
* **PRD-GOV-003 (Privacy, Telemetry & Anti-Abuse Terms):** Managed Workspace, Team, GCP PAYG, and Enterprise accounts must default Telemetry **OFF** (zero training on customer prompts/code). Personal accounts must expose an account-bound `Enable Telemetry` toggle (required ON for consumer 3P Claude usage under 30-day safety retention). Runtime terms and technical guardrails must prohibit extracting Antigravity OAuth tokens or repurposing the runtime as an unauthorized raw model proxy outside sanctioned interfaces (`agy acp`, `agy -p`, official extensions, Python SDK).
* **PRD-NFR-001 (Accessibility & Internationalization):** All desktop, web, mobile, and TUI surfaces must support keyboard-only navigation, Screen Reader mode (optimized terminal/chat ARIA announcements), high-contrast and colorblind-friendly themes (`colorblind-friendly light/dark`, `solarized`), configurable typography/width scaling, and RTL text rendering.
