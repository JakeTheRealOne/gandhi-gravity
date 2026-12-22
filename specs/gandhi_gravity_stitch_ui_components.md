# Gandhi Gravity — Minimal Complete UI Components & Menus Specification for Google Stitch

**Target Tooling:** Google Stitch (`DESIGN.md` Design-System Locking & Multi-Screen Infinite Canvas)  
**Target Product Baseline:** **Gandhi Gravity** v1.0 Open-Source (`Apache-2.0`) Desktop & Remote Control Web Client (covering both `Software Engineering` and `Knowledge Work` layouts; native mobile apps out of scope)  
**Related Specifications:** [gandhi_gravity_prd.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/gandhi_gravity_prd.md) · [gandhi_gravity_fsd.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/gandhi_gravity_fsd.md)

---

## 1. Deduplication Strategy & Stitch Design-System Token Map

> [!TIP]
> **Minimal Primitives, 100% Feature Completeness ("Less Is Better"):**  
> Even after adding Universal BYOK Vault management, full per-model parameter & context editors, local offline runtimes (`Ollama`/`LiteRT-LM`), the `Auto` smart router, pure PAYG cost telemetry, 5-mode atomic checkpointing, Zed-style **Agent Blame**, Claude-style **Multi-Device Remote Control**, and `/review` + `/security-review` finding workflows—every single screen element in **Gandhi Gravity** collapses into **just 18 Canonical Styled Component Primitives (`CMP-01` – `CMP-18`)** and **27 Menu & Popover Inventories (`MNU-01` – `MNU-27`)**. Style-locking these 18 primitives in Google Stitch restyles the entire application with zero visual drift.

### 1.1 Gandhi Gravity Theme Engine Surface & Semantic Tokens (`themes/<id>.json`)

| Token Slot | Role Across All 18 Components | Contrast / Rendering Constraint |
| :--- | :--- | :--- |
| **`background`** & **`foreground`** | Primary center canvas/chat background & primary body prose | `>= 4.5:1` WCAG AA contrast; assistant prose & tool rows sit directly on `background` (or chat wallpaper) with **no opaque bubble**. |
| **`sidebar`** *(+ `sidebarStrong`)* | Left Sidebar (Conversation History Bar), Settings left rail, File tree rail | Separated from center canvas by `1px` translucent `border`. |
| **`card`** & **`cardBorder`** *(+ `*Strong`)* | User prompt bubbles, Composer dock, in-thread Approval/Plan/Review cards, Vault/Model/Marketplace cards, Modals, Floating Menus/Popovers | `12px–16px` container radius with `1px` alpha hairline (`cardBorder`). |
| **`primary`** & **`primaryForeground`** | Primary solid action buttons, active toggles, selected radio indicators, Agent Blame active gutter bar | `>= 4.5:1` WCAG AA contrast. |
| **`codeForeground`** & `bg-muted` (~4%) | Inline code spans & fenced code blocks / terminal blocks | Fenced code uses ~4% translucent tint so `chat` / `chatColumn` wallpapers remain visible behind code. |
| **`link`**, **`success`**, **`warning`**, **`error`** | Links/comment/blame pills (`link`), `Live`/`Fits VRAM`/`Connected`/`0$/tok` (`success`), `>=80%` context threshold/`Medium` finding/`Spend Alert` (`warning`), `Stop` square/`Critical` CWE finding/destructive actions (`error`) | `>= 3:1` accent contrast against `background` and `card`. |
| **`homeGlow`** & **`wallpapers`** (`home`, `chat`, `chatColumn`) | Ambient top/center radial glow on Home; optional SVG/WebP/PNG/JPG wallpapers | When `wallpapers.home` loads, watermark logo hides and greeting gains a frosted pill; Strong contrast adds a `55% background` veil over chat wallpapers. |

### 1.2 Master Deduplication Architecture

```mermaid
flowchart LR
    subgraph Shell["Shell & Chrome (3)"]
        C01["CMP-01 App Shell, Wallpapers & Splitters"]
        C02["CMP-02 Top Chrome, Update & Remote Pill"]
        C08["CMP-08 Inline System, Compaction & Spend Banners"]
    end

    subgraph Atoms["Atomic Controls (3)"]
        C03["CMP-03 Unified Button (6 Variants)"]
        C04["CMP-04 Badge, Chip & Selector Pill (4 Variants)"]
        C05["CMP-05 Input, Parameter Slider & Segmented Toggle (4 Variants)"]
    end

    subgraph ListsAndChat["Sidebar, Composer & Thread (4)"]
        C06["CMP-06 Conversation History & Nav List Row"]
        C07["CMP-07 Composer Dock, Context/Cost Ring & Floating Pill"]
        C09["CMP-09 Chat Turn, Auto Badge, Cost Receipt & Rewind"]
        C10["CMP-10 In-Thread Action, Approval & Review Card (9 Uses)"]
    end

    subgraph Workspaces["Side Panel & Specialty Views (5)"]
        C11["CMP-11 Tabbed Diff, Agent Blame, Code & Artifact Canvas"]
        C12["CMP-12 Selection Toolbar & Region/Line Comment"]
        C13["CMP-13 Browser Chrome, Terminal & Swarm Views"]
        C14["CMP-14 PDF Floating Bar & Media Lightbox"]
        C15["CMP-15 Vault, Model Registry, Store Card & Data Table"]
    end

    subgraph Overlays["Floating HUDs, Modals & Menus (3)"]
        C16["CMP-16 Floating Voice Dock & Toast Stack"]
        C17["CMP-17 Unified Modal & Command Palette (14 Dialogs)"]
        C18["CMP-18 Unified Menu, Popover & Tooltip (27 Menus)"]
    end

    Atoms --> ListsAndChat
    Atoms --> Workspaces
    Atoms --> Overlays
    Shell --> ListsAndChat
    Shell --> Workspaces
```

---

## 2. Minimal Complete Catalog of Styled Components (`CMP-01` – `CMP-18`)

### `CMP-01` — App Shell Frame, Wallpaper Canvas & Split-Pane Dividers
* **Where It Is:** Root desktop / Remote Control web window framing the Left Sidebar, Center Conversation Column(s) (horizontal `Cmd/Ctrl+D` or vertical `Cmd/Ctrl+Shift+D` splits), and Right Side Panel / Overview Panel.
* **Short Description:** Multi-pane responsive workspace grid with layered background art, resizable `1px` splitters, and full-window drag-and-drop dropzone veil.
* **Content & Visual States:**
  * **3-Column + Multi-Split Grid:** Collapsible Left Rail (`sidebar` fill) | 1..N Split Conversation Panes (`background` fill) | Collapsible/Maximizable Right Side Panel.
  * **Home & Chat Wallpaper Layers:** `home` surface (vertical alpha fade `100% -> 0%`, `homeGlow`, open-source Gandhi Gravity watermark emblem when no wallpaper is active); `chat` + `chatColumn` (`text width + 3rem` each side) + optional `55%` Strong-contrast veil.
  * **Resizable Hairline Splitters & Drag-and-Drop Veil:** `1px` `border` lines brightening on hover/drag; translucent dropzone overlay accepting files, folders, `.zip` archives, links, and dragged sidebar threads.

