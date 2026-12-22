# Google Antigravity — Minimal Complete UI Components & Menus Specification for Google Stitch

**Target Tooling:** Google Stitch (`DESIGN.md` Design-System Locking & Multi-Screen Infinite Canvas)  
**Target Product Baseline:** Google Antigravity App `v2.42.0` (covering both `Software Engineering` and `Knowledge Work` layouts)  
**Related Specifications:** [google_antigravity_prd.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/google_antigravity_prd.md) · [google_antigravity_fsd.md](file:///C:/Users/Jakel/.gemini/antigravity/brain/4e61258b-7cf7-4b85-a333-007894b38227/google_antigravity_fsd.md)

---

## 1. Deduplication Strategy & Stitch Design-System Token Map

> [!TIP]
> **Why "Less Is Better, Yet 100% Complete" Works Best in Google Stitch:**  
> Across all screens, Google Antigravity contains **~135 discrete UI instances** and **25 interactive menus/popovers**. Prompting Stitch to design 135 standalone widgets produces inconsistent corner radii, mismatched borders, and conflicting button weights. Instead, every single pixel of the application collapses cleanly into **18 Canonical Styled Component Primitives (`CMP-01` – `CMP-18`)** plus **25 Menu & Popover Inventories (`MNU-01` – `MNU-25`)**. Designing and style-locking these 18 primitives in Stitch automatically restyles the entire product uniformly.

### 1.1 Antigravity Theme Engine Surface & Semantic Tokens (`themes/<id>.json`)
When locking styles in Stitch (or exporting Stitch rules back into an Antigravity Theme Plugin), bind all 18 primitives to Antigravity's native token slots:

| Token Slot | Role Across All 18 Components | Contrast / Rendering Constraint |
| :--- | :--- | :--- |
| **`background`** & **`foreground`** | Primary center canvas/chat background & primary body prose | `>= 4.5:1` WCAG AA contrast; assistant prose & tool rows sit directly on `background` (or chat wallpaper) with **no opaque bubble**. |
| **`sidebar`** *(+ `sidebarStrong`)* | Left Sidebar (Conversation History Bar), Settings left rail, File tree rail | Separated from center canvas by `1px` translucent `border`. |
| **`card`** & **`cardBorder`** *(+ `*Strong`)* | User prompt bubbles, Composer dock, in-thread Approval/Plan/Artifact cards, Marketplace cards, Modals, Floating Menus/Popovers | `12px–16px` container radius with `1px` alpha hairline (`cardBorder`). |
| **`primary`** & **`primaryForeground`** | Primary solid action buttons, active toggles, selected radio indicators | `>= 4.5:1` WCAG AA contrast. |
| **`codeForeground`** & `bg-muted` (~4%) | Inline code spans & fenced code blocks / terminal blocks | Fenced code uses ~4% translucent tint so `chat` / `chatColumn` wallpapers show through. |
| **`link`**, **`success`**, **`warning`**, **`error`** | Links/comment pills (`link`), `Live`/`Approved`/`200 OK` (`success`), `Needs review`/`<=20%` low quota/`Needs You` (`warning`), `Stop` square/destructive actions/errors (`error`) | `>= 3:1` accent contrast against `background` and `card`. |
| **`homeGlow`** & **`wallpapers`** (`home`, `chat`, `chatColumn`) | Ambient top/center radial glow on Home; optional SVG/WebP/PNG/JPG wallpapers | When `wallpapers.home` loads, watermark logo hides and greeting gains a frosted pill; Strong contrast adds a `55% background` veil over chat wallpapers. |

### 1.2 Master Deduplication Architecture

```mermaid
flowchart LR
    subgraph Shell["Shell & Chrome (3)"]
        C01["CMP-01 App Shell, Wallpapers & Splitters"]
        C02["CMP-02 Top Chrome & Titlebar"]
        C08["CMP-08 Inline System Banners"]
    end

    subgraph Atoms["Atomic Controls (3)"]
        C03["CMP-03 Unified Button (6 Variants)"]
        C04["CMP-04 Badge, Chip & Selector Pill (4 Variants)"]
        C05["CMP-05 Input, Search & Segmented Control (4 Variants)"]
    end

    subgraph ListsAndChat["Sidebar, Composer & Thread (4)"]
        C06["CMP-06 Conversation History & Nav List Row"]
        C07["CMP-07 Composer Dock & Floating Pill"]
        C09["CMP-09 Chat Turn & Trajectory Accordion"]
        C10["CMP-10 In-Thread Action & Approval Card (8 Uses)"]
    end

    subgraph Workspaces["Side Panel & Specialty Views (5)"]
        C11["CMP-11 Tabbed Diff, Code & Artifact Canvas"]
        C12["CMP-12 Selection Toolbar & Region/Line Comment"]
        C13["CMP-13 Browser Chrome, Terminal & Swarm Views"]
        C14["CMP-14 PDF Floating Bar & Media Lightbox"]
        C15["CMP-15 Store Hero, Grid Card & Data Table"]
    end

    subgraph Overlays["Floating HUDs, Modals & Menus (3)"]
        C16["CMP-16 Floating Voice Dock & Toast Stack"]
        C17["CMP-17 Unified Modal & Command Palette (14 Dialogs)"]
        C18["CMP-18 Unified Menu, Popover & Tooltip (25 Menus)"]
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
* **Where It Is:** Root desktop/PWA window container framing the Left Sidebar, Center Conversation Column(s) (horizontal `Cmd/Ctrl+D` or vertical `Cmd/Ctrl+Shift+D` splits), and Right Side Panel / Overview Panel.
* **Short Description:** Multi-pane responsive workspace grid with optional layered background art, resizable `1px` splitters, and full-window drag-and-drop dropzone veil.
* **Content & Visual States:**
  * **3-Column + Multi-Split Grid:** Collapsible Left Rail (`sidebar` fill) | 1..N Split Conversation Panes (`background` fill) | Collapsible/Maximizable Right Side Panel.
  * **Home & Chat Wallpaper Layers:** `home` surface (vertical alpha fade `100% -> 0%` into `background`, ambient `homeGlow`, watermark logo when no wallpaper is set); `chat` full-pane layer + `chatColumn` reading-width layer (`text width + 3rem` each side) + optional `55%` Strong-contrast veil.
  * **Resizable Hairline Splitters:** `1px` `border` lines brightening with grab handle cursor on hover/drag.
  * **File Drag-and-Drop Veil:** Translucent full-pane overlay highlighting valid drop targets for files, folders, `.zip` archives, links, and dragged sidebar conversations.

---

### `CMP-02` — Top Window Chrome & Breadcrumb Header Bar
* **Where It Is:** Top `36px–44px` header strip spanning (1) Left Sidebar Top Bar, (2) Center Conversation / Full-Page Plugin Header Bar (duplicated per split pane), and (3) Right Side Panel Header Bar.
* **Short Description:** Unified low-profile window titlebar housing navigation controls, workspace breadcrumbs, the **`Restart to update`** action, and panel layout toggles.
* **Content & Child Slots:**
  * **Left Sidebar Zone:** OS window traffic lights (macOS) | **`Antigravity`** wordmark | Sidebar collapse toggle (`[|]`) | Back `<` & Forward `>` history buttons | Search magnifying glass (`🔍`).
  * **Center Pane Zone:** Breadcrumb `<project-name or No Project> / <Conversation Title>` | **`Open IDE`** secondary pill *(Software Engineering layout only)* | Conversation overflow button (`⋮`) | Overview toggle | Right Side Panel toggle (`[|]`, also shown on New Conversation screen).
  * **Titlebar Update Slot (Right / Window Controls Zone):** Houses the **`Restart to update`** button (`CMP-03C`, remains visible even on full-page plugin views and collapses to an icon-only **`Update Available`** button with tooltip in narrow windows) + Windows/Linux native minimize/maximize/close controls.
  * **Right Side Panel Zone:** Horizontal scrollable **Tab Strip** (`CMP-11`) + `+` New Tab button + Maximize/Restore (`⤢`) + Collapse Side Panel (`[|]`).

---

### `CMP-03` — Unified Action Button Primitive (6 Shared Style Variants)
* **Where It Is:** Reused across every bar, card, toolbar, dialog, and empty state in the app.
* **Short Description:** Single button design family with 6 strict visual variants (so you only style 6 button treatments in Stitch instead of 40+ separate buttons).
* **Variants, Locations & Content:**
  1. **Variant A — Primary Solid Pill (`primary` fill, `primaryForeground` bold label, optional leading icon / trailing `↵`):**
     * *Instances:* `Proceed` (Implementation Plan card & Artifact header), `Submit ↵` (`/grill-me` question card), `Add Comment` (diff/file/artifact/image comment box), `+ Add` / `Enable` (Marketplace, Plugin detail, In-chat Automation card), `+ Create Automation` / `Run now` (Automations), `Create` / `Next` / `Trust` / `Replace` / `Commit` / `Confirm` (Modals & Onboarding), `Sign in` / `Continue with Google` / `Sign in with SSO` (Auth screens).
  2. **Variant B — Secondary Surface / Outline Pill (`card` fill, `cardBorder` `1px` stroke, muted-to-bright label + optional icon):**
     * *Instances:* `+ New Conversation` (full-width top of Left Sidebar), `Open IDE` (Conversation & Swarm header), `Review` (in-thread file changes bar), `Details` / `+ Create` / `See more` (Plugins), `Open the Swarm UI` (Subagent card), `Fix with Agent` (failed MCP server card), `Continue with Google Drive` (upload limit dialog), `Download` / `Reveal` (binary file viewer), `Copy sign-in link` / `Back` / `Skip` / `Cancel` (Dialogs & Onboarding).
  3. **Variant C — Accent Lifecycle / System Pill (tinted accent surface + status dot/arrow icon):**
     * *Instances:* **`Restart to update`** pill in top window titlebar (collapses at narrow widths to a compact **`Update Available`** icon button with hover/keyboard-focus tooltip); **`Upgrade`** / **`Get more access`** quota CTA pills in Model Selector & Workspace billing banners.
  4. **Variant D — Ghost / Icon-Only Square (`28×28px` / `32×32px`, `6–8px` radius, transparent idle -> subtle hover fill):**
     * *Instances:* Window nav (`<`, `>`, `[|]`, `🔍`), Sidebar section `Customize` sliders, Project row hover actions (`+`, `⚙`, `⋮`), Composer `+` attach & `🎤` dictate mic, Turn footer (`Copy`, `👍`, `👎`, `Fork`), quota/plan manual `↻ Refresh` icon, Browser toolbar (`←`, `→`, `↻`, Element Picker crosshair, tab audio `🔊/🔇` mute, `⋮`), Side Panel (`≡` outline, `⤢` maximize, `×` close), Side Question (`Continue as New Conversation`).
  5. **Variant E — High-Contrast Circular Trigger (`32×32px` `9999px` circle, inverted high-contrast fill):**
     * *Instances:* Composer **`Send (↑)`** button (`Alt/Option+Click` alternates queue/immediate mode), Composer **`Start Voice Mode`** button (waveform + sparkle icon), and Floating **`Scroll to Top (↑)`** button anchored above composer when scrolled up in long threads.
  6. **Variant F — Destructive / Stop Action (`error` red accent):**
     * *Instances:* Composer **`Cancel / Stop`** button while agent is working (solid red square `■` inside dark circle), Side Question **`Delete`** trash button, and destructive red modal confirmation buttons (`Delete`, `Remove`, `Discard Changes`, `Stop SSH Server`).

---

### `CMP-04` — Status Badge, Context Chip & Selector Trigger Pill (4 Variants)
* **Where It Is:** Sidebar rows, Composer selector strip & attachment tray, User/Agent turns, Overview inventory, Swarm header, Automations table, and Marketplace cards.
* **Short Description:** Compact pill/tag family conveying live status, attached context entities, dropdown triggers, and starter prompt suggestions.
* **Variants, Locations & Content:**
  1. **Variant A — Semantic Status & Policy Badge (non-interactive or hover-card pill):**
     * *Instances:* `Live` (green dot, Swarm header), `200 OK` / `Success` / `Connected · Direct` (`success`), `Needs review` (paused plugin), `Sign in required` (unauthenticated MCP/plugin), `<= 20%` low-quota highlight (`warning`), `Blocked` / `Approved` (Enterprise MCP Store allowlist badges), `401 Unauthorized` / `Failed` (`error`), `Recommended` (`/grill-me` & Shortcuts), `Started during <turn>` (`/btw` header), GitHub PR status pills (`Open`, `Merged`, `Draft`, `Checks failing`), file diff counters (`M`/`A`/`U`/`D`/`R` and `+38 -4`).
  2. **Variant B — Entity Reference, Attachment & Comment Chip (interactive removable/clickable pill):**
     * *Instances:* Inline `@file`, `@folder`, `.zip`, `@rule`, `@conversation` chips; queued media thumbnail/audio/PDF chips in Composer; quoted selection chips (`filename.ts#L13-17`); leading slash-command badge (`plan`, `swarm`) inside user messages; clickable blue **`1 Comment` / `2 Comments`** chip queued in Composer.
  3. **Variant C — Dropdown Selector Trigger Pill (leading icon + active label + `v`/`^` chevron + mid-turn lock tooltip):**
     * *Instances:* Pre-composer **`This Computer v` / `Remote v` / `SSH: <host> v`** pill, **`No Project v` / `<project> v`** pill, **`<branch / worktree> v`** pill; Bottom-composer **`✦ Gemini 4 Neon Medium ^`** model pill and **`🔒 Request Review ^` / `Auto ^` / `Turbo ^`** permission preset pill; Command Palette category filter pill (`Conversations v`).
  4. **Variant D — Frosted Greeting & Starter Prompt Suggestion Chip:**
     * *Instances:* Home **Personalized Greeting Pill** (frosted glass backdrop when Home wallpaper is active; plain display header otherwise; respects `Hide name and email`), Home **Starter Prompt Chips** (e.g., *Google Calendar*, *Google Drive*, *Google Slides* in Knowledge Work; role starters in Software Engineering), and **3 Starter Prompt Chips** inside Plugin Detail modals.

---

### `CMP-05` — Form Input, Search Bar & Segmented Control Primitive (4 Variants)
* **Where It Is:** Command Palette, Built-in Browser toolbar, Plugins/Settings headers, Settings cards, Create Project/Automation forms, and Shortcut Recorder.
* **Short Description:** Standardized data-entry, search, tab-switching, and preference toggle controls.
* **Variants, Locations & Content:**
  1. **Variant A — Text / Search / Address Input Field:**
     * *Instances:* Command Palette search input (leading category pill + query + trailing sort/filter button); `Search settings` & `Search plugins...` inputs; In-conversation/in-file/in-browser `Cmd/Ctrl+F` Find bar (`Match Case`, `Whole Word`, `Regex` toggles + `↑`/`↓` match counter); Built-in Browser **Address Bar** (security lock/warning badge + URL text + thin top page-loading progress bar); raw path/URL/API-key inputs (OS spellcheck/autocorrect disabled on path fields).
  2. **Variant B — Segmented Pill Toggle (`2–3` mutually exclusive views/modes in recessed track):**
     * *Instances:* Plugins (`Marketplace` | `Installed`), Markdown/Notebook Viewer (`Preview` | `Raw`), Diff Viewer (`Unified` | `Split`), Swarm (`Board <n>` | `Members <n>` | `Graph`), Create Project & Permissions (`This Computer` | `Remote`), Settings Input Box (`Queue` | `Send Immediately` and `Enter` | `Cmd+Enter`), Settings Appearance (`System` | `Light` | `Dark` and `12px` | `14px` | `16px`).
  3. **Variant C — Boolean Toggle Switch, Radio Card & Range Slider:**
     * *Instances:* Pill toggle switches across Settings/Plugins/Automations; Permission Preset radio rows (`Request Review`, `Auto`, `Turbo`); Voice & Notification `Volume` / `Playback speed` sliders.
  4. **Variant D — Shortcut Keystroke Recorder Box:**
     * *Instances:* `Settings > Keyboard Shortcuts` interactive capture pill displaying keycap glyphs (`Ctrl` + `Shift` + `P`), recording pulse state, and inline amber/red conflict alert before saving.

---

### `CMP-06` — Conversation History Bar & Hierarchical List Row Primitive
* **Where It Is:** **Left Sidebar (Conversation History Bar)** (`Cmd/Ctrl+B`), Overview Panel launcher & inventory lists, Command Palette result list, Workspace `Files`/`Folders` tree, and Settings left navigation rail.
* **Short Description:** Collapsible section-grouped navigation rail and multi-state list row component handling conversation lifecycle states, drag-and-drop project organization, and workspace trees.
* **Content & States (Conversation History Bar Detail):**
  * **Top Navigation Stack:** `+ New Conversation` button (`CMP-03B`), `Automations` nav row, collapsible `Plugins` section (inline installed UI plugin shortcuts + hover collapse chevron + options menu).
  * **History Section Header:** Group label (`Pinned`, `Running`, `Needs You`, `Idle`, or Project folder names / `Not in Project`) + **`Customize Sidebar`** sliders button (`MNU-02`).
  * **Project Group Header Row:** Repo/folder icon + Project title + optional managed-plugin badge + hover quick-actions (`+` new conversation / SSH host, `⚙` project settings, `⋮` project menu).
  * **Conversation Row (`36–44px` height, draggable in Manual Order / Move-to-Project):**
    * *Primary Line:* Leading status indicator (`Unread` dot, `Running` spinner, `Needs You` attention dot, `Archive` icon) + truncated conversation title + right-aligned relative timestamp (`now`, `19m`, `2h`, month).
    * *Optional Subtitle Line:* Folder icon + project name · Git branch icon + branch/worktree name.
    * *Interactive States:* Idle, Hover (reveals `Archive` button & `⋮` trigger `MNU-04`), Selected/Active (`#222429` elevated pill), Dragging.
  * **Bottom Sticky Footer:** `Settings` (`⚙`) row (and Account indicator where applicable).

---

### `CMP-07` — Composer Dock, Context/Quota Ring & Floating Maximized Pill
* **Where It Is:** Centered on Home screen, docked at the bottom of every active Conversation pane, and collapsed as a floating pill at the bottom of any Maximized Side Panel (`Cmd/Ctrl+Shift+M`).
* **Short Description:** Multi-layered prompt authoring workstation combining runtime/project targeting, staged context attachments, multiline `/` & `@` input, model/permission controls, live context-window telemetry, and voice/send triggers.
* **Content & Child Zones:**
  1. **Pre-Composer Context Bar (Home / New Thread):** Environment pill (`This Computer v`), Project pill (`No Project v`), Combined Git Branch/Worktree pill (`main v`).
  2. **Staged Context & Docked Prompt Tray:** Attachment/quote chips, blue `N Comments` chip, plus docked interactive `/grill-me` Question or Tool Approval cards (`CMP-10`).
  3. **Multiline Prompt Textarea:** Placeholder `"Ask anything, @ to mention, / for actions"`, inline `@` and `/` autocomplete triggers.
  4. **Bottom Control Toolbar:**
     * *Left:* `+` Attach button, Model & Thinking selector pill (`✦ Gemini 4 Neon Medium ^`).
     * *Right:* Permission preset pill (`🔒 Request Review ^`), opt-in **Circular Context & Quota Ring** (`16–20px` SVG progress ring turning warning amber/red at `>= 80%` context; click opens `MNU-13`), Dictation Mic icon (`🎤`), circular **Voice Mode** button, circular **Send (`↑`) / Stop (`■`)** button.
  5. **Collapsed Variant — Floating Maximized-Panel Composer Pill:** Compact floating bar over maximized side panels displaying live agent progress text, unread reply dot, and saved draft indicator; clicking expands full composer inline for follow-ups or dictation.

---

### `CMP-08` — Inline System, Fork & Quota Alert Banner Strip
* **Where It Is:** Directly below Top Window Chrome, below Conversation Header, or directly above the Composer Dock.
* **Short Description:** Slim, non-modal horizontal alert bar communicating environment state, lineage, or billing/quota blocks with 1-click remediation CTAs.
* **Instances & Content:**
  * **Global Service Announcement Banner:** Below window titlebar (never overlaps window controls); message + optional link + `×` dismiss.
  * **Forked Conversation Lineage Banner:** `"Forked from <Original Conversation>"` + actions to **Return to original** or **Compare side-by-side** (opens split view).
  * **Missing Workspace Folders Warning Banner:** Above composer when bound folders are deleted/moved on disk (keeps composer unlocked for typing).
  * **Workspace Trust / Restricted Mode Banner:** Warns that repo MCPs, hooks, custom agents, and Python workflows are disabled + **`Trust`** button.
  * **Quota / Prepaid Credit Exhaustion & Overage Disabled Banner:** Explains 5h/weekly reset time or depleted credits + `↻ Refresh`, `Learn more`, and `Upgrade` / `Get more access` buttons.
  * **Voice Dictation Diagnostic Banner:** Explains corporate proxy/TLS inspection block, quota limit, or high-demand failure.

---

### `CMP-09` — Conversational Turn & Collapsible Tool Trajectory Accordion
* **Where It Is:** Center Chat Thread scrolling feed.
* **Short Description:** Visual rhythm separating user prompts (`card` bubbles), collapsed/expanded agent work logs, frameless rich Markdown responses, and turn-level actions.
* **Content & Layout Variants:**
  * **User Turn Card:** Rounded `card` container; optional leading slash-command pill (`plan`, `boost`); user text; inline `@mention` and attachment chips.
  * **Agent Work Trajectory:**
    * *Software Engineering Layout:* Collapsible accordion header (`"Worked for 12s · 3 steps v"`, `"Explored 1 file, edited 2 files v"`) expanding into chronological step rows (`Thought` reasoning trace, `Read file` link, `Edited file +N -M` pill, `Ran command` exit code & snippet, `Browser` step, `Search` query).
    * *Knowledge Work Layout:* Single transient live status line (`update_focus`) while active that disappears cleanly once prose finishes.
  * **Live Checklist Widget (`update_steps`):** Ordered 3–12 item step tracker with `pending` circle, `in_progress` spinner, `done` checkmark, `skipped`, and `failed` icons.
  * **Assistant Response Surface:** Frameless GFM Markdown (headings, alerts, tables, KaTeX math, Mermaid diagrams), ~4%-tinted fenced code blocks (language tag + `Copy` button), and clickable inline `sidecar://` UI plugin pills.
  * **Turn Footer Bar:** `Copy`, `👍`, `👎`, `Fork Conversation`, relative timestamp (`just now`, `24m ago`).

---

### `CMP-10` — In-Thread Interactive Action, Approval & Artifact Card (8 Shared Uses)
* **Where It Is:** Embedded inline inside the Center Chat Thread or docked immediately above the Composer input.
* **Short Description:** One unified elevated card anatomy (`card` fill + `cardBorder` + header icon/title/badge + structured body + right-aligned CTA footer) powering all 8 structured agent-user interactions.
* **All 8 Card Instances Sharing This Exact Style:**
  1. **Implementation Plan Card (`/plan`):** Plan icon + `Implementation Plan` + summary + **`Proceed`** button (transforms after click into `"Proceeded with Implementation Plan"` or `"Proceeded with N Comments"` state).
  2. **Artifact / Walkthrough Opener Card:** Document/media icon + title (`Walkthrough`, report name) + 1-line summary (click opens Artifact Viewer tab in Side Panel).
  3. **File Changes Summary Card:** Diff icon + `"N files changed +X -Y"` + **`Review`** button.
  4. **Tool / Command / Upload / Download Approval Card:**
     * *Software Engineering:* Tool/shell command preview + editable raw `action(target)` rule input + expandable `Show tool arguments` (for MCP) + `Reject` / `Allow once` / `Always allow` buttons.
     * *Knowledge Work:* Plain-language action explanation + `Reject` / `Allow`.
     * *Browser Multi-File Upload Variant:* Scrollable file list (file icon, byte size, full local path per file) + single-step approve.
  5. **Interactive `/grill-me` / `ask_question` Card:** Sparkle-question header + collapse `v` / `×` + numbered choice rows (`1..N` square badges, `(Recommended)` tag on row 1, inline `Other (write your answer)` text row; RTL-aware) + `Skip` & `Submit ↵`.
  6. **Live Subagent & Swarm Card:** Agent role + live status badge + `Follow` / `Stop` controls + **`Open the Swarm UI`** button.
  7. **Scheduled Automation Card:** Cron cadence + IANA timezone + model badge + details link + inline **`Enable`** button (when disabled).
  8. **Marketplace `<plugin-card>` & MCP Auth Card:** Plugin/MCP icon + title + 1-line description + organization `Approved`/`Blocked` badge + `+ Add` / `Sign in` / `Open` button.

---

### `CMP-11` — Tabbed Side-Panel Workspace: Diff, Code, Notebook & Artifact Canvas
* **Where It Is:** Right Side Panel (`Cmd/Ctrl+Shift+B`) across `Review`, `Files`/`Folders`, and `Artifact` tabs.
* **Short Description:** Multi-tab document and code inspection frame supporting VCS staging/commits, syntax-highlighted source/notebooks, and structured artifact reading.
* **Content & Sub-Views:**
  * **Side-Panel Tab Bar:** Closable tabs (`icon` + `title` + `×`; Browser tabs add `🔊/🔇` mute button) + `+` New Tab launcher (renders Overview sections).
  * **Review / Diff Sub-View:** Scope & changed-file selector (`M`/`A`/`U`/`D`/`R` badges, `Uncommitted`/`Branch`/`Agent Edits`/`For Turn`), `Unified | Split` toggle, Stage/Unstage/Discard controls, **`Commit`** button, line numbers with word/character-level green/red diff highlights and gutter `+` comment button.
  * **Files / Folders & Notebook Sub-View:** Collapsible directory tree + breadcrumb bar + `Preview | Raw` toggle (for `.md` and Jupyter `.ipynb` cells) + `Copy` + `⋮` menu (RTL toggle) + non-previewable binary fallback card (`Download` & `Reveal` buttons).
  * **Artifact Reader Sub-View:** Title + collapsible **Heading Outline Drawer (`≡`)** + Refresh/version selector + `Proceed` button (on plans) + `⋮` Export menu (`Export as PDF`, `Export Artifact`).

---

### `CMP-12` — Contextual Selection Toolbar & Region/Line Comment Composer
* **Where It Is:** Floats over selected text (in Chat, Artifacts, Files, Diffs, Inline Widgets), over dragged bounding boxes on Images, over picked DOM elements in Built-in Browser, and inline beneath commented lines/regions.
* **Short Description:** Unified annotation and quoting micro-UI turning any text span, code line, image region, or webpage element into structured chat context.
* **Content & States:**
  * **Floating Selection Pill Bar:** `Quote` (`Cmd/Ctrl+L`), `Comment` (`c`), `Side question` (`Cmd/Ctrl+E` -> opens `/btw` tab), `Add to Chat`.
  * **Image Bounding-Box Selector:** Crosshair drag rectangle over any image/screenshot in File or Artifact Viewer with live resize handles and cropped preview thumbnail.
  * **Inline Comment Composer Card:** Highlighted target anchor + multiline `textarea` (supports voice dictation) + `Cancel` secondary button + **`Add Comment`** primary button (queues into Composer's `N Comments` chip).

---

### `CMP-13` — Specialty Tool Viewports: Built-in Browser, Terminal, Swarm, `/btw` & MCP Apps
* **Where It Is:** Dedicated tabs inside the Right Side Panel (and inline widget frames in Chat).
* **Short Description:** Specialized tool chrome wrapping live webviews, shells, multi-agent graph boards, forked side-threads, and sandboxed HTML apps.
* **Content by Viewport:**
  1. **Built-in Browser Tab:** Navigation bar (`←`, `→`, `↻/×`, lock/security indicator + URL Address Bar + top loading progress line, `Cmd/Ctrl+F` find, **Element Picker** crosshair button -> `Add to Chat` / `Comment`, `⋮` menu) + live Chromium viewport.
  2. **Integrated Terminal Tab (`Cmd/Ctrl+J`):** Multi-session terminal sub-tabs (showing live running program title) + themed ANSI canvas.
  3. **Swarm Live Panel (`/swarm`):** Header (`Swarm`, green `Live` badge, `Open IDE`) + `Board <n> | Members <n> | Graph` segmented switcher + `Search` / `Filter` / `Follow` bar + either (a) `@mention` message stream, (b) roster table with live per-agent **Model dropdown** & state (`Active`/`Waiting`/`Stopped`/`Killed`), or (c) interactive node-edge DAG **Graph**.
  4. **Side Question Tab (`/btw`):** Header (`Side Question`, `Started during <turn>` badge, `Continue as a New Conversation` icon, `Delete Side Question` trash icon) + read-only Q&A transcript + dedicated bottom input box.
  5. **Generative UI & SEP-1865 MCP App Frame:** Sandboxed CSP `<iframe>` container (`<= 500px` height inline in chat, or full-height Side Panel tab `</> <App Title>` with `⋮` & maximize controls).

---

### `CMP-14` — Media Overlay Chrome: PDF Floating Toolbar & Full-Screen Lightbox
* **Where It Is:** Overlaid inside the Built-in PDF Viewer tab and full-window over the entire app when clicking any image or video.
* **Short Description:** Translucent floating media control pill and dimmed full-screen inspection canvas.
* **Content:**
  * **PDF Floating Bottom Pill:** Page Thumbnails drawer toggle | `<` Prev / `1 / 12` / Next `>` | `-` Zoom Out / `100%` / `+` Zoom In | Fit-to-Width / Fit-to-Page toggle.
  * **Full-Screen Image & Video Lightbox:** Dimmed backdrop + cursor-anchored pinch-zoom & two-finger pan canvas + floating zoom/reset pill + top-right `×` close + right-click `Copy Image` / `Save Image`.

---

### `CMP-15` — Catalog Spotlight Hero, Grid Card & Structured Management Table
* **Where It Is:** `Plugins` (`Marketplace` & `Installed` views), `Automations` full-page view, `Settings` right-hand content cards, and Onboarding `6-Role Picker` / `Select Plan` cards.
* **Short Description:** Card-grid and table layout system for browsing catalogs, toggling services, and editing structured settings.
* **Content Variants:**
  * **Marketplace Featured Spotlight Banner:** Wide hero card with visual icon collage left, title + description center, `+ Add` primary & `Details` secondary buttons right.
  * **3-Column Plugin / Role / License Card:** App/role icon, title, 1-line description, status pills (`Approved`, `Blocked`, `Needs review`, `Sign in required`), action (`+` quick-add, enable toggle switch, or `⋮` menu; grayed-out state with admin-disabled explanation tooltip when org disables Marketplace).
  * **Settings Group Card:** Grouped rounded `card` rows with setting title + muted explanation on the left (plus optional `(i)` tooltip) and control (`CMP-05`) on the right, plus collapsible `Advanced Settings` drawer.
  * **Automations Grouped Lists (`Scheduled`, `Always on`, `Paused`):** Columns for Name/Prompt, Schedule + Timezone, Model badge, `Last run` (`Starting` spinner / `Success` / `Failed` error), `Next run`, Enable switch, `Run now` button, `⋮` menu, plus full-page **Automation Detail / Create Form** (prompt editor, plain-menu schedule & timezone pickers, model picker, reuse-conversation toggle, run logs).

---

### `CMP-16` — Floating HUDs: Live Voice Call Dock & Collapsible Toast Stack
* **Where It Is:** Floating above active workspace (Voice Dock) and anchored at the bottom-right window corner (Toast Stack).
* **Short Description:** Always-on-top transient overlays for active full-duplex voice calls and non-blocking system notifications.
* **Content:**
  * **Live Voice Call Floating Dock:** Animated real-time audio waveform, active voice persona label, Mute Mic toggle (`Option/Alt+M`), Mute Speaker toggle (`Option/Alt+Shift+M`), Playback Speed control, and red End Call button.
  * **Bottom-Right Collapsible Notification Toast Stack:** Rounded alert cards (`8-second` default duration) supporting multi-line error/status copy and `×` dismiss; multiple active toasts collapse into a compact layered deck that fans open vertically on hover.

---

### `CMP-17` — Unified Modal Dialog & Command Palette Shell (14 Shared Dialogs)
* **Where It Is:** Centered over a dimmed animated window backdrop (`Esc` closes topmost open menu first, then dialog).
* **Short Description:** Single modal container architecture (header + scrollable body with top/bottom overflow fade masks + sticky right-aligned action footer) reused across all 14 dialogs and full-screen overlays.
* **All 14 Modals Built From This Single Shell:**
  1. **Command Palette (`Cmd/Ctrl+K`, `P`, `Shift+K`, `Shift+P`, `Alt+,`):** Top search bar (`CMP-05A` + category pill + sort/filter button) + highlighted results list (`CMP-06` rows with snippet matches & right-aligned shortcut badges).
  2. **Settings Modal (`Cmd/Ctrl+,`):** Two-pane shell — Left nav sidebar (`Search settings`, `PREFERENCES`, `AGENT`, `SYSTEM`, `Projects > <name>`, `Give Feedback`, **Account Profile Card** with avatar initials, name, email) + Right scrollable settings cards (`CMP-15`), including **Remote Control QR Pairing Card** in `System > Environments`.
  3. **Plugin / Skill Detail Modal:** Icon, title, `Needs review` badge, `Add`/`Remove`/`Sign in`/Toggle, 3 Starter Prompt chips, and **`Overview | Skills | MCP | Agents | Rules`** sub-tabs.
  4. **Onboarding Sign-In, Select Plan & 6-Role Picker Modal Flow:** Step 1 (`Sign in` / `Continue with Google` / WIF SSO URL input); Step 2 (`Your plans` scrollable license list with top/bottom scroll-fade masks + `Use a Google Cloud project ID` + region dropdown + `↻` refresh + `Next`); Step 3 (6 work-role cards + `Skip` + Terms checkbox).
  5. **Create Project & Connect to SSH Host Modal:** `This Computer | Remote` toggle, Project name input, resource/folder list (`+ Add Folder`), Git `Local vs New worktree` radio, or OpenSSH host selector.
  6. **Custom Folder Picker Modal:** Path input (autocorrect off, Windows & Unix live directory suggestions), directory list, inline `New Folder` button, `Select`.
  7. **Commit Changes Modal (Review Pane):** AI-generated commit message textarea, checkable staged/unstaged file list, `Cancel` & `Commit`.
  8. **Confirm Undo Modal:** Fixed-height scrollable affected-files list + checkbox/option to **Revert only the conversation** (keeping workspace files untouched) + `Cancel` & `Confirm`.
  9. **Review Permissions & Plugin Shell Hooks Confirmation Modal:** Wraps full command/path strings and displays exact local shell hook commands before enabling an automation or paused `Needs review` plugin.
  10. **Plugin Conflict Resolution Modal:** Side-by-side preview cards of installed vs incoming plugin + `Cancel` & **`Replace`**.
  11. **Upload Limit Exceeded Modal:** Displays exact file/size limits + `Cancel` & **`Continue with Google Drive`**.
  12. **Queued Review Comments Modal:** File-grouped list of pending text/diff comments and cropped image-region thumbnails with edit/delete actions.
  13. **Add / Configure MCP Server Modal & Browser In-Page `prompt()` Modal:** Server command/URL/env/OAuth form; and minimal text-input dialog when a website invokes `window.prompt()` inside Built-in Browser.
  14. **Give Feedback Modal (`/feedback`) & Workspace Trust Modal:** Feedback textarea + *"Attach Antigravity server logs"* checkbox + `Submit`; and untrusted repo security summary + `Trust` / `Stay in Restricted Mode`.

---

### `CMP-18` — Unified Floating Menu, Rich Popover & Tooltip Primitive
* **Where It Is:** Anchored dynamically to any trigger button, `@`/`/` cursor caret, right-click coordinate, or hover target.
* **Short Description:** Single elevated floating overlay surface (`card` fill, `cardBorder` `1px` border, `10–12px` radius, soft elevation shadow) supporting 3 sub-layouts: (A) Action/Picker Menu List, (B) Rich Telemetry/Preview Popover, and (C) Compact Info Tooltip.
* **Shared Internal Building Blocks:** Optional top inline search filter (`> 15` items), section headers, selectable rows (`icon` + `label` + `muted subtitle` + right `shortcut` or `✓` checkmark or `>` submenu arrow), `1px` dividers, destructive red rows, and footer CTA bar. *(All 25 menus using this primitive are cataloged below in Section 3.)*

---

## 3. Complete Catalog of App Menus, Context Menus & Rich Popovers (`MNU-01` – `MNU-25`)

All 25 menus and popovers below share the **`CMP-18` Unified Floating Menu, Rich Popover & Tooltip Primitive** (with native OS chrome only on `MNU-01`).

### 3.1 System, Window Chrome & Sidebar Menus

| Menu ID & Name | Where It Is / Trigger | Short Description | Complete Content (Items, Submenus & Shortcuts) |
| :--- | :--- | :--- | :--- |
| **`MNU-01` Application Menu Bar & OS System Tray Menu** | Native OS top menu bar (macOS/Win/Linux) & OS menu-bar/system-tray icon (`Keep in menu bar`; left-click focuses window on Win/Linux) | Native application lifecycle, window zoom/view, and manual update actions. | **App/File:** `New Conversation (Cmd/Ctrl+N)`, `Check for Updates...` *(manual check when auto-check disabled)* / `Restart to Update`, `Settings (Cmd/Ctrl+,)`, `Quit`. **Edit:** `Undo`, `Redo`, `Cut`, `Copy`, `Paste`, `Find (Cmd/Ctrl+F)`. **View:** `Toggle Sidebar (Cmd/Ctrl+B)`, `Toggle Side Panel (Cmd/Ctrl+Shift+B)`, `Toggle Terminal (Cmd/Ctrl+J)`, `Toggle Overview (Cmd+Opt+O / Ctrl+Alt+O)`, `Zoom In (Cmd/Ctrl+=)`, `Zoom Out (Cmd/Ctrl+-)`, `Reset Zoom (Cmd/Ctrl+0)`. **Tray Menu:** `Open Antigravity`, active running agent status, `New Conversation`, `Quit`. |
| **`MNU-02` Customize Sidebar Menu** | Left Sidebar (Conversation History Bar) -> sliders/filter icon right of conversation list header | Configures filtering, sorting, grouping, and subtitle metadata in the Conversation History Bar. | **Filter:** `Only Unread`, `Only Archived`, `Only Automations`. **Sort:** `Last Updated`, `Last Prompt`, `Worktree`, `Manual Order` *(enables drag-and-drop reorder)*. **Grouping / Display:** Group by Status (`Pinned`, `Running`, `Needs You`, `Idle`) vs Group by `Projects`; Toggle **Conversation Subtitles** (`folder icon + project · branch icon + branch`). |
| **`MNU-03` Conversation Header Overflow Menu (`⋮`)** | Center Pane Top Bar -> `⋮` button next to `Open IDE` / Side Panel toggle | Thread-level actions, splitting, and branching for the active conversation. | `Fork >` (`Fork in Current Folder`, `Fork in New Git Worktree` *[SE Git repos]*), `Move to Project >` (existing projects, `+ New Project`, `No Project`), `Pin` / `Unpin (Cmd+Opt+P / Alt+Shift+P)`, `Rename`, `Split Right (Cmd/Ctrl+D)`, `Split Down (Cmd/Ctrl+Shift+D)`, `Archive (Cmd+Opt+A / Ctrl+Alt+A)`, divider, destructive `Delete`. |
| **`MNU-04` Sidebar Conversation Row Context Menu** | Left Sidebar -> right-click or hover `⋮` on any conversation row | Quick thread organization directly from the Conversation History Bar. | `Pin` / `Unpin`, `Rename`, `Fork >` (`Fork in Current Folder`, `Fork in New Git Worktree`), `Move to Project >`, `Split Right`, `Archive` / `Unarchive`, divider, destructive `Delete`. |
| **`MNU-05` Sidebar Project Header `+` & `⋮` Menus** | Left Sidebar -> hover `+` or `⋮` on `Projects` header or an individual Project row | Creates local/SSH projects or manages a specific project's workspace and remote daemon. | **`+` Menu:** `New Conversation in Project`, `New Project...`, `SSH Host...` (`Connect to SSH Host...`). **Project `⋮` Menu:** `New Conversation`, `Open in IDE` *(SE only)*, `Project Settings`, `Stop SSH Server...` *(when connected over SSH)*, `Remove Project`. |

### 3.2 Composer & Prompt Authoring Menus

| Menu ID & Name | Where It Is / Trigger | Short Description | Complete Content (Items, Submenus & Shortcuts) |
| :--- | :--- | :--- | :--- |
| **`MNU-06` Runtime Environment Switcher Menu** | Above Home/New Composer -> `[monitor] This Computer v` pill (`Cmd/Ctrl + .`) | Selects execution machine (local workstation, hosted cloud container, or remote Linux SSH host). | `This Computer` (*"Runs on this machine"* + `✓`), `Remote` (*"Runs in a cloud environment"*), divider, `SSH Host >` (configured `~/.ssh/config` hosts + `Connect to New SSH Host...`). |
| **`MNU-07` Project & Cloud Repo Selector Menu** | Above Home/New Composer -> `No Project v` / `<project> v` pill (`Cmd/Ctrl + ;`) | Binds conversation to a local folder project, cloud GitHub repo, or scratch workspace. | Search filter *( automatically fast-virtualized for 100s of projects)*, `No Project` (standalone scratch), Local/Remote Project rows (with `Clone Locally` submenu on Cloud GitHub repos + `Configure on GitHub` link), divider, `+ New Project...`. |
| **`MNU-08` Combined Git Branch & Worktree Menu** | Above Home/New Composer *(Software Engineering layout, Git projects)* -> `<branch> v` pill | Selects target Git branch and Local vs isolated New Worktree execution mode. | Inline **`Search branches...`** input *(auto-appears when `> 15` branches exist)*, Mode toggle (`Local` vs `New worktree` — remembers last-used worktree), Branch list with `✓` on active branch (or short commit SHA badge when in `detached HEAD`), `+ Create branch / worktree`. |
| **`MNU-09` Composer `+` Attachment Menu** | Bottom-left of Composer -> `+` icon button | Attaches local files, directories, archives, or cloud Drive items to the draft prompt. | `Attach Files...` (images, PDFs, Office `.docx`/`.xlsx`/`.pptx`, code, audio MP3/WAV/M4A/AAC/OGG/FLAC/OPUS up to 20 MiB, `.zip` archives), `Attach Folder...` (opens `CMP-17` Folder Picker), `Google Drive...` *(when plugin enabled)*. |
| **`MNU-10` `@` Context Mention Autocomplete Menu** | Composer textarea -> typing `@` | Fuzzy-searchable hierarchical picker injecting typed context chips into the prompt. | Filterable categories & items: `Files`, `Folders`, `Rules` (`@rules:`), `Skills`, `Conversations` (`@conversation:`), `Subagents` *(at prompt start)*, `Terminals`, and `MCP Resources / Tools`. |
| **`MNU-11` `/` Slash Command & Skill Menu** | Composer textarea -> typing `/` | Typeahead launcher for built-in agent workflows and installed skill commands. | Built-in rows (command name + 1-line description): `/plan`, `/grill-me`, `/goal`, `/swarm`, `/automation`, `/run-workflow`, `/browser`, `/schedule`, `/teamwork`, `/boost`, `/btw`, `/antigravity-guide`, `/compact`, `/learn`, `/agy-customizations`, `/plugin`, `/theme`, `/generative_ui`, `/mcp-app-development`, `/migrate-agent-settings`, `/migrate-workflows`, `/feedback`, plus all enabled plugin/workspace `/<skill-name>` entries. |
| **`MNU-12` Model, Thinking Effort & Custom Agent Menu** | Bottom-left of Composer -> `✦ <Model> <Effort> ^` pill (`Cmd/Ctrl + /`) | Selects active reasoning model, thinking budget, or custom agent persona, and surfaces low-quota alerts. | **Header:** `Models` + manual `↻ Refresh` icon. **Model Rows** (name + standalone `(i)` description tooltip + `<= 20%` remaining amber warning highlight): `Orchestrator` (planner + executor), `Gemini 4 Neon`, `Gemini 4 Argon` *(Enterprise GCP)*, `Gemini 4 Carbon`, `Gemini 4 Helium`, `Gemini 4 Hydrogen`, `Gemini Flash` *(Enterprise)*, `Claude Sonnet 5.5` / `Claude Opus 5.5`, Partner/Plugin models, Personal `BYOK` API key models. **Thinking Effort Sub-Pills:** `Low`, `Medium`, `High`, `Extra` (`Max` on Claude). **Custom Agent Section:** Active agent selector (`Default` + custom `.md` agents). **Footer:** `View Usage` link + conditional **`Upgrade`** button (on upgrade-eligible plans). |
| **`MNU-13` Permission Preset Picker Menu** | Bottom-right of Composer -> `🔒 Request Review ^` pill | Overrides autonomy/sandbox boundary for the active conversation. | `Request Review` (*"Run commands in sandbox; ask before sensitive operations"* or *"Every command requires approval"*), `Auto` (*"Automatically decide if commands run"*), `Turbo` (*"Run all commands without restrictions"*), divider, `From settings` / `Use Global Settings` (clears per-thread override). |
| **`MNU-14` Context Window & Model Quota Rich Popover** | Bottom-right of Composer -> clicking the circular **Context & Quota Ring** | Displays live token-budget segmentation and remaining 5-hour/weekly model quotas. | **Context Window Section:** `% used` header, `X of Y tokens` ratio, 3-color segmented bar + legend (`Instructions and tools`, `Conversation`, `Free`; plus post-compaction refresh note). **Usage Section** *(omitted on Cloud ToS accounts)*: Per-group rings & `% left` bars (`Gemini Models` 5h & Weekly, `Claude / Partner Models` Weekly) + `↻ Refresh` + `Manage / Overages` shortcut. |
| **`MNU-15` Queued Review Comments Hover Popover** | Above Composer -> hovering/clicking blue **`1 Comment` / `N Comments`** chip | Previews inline file, diff, artifact, and cropped image-region comments queued for the next send. | File-grouped comment rows (filename + line number `#L42` or cropped image region thumbnail + comment text + inline `Edit` / `× Remove`), plus `View All` modal trigger. |

### 3.3 Side Panel, Overview, Viewer & Browser Menus

| Menu ID & Name | Where It Is / Trigger | Short Description | Complete Content (Items, Submenus & Shortcuts) |
| :--- | :--- | :--- | :--- |
| **`MNU-16` Overview `Customize Sections` Menu** | Right Overview Panel header -> sliders icon *(Software Engineering only)* | Toggles visibility of collapsible inventory sections in the Overview panel. | Checkable toggles for: `Subagents`, `Background Tasks`, `Goals`, `Pull Requests`, `Artifacts`, `Documents`, `Links`, `Modified Files`, `Uploads`, `Skills Used`. |
| **`MNU-17` GitHub Pull Request Hover Card** | Overview Panel (`Pull Requests`) or Chat -> hovering a GitHub PR status pill | Rich preview card for linked GitHub pull requests. | Repo & PR `#number`, PR title, status badge (`Open`, `Draft`, `Merged`, `Closed`), CI check rollup status, branch `head -> base`, and `Open Pull Request` / `Sign in` link. |
| **`MNU-18` Artifact Viewer `⋮` Export & Actions Menu** | Side Panel Artifact tab header -> `⋮` button | Copies, locates, or exports rendered Markdown/HTML artifacts. | `Copy` (markdown/content), `Copy Path`, `Export Artifact` (saves raw `.md` / `.html` file), `Export as PDF` (renders clean document PDF). |
| **`MNU-19` File / Markdown / Notebook Viewer `⋮` Menu** | Side Panel File tab header -> `⋮` button | Controls file presentation, text directionality, and OS file reveal. | `Copy File Content`, `Copy Relative / Absolute Path`, `Toggle RTL / LTR Text Direction`, `Reveal in Finder / Explorer`, `Open in External Editor`. |
| **`MNU-20` Built-in Browser Tab Context Menu & Toolbar `⋮` Menu** | Right-clicking a Browser tab (`Tab Menu`) or clicking `⋮` in Browser toolbar (`Toolbar Menu`) | Controls per-tab audio and built-in Chromium profile utilities. | **Browser Tab Context Menu:** `Mute Tab` / `Unmute Tab`, `Reload`, `Duplicate`, `Close Tab (Cmd/Ctrl+W)`. **Browser Toolbar `⋮` Menu:** `Open in External Browser`, `Downloads`, `Browsing History`, `Clear Browsing Data...`, `Browser Settings`. |
| **`MNU-21` Built-in Browser Element Picker Action Popover** | Built-in Browser -> activating **Element Picker** and clicking any DOM element | Routes selected live DOM element screenshot/selector context into chat or page review. | Element tag/selector preview header, **`Add to Chat`** button (injects element context chip directly into Composer), **`Leave Comment`** button (opens inline page comment box). |
| **`MNU-22` Image & Media Right-Click Context Menu** | Chat attachments, File Viewer images, Built-in Browser images, or Full-Screen Lightbox -> right-click | Quick clipboard and disk export for visual media. | `Copy Image`, `Save Image As...`, `Open in Full-Screen Viewer` *(when clicked inline)*. |

### 3.4 Search, Plugins, MCP & Automations Menus

| Menu ID & Name | Where It Is / Trigger | Short Description | Complete Content (Items, Submenus & Shortcuts) |
| :--- | :--- | :--- | :--- |
| **`MNU-23` Command Palette Category & Sort/Filter Menus** | Command Palette (`Cmd/Ctrl+K`) -> left Category pill & right Filter/Sort button | Scopes universal search and filters conversation results. | **Category Pill Menu:** `Conversations (Cmd/Ctrl+K)`, `Files (Cmd/Ctrl+P)`, `Projects (Cmd/Ctrl+Shift+K)`, `Commands (Cmd/Ctrl+Shift+P or >)`, `Settings (Cmd+Opt+, / Ctrl+Alt+,)`. **Sort/Filter Menu** *(Conversations mode)*: Sort (`Last Updated`, `Last Prompt`); Filter (`Only Unread`, `Only Archived`, `Only Automations`). |
| **`MNU-24` Installed Plugin & MCP Server `⋮` Menus** | `Plugins > Installed` tab -> `⋮` button on any Plugin or MCP Server row (plus `Plugins` sidebar section options menu) | Manages plugin credentials, server lifecycle, and AI-assisted MCP troubleshooting. | **Plugin `⋮` Menu:** `View Details`, `Configure Variables / Secrets`, `Sign in` / `Manage Accounts`, `Review Hooks & Permissions` *(when paused)*, destructive `Remove Plugin`. **MCP Server `⋮` Menu:** `Sign in` / `Reconnect OAuth`, `Restart` server, **`Fix with Agent`** *(shown when server fails to start)*, `Edit Configuration`, `Disable` / `Remove`. |
| **`MNU-25` Automations Schedule Pickers & Row `⋮` Menu** | `Automations` create/detail form (plain-menu pickers) & Automation table row `⋮` button | Configures recurring cron cadences without raw cron syntax and manages saved automations. | **Cadence & Time Menus:** Frequency (`Hourly`, `Daily`, `Weekly`, `Custom cron`), Day-of-week multi-select, Time-of-day picker, IANA Timezone searchable menu, Model menu (`Flash`, `Flash Lite`, `Pro`). **Row `⋮` Menu:** `Run now`, `Edit Automation`, `View Run History & Logs`, `Enable` / `Pause`, destructive `Delete`. |

---

## 4. Ten-Artboard Master Composition Matrix for Google Stitch

To redesign the entire application cleanly on Google Stitch's infinite canvas without redundant screens, generate these **10 interconnected master artboards** referencing the locked `CMP-*` primitives and `MNU-*` menus above:

| Stitch Artboard # | Master Screen / Flow | Included Styled Components (`CMP-*`) | Key Menus & Overlays to Showcase (`MNU-*`) |
| :--- | :--- | :--- | :--- |
| **Artboard 01** | **Onboarding, Sign-In, Plan & Role Picker** | `CMP-01`, `CMP-03 (A,B)`, `CMP-05 (A,C)`, `CMP-15`, `CMP-17 (#4)` | WIF SSO expansion, scrollable `Select Plan` list with fade masks, 6-Role grid (`Software Engineering` vs `Knowledge Work`). |
| **Artboard 02** | **Home / Empty State & Context Targeting** | `CMP-01` (Home wallpaper/glow), `CMP-02` *(incl. **`Restart to update`** `CMP-03C`)*, `CMP-04 (C,D)`, `CMP-06`, `CMP-07` | `MNU-02` (Customize Sidebar), `MNU-06` (Environment/SSH), `MNU-07` (Projects), `MNU-08` (Branch/Worktree). |
| **Artboard 03** | **Active Conversation, Approvals & `/grill-me`** | `CMP-02`, `CMP-06` *(Conversation History Bar all states)*, `CMP-07` *(Context Ring + Stop `■`)*, `CMP-08`, `CMP-09`, `CMP-10 (#1,#3,#4,#5)`, `CMP-16` *(Voice Dock & Toast Stack)* | `MNU-03`/`04` (Fork/Move), `MNU-10` (`@`), `MNU-11` (`/`), `MNU-12` (Model/Effort/Agent), `MNU-13` (Permissions), `MNU-14` (Context/Quota Popover). |
| **Artboard 04** | **Overview Panel & Split Conversation View** | `CMP-01` (Splitters), `CMP-02`, `CMP-04A` (PR pills), `CMP-06` (Overview launchers & collapsible sections), `CMP-08` (`Forked from` banner) | `MNU-16` (`Customize Sections`), `MNU-17` (GitHub PR Hover Card). |
| **Artboard 05** | **Side Panel: Review Diff, Commit & Comments** | `CMP-11` (Tab strip + Unified/Split Diff), `CMP-12` (Floating Selection Pill + Inline Comment Box), `CMP-17 (#7,#12)` | `MNU-15` (Queued `N Comments` hover preview), Commit Changes modal. |
| **Artboard 06** | **Side Panel: Artifact, PDF, Notebook & Lightbox** | `CMP-07` *(Floating Maximized Composer Pill)*, `CMP-11` (`Preview\|Raw` + Outline `≡`), `CMP-12` *(Image Bounding-Box Comment)*, `CMP-14` *(PDF Bar + Full-Screen Lightbox)* | `MNU-18` (`Export as PDF`), `MNU-19` (`RTL/LTR` file menu), `MNU-22` (Image right-click). |
| **Artboard 07** | **Side Panel: Built-in Browser, Terminal & `/btw`** | `CMP-13` (Browser toolbar + Element Picker, Terminal tabs, `/btw` Side Question tab, MCP App iframe) | `MNU-20` (`Mute Tab` & Browser `⋮`), `MNU-21` (Element Picker `Add to Chat` popover). |
| **Artboard 08** | **Side Panel: Live Swarm Board, Members & DAG** | `CMP-03B`, `CMP-04A` (`Live`), `CMP-05B` (`Board\|Members\|Graph`), `CMP-13 (#3)` | Per-member Model switcher dropdown inside `Members` table & node-edge `Graph`. |
| **Artboard 09** | **Automations & Plugins / Marketplace Views** | `CMP-05 (A,B,C)`, `CMP-15` (Spotlight Hero, Plugin Grid Cards, `Scheduled\|Always on\|Paused` Table & Form), `CMP-17 (#3,#9,#10)` | `MNU-24` (Plugin & MCP `Fix with Agent` `⋮` menus), `MNU-25` (Schedule/Timezone pickers). |
| **Artboard 10** | **Two-Pane Settings, Command Palette & System Dialogs** | `CMP-05D` (Shortcut Recorder), `CMP-15` (Settings cards + QR Remote Control card), `CMP-17 (#1,#2,#5,#6,#8,#11,#14)` | `MNU-01` (App/Tray menu), `MNU-23` (Command Palette category & sort/filter menus). |
