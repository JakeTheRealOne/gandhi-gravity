---
name: "Gandhi Gravity — Design System"
description: "Obsidian-dark AI workspace and agentic research interface with crisp hairline borders, cobalt-blue primary actions, and clean geometric-grotesque typography."
---

## Overview

Gandhi Gravity is a high-density, low-glare agentic workspace designed for deep research, multi-pane artifact inspection, and autonomous task execution. Its personality is **focused, technical, and understated**: pure obsidian surfaces (`#070708`) recede behind crisp white typography (`#FFFFFF`), while a single saturated cobalt accent (`#2F71E3`) directs attention to active selections, primary actions, and system updates.

The visual style blends **Minimalism** with **Low-Contrast Outlines**—avoiding heavy drop shadows in favor of 1px hairline borders (`#232329`) and subtle tonal stepping (`#070708` → `#0E0E10` → `#141417` → `#1C1C21`) to separate navigation, conversation, and artifact panes.

## Colors

The palette is anchored in deep obsidian neutrals (`#070708`) paired with pure white foregrounds (`#FFFFFF`) and a cobalt-blue accent (`#2F71E3`), matching the Default Dark preset.

- **Primary (`#2F71E3`):** Reserved for primary CTAs (`Restart to Update`, `+ Add`, `Set up in chat`), active selection rings, and interactive focus states.
- **Surfaces:** Step outward by 4–6% lightness from the `#070708` canvas to `#0E0E10` (sidebars), `#141417` (cards, composer, flow nodes), and `#1C1C21` (hover states, active pills, popovers).
- **Borders:** Hairline 1px borders (`#232329`) define structural boundaries without visual weight.
- **Semantic Accents:** Amber (`#F59E0B`) for offline/account warnings, violet (`#7C5CFF`) for research callout bars, and emerald (`#22C55E`) for active/connected states.

```yaml
colors:
  surface: "#070708"
  surface-container-low: "#0E0E10"
  surface-container: "#141417"
  surface-container-high: "#1C1C21"
  surface-container-highest: "#26262C"
  on-surface: "#FFFFFF"
  on-surface-variant: "#A1A1AA"
  outline: "#71717A"
  outline-variant: "#232329"
  primary: "#2F71E3"
  on-primary: "#FFFFFF"
  primary-container: "#112240"
  on-primary-container: "#AFC6FF"
  secondary: "#26262C"
  on-secondary: "#F4F4F5"
  callout-accent: "#7C5CFF"
  warning: "#F59E0B"
  on-warning: "#070708"
  warning-container: "#1F170A"
  on-warning-container: "#FCD34D"
  success: "#22C55E"
  on-success: "#070708"
  error: "#FF5449"
  on-error: "#070708"
```

## Typography

Gandhi Gravity pairs **Red Hat Text** for headlines and display moments with **Instrument Sans** for dense UI body copy and **Source Code Pro** for file chips, hex tokens, and inline code.

- **Scale:** Compact and utilitarian, anchored at a `14px` body default (`body-md`) matching the Appearance settings.
- **Hierarchy:** Achieved through subtle weight shifts (`400` → `500` → `600`) and crisp contrast (`#FFFFFF` vs `#A1A1AA`) rather than oversized headings.

```yaml
typography:
  display-md:
    fontFamily: "Red Hat Text"
    fontSize: 28px
    fontWeight: 500
    lineHeight: 36px
    letterSpacing: -0.4px
  headline-lg:
    fontFamily: "Red Hat Text"
    fontSize: 22px
    fontWeight: 600
    lineHeight: 30px
    letterSpacing: -0.3px
  headline-md:
    fontFamily: "Red Hat Text"
    fontSize: 17px
    fontWeight: 600
    lineHeight: 24px
    letterSpacing: -0.1px
  title-md:
    fontFamily: "Instrument Sans"
    fontSize: 15px
    fontWeight: 500
    lineHeight: 22px
  body-md:
    fontFamily: "Instrument Sans"
    fontSize: 14px
    fontWeight: 400
    lineHeight: 21px
  body-sm:
    fontFamily: "Instrument Sans"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 19px
  label-lg:
    fontFamily: "Instrument Sans"
    fontSize: 13px
    fontWeight: 500
    lineHeight: 18px
  label-sm:
    fontFamily: "Instrument Sans"
    fontSize: 12px
    fontWeight: 500
    lineHeight: 16px
    letterSpacing: 0.1px
  mono-sm:
    fontFamily: "Source Code Pro"
    fontSize: 12px
    fontWeight: 400
    lineHeight: 18px
```

