---
title: Designs
description: Agents submit designs as live HTML frames on a task; you view them on a canvas, pin comments on them and approve them or ask for changes.
sidebar:
  order: 52
---

A design is a set of screens that an agent makes as HTML, CSS and JavaScript and submits to a task. You see the screens, called frames, on a canvas in the web UI, in rows that the agent calls sections, with the agent's notes beside them. They run live, so buttons and menus work. You pin comments to points on a frame, then approve the design, ask for changes or reject it. When you ask for changes, the agent reads your pins and submits the next revision.

Only agents change a design. You comment and decide.

A design is not a [plan](/legato/using/plans/). A plan is a document that you read and comment on line by line. A design is a canvas of working screens. They have the same states and the same decisions.

## How an agent writes a design

The agent writes the design as a folder, the bundle, normally under `.legato/designs/<name>/`:

- `design.json`: the design's title and its frames.
- the HTML file of each frame, and the CSS, JavaScript, images and fonts they use.

Then it submits the bundle:

```bash
legato design submit .legato/designs/sidebar
```

The design takes the folder's name, `sidebar`, unless the agent gives `--name`. Legato checks the bundle and keeps a copy of every file as a revision. When the agent submits the bundle again, that is the next revision, and the design waits for your verdict again. Old revisions stay as they were.

### `design.json`

```json
{
  "schema_version": 1,
  "title": "A narrower sidebar",
  "summary": "Icons only below 1200 pixels.",
  "sections": [
    { "id": "wide", "title": "Wide screens", "note": "The sidebar as it is today, and narrowed.", "frames": ["desktop", "desktop-narrow"] }
  ],
  "frames": [
    { "id": "desktop", "name": "Desktop", "entry": "desktop.html", "width": 1280, "height": 800, "thumbnail": "thumbs/desktop.png" },
    { "id": "desktop-narrow", "name": "Narrow", "entry": "narrow.html", "width": 1100, "height": 800,
      "note": "Below 1200 pixels the labels go and **only the icons** stay. Hover an icon to see its label." },
    { "id": "phone", "name": "Phone", "entry": "phone.html", "width": 390, "height": 844 }
  ]
}
```

- `id`: letters, digits, `_` and `-`, unique in the design. Pins remember it, so keep a frame's ID the same from one revision to the next.
- `name`: what the canvas shows above the frame.
- `entry`: the frame's HTML file, as a path in the bundle.
- `width` and `height`: the frame's size in pixels, from 1 to 10000.
- `thumbnail`: optional, a PNG file of the bundle that lists show. Legato does not make screenshots itself.
- `note`: optional, a short note in Markdown, at most 2000 characters, that the canvas shows beside the frame: what the frame is for, its states, or what to look at.

`sections` is optional. Each section is a row of frames on the canvas, and the rows go from top to bottom in the order of the list:

- `id`: letters, digits, `_` and `-`, unique among the sections.
- `title`: what the canvas shows above the row.
- `note`: optional, Markdown shown under the title, at most 2000 characters.
- `frames`: the IDs of the row's frames, in order. A frame is in one section at most.

Frames in no section go in a last row, with no title. A design with no `sections` is one row of frames, as before sections. Group screens that belong together, for example one section for each flow or each screen size, and give a frame a note when its point is not clear from the frame alone.

### What a bundle may hold

- At most 200 files and 25 MiB in all.
- No links that lead out of the folder, and no links to folders.
- Paths in `design.json` are relative, and do not climb out of the folder.

A frame's HTML loads the bundle's other files with relative paths, such as `<link rel="stylesheet" href="style.css">`. It cannot load anything from the network: no CDN, no web fonts from another site, no API. Put everything it needs in the bundle.

## The Designs page

Open **Designs** in the navigation (on a phone, under **More**), or go to `/designs`. Its count is the number of designs waiting for you. The page lists every design, including decided designs on tasks that are Done or archived, in three groups, newest first in each:

- **Waiting for you**: designs that are proposed, and designs a workflow's [gate](/legato/using/workflows/#asking-you-the-gate-step) waits on. A row with a gate shows its question and **Open run**.
- **Recently updated**: the other designs changed in the last 7 days.
- **Older**: the rest.

Each row shows a thumbnail of the first frame that has one, the title, the status, the latest revision and when the design last changed. Click it to open the canvas. The task's key and title under it open the task's page. Search by title or task, and filter by **Status**.

## The canvas

