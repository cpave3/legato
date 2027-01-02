---
version: alpha
name: Legato
description: A clear, operational, state-led control room with tactile, confident tools.
colors:
  primary: "var(--color-lw-accent)"
  on-primary: "var(--theme-canvas, white)"
  primary-soft: "var(--color-lw-accent-soft)"
  on-primary-soft: "var(--color-lw-accent-text)"
  link: "var(--color-lw-link)"
  rail: "var(--color-lw-rail)"
  canvas: "var(--color-lw-ground)"
  panel: "var(--color-lw-surface)"
  raised: "var(--color-lw-raised)"
  selected: "var(--color-lw-selected)"
  ink: "var(--color-lw-text)"
  secondary-ink: "var(--color-lw-text-2)"
  divider: "var(--color-lw-line)"
  boundary: "var(--color-lw-line-strong)"
  focus: "var(--theme-focus, var(--color-lw-accent))"
  running: "var(--color-lw-live)"
  running-wash: "var(--color-lw-live-soft)"
  needs-attention: "var(--color-lw-needs)"
  needs-attention-wash: "var(--color-lw-needs-soft)"
  complete: "var(--color-lw-done)"
  complete-wash: "var(--color-lw-done-soft)"
  error: "var(--color-lw-error)"
  error-wash: "var(--color-lw-error-soft)"
  danger: "var(--color-lw-danger)"
  danger-line: "var(--color-lw-danger-line)"
  idle-wash: "var(--color-lw-idle-soft)"
  legato-message: "var(--color-lw-notice)"
  legato-message-wash: "var(--color-lw-notice-soft)"
  legato-message-line: "var(--color-lw-notice-line)"
typography:
  page-title:
    fontFamily: "var(--font-lw)"
    fontSize: "1.25rem"
    fontWeight: 600
    lineHeight: "1.75rem"
  section-title:
    fontFamily: "var(--font-lw)"
    fontSize: "1rem"
    fontWeight: 600
    lineHeight: "1.5rem"
  body:
    fontFamily: "var(--font-lw)"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: "1.25rem"
  body-dense:
    fontFamily: "var(--font-lw)"
    fontSize: "0.8125rem"
    fontWeight: 400
    lineHeight: "1.25rem"
  reading:
    fontFamily: "var(--font-lw)"
    fontSize: "1rem"
    fontWeight: 400
    lineHeight: "1.625rem"
  label:
    fontFamily: "var(--font-lw)"
    fontSize: "0.75rem"
    fontWeight: 500
    lineHeight: "1rem"
  code:
    fontFamily: "var(--font-lw-mono)"
    fontSize: "0.75rem"
    fontWeight: 400
    lineHeight: "1rem"
rounded:
  sm: "0.25rem"
  md: "0.375rem"
  lg: "0.5rem"
  xl: "0.75rem"
  full: "9999px"
spacing:
  "1": "0.25rem"
  "2": "0.5rem"
  "3": "0.75rem"
  "4": "1rem"
  "5": "1.25rem"
  "6": "1.5rem"
  "8": "2rem"
  "12": "3rem"
motion:
  state-change: { duration: 150ms, delay: 0ms, timingFunction: "cubic-bezier(0.4, 0, 0.2, 1)" }
  surface-enter: { duration: 200ms, delay: 0ms, timingFunction: "cubic-bezier(0.2, 0, 0, 1)" }
  surface-exit: { duration: 150ms, delay: 0ms, timingFunction: "cubic-bezier(0.3, 0, 1, 1)" }
  loading-enter: { duration: 200ms, delay: 150ms, timingFunction: ease-out }