---

### `CMP-02` — Top Window Chrome, Update Pill & Multi-Device Remote Status Bar
* **Where It Is:** Top `36px–44px` header strip spanning (1) Left Sidebar Top Bar, (2) Center Conversation / Full-Page Plugin Header Bar (duplicated per split pane), and (3) Right Side Panel Header Bar.
* **Short Description:** Low-profile window titlebar housing navigation controls, workspace breadcrumbs, live multi-device Remote Control status, the **`Restart to update`** action, and panel toggles.
* **Content & Child Slots:**
  * **Left Sidebar Zone:** OS traffic lights (macOS) | **`Gandhi Gravity`** wordmark + optional `Offline` shield icon when Air-Gapped Mode is active | Sidebar toggle (`[|]`) | Back `<` & Forward `>` buttons | Search magnifying glass (`🔍`).
  * **Center Pane Zone:** Breadcrumb `<project-name or No Project> / <Conversation Title>` (with subtle lock `🔒` icon when title is manually locked) | **`Open IDE`** secondary pill *(Software Engineering layout only)* | Conversation overflow (`⋮`) | Overview toggle | Right Side Panel toggle (`[|]`).
  * **Titlebar System Status & Update Zone (Right):**
    * **`Remote Control · N Devices`** live accent pill (`CMP-03C`, visible whenever outbound Multi-Device Remote Control is active; click opens quick device disconnect/pair popover).
    * **`Restart to update`** pill (`CMP-03C`, stays visible across full-page views and collapses to an icon-only **`Update Available`** button with hover/focus tooltip in narrow windows) + Windows/Linux native window controls.
  * **Right Side Panel Zone:** Horizontal scrollable **Tab Strip** (`CMP-11`) + `+` New Tab button + Maximize/Restore (`⤢`) + Collapse Side Panel (`[|]`).

---

### `CMP-03` — Unified Action Button Primitive (6 Shared Style Variants)
* **Where It Is:** Reused across every bar, card, vault form, review gutter, toolbar, dialog, and empty state.
* **Short Description:** Single button design family with 6 strict visual variants covering all 45+ interactive triggers in the app.
* **Variants, Locations & Content:**
  1. **Variant A — Primary Solid Pill (`primary` fill, `primaryForeground` bold label, optional leading icon / trailing `↵`):**
     * *Instances:* `Proceed` (Implementation Plan), `Submit ↵` (`/grill-me` card), `Add Comment`, **`Apply Fix`** / **`Apply All Safe Fixes`** (`/review` & `/security-review` finding cards), **`+ Add Key`** / **`Save Model`** / **`Pull & Run Locally`** (Vault & Local Runtimes), **`Restore Checkpoint`** (5-Mode Checkpoint modal), `+ Add` / `Enable` (Plugins & Automations), `Run now`, `Create` / `Trust` / `Replace` / `Commit` / `Pair Workstation`.
  2. **Variant B — Secondary Surface / Outline Pill (`card` fill, `cardBorder` `1px` stroke):**
     * *Instances:* `+ New Conversation` (Left Sidebar), `Open IDE`, `Review` (file changes bar), **`Run /review`** & **`Run /security-review`** (`Review` pane header quick actions), **`Compact Now`** (Context popover & threshold banner), **`Test Key`** / **`Sync Models`** (Vault & Model Registry), `Details` / `+ Create` / `See more` (Plugins), `Open the Swarm UI`, `Fix with Agent` (failed MCP server), `Ask /btw Why` (Agent Blame popover), `Download` / `Reveal`, `Skip` / `Cancel`.
  3. **Variant C — Accent Lifecycle & Connection Pill (tinted semantic accent surface + status dot/icon):**
     * *Instances:* **`Restart to update`** (and collapsed **`Update Available`** icon) in top titlebar; **`Remote Control · N Devices`** live outbound bridge pill in top titlebar.
  4. **Variant D — Ghost / Icon-Only Square (`28×28px` / `32×32px`, `6–8px` radius):**
     * *Instances:* Window nav (`<`, `>`, `[|]`, `🔍`), Sidebar `Customize` sliders, Project hover (`+`, `⚙`, `⋮`), Composer `+` attach & `🎤` dictate mic, Turn footer (`Copy`, `👍`, `👎`, `Fork`, **`↺ Checkpoint / Rewind`**), `Review`/`Files` **`Agent Blame` gutter toggle**, Browser toolbar (`←`, `→`, `↻`, Element Picker, `🔊/🔇` mute, `⋮`), Side Panel (`≡` outline, `⤢` maximize, `×` close).
  5. **Variant E — High-Contrast Circular Trigger (`32×32px` `9999px` circle):**
     * *Instances:* Composer **`Send (↑)`**, Composer **`Start Voice Mode`** (waveform + sparkle), and Floating **`Scroll to Top (↑)`** button in long threads.
  6. **Variant F — Destructive / Stop Action (`error` red accent):**
     * *Instances:* Composer **`Cancel / Stop`** (red square `■` in dark circle), **`Revoke Device`** (Remote Control), **`Delete Key`** (Vault), `Delete` / `Remove` / `Discard Changes` / `Stop SSH Server`.

---

### `CMP-04` — Status Badge, Context Chip & Selector Trigger Pill (4 Variants)
* **Where It Is:** Sidebar rows, Composer selector strip & attachment tray, Turn headers, `/review` & `/security-review` cards, Vault/Local Runtime cards, Swarm header, and Marketplace cards.
* **Short Description:** Compact pill/tag family conveying routing/hardware/security status, attached entities, dropdown triggers, and starter suggestions.
* **Variants, Locations & Content:**
  1. **Variant A — Semantic Status, Routing, VRAM & Security Badge:**
     * *Instances:* **`Auto -> <provider>/<model>`** turn routing badge; **`Local · $0.00`** & **`Fits in VRAM (14.2 / 24 GB)`** / `Partial CPU Offload` hardware badges (`success`/`warning`); **`Critical` / `High` / `Medium` / `Low` / `CWE-89` / `OWASP A03`** (`/review` & `/security-review` severity badges); `Connected · Direct` / `Connected · Relayed` (Remote Control); `Live` (Swarm); `Key Valid (142ms)` / `Needs review` / `Sign in required`; GitHub PR status pills; file diff counters (`M`/`A`/`U`/`D`/`R`, `+38 -4`).
  2. **Variant B — Entity Reference, Attachment, Comment & Blame Chip:**
     * *Instances:* Inline `@file`, `@folder`, `.zip`, `@rule`, `@conversation` chips; queued media/PDF/audio chips; quoted line-range chips (`#L13-17`); leading slash-command badge (`plan`, `review`, `security-review`); clickable blue **`N Comments`** chip in Composer; compact **`AI · Turn #4`** gutter chip in **Agent Blame** mode.
  3. **Variant C — Dropdown Selector Trigger Pill (leading icon + active label + `v`/`^` chevron):**
     * *Instances:* Pre-composer Host pill (**`This Workstation v` / `Paired: <host> v` / `SSH: <host> v`**), Project pill (`No Project v` / `<project> v`), Branch/Worktree pill (`main v`); Bottom-composer Model & Context pill (**`✦ Auto ^`** or **`✦ Sonnet 5.5 · High · 512K ^`**) and Permission Preset pill (`🔒 Request Review ^` / `Auto ^` / `Turbo ^`).
  4. **Variant D — Frosted Greeting & Starter Prompt Suggestion Chip:**
     * *Instances:* Home **Greeting Pill** (frosted glass over Home wallpaper) and 1-click **Starter Prompt Chips** (Home & Plugin Detail modals).