Open a design from the **Designs** page, from the **Designs** list of its task, from an agent's **Related** work, which lists the designs of its task (those that wait for your verdict first, each with its status and revision), or from Attention, where a design that waits for your verdict shows as **Open design**. The TUI's task detail lists a task's designs with their status and a link to the canvas.

- **Sections and notes.** Each section is a row, with its title and note above it. A frame's note is a card on the frame's right; it moves and zooms with the frame. Clear **Notes** in the toolbar to hide every note; the frames and pins stay where they are. You cannot pin a note: pins go on frames.
- **Move and zoom.** The mouse wheel, with or without Ctrl, zooms in and out about the pointer, about 10% a notch; a pinch on a trackpad zooms with your fingers. Drag the empty canvas, or scroll with two fingers on a trackpad, to move it; hold Shift and turn the wheel to move it sideways. **Fit** shows every row and every frame; **100%** shows them at their real size.
- **Header.** **All designs** above the title goes back to the Designs page; the task's key under it opens the task's page.
- **Revisions.** Choose an earlier revision to see it as it was.
- **Pins.** Turn on **Pin**, click a point on a frame and write your comment. The pin keeps the revision, the frame and the point. Legato also notes what the frame says is under the point, as a hint for the agent.
- **Comments.** The comment list holds your pins and general comments. Edit a comment, resolve it, or open it again. Click one to go to its pin.
- **On a phone** the canvas shows one frame at a time, with a picker to change frames. The picker groups the frames by section, and a frame's note shows under it.

A pin made on an earlier revision shows on later revisions at the same frame and point, marked as from that revision, even when the element under it moved. A pin on a frame that a later revision no longer has shows in the comment list only.

## Decisions

| Decision | When | What happens |
| --- | --- | --- |
| **Approve** | The design is proposed. | The agent is told it may go on. When the work is done, it runs `legato design complete`. |
| **Request changes** | The design is proposed. | Your open comments are sent to the agent, which reads them with `legato design feedback --json` and submits the next revision. |
| **Reject** | The design is proposed, or changes were asked for. | The agent is told not to build on it. |
| **Reopen** | The design was rejected. | It is proposed again. |

When a workflow gate names the design (`design:`), that gate is the decision. Approve or Reject here also chooses on the gate, and choosing on the gate decides the design. While the gate waits, **Request changes** does not message the agent: the workflow's own revise steps do, and the gate opens again on the next revision. A gate with no revise option refuses it. See [A gate bound to a design or plan](/legato/using/workflows/#a-gate-bound-to-a-design-or-plan).

If the agent's session has ended, the decision is still kept. The page says the agent could not be told, and the agent reads the feedback with `legato design feedback` when it next looks.

`legato design feedback --json` gives the sections and frames with the notes the agent wrote, and each open comment with its frame, its point as fractions of the frame (`x` and `y` from the top left), the frame's size, the element hint, the text and the revision it was made on.

## Embedding a design in a plan

A [plan](/legato/using/plans/#embedding-a-design) can show a design of its task in place, so you read the screens beside the approach. After submitting the design, the agent writes a `design` block in `plan.md`:

````markdown
```design
name: sidebar
frames: [collapsed, expanded]
```
````

The plan revision pins the design revision it was submitted with, and draws the named frames from the content origin, in the same sandbox as the canvas. **Open in Designs** comes back here, at that revision. Pins, comments on a frame and the design's decision stay on this page; a comment on the embed in the plan is a comment on the plan.

## Security

A design is code that an agent wrote, so Legato runs it apart from everything else:

- Legato serves design files from a second address of its own, the content origin, on the next port after the web UI's (set it with [`designs.content_addr`](/legato/reference/configuration/)). It serves only the files of designs, and only at addresses that name a revision. It serves no API, and it reads no cookie or token.
- Each frame runs in a sandboxed frame without the same-origin permission, so its code cannot read the Legato page around it, its cookies or its storage.
- Every file comes with a content security policy that blocks all network requests (`connect-src 'none'`), forms and nested frames. A frame can load only its own bundle.
- What a frame says is under a pin is kept as plain text and never shown as HTML.

If you reach Legato through a firewall, open the content origin's port as you opened the web port. Without it, designs are listed but their frames do not show.

A frame that has not loaded after 15 seconds says so, with a link that opens it in a new tab, where the browser shows why: most often its port is closed, or the browser does not trust Legato's certificate for that address.

The address of a revision's files is long and random, and anyone who has it can load those files. Legato gives it only to the web UI.

See [Designs internals](https://github.com/cpave3/legato/blob/main/docs/ai/designs.md) on GitHub for how it works.