## Layout & Spacing

The application uses a **Fluid Multi-Pane Desktop Shell** anchored by a fixed-width `228px` left navigation rail, a `44px` top window chrome bar, and a flexible main stage that either centers a focused workspace (Home, Automations, Plugins) or splits 40/60 between a live agent conversation and a rich Artifact viewer.

- **Base Unit:** Strict `4px` / `8px` grid.
- **Component Padding:** Tight and purposeful (`8px`–`12px` inside list rows and pills; `16px`–`20px` inside cards and modals).
- **Stage Margins:** Centered content columns (`max-w-3xl` to `max-w-4xl`) with `24px`–`32px` horizontal breathing room.

```yaml
spacing:
  xs: 4px
  sm: 8px
  md: 12px
  lg: 16px
  xl: 24px
  2xl: 32px
  3xl: 48px
```

## Elevation & Depth

Gravity relies on **Tonal Layering** and **Low-Contrast Outlines** rather than drop shadows.

- **Base Canvas:** `#070708` for the main conversation, greeting, and plugin/automation stages.
- **Chrome & Sidebars:** `#0E0E10` with a `1px solid #232329` divider.
- **Interactive Cards & Composer:** `#141417` with `1px solid #232329` hairline borders.
- **Popovers & Modals:** `#141417` / `#1C1C21` floating over a `rgba(0,0,0,0.65)` scrim with crisp `1px solid #232329` borders.

## Shapes

Corner radii are soft, modern, and nested proportionally:

- **Full Pills (`9999px`):** Primary CTAs (`Restart to Update`, `+ Add`), segmented controls, model/permission chips, and circular voice submit button.
- **Large Containers (`16px`):** Prompt composer card, Settings modal, Featured plugin banner, and Interface Layout cards.
- **Medium Elements (`10px`–`12px`):** Inner prompt input box, artifact preview cards, warning banners, and popover menus.
- **Small Elements (`6px`–`8px`):** Sidebar navigation items, inline file chips, and icon badges.

```yaml
rounded:
  sm: 6px
  DEFAULT: 8px
  md: 12px
  lg: 16px
  full: 9999px
```

## Motion & Micro-interaction

Motion is crisp, restrained, and functional—never decorative or bouncy.

- **State Transitions:** Hover highlights, border focus, and toggle switches complete in `120ms ease-out`.
- **Popovers & Menus:** Permission and model dropdowns appear in `150ms cubic-bezier(0.2, 0, 0, 1)`.
- **Modals:** Settings overlay enters in `200ms cubic-bezier(0.2, 0, 0, 1)` and exits in `150ms ease-in`.

```yaml
motion:
  state-change:
    duration: 120ms
    delay: 0ms
    timingFunction: ease-out
  popover-enter:
    duration: 150ms
    delay: 0ms
    timingFunction: cubic-bezier(0.2, 0, 0, 1)
  modal-enter:
    duration: 200ms
    delay: 0ms
    timingFunction: cubic-bezier(0.2, 0, 0, 1)
```

## Voice & Content Strategy

- **Tone:** Direct, technical, and calm. System prompts and empty states are concise and action-oriented (`"Ask anything, @ to mention, / for actions"`, `"No automations yet"`).
- **Capitalisation:** Title Case for navigation items, section headers, and button labels (`New Conversation`, `Restart to Update`, `Interface Layout`); sentence case for descriptions and helper text.
- **Terminology:** Consistently use `Conversation`, `Automations`, `Plugins`, `Artifact`, and `Permissions` (`Request Review`, `Auto`, `Turbo`).
- **Timestamps & Figures:** Compact relative timestamps (`20h`, `1d`, `13d ago`) and tabular numbers (`tabular-nums`) in lists and tables.

## Components

Component implementations live as individual HTML sticker sheet files in
`components/`. Each file contains the canonical, styled HTML components with
`<!-- COMPONENT: name -->` comment markers. Read each file before use.

- **Button** → `@components/button.html` — `button-primary`, `button-icon`, `button-with-icon`
- **Card** → `@components/card.html` — `card-elevated`, `card-action`, `card-interactive`, `card-interactive-2`
- **Input Field** → `@components/input-field.html` — `input-field-text`, `input-field-icon`
- **Modal** → `@components/modal.html` — `modal-standard`, `modal-alert`, `modal-drawer`
- **Tabs** → `@components/tabs.html` — `tabs-horizontal`, `tabs-with-icon`