components:
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    typography: "{typography.body}"
    rounded: "{rounded.md}"
    padding: "0 1rem"
  button-secondary:
    backgroundColor: "{colors.raised}"
    textColor: "{colors.ink}"
    typography: "{typography.body}"
    rounded: "{rounded.md}"
    padding: "0 1rem"
  button-outline:
    textColor: "{colors.ink}"
    typography: "{typography.body}"
    rounded: "{rounded.md}"
    padding: "0 1rem"
  button-danger-outline:
    textColor: "{colors.danger}"
    typography: "{typography.body}"
    rounded: "{rounded.md}"
    padding: "0 1rem"
  input:
    backgroundColor: "{colors.canvas}"
    textColor: "{colors.ink}"
    typography: "{typography.body}"
    rounded: "{rounded.md}"
    height: "2.25rem"
    padding: "0 0.75rem"
  page-header:
    backgroundColor: "{colors.canvas}"
    textColor: "{colors.ink}"
    typography: "{typography.page-title}"
    padding: "1rem 1.5rem"
  section-label:
    textColor: "{colors.secondary-ink}"
    typography: "{typography.label}"
  chip:
    backgroundColor: "{colors.raised}"
    textColor: "{colors.secondary-ink}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "0.125rem 0.375rem"
  chip-legato-message:
    backgroundColor: "{colors.legato-message-wash}"
    textColor: "{colors.legato-message}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "0.125rem 0.375rem"
  legato-message:
    backgroundColor: "{colors.legato-message-wash}"
    textColor: "{colors.ink}"
    typography: "{typography.body}"
    rounded: "{rounded.lg}"
    padding: "0.5rem 0.75rem"
  status-running:
    backgroundColor: "{colors.running-wash}"
    textColor: "{colors.running}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "0.125rem 0.5rem"
  status-needs:
    backgroundColor: "{colors.needs-attention-wash}"
    textColor: "{colors.needs-attention}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "0.125rem 0.5rem"
  notice-info:
    backgroundColor: "{colors.complete-wash}"
    textColor: "{colors.complete}"
    typography: "{typography.body}"
    rounded: "{rounded.lg}"
    padding: "0.5rem 0.75rem"
  notice-success:
    backgroundColor: "{colors.running-wash}"
    textColor: "{colors.running}"
    typography: "{typography.body}"
    rounded: "{rounded.lg}"
    padding: "0.5rem 0.75rem"
  notice-warning:
    backgroundColor: "{colors.needs-attention-wash}"
    textColor: "{colors.needs-attention}"
    typography: "{typography.body}"
    rounded: "{rounded.lg}"
    padding: "0.5rem 0.75rem"
  notice-error:
    backgroundColor: "{colors.error-wash}"
    textColor: "{colors.error}"
    typography: "{typography.body}"
    rounded: "{rounded.lg}"
    padding: "0.5rem 0.75rem"
  empty-state:
    textColor: "{colors.secondary-ink}"
    typography: "{typography.body}"
  navigation-item:
    backgroundColor: "{colors.rail}"
    textColor: "{colors.secondary-ink}"
    typography: "{typography.label}"
    rounded: "{rounded.lg}"
  navigation-item-active:
    backgroundColor: "{colors.selected}"
    textColor: "{colors.ink}"
    typography: "{typography.label}"
    rounded: "{rounded.lg}"
  group-panel:
    backgroundColor: "{colors.panel}"
    textColor: "{colors.ink}"
    rounded: "{rounded.xl}"
    padding: "1rem"
  list-row:
    backgroundColor: "{colors.panel}"
    textColor: "{colors.ink}"
    typography: "{typography.body}"
    padding: "0.75rem 1rem"
  task-card:
    backgroundColor: "{colors.panel}"
    textColor: "{colors.ink}"
    typography: "{typography.body-dense}"
    rounded: "{rounded.lg}"
    padding: "0.625rem 0.75rem"
  dialog:
    backgroundColor: "{colors.panel}"
    textColor: "{colors.ink}"
    rounded: "{rounded.xl}"
    padding: "1.25rem"
---

# Design System: Legato

## Overview

**Creative North Star: "The Control Room"**

Legato is a product tool: dense, operational and state-led. Its screens let the operator scan work, tell agent activity from requests that need them, and act without losing their place. Hierarchy comes from state, type and surface roles, not decoration.

Components feel **tactile and confident**: layered surfaces and slightly raised controls, no decorative effects. This file covers the web app (`web/`), and through the shared roles the desktop shell, Android and theme-aware artifacts. It is not the documentation site's design.

**Key characteristics**
- Colour roles named for what they do, never for a hue.
- Dense, legible content with a clear current location and state.
- Distinct rail, canvas, panel and raised-control planes.
- One look across every page and every theme: the default Legato theme and the named themes use the same roles.

## Colors

Colour carries function: where to read, what is interactive, what is selected and what needs attention.

**Authority.** [themes/palettes.json](themes/palettes.json) owns the named themes' colours, materials and ink contract; [themes/render.ts](themes/render.ts) derives the web and desktop materials; Android reads the same JSON. The default Legato theme's values are the `--color-lw-*` block in `web/src/index.css`. The frontmatter binds roles to those variables and creates no second palette.

**Every component uses a role.** Raw Tailwind palette classes (`zinc-*`, `neutral-*`, `indigo-*`, `red-*`, `emerald-*`, `amber-*`) are legacy: `theme-utilities.css` maps them to roles for named themes only, so in the default theme they render as raw Tailwind colours. New code never adds one; touched code moves to the `lw-*` utility of its role.

### Primary
- **primary** marks the one main action of a view, the selected item's boundary and focus. Not a second link colour.
- **on-primary** is paired with primary by the theme; never assume white.
- **primary-soft / on-primary-soft** tint a selected chip or the current item in a list.
- **link** is interactive text, underlined in running prose.

### Neutral
- **rail**: recessed navigation and structural chrome.
- **canvas**: the steady reading and terminal ground. Never changed locally to fake depth.
- **panel**: grouped content above the canvas.
- **raised**: controls and small elevated surfaces on a panel.
- **selected**: the current choice, distinct from hover and focus.
- **ink / secondary-ink**: content and supporting metadata, both readable on their surface (secondary-ink is 6.7:1 on canvas in the default theme).
- **divider / boundary**: quiet structural separation versus the edge that makes a control findable. Different roles; never swap them.

### Operational states
running, needs-attention, complete, error and idle each have an ink and a wash. A state is always the wash, an icon and a text label, never hue alone. The meaning of each state holds across themes. Server tints (`TintBand`) identify a Legato and never mean status. The Reeve's violet (`--theme-keyword`) marks the Reeve's own entry (decision 7's wash); what the Reeve says in a conversation (a said line, another instance's Reeve message, a peer approval) sits on a neutral surface with its crown icon and a label, never a violet tint or a side stripe. **danger** is the ink of destructive actions; it is not the error state.