---

### `CMP-05` — Form Input, Parameter Slider & Segmented Control Primitive (4 Variants)
* **Where It Is:** Local Vault & Model Parameter Drawer, Context Popover, Command Palette, Built-in Browser toolbar, Plugins/Settings headers, and Shortcut Recorder.
* **Short Description:** Standardized inputs, precision numeric/token sliders, segmented mode switchers, and shortcut recorders.
* **Variants, Locations & Content:**
  1. **Variant A — Text, Masked Key, URL & Search Input Field:**
     * *Instances:* Masked Vault API Key input (with show/hide eye toggle & custom Base URL / HTTP Header key-value fields); Command Palette search; `Search settings` & `Search models/plugins...`; In-page `Cmd/Ctrl+F` Find bar (`Match Case`, `Whole Word`, `Regex`); Built-in Browser **Address Bar** (security lock + URL + thin top progress bar); Folder path input (autocorrect off).
  2. **Variant B — Segmented Pill Toggle (`2–3` mutually exclusive options in recessed track):**
     * *Instances:* Compaction Policy (**`Auto %` | `Ask` | `Manual Off`**); Thinking Mode (**`Off` | `Effort Level` | `Token Budget`**); Remote Control Transport (**`LAN / Tailscale` | `Community Relay` | `Self-Hosted`**); Plugins (`Marketplace` | `Installed`); File/Notebook (`Preview` | `Raw`); Diff (`Unified` | `Split`); Swarm (`Board` | `Members` | `Graph`); Settings (`Queue` | `Send Immediately`, `Enter` | `Cmd+Enter`, `System` | `Light` | `Dark`).
  3. **Variant C — Precision Numeric Slider, Toggle Switch & Radio Row:**
     * *Instances:* **Effective Context Size Slider** (`4K` – `2M` logarithmic stops with token input box); **Auto-Compact Threshold Slider** (`50%` – `95%`); **Thinking Token Budget Slider** (`1K` – `128K`); Sampling sliders (`Temperature 0.0–2.0`, `Top-P`); optional **Spend Cap USD Inputs** (`Per-Turn $`, `Session $`, `Daily $`); standard boolean pill switches & Permission Preset radios.
  4. **Variant D — Shortcut Keystroke Recorder Box:**
     * *Instances:* `Settings > Keyboard Shortcuts` interactive capture pill with conflict detection.

---

### `CMP-06` — Conversation History Bar & Hierarchical List Row Primitive
* **Where It Is:** **Left Sidebar (Conversation History Bar)** (`Cmd/Ctrl+B`), Overview Panel launcher & inventory lists, Command Palette result list, Queued Messages reorderable list, Workspace `Files`/`Folders` tree, and Settings left rail.
* **Short Description:** Collapsible section-grouped navigation rail and multi-state list row synced live with `gg` CLI via the unified local store.
* **Content & States (Conversation History Bar Detail):**
  * **Top Navigation Stack:** `+ New Conversation` (`CMP-03B`), `Automations` row, collapsible `Plugins` section.
  * **History Section Header:** Group label (`Pinned`, `Running`, `Needs You`, `Idle`, or Project names / `Not in Project`) + **`Customize Sidebar`** sliders button (`MNU-02`).
  * **Project Group Header Row:** Repo/folder icon + Project title + hover quick-actions (`+` new conversation / SSH host, `⚙` project settings, `⋮` project menu).
  * **Conversation Row (`36–44px` height, drag-to-reorder & drag-to-project):**
    * *Primary Line:* Status indicator (`Unread` dot, `Running` spinner, `Needs You` amber dot, `Archive` icon) + truncated title (with optional `🔒` manual title-lock state) + right-aligned timestamp (`now`, `19m`, `2h`).
    * *Optional Subtitle Line:* Folder icon + project · Git branch icon + branch/worktree · optional subtle session cost (`\$0.12` or `Local`).
    * *States:* Idle, Hover (reveals `Archive` & `⋮` `MNU-04`), Selected/Active (`#222429` pill), Dragging.
  * **Bottom Sticky Footer:** `Vault & Models` quick status indicator + `Settings` (`⚙`) row.

---

### `CMP-07` — Composer Dock, Context/Cost Ring & Floating Maximized Pill
* **Where It Is:** Centered on Home screen, docked at the bottom of every Conversation pane, and collapsed as a floating pill at the bottom of Maximized Side Panels (`Cmd/Ctrl+Shift+M`).
* **Short Description:** Prompt authoring workstation featuring multi-device host targeting, reorderable queued messages, universal model/context controls, and live context + PAYG token cost telemetry.
* **Content & Child Zones:**
  1. **Pre-Composer Context Bar (Home / New Thread):** Host Switcher pill (`This Workstation v` / Paired Remote Host / SSH Host), Project pill (`No Project v`), Combined Git Branch/Worktree pill (`main v`).
  2. **Staged Context, Reorderable Queue & Docked Prompt Tray:** Drag-to-reorder **Queued Mid-Turn Messages** strip (with inline edit / `Steer Now` promote action), attachment/quote chips, blue `N Comments` chip, and docked `/grill-me` or Tool Approval cards (`CMP-10`).
  3. **Multiline Prompt Textarea:** Zero-loss per-tab draft persistence; placeholder `"Ask anything, @ to mention, / for actions"`.
  4. **Bottom Control Toolbar:**
     * *Left:* `+` Attach button, Model/Router/Context pill (**`✦ Auto ^`** or **`✦ <Model> · <Effort> · <ContextCap> ^`**, `Cmd/Ctrl+/`).
     * *Right:* Permission preset pill (`🔒 Request Review ^`), **Circular Context & PAYG Cost Ring** (`16–20px` progress ring tracking `%` of user's Effective Context Size + subtle live session cost label e.g. `\$0.04` or `Local`; turns amber at user's compaction threshold; click opens `MNU-14`), Dictation Mic (`🎤`), circular **Voice Mode** button, circular **Send (`↑`) / Stop (`■`)** button.
  5. **Collapsed Variant — Floating Maximized-Panel Composer Pill:** Compact floating bar over maximized side panels showing live agent progress, unread replies, and saved draft state.

---

