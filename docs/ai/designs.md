## Designs: internals

The user guide is [Designs](../../site/src/content/docs/using/designs.md) (on the site at `/legato/using/designs/`). This file keeps what an agent working on Legato's code needs: storage, the content origin and its security rules, the API, the work engine, and where each part lives. Designs are LEG-768.

A design is a canvas of live HTML frames that an agent submits to a task. The operator views the frames, pins comments on them and decides; only agents write designs (D2). Designs are separate from [plans](plans.md) (D1): their own tables, service and routes, with the same lifecycle.

### Where it lives

| Part | Files |
| --- | --- |
| Bundle checks | `internal/service/design_bundle.go` (`LoadDesignBundle`, `DesignManifest`, `DesignContentType`, `DesignNameFromDir`) |
| Kept files | `internal/service/design_files.go` (`DesignFileStore`) |
| Service | `internal/service/design.go` (`DesignService`) |
| Store | `internal/engine/store/design.go`, migration `20261202T124833_designs.sql` |
| CLI | `cmd/legato/design_cmd.go`, `internal/cli/design.go` (see [CLI](cli.md) § Design verbs) |
| API | `internal/server/design.go` |
| Content origin | `internal/server/design_content.go`, `internal/server/design_pin.js`, wired by `cmd/legato/design_runtime.go` (`wireDesigns`) |
| Work engine | `WorkPlanFact.Design` (`work_facts.go`, `work_facts_read.go`, `work_decision.go`) |
| TUI | `internal/tui/detail` (`SetDesigns`), `App.SetDesignService` |
| Web UI | `web/src/pages/DesignPage.tsx`, `web/src/components/design/`, `web/src/lib/design.ts`, `web/src/hooks/useDesign.ts` |

### The bundle

A folder with `design.json` and the files its frames use. `design.json` is `schema_version: 1`, `title`, optional `summary`, and `frames`: each with `id` (`[A-Za-z0-9][A-Za-z0-9_-]{0,63}`, unique), `name`, `entry` (an `.html` or `.htm` file of the bundle), `width` and `height` (1 to 10000) an optional `thumbnail` (a PNG of the bundle, checked by its signature) and an optional `note` (Markdown, trimmed, at most 2000 characters, `designMaxNote`; LEG-779). An optional `sections` list (`DesignSectionSpec`, LEG-779) groups frames into rows: each with `id` (the frame-id characters, unique among sections), `title` (trimmed, required, at most 200 characters), an optional `note` (as a frame's) and `frames` (at least one frame ID; each a frame of the design, in at most one section). `checkDesignSections` names the section and the frame in each refusal. Unknown fields are refused.

`LoadDesignBundle` reads every file under the folder but `design.json`: at most 200 files (`DesignBundleMaxFiles`) and 25 MiB in all (`DesignBundleMaxBytes`). A link counts only when it leads to a file inside the folder: a link out, a link that leads nowhere and a link to a folder are refused, as is anything but a regular file. A path with a control character, a backslash, `?` or `#`, or longer than 300 bytes is refused, so the content origin can serve every name as it is. Paths in `design.json` must be relative and must not climb out; `./phone/index.html` is kept as `phone/index.html`. Every refusal wraps `ErrDesignBundle`.

Legato never parses the HTML, CSS or JS beyond these checks (D3).

### Storage

- `designs`: one row per task and name (`UNIQUE (task_id, name)`), with `status`, `latest_revision`, `author_task_id`, `author_slot` (where decisions are sent) and `source_bundle_path`. Deleted with its task.
- `design_revisions`: immutable; `manifest_json` is the manifest as Legato normalised it, `bytes` the total size. The ID is `dr-` and 128 random bits: the content origin serves a revision's files to whoever names it, as an iframe cannot send a token, so the address is its capability.
- `design_files`: each file of a revision by path, with its SHA-256, size and content type.
- `design_comments`: a pin (`frame_id`, `x`, `y` as fractions of the frame from its top left, `viewport_w`/`viewport_h`, the untrusted `hint_selector` and `hint_text`) or a general comment (no frame), with the revision it was made on (`revision_id`, `revision`), `submitted_at` (sent to the agent with Request changes) and `resolved_at`.

The files themselves are kept under `<data_dir>/design-files/<first two hex>/<sha256>` (`DesignFileStore`, folders `0700`, files `0600`), so a file the same in ten revisions is kept once and a kept file never changes. A web server sweeps the files no revision names when it starts (`DesignService.SweepFiles`), leaving those written in the last hour.

### Lifecycle

`proposed`, `changes_requested`, `approved`, `rejected`, `completed`, as for plans, in separate code:

- Submit makes the next revision and puts the design back to `proposed`, whatever it was.
- Request changes (from `proposed`) marks the open drafts submitted and tells the author.
- Approve (from `proposed`) and Reject (from `proposed` or `changes_requested`) tell the author.
- Reopen (from `rejected`) puts it back to `proposed`.
- `legato design complete` (from `approved`) marks it done; completing again changes nothing.
- `legato design withdraw` deletes a design that is not approved or completed.
- A workflow gate with `design:` is the design's decision (LEG-780). When it opens, `AwaitVerdict` puts a `changes_requested` design back to `proposed`. A verdict on the canvas resolves the gate, a choice on the gate is a verdict on the design, and while it waits Request changes tells the author nothing (the workflow's revise steps revise) and is refused when the gate offers no revise; a withdrawn design fails the gate. See [Workflows internals](workflows.md) § Gates bound to a design or plan.