### Legato's messages
**legato-message**, its **wash** and its **line** mark the words Legato sends into an agent's conversation (`Legato · review pass`, `Legato · steward`, `Legato · hook <name>`, every `[legato <kind>]` message drawn as a bubble), so they read apart from the operator's own message at a glance. The bubble is the wash with a 1px line on every side and the label (info icon, `Legato · <kind>`) in legato-message; its body stays in ink. An event row (`change set`, `restart`, `agent`) stays neutral and only its `Legato · <kind>` chip takes the accent (`Chip` tone `notice`).

It comes from the applied theme, never a hue of its own: the theme's cyan (the terminal's ANSI cyan, a named theme's `type`) is the label, moved toward the text until it reads at 4.5:1 on the wash; the wash and the line mix it into the canvas at 12% and 45% (`legatoMessageColors` in `themes/render.ts`, recipe `legato_message` in `themes/palettes.json`). The default theme's are `#4fd1c5` on `#182829`, line `#2d6764`; Ocular Light's `#286169` on `#dce1dd`. Every kind shares the one accent: the label names the kind, and a hue per kind would borrow the state colours. It is not a state, and another agent's or the Reeve's words never take it.

## Typography

Product UI uses **Geist Sans** (`--font-lw`) for every word and **Geist Mono** (`--font-lw-mono`) for code, IDs, durations and aligned figures only. The `body` element itself uses `--font-lw`, so no page falls back to the system font.