### `CMP-08` — Inline System, Compaction & Spend Circuit-Breaker Banner Strip
* **Where It Is:** Directly below Top Window Chrome, below Conversation Header, or directly above the Composer Dock.
* **Short Description:** Slim, non-modal horizontal alert bar for lineage, user-governed compaction prompts, optional spend circuit breakers, and workspace notices.
* **Instances & Content:**
  * **Compaction Threshold Prompt Banner** *(when Compaction Mode = `Ask` or `Manual` at `>=90%`)*: `"Context reached 85% of your 256K ceiling"` + **`Compact Now`**, **`Partial Compact...`**, or **`Expand Ceiling`** buttons.
  * **Optional Local Spend Cap Pause Banner:** `"Paused: reached your $2.00 session spend cap ($2.01 used)"` + **`Resume (+$2.00)`** or **`Switch to Local Model`** buttons.
  * **Forked Conversation Lineage Banner:** `"Forked from <Parent>"` + **Return to original** / **Compare side-by-side**.
  * **Air-Gapped Offline / Missing Folders / Workspace Trust Restricted Mode / Release Notice Banners.**

---

### `CMP-09` — Conversational Turn, `Auto` Badge, Cost Micro-Receipt & Checkpoint Trigger
* **Where It Is:** Center Chat Thread scrolling feed.
* **Short Description:** Clean turn hierarchy combining user prompt cards, collapsible trajectories, transparent model-routing & token-cost receipts, frameless Markdown prose, and 1-click 5-mode turn checkpointing.
* **Content & Layout Variants:**
  * **User Turn Card:** Rounded `card` bubble; leading slash-command badge (`plan`, `review`, `security-review`); prompt text; `@mention` chips; **`↺ Checkpoint`** hover icon.
  * **Agent Turn Header & Work Trajectory:**
    * *Software Engineering:* Collapsible accordion (`"Worked for 9s · 4 steps v"`) + transparent model badge (`Auto -> claude-sonnet-5.5` or `ollama/qwen3-coder:32b`).
    * *Knowledge Work:* Single transient live progress phrase cleared upon completion.
  * **Live Checklist Widget (`update_steps`):** 3–12 step progress checklist.
  * **Assistant Response Surface:** Frameless GFM Markdown, alerts, tables, KaTeX math, Mermaid diagrams, ~4%-tinted code blocks, and `sidecar://` UI plugin pills.
  * **Turn Footer Bar:** `Copy`, `👍`, `👎`, `Fork Conversation`, **`↺ Checkpoint / Rewind`** (`MNU-26` — 5-mode atomic file/chat restore & partial compaction), timestamp, and subtle **PAYG Token/Cost Receipt** (`12.4k in · 1.8k out · 9.1k cached · \$0.031` or `Local · 54 tok/s · \$0.00`).

---

### `CMP-10` — In-Thread Action, Approval & Code/Security Review Card (9 Shared Uses)
* **Where It Is:** Embedded inline in the Center Chat Thread or docked above the Composer input.
* **Short Description:** One unified elevated card shell (`card` fill + `cardBorder` + header + body + CTA footer) powering all 9 structured agent-user workflows.
* **All 9 Card Instances Sharing This Exact Style:**
  1. **Code & Security Review Report Card (`/review` & `/security-review`):** Shield/diff icon + summary (`1 Critical [CWE-89], 2 Medium, 1 Nit`) + expandable finding rows (`file:line`, severity & CWE/OWASP pills, taint/logic explanation, inline replacement diff preview) + **`Open in Review Pane`**, **`Apply Fix`**, and **`Apply All Safe Fixes`** buttons.
  2. **Implementation Plan Card (`/plan`):** Summary + **`Proceed`** gate button.
  3. **Artifact / Walkthrough Opener Card:** Opens rendered document/media in Side Panel.
  4. **File Changes Summary Card:** `"N files changed +X -Y"` + **`Review`** button.
  5. **Tool / Command / Upload / Download Approval Card:** Raw `action(target)` rule editor + `Show tool arguments` in SE vs plain-language summary in KW (mirrored live across paired Remote Control devices).
  6. **Interactive `/grill-me` / `ask_question` Card:** Numbered choices (`(Recommended)` first + `Other` write-in) + `Skip` & `Submit ↵`.
  7. **Live Subagent & Swarm Card:** Status + `Follow` / `Stop` + **`Open the Swarm UI`**.
  8. **Scheduled Automation Card:** Schedule + timezone + model + inline **`Enable`**.
  9. **Community `<plugin-card>` & MCP Auth Card:** Plugin summary + `+ Add` / `Sign in` / `Open`.

---

