# Page archetypes: the inventory (LEG-869)

LEG-854 put every page of the web UI on one design system: tokens, type, colours and shared parts. The pages still did not share a structure. Each list looked and behaved differently, overview pages each had their own frame, and the plan and review brief documents were pinned to the left edge of wide windows. This is the audit that decided which archetype each page is. The patterns themselves are in `DESIGN.md` § Layout, Page archetypes; this file records the reasons, page by page.

## What the audit found (2026-12-06, main at `e575565c`)

| Signal | Where |
| --- | --- |
| Five content widths for one kind of page | Plans and Designs: none (rows ran the full window). Review: 1080px. Macros: 980px. Workflows, Shipping, Remote: 1024px (`max-w-5xl`). Usage, Settings: 1152px. Reports: 1280px. Workflow run: 768px. Learning detail: 896px. |
| A header band of their own instead of `PageHeader` | Macros (24px h1), Workflows, Shipping, Mission, Reports, Usage, Remote, Learning, Learning detail, Workflow run, Mission item. |
| h1 and content on different left edges | Review: the header ran the full window, the rows were centred at 1080px. |
| Three row looks | A bordered card per row (Plans, Designs); divided rows on one panel (Review, Workflows, Macros, Shipping's grouped rows); a table (Audit, Remote, Learning). |
| Three group heading looks | 16px semibold (Plans, Designs), 14px semibold with an aside (Review), tracked uppercase 12–13px (Macros, Workflows). |
| Filters in four places and shapes | Plans: inline labels inside the folded "All plans". Designs: labels above, search first. Workflows: pill toggles and a bare select. Learning and Audit: in the header. |
| Left-aligned documents | Plan details: the document capped at 1024px but not centred. Review brief: the item cards capped at 820px, the index beside them, both pinned left. |
| Old titles | Reports and Usage: "Time & usage"; Mission: "Mission Control" (DESIGN.md § Voice names both). |
| Raw palette | Learning and Learning detail are still on zinc and indigo classes. |

## Archetypes

- **List**: the operator comes to find an item and open it, or to act on the ones waiting. Groups of rows, waiting ones first.
- **Detail**: one item, read and decided on. A document or a set of cards, with its verdict in the header.
- **Overview**: how things stand across many items: figures, sections, a table. The operator scans, then drills in.
- **Workspace**: a surface the operator works in, which uses the whole window: the board, the agents, a canvas.
- **Settings**: one category at a time beside a category nav.

## Every page

| Page (route) | Intent: what the operator comes for | Archetype | Decision |
| --- | --- | --- | --- |
| Plans (`/plans`) | Decide the plans waiting; find an older plan | List | Adopts `ListPage`, `ListSection`, `ListRow`, `FilterBar`. |
| Plan (`/plans/:id`) | Read a plan, comment, give a verdict | Detail | Adopts `DetailPage`: the document centred on the reading column, the feedback panel docked right from lg. |
| Designs (`/designs`) | Decide the designs waiting; find one | List | Adopts the list parts; the thumbnail is the row's leading slot. |
| Design (`/designs/:id`) | Look at a design's frames, pin, give a verdict | Workspace (canvas) | Its own thing: the canvas needs the whole window to pan and zoom. Keeps `PageHeader` and `ItemHeading`'s shape. |
| Review (`/review`) | Work through the briefs and tours that need you | List | Adopts the list parts; keeps its J/K keys, selection and Complete. |
| Review brief (`/review/brief/:id`) | Answer a brief's items, complete the review | Detail | The brief's cards and index centred on the list column (the index needs the room). Changes uses the same column, so switching tabs does not move the page; 1016px holds a unified diff. |
| Review tour (`/review/:id`) | Walk a tour's chapters through the diff | Detail, with a workspace view | The Brief view is centred like the brief page. The Diff view is a three-pane workspace (steps, diff, notes) and keeps the window. |
| Workflows (`/workflows`) | See runs that need you; find or start a workflow | List (Runs, the Workflows list); workspace (Map) | The Runs and Workflows tabs adopt the list parts. The Map view is a canvas and keeps `CanvasHeader`. |
| Workflow (`/workflows/:name`) | See a workflow's graph and run it | Workspace (canvas) | Its own thing: the graph is the page. |
| Workflow editor (`/workflows/new`, `/:name/edit`) | Write a workflow | Workspace (editor) | Its own thing. |
| Workflow run (`/workflows/runs/:id`) | Follow a run, act on a step | Detail | Should adopt `PageHeader` (h1 Workflows) and `ItemHeading` on the reading column; its graph view stays a canvas. Not moved in LEG-869: its list view and its canvas share one header whose h1 is the run's title, and changing that is a change of its own. |
| Macros (`/macros`) | Find, write and edit macros | List | Adopts the list parts; the "what a macro is" note moves under the header as a fact line. |
| Learning (`/learning`) | Find and curate learnings | List | Adopts the list parts and lw roles. |
| Learning detail (`/learning/:id`) | Curate one learning | Detail | Adopts `DetailPage` and `ItemHeading`. |
| Shipping (`/shipping`) | See which loops wait for you and why the rest are not ready | Overview | Adopts `PageFrame` on the list column: its sections are rows of loops, so it reads like a list with a summary strip. |
| Mission (`/mission`) | See every work item by what it waits for | Overview | Adopts `PageHeader` (h1 "Mission") with lane tabs (`?lane=`) on the `list` column (`1080px`, LEG-1025 Direction C): one lane in focus at a time, dense rows with an inline inspect drawer, and a compact fleet pulse footer. |
| Mission item (`/mission/:id`) | Everything about one work item | Detail | Adopts `PageHeader` (h1 Mission, a back link to All work) on the list column (it holds panels and tables, not one document); its own head, now an h2, keeps the item's key, title and state. |
| Reports, Time (`/reports`) | How time was spent in a period | Overview | Adopts `PageFrame` on the wide column, h1 "Reports" with the Time and Usage tabs. |
| Reports, Usage (`/reports/usage`) | Tokens and cost by group | Overview | Same frame as Time, so switching tabs does not move the page. |
| Audit (`/audit`) | Who used which credential, and the standing grants | Overview (a log) | Adopts `PageFrame` on the wide column; its log is a table and needs the width. |
| Remote (`/remote`) | The managed clones on this server | Overview (a table) | Adopts `PageFrame` on the wide column. |
| Session history (`/agents/history`) | Find a past session | List, with a detail panel | Adopts `PageFrame` on the wide column (the detail panel sits beside the list). |
| Agents (`/agents`), Ensemble | Watch and talk to agents | Workspace | Its own thing: a sidebar, a conversation and panels using the whole window. |
| Board (`/board`) | Move cards through columns | Workspace | Its own thing: columns across the whole window. |
| Attention (`/attention`) | What needs you, on a phone | List (phone) | The desktop shows it as a panel; the route keeps its phone list. |
| Settings (`/settings`) | Change one setting | Settings | Its own thing: the category nav beside one category, already centred at 1152px; its header keeps the search. |

## Order of the work

The stack lands the archetypes and the parts first, then moves pages in groups, clearest wins first:

1. `DESIGN.md` § Page archetypes and the parts: `PageFrame` (`ListPage`, `DetailPage`, `PageBody`, `PageColumn`), `ListParts`, `FilterBar`, `ItemHeading`, and `PageHeader` on the page's column.
2. The lists: Plans, Designs, Review, Macros, Workflows.
3. The details: plan details and review briefs, centred.
4. Learning and its detail.
5. The overviews: Shipping, Mission, Reports, Audit, Remote, Session history, Workflow run, Mission item.