The scale, in px: **12** (label: chips, metadata, rail and tab labels), **13** (body-dense: board cards, lists, Shipping and Mission rows), **14** (body: forms, dialogs, settings), **16** (section-title, and reading text in plan and review documents), **20** (page-title, every page's h1). Document headings inside rendered Markdown may use 18 and 24. Nothing renders below 12px. body-dense is the `text-body-dense` utility. Numbers that line up or update use `tabular-nums`.

Two weights per screen carry it: 400 and 600, with 500 for labels and buttons. Secondary text is lower in the hierarchy by size and secondary-ink, never by opacity. Prose in reading views runs at most 65ch.

## Layout

Spacing comes from the quarter-rem scale in the frontmatter (4, 8, 12, 16, 20, 24, 32, 48 px). Tight within a group, generous between groups, more space above a heading than below it.

**Page frame.** Every routed page starts with the shared `PageHeader`: the h1 (page-title), an optional count, optional view tabs under it, actions on the right, and a divider rule under the band. The h1 says the same word as the rail label. On an item's page (a review tour, a brief) the h1 is still the rail word; the item's name is an h2 in the band under it (`ItemHeading`), after a back link to the list, and the view tabs follow it. The rule runs the window's width; the band's content sits on the page's content column, so the h1 and the content share one left edge. Content sits on a centred column whose width the page's archetype sets (below); within it, reading prose (a plan or review document, a macro's text) caps its measure at 65ch. A page that refreshes says when it last read ("Updated 2m ago") beside a labelled Refresh button.

### Page archetypes

Every page is one of five archetypes. Pages of one archetype share their structure; a detail page may look different from another detail page, but its header, column, notices, actions and metadata sit in the same places. The page-by-page audit and the reasons are in `docs/analysis/page-archetypes-leg-869.md`; a new page names its archetype there.

**Columns and gutters.** Content sits on one centred column (`PageColumn`, widths in `shell/pageWidth.ts`): **reading** 960px for an item's document, **list** 1080px for lists and for detail pages that hold cards rather than one document, **wide** 1280px for overviews of figures and tables, **full** for workspaces. The gutters are 16px on a phone, 24px from `sm`, 32px from `lg`, and past the column's width they grow with the window, so the column stays centred and never pins to the left edge. Nothing scrolls sideways at 320px; a table that must be wider scrolls inside its own region.

- **List** (Plans, Designs, Review, Macros, Workflows with its Runs, Workflows and Evals tabs, Learning, Knowledge). Built with `ListPage`, `ListSection`, `ListRows`, `ListRow`, `FilterBar` (`shell/ListParts.tsx`, `shell/FilterBar.tsx`).
  - *Header:* `PageHeader` with the page's one primary action ("New macro") and, when it refreshes, Updated and Refresh. Header actions are the `sm` size, so every header band is the same height. A selection mode (Review's Select) replaces the actions with what is picked and what to do with it.
  - *Filters:* one `FilterBar` at the top of the column: the search first and widest, then the selects, each with a visible label above it; Any is a select's empty choice. A filter that narrows only one group sits at the top of that group.
  - *Groups:* `ListSection`s in a column 32px apart, what waits for you first. A group's heading is section-title with its count beside it (needs-attention when it waits for you) and, from `md`, a short note at the right on how it is ordered. A group with nothing says so in one quiet line, or is left out when its absence says enough.
  - *Rows:* a group's rows sit on one panel (`ListRows`), divided by rules, never a separate bordered card per row. A row (`ListRow`) has, left to right: an optional leading part (a thumbnail, a state), then the facts line (kind, key, state chip, revision, when) above the title (an h3, body, 600) and at most two lines of summary, then a trailing part (what needs you, when, an arrow). The whole of that is one link to the item. The row's own actions sit at its right outside the link; anything about the item that is not the item (the workflow gate that waits on it, its task) sits under it as a footer band. Hover is raised; the row J/K focus rests on is selected. A list whose rows compare along the same columns (the Workflows tab's list, Audit's log) draws them as a table on the same panel, with column heads that sort; it keeps the row's link, actions and states.
  - *Opening an item:* the row's link goes to the item's own page; the item's page leads back with "All <items>". A list never opens an item in place, except Session history's side panel.
  - *States:* loading is `LoadingState` filling the column; failed to load is an error `InlineNotice` at the top of the column with Retry, keeping any rows already read; nothing at all is `EmptyState` with at most one action; filtered to nothing is one line with "Clear filters".
- **Detail** (a plan, a review brief, a workflow run, a learning, a Mission item, an eval). Built with `DetailPage` and `ItemHeading`.
  - *Header:* `PageHeader` with the rail word, `ItemHeading` in its band (back link, the item's name as an h2, its facts: key, kind, state chip, revision), then the view tabs. The verdict bar or the item's main actions are the header's actions, at the right; secondary actions go in a ⋯ menu there.
  - *Column:* the document on the reading column, centred. A detail that holds cards with an index beside them (the review brief) or panels and tables (a Mission item, an eval's scorecard) uses the list column.
  - *Notices* about the item (an earlier revision, a failed action, where else it is shown) sit at the top of the column, above the document, not as full-window bands.
  - *Side panel:* a panel the item needs beside it (plan feedback) docks at the right of the reading column from `lg`, 25rem wide. The column and the panel are centred together (at most 960px plus 25rem), and the header's row spans both, so the h1 shares the document's left edge and the actions end above the panel. Below `lg` it is a sheet opened from the header.
  - *States:* loading and failure keep the header band with the rail word, and show `LoadingState` or the error in the column.
- **Overview** (Shipping, Mission, Reports, Audit, Remote, Session history). Built with `PageFrame`.
  - *Header:* `PageHeader` with Updated and Refresh, and the view tabs (Reports' Time and Usage, Mission's lane tabs).
  - *Column:* wide for figures and tables (Reports, Audit, Remote, Session history), list for an overview made of rows (Shipping, Mission).
  - *Order:* a summary first (figures or a strip of counts), or focused lane tabs (Mission) with a compact fleet pulse footer, then sections, what waits for you first; a period or range picker sits at the top of the column like a list's filters.
- **Workspace** (Board, Agents, the design canvas, a workflow's graph and its editor, the tour's Diff view, the Workflows map, a knowledge room). The surface uses the whole window. Its header is `PageHeader` or `CanvasHeader` on the full width; it has no content column, and its gutters are 16px, then 24px from `sm`, as the board's columns are.
- **Settings** keeps its own frame: the category nav beside one category, centred at 1152px with the category's content at 768px.

Web navigation is the 64px left rail at `md` and wider, and a five-slot bottom bar with More below it; the app reserves the bar's height and the safe areas. Boards change composition on a phone rather than shrinking. Check 320px and 390px as well as wide views.

Platform exceptions stay: desktop's 68px server dock and 40px title bar; Android's single-column screens and 16dp gutters.

## Elevation & Depth

Depth is tonal layers plus soft structural shadows: the rail recedes, the canvas stays steady, panels group, raised surfaces make controls tangible.

- **Control:** `var(--shadow-lw-control)` for raised and selected controls.
- **Panel:** `var(--shadow-lw-panel)` for grouped elevated content, not every row.
- **Overlay:** `var(--shadow-lw-overlay)` for menus, popovers, sheets and dialogs, one shadow tier above panel, defined in every theme. Overlays still written as Tailwind `shadow-xl`/`shadow-2xl` or raw values move to it as their pages move to the shared parts.

Nothing glows. A shadow always has a vertical offset and shows a tier.

## Shapes

Radius follows size: **sm** (4px) chips, badges, kbd; **md** (6px) buttons, inputs, menu items; **lg** (8px) cards and nav items; **xl** (12px) panels, dialogs, sheets; **full** toggles, dots and avatars. A nested radius is the outer minus the padding. Borders are 1px. The off-scale `rounded-[10px]` and `rounded-[14px]` of the voice UI move to md and xl, as the spawn dialog's have.

## Motion & Micro-interaction

Motion explains a change of state. Hover, press and toggle use **state-change** (Tailwind's `transition-colors` default). Menus, sheets and dialogs enter with **surface-enter** and leave with **surface-exit**. `LoadingState` fades in with **loading-enter**, so a fast load never flashes it. Transitions name their properties; nothing uses `transition: all`.

Loops are for live state only: the working-agent trace (`lw-trace`), the voice ring while listening or speaking, the recording dot, the streaming caret and spinners. Each stops under `prefers-reduced-motion` (the global rules in `web/src/index.css`) and under the operator's own Animated agent activity and Glitch effect settings, which are never changed silently.

## Voice & Content Strategy

- **Tone of voice:** plain, precise, calm. Facts over adjectives. The product never speaks as "we".
- **Capitalization:** sentence case for headings, buttons, labels, section labels, chips, tabs and menu items. No tracked all-caps eyebrows.
- **Terminology:** the rail label is the page's name everywhere: Mission, Agents, Ensemble, Board, Review, Shipping, Plans, Designs, Workflows, Macros, Knowledge, Learning, Reports (tabs Time and Usage), Remote, Audit, Settings. A task on the board is a **card**; the human is **you** in the UI (and "the operator" only in text an agent reads). Avoid: Flows, Plan queue, Review queue, Time & usage, Audit log, Mission Control as a title.
- **Button and action labels:** a verb naming the outcome, with its object when the context leaves it open: "New card", "Open plan", "Request changes". Dialog buttons repeat the verb ("Delete card", "Cancel"). No "+" glyph in the label; use the Plus icon.
- **Errors:** "Could not <what>: <why>." with the next step when there is one, impersonal, placed next to their source; `role="alert"` for errors, `role="status"` for routine updates. Never "Failed to …", "Please …" or a bare "Error".
- **Empty states:** the shared `EmptyState`, centred in the content area: a small line icon, a heading that names the state ("No runs yet", "Nothing to review"), at most one sentence with a fact the reader needs, and at most one action starting with a verb. Failed-to-load is an error, never an empty list.
- **Loading:** the shared `LoadingState`, naming what loads ("Loading the session").
- **Numbers, dates and units:** numerals; relative time for recent events ("2m ago", "just now") with the absolute time on hover; durations and IDs in Geist Mono; units always given.
- **Placeholders** show an example value; every field has a visible label.

## Components

Shared web components live in `web/src/components/ui/` and `web/src/components/shell/`. Reach for them first and extend with a variant instead of forking.

- **Button** (`ui/Button.tsx`): variants primary, secondary, outline, ghost, danger-outline, all on lw roles; sizes default (44px min height), sm (36px), icon (44px), icon-sm (36px). One primary per view or group. The success/warning/destructive fill variants are retired.
- **Verdict bar** (plans, designs, reviews): Approve = primary; Request changes = outline; Reject = danger-outline. Same order and labels on every page.
- **Go to agent** (`GoToAgentButton`, resolved by `lib/subjectAgent.ts`; LEG-799): the way from an item's page back to the agent behind it. It is the first of the header's actions on the plan, design, review tour, review brief, workflow run and work item pages, an outline sm button with the `Bot` icon, labelled **Go to agent** while the agent runs (its tooltip names the agent and its slot). Once that agent has ended it stays as a disabled **Agent ended**; it is left out when the item has no agent, or several and none is its own. Never a bare link to `/agents`: it promises one agent.
- **Knowledge room** (`knowledge/RoomEditor.tsx`, `knowledge/RoomRail.tsx`; LEG-1048): the page's Markdown on the canvas, styled in place (headings at 1.6/1.35/1.15em, 600), at most 72ch, with the paired agent's conversation in a 25rem rail at the right from `lg` and a sheet below it. Who changed text is shown for 4 s by a wash and a title naming them, never hue alone: the agent's edit in the running wash with a caret labelled with the agent's name (12px), an outside change in the notice wash with the header's "Changed outside the room · merged" and a title naming Obsidian or the agent that wrote it, another editor's in the accent wash. A failed spoken turn or a microphone that stops is an error notice; Preview draws the Markdown on the reading column, Mermaid included. Tables and Mermaid diagrams are drawn in place in the editor while the cursor is outside them (`knowledge/roomBlocks.tsx`), as Obsidian's Live Preview does: a click or the cursor shows the Markdown again. Tables are 14px in the room (`MarkdownBody`'s 12px is for side panels) and scroll sideways inside the 72ch column; a diagram that cannot be drawn is an error `InlineNotice` with Mermaid's reason and **Edit source**, never a blank area. Images in a room (Preview and drawn tables) show as their alt text: a knowledge page has no attachments, so nothing on it makes the browser fetch an address. The agent's text is revealed over 250 ms, and not at all with reduced motion.
- **PageHeader** (`shell/`): see Layout. Inside a `PageFrame` it takes the frame's width; elsewhere pass `width`, or it runs the full width.
- **Page frames** (`shell/PageFrame.tsx`): `PageFrame` (header, then the body scrolling on one column), `ListPage` and `DetailPage` (the list and detail archetypes), `PageBody` and `PageColumn` for a page that lays out its own body. See Page archetypes.
- **List parts** (`shell/ListParts.tsx`, `shell/FilterBar.tsx`): `ListSection`, `ListRows`, `ListRow`, `EmptyLine`; `FilterBar`, `SearchField`, `FilterSelect`. **ItemHeading** (`shell/ItemHeading.tsx`): the item's band on a detail page.
- **Section label**: sentence case, label typography, secondary-ink.
- **Chip / status**: label typography, sm radius, a wash with its ink, and an icon or a word that names the state. Kinds of thing ("Plan", "Design") use the neutral chip; Legato's label on an event row in a conversation uses the `notice` tone (legato-message, see Colors).
- **Agent kind badge** (`AgentKindBadge`, tones in `lib/agentKind.ts`): names the agent tool and its connection (`native` or `terminal`) with a 1px tinted border, soft wash, and ink from the shared `lw-*` roles — distinct in shape and copy from borderless operational-state chips with glyphs. Claude Code uses `needs`, Chimera uses `accent`, Codex uses `done`, Antigravity uses a four-hue gradient border and soft wash from the theme's `done`, `error`, `needs` and `live` roles with solid ink (`.lw-badge-antigravity`), Pi uses `live`, and Shell or unknown adapters use the neutral `raised` / `line` / `secondary-ink` role.
- **Inputs**: visible label, canvas fill, boundary edge, focus ring in the focus role (`ui/fieldFocus.ts`: `fieldFocus` on a field, `fieldFocusWithin` on a wrapper whose field sets `outline-none`); compact settings fields stay 36px, phone fields 44px.
- **Checkbox** (`ui/Checkbox.tsx`): a visually hidden native input driving a 20px box (4px radius, accent fill with a white check when ticked, focus ring on the box) on a 44px row, 36px from `sm`; the label is the row, with an optional faint sub-line under it. The spawn dialog's resources, managed hooks, engram remember, save-preset and sandbox toggles use it; session-policy radios take the same 20px size. A check row inside a bordered ground panel replaces checkbox-chips.
- **Dialog / ConfirmDialog** (`ui/Dialog.tsx`, `ui/ConfirmDialog.tsx`, `useConfirm`): focus moves in, stays in, Escape closes, focus returns. Every confirmation uses ConfirmDialog, never `window.confirm`; a destructive confirm names the object and its consequence and uses danger-outline for the verb.
- **Command palette** (`command-palette/CommandPalette.tsx`, `hooks/useCommandPalette.ts`, LEG-1023): upper-third centred modal (`max-w-[660px]`) on wide screens and full-height top-anchored sheet on phones (`16px` input, 44×44 header trigger + row in `MoreSheet`, leaving the 5-slot bottom bar unchanged). Opens with `/` outside editable targets/terminals/CodeMirror/modals (or `⌘K`/`Ctrl+K` outside terminals, or the Search `/` button at the top of `NavRail`), uses `useModalLayer` and the ARIA combobox/listbox pattern, and highlights matched substrings without splitting words.
- **InlineNotice** (`ui/InlineNotice.tsx`): info, success, warning, error on the state washes and inks, icon plus text, 1px border on all sides. A toast is one that floats at the bottom right, from `md` up only: a phone shows no toasts, so what must be seen there is said in place.
- **LoadingState**, **EmptyState**: see Voice & Content Strategy.
- **Navigation**: the rail and phone tab bar show icon plus a 12px label. Counts use the needs-attention or error tone with a number. The current item uses selected with ink. On phones the **More** badge shows the same waiting count as Mission’s bell. The first action in More is **Attention**, with a bell and a count when positive. It replaces More with the sheet over the current page. Incoming items update the badge and leave the sheet closed.
- **Agent list row** (`AgentSidebar`, `AgentSidebarTask`, the phone picker in `AgentSelect`; LEG-873): two lines. The agent tool's logo in a fixed 14px square (each mark fitted inside it, its own colours, or the text or accent ink for a one-colour mark; a neutral icon in secondary ink for a tool with none; left out entirely when Settings › Appearance turns logos off), the key in Geist Mono and secondary-ink, the row's marks, then the quiet activity strip at the right; under it the title in ink with the time in its state at the right. Marks (`AgentRowMarks`) are 12px lucide icons for what is out of the ordinary only, each `role="img"` named in words: needs you (diamond, needs-attention; a triangle in error for an error), a wait on the Reeve (crown, the Reeve's violet), context 70% full or more, sub-agents running, outside the sandbox, notifications, a note to read. Everything else (stage and reason, the work's state, tool, context) is the row's tooltip and the conversation header, never another line. A task with several agents is the same two lines (key, an agent count, the needs mark; title and time) over one line per slot (logo, slot name, marks, strip, time); collapsed, it shows one merged strip. Group headings are sentence case, an icon, the label and the count, and fold. The quiet strip (`ActivityBar quiet`) has 5×8px cells mixed toward the panel and its newest cell in full colour. In the list, the usage summary and the Reeve take one line each.
- **Measured signals** (the trace on a run's page, `workflow-run/RunTrace.tsx`; LEG-910): a definition list, the label in secondary-ink and the value in Geist Mono with `tabular-nums`. A value that is only part of the truth keeps its number with a line under it in secondary-ink saying why ("Partial: counted for the whole card"). A value that is not known has no number: the line says its state and why ("Not captured: …", "Pruned: …", "Not applicable: …"). Never show an unknown as 0 or a dash, and never by colour alone. Repeated items (attempts) list the latest first.
- **Scores** (the run page's Scores card, `workflow-run/RunScores.tsx`; LEG-915): rows on one bordered panel per eval, divided by rules. A row is the scorer's name (500) with its step in Geist Mono, and at its right a state chip: Pass (complete) or Fail (error) with the value beside it in Geist Mono, else Pending, Unknown or Skipped (idle) or Error (error), each with its icon and word. Unknown, skipped and error are never drawn as a fail. Under it, in secondary-ink: the reason in words, the coverage of each path read (as Measured signals word it) and the evidence. A human scorer's choices are a **segmented control**: a `role="group"` named "Your score for <scorer>" on the canvas fill with a boundary edge, its options 32px buttons with `aria-pressed`, the chosen one raised on selected with ink. A choice no longer declared says so in words ("Stale: …") and is never only a colour; earlier choices follow as one "Earlier:" line, the newest first. A precision scorer's row (LEG-1090, `workflow-run/FindingMarks.tsx`) lists its findings instead of choices: "N of M findings marked" in secondary-ink, then the findings on one bordered panel divided by rules, each its title (500), its pull request and `path:line` in Geist Mono and up to two lines of its body in secondary-ink, with the same segmented control ("Your mark for <title>", Real and False) at its right; an earlier precision is its percentage in the Earlier line.
- **Captured badge** (a trial's run page, `workflow-run/RunShadow.tsx`; LEG-923): a step a trial captured carries the `notice` chip with the word **Captured** beside its title, in the step list, its panel and the Captured effects card: Legato saying the step sent nothing, never a state colour alone. Its preview sits beside the primary's same step in two columns (one below the other at phone width), each headed in secondary-ink ("Would have sent", "Sent by wr-…"). A chat message is drawn as its channel shows it, on the canvas fill: the bot and channel in secondary-ink, the text in ink, its buttons outline and disabled (`cursor-not-allowed`, 70% opacity), so a preview is never a way to send. The shadow's banner is a note on the surface panel: "Shadow of wr-… — nothing sent" (500), the primary a Geist Mono link, the eval and variant under it in secondary-ink.
- **Eval tag** (agent lists; LEG-923): the one row mark that is a word, **Eval**, 11px, 500, secondary-ink on the raised fill, sm radius, with a title saying it is a trial's or a judge's agent.
- **Scorecard** (an eval's page, `components/evals/Scorecard.tsx`; LEG-914): a table on a panel, rows the observed variants (the row head in ink, its runs and assigned names in secondary-ink, and a `?` tier explained under it in words, "? tier not recorded"), a column per scorer whose head names its kind and short digest in Geist Mono. A cell's value is Geist Mono with `tabular-nums` (`67%` then `2 of 3` in secondary-ink); what did not score is listed under it by name (`1 unknown`, `1 error`), never folded into a fail. A cell with fewer than 3 scores is dimmed to secondary-ink and says so in words ("n 2, fewer than 3 scores"), never by colour alone. Cost medians follow the Measured signals rule: an unknown median reads "Not captured", never 0. The table scrolls inside its own region at phone width. Shadow reviews (LEG-1094) are a table of their own on the same panel, a row per variant (its preset and review count under it in secondary-ink), Confirmed and Recall each a percentage in Geist Mono over its counts ("3 of 4 findings"), or "Not applicable: …" in secondary-ink, never 0; a row of fewer than 3 shadow reviews is dimmed and says so.
- **What a pass was given** (a review loop's passes on the run page, `ReviewPassesGiven.tsx`; LEG-1076): a list, each pass its number in ink and its digest's first 12 hex digits in Geist Mono with the full digest as its title; a preset that changed since the baseline pass is a `role="note"` line in needs-ink naming each module and its versions, never colour alone. **What this pass was given** is a link-ink Disclosure; open, the manifest (as indented JSON) and the prompt each sit under a 12px secondary-ink heading in a scrolling block (max 20rem) on the ground fill with a boundary edge, Geist Mono 12px, wrapped. A pass's repeated nits (LEG-1101) sit under its line, indented, 12px secondary-ink: a count ("2 repeated nits left out, not posted"), then a list (labelled "Pass N repeated nits"), each nit its title in ink, its place (`path:start–end`) in Geist Mono and the finding it repeats ("Repeats pass 1: <title>"); no state colour, since nothing waits on them.
- **Shadow reviews** (a real loop's run page, `ReviewShadowReviews.tsx`; LEG-1094): under the passes, a section-title-sized heading, then one table per pass (labelled "Pass N") on a bordered surface panel that scrolls inside its own region at phone width. Columns: a 12px secondary-ink row head, the real review, then each shadow review (its variant in ink, its eval and preset in secondary-ink). The first rows compare (Verdict, Blocking, Tokens, Wall time, Prompt); costs are Geist Mono `tabular-nums`, and an unknown one follows Measured signals in words ("Not captured", "Not ended", "Not applicable: skipped"); a skipped or failed shadow pass names its state and reason in the Verdict row. Then a row group of findings: matched findings share a row, each its title in ink over its severity word and `#pr path:start–end` in Geist Mono; an empty side reads "Nothing on these lines" in secondary-ink. No state colour: nothing here waits on you.
- **Disclosure**: ChevronRight/ChevronDown icons from lucide (`ui/DisclosureIcon`), never ▶ ▼ text glyphs, on a button that carries `aria-expanded`.
- **Icons**: lucide-react only, 1.5–2px stroke, sized to the text beside them, `aria-hidden` when a label sits next to them; an icon-only control has an `aria-label`. The one exception is an agent tool's mark (below).
- **Agent tool marks** (`AgentToolMark`, `DefaultAgentMark`, `AgentSelectFrame`; LEG-1037): wherever a tool is chosen, its mark sits before its name, `aria-hidden`, never alone and never on a status surface. The registry in `lib/agentKind.ts` names each adapter's mark; no picker names a tool. Vendor marks are the published files, unchanged and in their own colours (Codex's one-colour mark takes ink); Chimera's placeholder takes the accent role; Default is lucide Gauge (except where the choice names the default tool, as Macros' "Your default (Codex)" does: there it takes that tool's mark), Shell SquareTerminal and an unknown adapter Bot, in secondary-ink. 16px beside a name, 20px above it in a phone cell. The spawn dialog's **Agent** is a three-column radio grid in one well (canvas fill, boundary edge): the chosen cell selected with ink and the control shadow, hover raised; one tab stop, arrow keys move the choice; while loading, placeholder cells keep its shape and fade in with `lw-loading`, so a quick read never flashes them. A native select of tools keeps its own list and is led by the chosen tool's mark.
- **A credential approval's scope** (`ScopeChoice` in `approvals/ApprovalCardParts.tsx`; LEG-1116): when an approval offers a wider grant, the scope is chosen apart from the time, so the card never lists five allow buttons. Above the choices, the segmented control of Scores (`role="group"` named "What the grant covers", canvas fill, boundary edge, `aria-pressed`, the chosen one raised on selected with ink): **This request**, pressed by default, and **Any <operation>**. Below `md` its two halves fill the card's width at 44px. Under the wider choice, one secondary-ink line says what it covers in the server's words, and **Once** is not offered. The first duration stays the primary button under either scope.
- Controlled eval attempts show requested and observed windows, compaction sizes with their source, and host verification in the existing trace definition list. Missing measurements read “unavailable”.
- **Quaver** shares the monochrome Pi mark. The picker and native badge distinguish the two by name.

- **Agent tool marks** (`AgentToolMark`, `DefaultAgentMark`, `AgentSelectFrame`; LEG-1037): wherever a tool is chosen, its mark sits before its name, `aria-hidden`, never alone and never on a status surface. The registry in `lib/agentKind.ts` names each adapter's mark; no picker names a tool. Vendor marks are the published files, unchanged and in their own colours (Codex's and Pi's one-colour marks take ink); Chimera's placeholder takes the accent role; Default is lucide Gauge (except where the choice names the default tool, as Macros' "Your default (Codex)" does: there it takes that tool's mark), Shell SquareTerminal and an unknown adapter Bot, in secondary-ink. 16px beside a name, 20px above it in a phone cell. The spawn dialog's **Agent** is a three-column radio grid in one well (canvas fill, boundary edge): the chosen cell selected with ink and the control shadow, hover raised; one tab stop, arrow keys move the choice; while loading, placeholder cells keep its shape and fade in with `lw-loading`, so a quick read never flashes them. A native select of tools keeps its own list and is led by the chosen tool's mark.

Dialogs share focus containment and restoration, background isolation, topmost Escape and reachable actions. Desktop side columns stay nonmodal; phone sheets use the modal contract. Action menus share measured placement and keyboard behaviour. Settings shows one category at a time with search, explicit scope and stable deep links; text edits save explicitly and survive rejected requests.

## Do's and Don'ts

### Do
- Do make the current state and the next action easy to scan.
- Do use the lw roles in every component, on every page, in every theme.
- Do show status as icon + text label + wash.
- Do use `primary` only for the single main action of a view.
- Do verify rendered states at 390px and wide, in the default theme and one named theme, and say what was not verified.

### Don't
- Don't add raw Tailwind palette classes, hex values or `text-[Npx]` sizes; use the role or the scale.
- Don't put text below 12px anywhere.
- Don't use tracked uppercase labels, monospace as decoration, or `·`-joined metadata strings where a layout would do.
- Don't use coloured side stripes on cards, callouts or messages (blockquotes and the selected nav or tab marker are fine).
- Don't fill verdict or confirm buttons with status colours.
- Don't use emoji or text glyphs as icons.
- Don't use quiet dividers as required control boundaries, or colour alone as status.
- Don't silently change saved theme, terminal or motion preferences.

### Sanctions
- Sanctioned: V1 state washes, the radial washes on Shipping rows, the needs-you wash on Mission's lane, the Reeve entry gradient and the voice primary gradient, because they mark state or the Reeve's identity. Each uses theme roles, never raw hues. (Cameron, 2026-12-05)
- Sanctioned: V11 the dot grid behind the design canvas, because it shows scale and pan. (LEG-853 audit, 2026-12-05)
- Sanctioned: M3 the working-agent trace, voice ring and recording dot, because they show live state; each stops under reduced motion. (LEG-853 audit, 2026-12-05)
- Sanctioned: the legato-message accent (label, wash and line) on messages Legato sends into an agent's conversation and on the `Legato · <kind>` chip of its event rows, because it tells Legato's words from the operator's at a glance; it is Cameron's chosen colour accent, which LEG-860 removed by mistake. It comes from the applied theme's cyan with one recipe (Colors § Legato's messages): default `#4fd1c5` on `#182829`, line `#2d6764`; Ocular Light `#286169` on `#dce1dd`. One accent for every kind. It is not a state, never a side stripe (V6), never on another agent's or the Reeve's words, and no cleanup removes or neutralises it; `NativeAgentPanelLook.test.tsx` holds it. (Cameron, LEG-870, 2026-12-06)
- Sanctioned: T1 Geist Sans and Geist Mono as the product faces, chosen for the app and its native shells. (LEG-853 audit, 2026-12-05)
- Sanctioned: V1 the Antigravity agent badge's four-hue gradient border and soft wash (`.lw-badge-antigravity`), because it marks Antigravity's Google identity alongside the single-hue tool badges while keeping solid ink; uses the active theme's `done`, `error`, `needs` and `live` roles, never raw hues. (Cameron, LEG-959, 2026-12-08)
- Sanctioned: vendor agent-tool marks (Claude, Codex, Antigravity) as published, in their own colours, beside the tool's name wherever a tool is chosen (`AgentToolMark`), as the one exception to lucide-only icons, because they identify the tool at a glance; they are identity, never status, and never stand without the name. (Cameron, LEG-1037 design approval, 2026-12-09)
- Sanctioned: Mission Control's `Legato · healing` chip (`Chip` tone `notice` + `text-lw-notice` icon) on `Stalled` rows and inline `Unblocks N` chip (`primary-soft` / `on-primary-soft`) on `Needs you` rows (shown only when `unblocks.count > 0`), because healing names Legato's own automated retry action and `Unblocks` highlights high-leverage work without a permanent empty column. (Cameron, LEG-1025 Direction C, 2026-12-08)