### `CMP-11` — Tabbed Side-Panel Workspace: Diff, Agent Blame, Inline Review, Code & Artifacts
* **Where It Is:** Right Side Panel (`Cmd/Ctrl+Shift+B`) across `Review`, `Files`/`Folders`, and `Artifact` tabs.
* **Short Description:** Multi-tab code, diff, provenance, and document canvas integrating `/review` & `/security-review` gutter cards, **Agent Blame** causal lineage bars, lightweight inline file editing, and artifact outlines.
* **Content & Sub-Views:**
  * **Side-Panel Tab Bar:** Closable tabs (`icon` + `title` + `×`; Browser tabs add `🔊/🔇` mute) + `+` New Tab launcher.
  * **Review / Diff Sub-View:**
    * *Toolbar:* Scope & file picker (`Uncommitted`, `Branch`, `Stacked`, `Agent Edits`, `For Turn`), `Unified | Split` toggle, **`Agent Blame` toggle (`Cmd/Ctrl+Shift+G`)**, **`Run /review`** & **`Run /security-review`** quick buttons, Stage/Unstage/Discard, **`Commit`**.
    * *Canvas:* Word/character diff highlights, gutter `+` comment trigger, inline **Finding Cards** anchored to flagged lines (`Critical`/`CWE` badge + `Apply Fix`), and color-coded **Agent Blame Gutter Bars** showing which AI turn/model authored each hunk (clicking opens `MNU-27`).
  * **Files / Folders, Micro-Editor & Notebook Sub-View:** Directory tree + breadcrumb + `Preview | Raw | Edit` toggle (lightweight syntax-highlighted editing with `Cmd/Ctrl+S` save so users don't need an external IDE for quick tweaks) + **`Agent Blame` gutter toggle** + binary `Download`/`Reveal` fallback.
  * **Artifact Reader Sub-View:** Title + collapsible **Heading Outline Drawer (`≡`)** + `Proceed` + `⋮` Export menu (`Export as PDF`, `Export Artifact`).

---

### `CMP-12` — Contextual Selection Toolbar & Region/Line Comment Composer
* **Where It Is:** Floats over selected text, over dragged Image Bounding Boxes, over Built-in Browser Element Picker targets, and inline below commented lines.
* **Short Description:** Unified quoting and annotation micro-UI feeding the Composer's `N Comments` chip.
* **Content:** Floating Selection Pill (`Quote`, `Comment`, `Side question`, `Add to Chat`); Drag-to-Select Image Region rectangle with cropped thumbnail; Inline Comment Composer Card (`textarea`, `Cancel`, `Add Comment`).

---

### `CMP-13` — Specialty Tool Viewports: Built-in Browser, Terminal, Swarm, `/btw` & MCP Apps
* **Where It Is:** Dedicated tabs inside the Right Side Panel (and inline widget frames in Chat).
* **Short Description:** Tool chrome wrapping Chromium webviews, configured shells, multi-provider Swarm boards, forked `/btw` threads, and SEP-1865 MCP Apps.
* **Content:** (1) **Built-in Browser** (nav bar, security/URL bar + loading line, Find, Element Picker -> `Add to Chat`/Comment, `⋮`); (2) **Integrated Terminal** (uses user's configured `pwsh 7`/`bash`/`zsh`/`wsl` shell); (3) **Swarm Live Panel** (`Board | Members | Graph`, where `Members` allows assigning different BYOK/Local models per worker live); (4) **Side Question (`/btw`)** (used both for selection queries and **Agent Blame** *"Ask `/btw` why"* investigations); (5) **Generative UI & MCP App CSP `<iframe>`**.

---

### `CMP-14` — Media Overlay Chrome: PDF Floating Toolbar & Full-Screen Lightbox
* **Where It Is:** Overlaid in the Built-in PDF Viewer tab and full-window over any clicked image/video.
* **Short Description:** Translucent floating PDF controls (thumbnails, `< 1/12 >`, `- 100% +`, fit) and cursor-anchored pinch-zoom/pan media lightbox.

---

### `CMP-15` — Vault, Model Registry, Local Runtime, Store & Settings Cards/Tables
* **Where It Is:** `Settings > Agent` (`Local Vault`, `Models & Parameters`, `Local Runtimes`, `Router & Cost`), `System > Remote Control`, `Plugins` (`Marketplace` & `Installed`), `Automations`, and Onboarding cards.
* **Short Description:** Unified card-grid and structured table layout powering provider key management, model parameter tuning, local GPU runtimes, plugin catalogs, and cron automations.
* **Content Variants:**
  * **Encrypted Vault Provider Card:** Provider logo (`OpenRouter`, `Anthropic`, `OpenAI`, `Gemini`, `Custom HTTP`, etc.), masked key label (`sk-or-...9f2a`), latency health badge (`142ms OK`), custom Base URL badge, `Test`, `Edit`, `Rotate`, `Delete`.
  * **Model Registry Table & Parameter Row:** Search/filter by provider/capability + `Sync Catalog` button; rows showing Model Name, Provider Key, Effective Context (`512K / 1M`), Default Thinking/Effort (`High · 16K budget`), Pricing (`\$3 / \$15`), Enable toggle, and `Configure` trigger (opens `CMP-17 #4b`).
  * **Local Runtime & Hardware Card:** Detected GPU/Unified Memory header (`NVIDIA RTX 4090 · 24 GB VRAM` / `Apple M4 Max · 64 GB`), connected local servers (`Ollama`, `LiteRT-LM`, `LM Studio`, `vLLM`), model cards with `Fits in VRAM` badge + `Pull / Start`, and `Max Concurrent Local Requests` governor.
  * **Multi-Device Remote Control Card:** Outbound E2EE toggle, Transport switcher (`LAN/Tailscale | Community Blind Relay | Self-Hosted URL`), 1-time Pairing URI & QR code, and **Connected Workstations & Browsers Table** (`Device Name`, `Direct`/`Relayed` badge, last active, `Revoke`).
  * **Marketplace Spotlight Hero + 3-Column Plugin Grid Cards + Automations (`Scheduled | Always on | Paused`) Table.**

---

### `CMP-16` — Floating HUDs: Live Voice Call Dock & Collapsible Toast Stack
* **Where It Is:** Floating above workspace (Live Voice Dock showing active cloud or offline local Whisper/Piper engine + waveform + Mute Mic/Speaker + Speed + End) and anchored bottom-right (8-second Notification Toast Stack collapsing into a hover-expandable deck).

---

### `CMP-17` — Unified Modal Dialog & Command Palette Shell (14 Shared Dialogs)
* **Where It Is:** Centered over a dimmed animated window backdrop.
* **Short Description:** Single modal architecture (header + scrollable body with overflow fade masks + sticky action footer) powering all 14 dialogs:
  1. **Command Palette (`Cmd/Ctrl+K`, `P`, `Shift+K`, `Shift+P`, `Alt+,`)**
  2. **Two-Pane Settings Modal (`Cmd/Ctrl+,`):** Left rail (`Search settings`, `PREFERENCES`, `AGENT` [`Local Vault`, `Models & Parameters`, `Local Runtimes`, `Router, Context & Cost`, `Checkpoints & Blame`, `Permissions`, `Browser`], `SYSTEM` [`Remote Control & SSH`], `Projects > <name>`, `Report Issue / Logs` footer — zero SaaS account bloat) + Right content cards.
  3. **Plugin / Skill Detail Modal** (`Overview | Skills | MCP | Agents | Rules`)
  4. **Zero-Account Local-First Onboarding Flow & Edit Key / Model Parameters Modal:**
     * *Onboarding Step 1:* Connect Local Runtime (`Ollama`/`LiteRT-LM` 1-click detect) **or** Add BYOK Key to Local Vault (`OpenRouter`, `Anthropic`, `OpenAI`, `Gemini`, `Custom`) **or** `Skip (Configure Later)`. *Step 2:* 6-Role Layout Picker (`Software Engineering` vs `Knowledge Work`) + Competitor Settings Import button.
     * *Edit Key & Model Parameters Modal:* Full editor for Key Label, Base URL, Custom Headers, Model Slug, Max vs Effective Context Slider, Max Output, Temperature/Top-P, Thinking Mode (`Off | Effort | Token Budget`), Enabled Effort Levels, Capability checkboxes, and Input/Output/Cache Token Pricing.
  5. **Create Project, Pair Remote Workstation & Connect to SSH Host Modal**
  6. **Custom Folder Picker Modal**
  7. **Commit Changes Modal (Review Pane, with optional `Attach Agent Blame Git Note` checkbox)**
  8. **5-Mode Atomic Checkpoint Restore & File Diff Preview Modal:** Displays turn timestamp, prompt, scrollable file-diff preview of workspace changes since that shadow tree, and the 5 explicit restore/partial-compaction radio choices + `Confirm`.
  9. **Review Permissions & Plugin Shell Hooks Confirmation Modal**
  10. **Plugin Conflict Resolution (`Replace`) Modal**
  11. **Attachment Size Warning Modal**
  12. **Queued Review Comments Modal**
  13. **Add / Configure MCP Server Modal & Browser In-Page `prompt()` Modal**
  14. **Open-Source Diagnostic Bundle / Issue Modal (`/feedback`) & Workspace Trust Modal**

---

### `CMP-18` — Unified Floating Menu, Rich Popover & Tooltip Primitive
* **Where It Is:** Anchored to any trigger pill, `@`/`/` caret, turn `↺` button, **Agent Blame** gutter bar, right-click target, or hover pill.
* **Short Description:** Single elevated floating surface (`card` fill, `cardBorder` `1px` stroke, `10–12px` radius, soft shadow) supporting Action/Picker Lists, Rich Telemetry/Provenance Popovers, and Compact Info Tooltips across all 27 menus in Section 3.

---

## 3. Complete Catalog of App Menus, Context Menus & Rich Popovers (`MNU-01` – `MNU-27`)

All 27 menus and popovers share the **`CMP-18` Unified Floating Menu, Rich Popover & Tooltip Primitive** (native OS chrome only on `MNU-01`).

### 3.1 System, Window Chrome & Sidebar Menus

| Menu ID & Name | Where It Is / Trigger | Short Description | Complete Content (Items, Submenus & Shortcuts) |
| :--- | :--- | :--- | :--- |
| **`MNU-01` Application Menu Bar & OS System Tray Menu** | Native OS top menu bar & system-tray icon (`Keep in menu bar`; left-click focuses window on Win/Linux) | Native lifecycle, offline toggle, Remote Control quick toggle, zoom, and signed update checks. | **App/File:** `New Conversation (Cmd/Ctrl+N)`, `Toggle Air-Gapped Offline Mode`, `Check for Updates...` / `Restart to Update`, `Settings (Cmd/Ctrl+,)`, `Quit`. **Edit:** `Undo`, `Redo`, `Cut`, `Copy`, `Paste`, `Find (Cmd/Ctrl+F)`. **View:** `Toggle Sidebar (Cmd/Ctrl+B)`, `Toggle Side Panel (Cmd/Ctrl+Shift+B)`, `Toggle Agent Blame (Cmd/Ctrl+Shift+G)`, `Toggle Terminal (Cmd/Ctrl+J)`, `Toggle Overview (Cmd+Opt+O / Ctrl+Alt+O)`, `Zoom In/Out/Reset`. **Tray Menu:** `Open Gandhi Gravity`, running daemon/remote-control status, `Pause Remote Control`, `New Conversation`, `Quit`. |
| **`MNU-02` Customize Sidebar Menu** | Left Sidebar (Conversation History Bar) -> sliders icon beside list header | Configures filtering, sorting, grouping, and subtitle metadata in the unified App+CLI history rail. | **Filter:** `Only Unread`, `Only Archived`, `Only Automations`. **Sort:** `Last Updated`, `Last Prompt`, `Worktree`, `Manual Order` *(drag-and-drop)*. **Grouping / Display:** Group by Status (`Pinned`, `Running`, `Needs You`, `Idle`) vs Group by `Projects`; Toggle **Conversation Subtitles** (`project · branch · session cost`). |
| **`MNU-03` Conversation Header Overflow Menu (`⋮`)** | Center Pane Top Bar -> `⋮` button | Thread actions, title locking, splitting, checkpoint inspection, and branching. | `Rename & Lock Title` / `Unlock Title`, `View Checkpoints (/rewind)`, `Fork >` (`Fork in Current Folder`, `Fork in New Git Worktree`), `Move to Project >`, `Pin / Unpin (Cmd+Opt+P / Alt+Shift+P)`, `Split Right (Cmd/Ctrl+D)`, `Split Down (Cmd/Ctrl+Shift+D)`, `Archive (Cmd+Opt+A / Ctrl+Alt+A)`, divider, destructive `Delete`. |
| **`MNU-04` Sidebar Conversation Row Context Menu** | Left Sidebar -> right-click or hover `⋮` on any conversation row | Quick thread organization from the Conversation History Bar. | `Pin / Unpin`, `Rename (Locks Title)`, `Fork >`, `Move to Project >`, `Split Right`, `Archive / Unarchive`, divider, destructive `Delete`. |
| **`MNU-05` Sidebar Project Header `+` & `⋮` Menus** | Left Sidebar -> hover `+` or `⋮` on `Projects` header or Project row | Creates local, paired-workstation, or SSH projects. | **`+` Menu:** `New Conversation in Project`, `New Project...`, `Pair Remote Workstation...`, `SSH Host...`. **Project `⋮` Menu:** `New Conversation`, `Open in IDE` *(SE only)*, `Project Settings`, `Stop SSH Server...`, `Remove Project`. |

### 3.2 Composer, Model/Context Control & Routing Menus

| Menu ID & Name | Where It Is / Trigger | Short Description | Complete Content (Items, Submenus & Shortcuts) |
| :--- | :--- | :--- | :--- |
| **`MNU-06` Host & Multi-Device Switcher Menu** | Above Home/New Composer & Titlebar Remote Pill -> `[monitor] This Workstation v` (`Cmd/Ctrl + .`) | Targets local machine, another paired user workstation (outbound E2EE Remote Control), or an SSH host. | `This Workstation` (*"Local files, Vault & sandboxes"* + `✓`), **Paired Remote Workstations** (`<workstation-name>` · `Connected · Direct` / `Relayed` / `Offline` + `Pair New Workstation...`), divider, `SSH Hosts >` (`~/.ssh/config` hosts + `Connect to SSH Host...`). |
| **`MNU-07` Project Selector Menu** | Above Home/New Composer -> `No Project v` / `<project> v` (`Cmd/Ctrl + ;`) | Binds conversation to a project on the selected workstation or a scratch folder. | Fast-virtualized search filter, `No Project` (standalone scratch), Project list on active host, divider, `+ New Project...`. |
| **`MNU-08` Combined Git Branch & Worktree Menu** | Above Home/New Composer *(Software Engineering, Git repos)* -> `<branch> v` | Selects Git branch and `Local` vs isolated `New worktree` execution. | Inline `Search branches...` *(shown when `> 15` branches)*, `Local` vs `New worktree` toggle, Branch list (`✓` active or detached HEAD SHA), `+ Create branch / worktree`. |
| **`MNU-09` Composer `+` Attachment Menu** | Bottom-left of Composer -> `+` icon button | Attaches local files, folders, audio/video/PDFs, or `.zip` archives (streams over E2EE when on a paired Remote host). | `Attach Files...` (code, images, PDFs, Office docs, audio up to 20 MiB, `.zip`), `Attach Folder...` (`CMP-17 #6` Folder Picker). |
| **`MNU-10` `@` Context Mention Autocomplete Menu** | Composer textarea -> typing `@` | Fuzzy picker injecting context chips into the prompt. | `Files`, `Folders`, `Rules` (`@rules:`), `Skills`, `Conversations` (`@conversation:`), `Subagents`, `Terminals`, `MCP Resources / Tools`. |
| **`MNU-11` `/` Slash Command & Skill Menu** | Composer textarea -> typing `/` | Typeahead launcher for all built-in workflows (including `/review`, `/security-review`, `/blame`, `/vault`) and skills. | `/plan`, **`/review`** (`--stack`, `--fix`), **`/security-review`** (`--fix`), **`/blame`**, `/rewind`, `/compact`, `/context`, `/cost`, **`/vault`**, **`/local-models`**, `/grill-me`, `/goal`, `/swarm`, `/automation`, `/run-workflow`, `/browser`, `/schedule`, `/teamwork`, `/boost`, `/btw`, `/guide`, `/learn`, `/customizations`, `/plugin`, `/theme`, `/generative_ui`, `/mcp-app-development`, `/migrate-agent-settings`, `/feedback`, plus enabled `/<skill-name>` entries. |
| **`MNU-12` Universal Model, `Auto` Router & Parameter Quick-Menu** | Bottom-left of Composer -> `✦ Auto ^` or `✦ <Model> · <Effort> · <Context> ^` (`Cmd/Ctrl + /`) | Selects **`Auto`** smart router, `Orchestrator`, any BYOK Vault model, or any Local Runtime model—with live inline effort, thinking, and context overrides. | **Search & Filter Bar:** Search across all synced providers + `All \| Cloud BYOK \| Local ($0)` filter tabs. **Pinned Meta-Routers:** **`✦ Auto (Smart 4-Slot Router)`** (with hover/gear showing mapped `Fast`/`Coding`/`Reasoning`/`Local` models) and **`Orchestrator`** (`Planner` + `Executor`). **Grouped Model List (by Provider & Local Runtime):** Model name, pricing (`\$3/\$15` or `Local · Fits VRAM`), max context badge. **Inline Active-Model Controls Footer:** **Thinking Mode & Effort** pills (`Off` \| `Low` `Med` `High` `XHigh` `Max` \| `Budget: 16K`), **Session Context Ceiling** quick slider (`32K`..`Model Max`), `+ Add Key / Sync Models` & `Edit Model Parameters...` (`CMP-17 #4b`). |
| **`MNU-13` Permission Preset Picker Menu** | Bottom-right of Composer -> `🔒 Request Review ^` pill | Sets execution autonomy/sandbox boundary for the active conversation. | `Request Review` (*"Sandboxed commands auto-run; ask outside sandbox"*), `Auto` (*"Auto-approve safe reversible commands & edits"*), `Turbo` (*"Unrestricted execution"*), divider, `From settings` (reset override). |
| **`MNU-14` Context Ceiling, Compaction & PAYG Cost Rich Popover** | Bottom-right of Composer -> clicking the circular **Context & Cost Ring** | Full user control over active context window size, auto-compaction policy, and live PAYG token/USD spend telemetry. | **Context Window Control Section:** `% used` (`81.2K / 256K effective · 1M max`), 3-segment bar (`Instructions & Pinned Rules`, `Conversation`, `Free`), live **Effective Context Ceiling Slider** (`4K` – `Model Max`), **Compaction Policy Switcher** (`Auto at 85%` slider \| `Ask` \| `Manual Off`), and **`Compact Now`** button. **PAYG Cost Ledger Section:** Turn & Session token counts (`Input`, `Output`, `Reasoning`, `Cache Read` hit `%`), live estimated USD cost (`\$0.042` or `Local · \$0.00`), and quick toggle for **Optional Session Spend Cap (`$`)**. |
| **`MNU-15` Queued Review Comments Hover Popover** | Above Composer -> hovering/clicking blue **`N Comments`** chip | Previews inline file, diff, artifact, and cropped image-region comments queued for next turn. | File-grouped comment rows (`file#L42` or cropped image region + text + `Edit` / `×`), `View All` modal button. |

### 3.3 Checkpointing, Agent Blame, Side Panel & Review Menus

| Menu ID & Name | Where It Is / Trigger | Short Description | Complete Content (Items, Submenus & Shortcuts) |
| :--- | :--- | :--- | :--- |
| **`MNU-16` Overview `Customize Sections` Menu** | Right Overview Panel header -> sliders icon *(Software Engineering)* | Toggles collapsible sections in the Overview panel. | Checkboxes: `Subagents`, `Background Tasks`, `Goals`, `Pull Requests`, `Artifacts`, `Documents`, `Links`, `Modified Files`, `Uploads`, `Skills Used`. |
| **`MNU-17` GitHub Pull Request Hover Card** | Overview (`Pull Requests`) or Chat -> hovering PR status pill | Live summary card for linked pull requests. | Repo & PR `#`, title, status (`Open`/`Draft`/`Merged`), CI status, `head -> base`, `Open PR` / `Run /review on PR`. |
| **`MNU-18` Artifact Viewer `⋮` Export Menu** | Side Panel Artifact tab header -> `⋮` button | Copies or exports rendered Markdown/HTML artifacts. | `Copy Content`, `Copy Path`, `Export Artifact`, `Export as PDF`. |
| **`MNU-19` File / Micro-Editor / Notebook `⋮` Menu** | Side Panel File tab header -> `⋮` button | Controls file view/edit mode, Agent Blame, RTL direction, and OS reveal. | `Switch to Inline Edit Mode`, `Toggle Agent Blame Gutter (Cmd/Ctrl+Shift+G)`, `Copy Content`, `Copy Path`, `Toggle RTL / LTR`, `Reveal in Finder / Explorer`, `Open in External Editor`. |
| **`MNU-20` Built-in Browser Tab & Toolbar `⋮` Menus** | Right-clicking Browser tab or clicking Browser toolbar `⋮` | Manages tab audio and isolated Chromium profile data. | **Tab Menu:** `Mute / Unmute Tab`, `Reload`, `Duplicate`, `Close Tab`. **Toolbar `⋮`:** `Open in External Browser`, `Downloads`, `History`, `Clear Browsing Data...`, `Browser Settings`. |
| **`MNU-21` Browser Element Picker Action Popover** | Built-in Browser -> Element Picker click on DOM node | Sends picked DOM node into chat or page comments. | Tag/selector header, **`Add to Chat`** button, **`Leave Comment`** button. |
| **`MNU-22` Image & Media Context Menu** | Right-clicking any image in Chat, Files, Browser, or Lightbox | Clipboard and disk save actions for images. | `Copy Image`, `Save Image As...`, `Open in Full-Screen Viewer`. |
| **`MNU-23` Command Palette Category & Sort/Filter Menus** | Command Palette (`Cmd/Ctrl+K`) -> Category pill & Filter icon | Scopes search across threads, files, projects, commands, models, and settings. | **Categories:** `Conversations`, `Files`, `Projects`, `Commands (>)`, `Models & Vault`, `Settings`. **Filters:** `Last Updated`, `Last Prompt`; `Only Unread`, `Only Archived`, `Only Automations`. |
| **`MNU-24` Installed Plugin & MCP Server `⋮` Menus** | `Plugins > Installed` -> `⋮` on Plugin or MCP Server row | Manages plugin secrets, MCP lifecycle, and AI-assisted repair. | **Plugin `⋮`:** `View Details`, `Configure Secrets`, `Review Hooks`, `Remove`. **MCP `⋮`:** `Authenticate OAuth`, `Restart`, **`Fix with Agent`** *(on startup failure)*, `Edit JSON`, `Disable / Remove`. |
| **`MNU-25` Automations Schedule Pickers & Row `⋮` Menu** | `Automations` form & table row `⋮` | Configures local cron schedules and manages automation runs. | Cadence (`Hourly`/`Daily`/`Weekly`/`Custom cron`), Day/Time, IANA Timezone, Model picker (`Auto` or any Vault/Local model); Row `⋮` (`Run now`, `Edit`, `View Logs`, `Pause`, `Delete`). |
| **`MNU-26` 5-Mode Turn Checkpoint & Partial Compaction Menu** *(NEW)* | Chat Thread -> clicking **`↺ Checkpoint / Rewind`** on any turn (or `/rewind`) | Claude Code–inspired 5-way surgical restore and directional context compaction menu. | **Header:** `Turn #<N> Snapshot · <M> files tracked` + `Preview File Diff...` (`CMP-17 #8`). **Atomic Restore Actions:** `1. Restore code & conversation`, `2. Restore code only` *(keep chat history)*, `3. Restore conversation only` *(keep current files)*. **Partial Compaction Actions:** `4. Summarize from here to latest` *(compress tail)*, `5. Summarize start up to here` *(compress prefix)*. |
| **`MNU-27` Agent Blame Causal Provenance Popover** *(NEW)* | `Review` or `Files` pane (with **Agent Blame** active) -> clicking/hovering colored AI gutter bar | Zed/Delta–inspired provenance card linking code lines back to the authoring prompt, model, and reasoning trace. | **Header:** Model & Effort pill (`Auto -> claude-sonnet-5.5 · High`) + relative timestamp + Git Note sync badge. **Body:** Original **User Prompt Excerpt** + **Agent Reasoning Digest** explaining why the hunk was written. **Footer Actions:** **`Open Original Turn`** (`conversation://<id>#turn-<n>`) and **`Ask /btw Why`** (spawns pre-seeded read-only Side Question tab). |

---

## 4. Ten-Artboard Master Composition Matrix for Google Stitch

Generate these **10 interconnected master artboards** on Google Stitch's infinite canvas using the 18 style-locked `CMP-*` primitives above:

| Stitch Artboard # | Master Screen / Flow | Included Styled Components (`CMP-*`) | Key Menus & Overlays Showcased (`MNU-*`) |
| :--- | :--- | :--- | :--- |
| **Artboard 01** | **Zero-Account Local-First Onboarding & Model Parameter Modal** | `CMP-01`, `CMP-03 (A,B)`, `CMP-04A` (`Fits in VRAM`), `CMP-05 (A,B,C)`, `CMP-15`, `CMP-17 (#4)` | 1-click Local Runtime (`Ollama`/`LiteRT`) vs Vault BYOK setup (`OpenRouter`/`Anthropic`/`Gemini`), 6-Role Layout Picker, and `Edit Key & Model Parameters Modal`. |
| **Artboard 02** | **Home / Empty State & Multi-Workstation Targeting** | `CMP-01` (Home glow/wallpaper), `CMP-02` *(incl. **`Restart to update`** & **`Remote Control · 2 Devices`** `CMP-03C`)*, `CMP-04 (C,D)`, `CMP-06`, `CMP-07` | `MNU-02` (Customize Sidebar), `MNU-06` (Workstation / Remote Control / SSH switcher), `MNU-07` (Projects), `MNU-08` (Branch/Worktree). |
| **Artboard 03** | **Active Conversation: `Auto` Router, Context/Cost Ring & 5-Mode Checkpoints** | `CMP-02`, `CMP-06` *(unified App+CLI History Bar)*, `CMP-07` *(reorderable queue + Context/Cost Ring)*, `CMP-08` *(Compaction/Spend banner)*, `CMP-09` *(`Auto ->` badge + `\$` receipt + `↺`)*, `CMP-10 (#2,#5,#6)`, `CMP-16` | `MNU-11` (`/`), `MNU-12` (`Auto` + Universal Model & Context Menu), `MNU-14` (Context Ceiling, Compaction & PAYG Cost Popover), **`MNU-26` (5-Mode Checkpoint & Partial Compaction Menu)**. |
| **Artboard 04** | **Overview Panel & Split Multi-Conversation View** | `CMP-01` (Splitters), `CMP-02`, `CMP-04A` (PR pills), `CMP-06` (Overview launchers & inventory), `CMP-08` (`Forked from` banner) | `MNU-16` (`Customize Sections`), `MNU-17` (GitHub PR Hover Card with `Run /review`). |
| **Artboard 05** | **Side Panel: Review Diff, `/review` + `/security-review` & Agent Blame** | `CMP-10 (#1)` (Review Report Card), `CMP-11` (Unified/Split Diff + inline Severity/CWE Finding Cards + **Agent Blame** colored gutter), `CMP-12`, `CMP-17 (#7,#8)` | **`MNU-27` (Agent Blame Causal Provenance Popover + `Ask /btw Why`)**, `5-Mode Checkpoint File Diff Preview Modal`, `Commit Modal`. |
| **Artboard 06** | **Side Panel: Inline File Micro-Editor, Artifact, PDF & Lightbox** | `CMP-07` *(Floating Maximized Composer Pill)*, `CMP-11` (`Preview\|Raw\|Edit` + Outline `≡`), `CMP-12` *(Image Bounding-Box Comment)*, `CMP-14` *(PDF Bar + Lightbox)* | `MNU-18` (`Export as PDF`), `MNU-19` (`Inline Edit` & `Agent Blame` file menu), `MNU-22` (Image right-click). |
| **Artboard 07** | **Side Panel: Built-in Browser, Configured Terminal & `/btw`** | `CMP-13` (Browser toolbar + Element Picker, multi-shell Terminal tabs, `/btw` Side Question tab, MCP App iframe) | `MNU-20` (`Mute Tab` & Browser `⋮`), `MNU-21` (Element Picker `Add to Chat`). |
| **Artboard 08** | **Side Panel: Cross-Provider Live Swarm Board, Members & DAG** | `CMP-03B`, `CMP-04A` (`Live`), `CMP-05B` (`Board\|Members\|Graph`), `CMP-13 (#3)` | Mixing BYOK Cloud Planners + Zero-Cost Local `Ollama`/`LiteRT` Workers in `Members` table & `Graph`. |
| **Artboard 09** | **Local Automations & Open Plugin Marketplace Views** | `CMP-05 (A,B,C)`, `CMP-15` (Spotlight Hero, Plugin Grid Cards, `Scheduled\|Always on\|Paused` Table & Form), `CMP-17 (#3,#9,#10)` | `MNU-24` (Plugin & MCP `Fix with Agent` `⋮` menus), `MNU-25` (Cron/Timezone/Model pickers). |
| **Artboard 10** | **Settings: Encrypted Local Vault, Model Registry, Local Runtimes & Multi-Device Remote Control** | `CMP-05 (A,B,C,D)`, `CMP-15` (Vault Provider Cards, Model Registry Table, Hardware VRAM Local Runtime Cards, Outbound Remote Control Pairing & Devices Table), `CMP-17 (#1,#2)` | `MNU-01` (App/Tray menu with Offline & Remote toggles), `MNU-23` (Command Palette). |