The author is told through `DesignMessenger` (the agent service's `QueueMessage`, addressed to `author_slot` with `WithAgentSlot`), with messages tagged `[legato design]`. The decision stands when the agent cannot be told: the service returns `ErrDesignAuthorOffline`, the API answers `200` with a `warning`, and the agent reads the feedback with `legato design feedback` when it next looks. Designs do not use the artifact claim and interaction queue of plans and reviews (`artifact_claims` allows only `plan` and `review`).

`Feedback` is the latest revision's `sections` and `frames` (`DesignFeedbackFrame`: ID, name, section, note), so the agent reads back what it wrote, and the open (unresolved) comments with the frame's name from any revision, the position, the viewport, the element hint and whether it was submitted. Pins keep their revision, frame and position across revisions (D5): a later revision shows them as from revision N, at the same frame and position, even when the element under them moved.

### The content origin

A second listener serves revision files, so a design's code never shares an origin with Legato (D4). `designs.content_addr` (file-only, `host:port` or `:port`) says where; empty, it is the web port + 1 (`config.DesignContentAddr`). It uses the web server's TLS. When it cannot listen, the API still lists designs, with `content_origin: ""`, and the web UI says the frames cannot show. While it listens, `/api/meta` (no token) also gives its port as `design_content_port`, for the desktop app, which must let a server's page load frames from it ([Desktop app](desktop.md) § `links.rs`, LEG-773).

`NewDesignContentHandler` serves only:

- `GET|HEAD /r/<revision ID>/<path>`: a file of that revision, by its path in the bundle, with `ETag` its hash and `Cache-Control: private, max-age=31536000, immutable`. Anything else is `404`; other methods `405`.
- `GET /_legato/pin.js`: the pin helper.

Every response has `Content-Security-Policy: default-src 'self' <own>; script-src 'self' <own> 'unsafe-inline'; style-src 'self' <own> 'unsafe-inline'; img-src 'self' <own> data: blob:; font-src 'self' <own> data:; media-src 'self' <own> data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors <Legato's web origin>; sandbox allow-scripts`, `nosniff`, `Referrer-Policy: no-referrer` and a `Permissions-Policy` that denies devices. `frame-ancestors` is the scheme and host the request came to, on the web port (the page that embeds a frame built its address from that host); with no web port known it is `'none'`. The `sandbox` directive keeps a file opened by itself in an opaque origin too. `<own>` is the content origin as the request reached it (`designContentSelf`: its scheme and `Host`, left out when the `Host` is not a plain host and port, so nothing else reaches the policy). WebKit (Safari, and the desktop app's WebKitGTK) matches `'self'` against the document's origin, which the sandbox makes opaque, so with `'self'` alone a frame's own stylesheets, images and scripts, the pin helper included, were never requested there; Chromium matches it against the URL (LEG-773, checked with a WebKitGTK probe). `Access-Control-Allow-Origin: *` lets the frame's own module scripts and fonts load, which are CORS requests from an opaque origin; it reveals nothing the capability address does not.

It reads no cookie, token or header but the path, sets no cookie, and serves no API route.

The web UI embeds each frame as `<iframe sandbox="allow-scripts" src="<content_origin>/r/…">`, never with `allow-same-origin` and never as `srcdoc`. A frame whose request is refused (an untrusted certificate, a closed port) never fires `load`, so `DesignFrameView` shows **Loading…** for `FRAME_LOAD_TIMEOUT_MS` (15 s), then says the frame hasn't loaded, with a link that opens it in a new tab (in the desktop app, the system's browser). A `load` after that drops the message. Each change of the frame's address (another revision, or back to one shown before) starts again from **Loading…** with a fresh timer (LEG-771).

The canvas (`DesignCanvas`, `useCanvasView`) draws every frame on one layer under one transform. `layoutDesign` (`layout.ts`, LEG-779) places them: each section a row under its header (at least `SECTION_HEADER`, holding the note; its title is drawn just above it at one size on screen, as frame labels are, so it reads at Fit), top to bottom, `ROW_GAP` below the row's tallest frame or note, and the frames in no section in a last row with no header; with no sections, the frames are one row exactly as before. A frame with a note leaves `NOTE_GAP` and `NOTE_WIDTH` on its right for the note card, at the frame's top edge, in world pixels so it zooms with the frame. Notes and headers are measured as drawn (`useMeasuredHeights`, a `ResizeObserver`) so a long note pushes the next row down; while the view is still the one the opening fit made, a measurement that changes the world's size fits again (`useAutoFit`), and once the operator moves the view it does not. A section header is at least `SECTION_MIN_WIDTH` (480) wide, and the world's width counts it, so Fit takes in a section note over a narrow row. **Notes**, beside the zoom controls when the design has a note, hides them: frame notes are not drawn and headers keep their measured height, so no frame or pin moves. Notes are Markdown through `MarkdownBody` with raw HTML skipped and images not loaded (`DesignNote`); they are not pin targets, and a drag on one pans. The phone view (`DesignPhoneCanvas`) groups its picker by section (`designRows`), one tablist each, the frames in none under **Other frames**, and shows a frame's note under it. The browser test `web/e2e/designs.spec.ts` covers both on the `testdata/designs/checkout` sample (three sections of 2, 3 and 4 frames, one frame in none, three notes). A wheel event is read by `readWheel` in `canvasMath.ts` (LEG-772), its deltas in pixels (lines 16 px, pages the viewport's height). A mouse wheel zooms about the pointer, with or without ctrl or cmd, in proportion to its delta: `wheelZoomFactor`, `exp(-deltaY · 0.001)`, about 10% for a 100 px notch. A trackpad pinch (a wheel with ctrl and small deltas) zooms at 0.01 a pixel, which follows the fingers, since Chrome reports a pinch to scale s as a deltaY of -100·ln(s). No one event zooms by more than 18% in or 15% out. Shift with the wheel pans sideways; a trackpad scroll pans by its deltas, told from a mouse by a `deltaX` or a pixel `deltaY` smaller than 50 (so a free-spinning wheel's small steps pan too). Wheel moves are applied once an animation frame (`useFrameMoves`; a drag sets the view at once, so a gesture that restarts when a finger lifts starts from the latest view), and while wheel events keep coming the frames let the pointer by and the layer has `will-change: transform`. The scale stays between `MIN_SCALE` and `MAX_SCALE`; a drag on empty space (or with space held) pans 1:1, two fingers pinch.

### Pins and the hint

The canvas places a pin from a click on a transparent overlay in Legato's own page, above the frame: `{frame_id, x, y}` as fractions of the frame, with the frame's size as the viewport. Then it asks the frame what is there: the content origin puts `<script src="/_legato/pin.js">` first in every HTML file it serves (after the doctype, so the page keeps its rendering mode), which answers `{type: "legato-design-hint", id, x, y}` from its parent with `{type: "legato-design-hint-reply", id, selector, text}`: a short selector of the element under the point (up to three levels) and its text, at most 120 characters. The page takes a reply only from that frame's window, and saves the pin without a hint after a short wait. The hint is untrusted: the service keeps it as one line of printable text (`designHint`: 200 characters for the selector, 300 for the text), the web UI shows it as text, and the agent reads it as a hint.

### API

| Route | What |
| --- | --- |
| `GET /api/tasks/{id}/designs` | `{designs: [DesignListItem], content_origin}`, newest first; `404` for no task |
| `GET /api/designs` | the same, of the designs that wait for a verdict |
| `GET /api/designs?all=true` | `{designs: [DesignPageItem], content_origin}`: every design, grouped for the Designs page |
| `GET /api/designs/{id}[?revision=N]` | `DesignView` (design, revision, frames with `url`, files, revisions, comments) and `content_origin` |
| `POST /api/designs/{id}/comments` | `DesignCommentInput`; `201` with the comment |
| `PATCH /api/designs/{id}/comments/{comment_id}` | `{body}` and/or `{resolved}` |
| `POST /api/designs/{id}/request-changes`, `/approve`, `/reject`, `/reopen` | `{status: "ok"}`, with `warning` when the agent was not told; `400` when the status does not allow it |

The reads are classed `read` and the rest `change` (`route_class_table.go`).

**The Designs page** (LEG-792). `GET /api/designs?all=true` (`DesignService.List`, `design_list.go`) lists every design, decided ones and those on Done and archived tasks included, each a `DesignPageItem`: the `DesignListItem` fields (the thumbnail is the first frame's that has one), `task_key` (`cardKey`: the ticket's key, else the task ID), `task_title`, `task_archived`, `group` and, for one a gate waits on, `gate` (a `PlanGate`). The groups are the Plans page's (`DesignGroupWaiting`, `DesignGroupRecent`, `DesignGroupOlder`, `PlanRecentWindow`): `waiting` is `proposed`, or named by the `design` field of a workflow gate that waits (`waitingGatesBy`, shared with `PlanService.List`); `recent` changed in the last 7 days; `older` the rest; each newest first. `GET /api/designs` without `all` keeps its meaning. `WaitingCount` is the `waiting` group's size, the navigation summary's `designs` (the rail's and More's **Designs** badge). The web page (`DesignsPage`, `/designs`) shows the three groups under a search (title, name, task key and title) and a status filter; each row links to `/designs/<id>` and to the task's work item page (`/mission/<task>`), and a gate's row links its run. It reads `designs` again on `design_changed`, on a run's `workflow_changed` and on `cards_changed` (a task renamed, archived or deleted, which takes its designs). Changes publish `EventDesignChanged`, which the web server sends on as the `design_changed` WebSocket message; the CLI's broadcast `design_changed` over IPC reaches it the same way.

### Attention, Mission Control and the work engine

A design is read into its card's `WorkFacts.Plans` as a `WorkPlanFact` with `Design: true` and the ID `design:<design ID>`, by the card's task (a design belongs to its card for good, so it needs no link). A proposed design is then a decision of kind `plan` (`plan:design:<id>@<revision>`), verb **Open design**, target `/designs/<id>`, cleared by a verdict, as a proposed plan is: Needs you, Attention's work producer and Mission Control show it. `ListWorkOperatorActs` counts an approval or rejection. Park does not reject designs. Its `ExecutionID` is the author's when the author is in the main slot. A design a waiting gate names is `Gated` and offered as the gate's decision alone (LEG-780).

A task's designs are also in `GET /api/tasks/{id}/activity` as `designs` (ID, name, title, status, revision, updated time; newest first), so the agent view's Related work lists them (LEG-772): kind `design`, linking to `/designs/<id>`, those proposed first, then changes requested, approved, and the completed and rejected ones (`toRelatedWork`). `useTaskActivity` reads it again on `design_changed` for the task.

### TUI

The task detail lists the task's designs on its metadata line: name, status, revision, open comments and the web link (`<web URL>/designs/<id>`) when the web UI's address is known. There is no canvas in the TUI.

### Embedded in plans

A plan's `design` block embeds a design of its task, pinned to the revision it had when the plan revision was submitted (LEG-1051). See [Plans](plans.md) § Design embeds. The plan page loads the frames from this content origin with the canvas's sandbox; pins and the design's decision stay on its canvas. Withdrawing a design leaves plans that embed it naming it with no frames.

### Not in v1

Share links and their origin, pins from the browser extension (Scope), export, design systems, people editing a design, rendering thumbnails (the agent may include PNGs), and embedding designs anywhere but plans.
