---
title: The web UI
description: A tour of Legato's web UI, from the board and the agents to Attention, plans, reviews, reports and settings.
sidebar:
  order: 30
---

The web UI shows the same board and agents as the TUI, in a browser. It adds a conversation view for agents, a side panel for what they show you, and pages for plans, reviews, workflows and reports. Use it on a second screen, on a laptop away from your desk, or on your phone.

To start the web server, see [Web server](/legato/running/web-server/). To run it with the TUI, set `web.enabled: true`. To reach it from a phone or another computer, see [Devices](/legato/running/devices/). You can also install the web UI as an app (a PWA) from the browser.

## Getting around

On a wide screen, a rail on the left holds every page. A count beside a page says how many things there wait on you, or how many agents are at work. At the foot are **Settings**, the server switcher when you use more than one Legato, and the connection state (**Synced**, or a red **Offline**), whose tooltip names the version of the Legato in use.

On the right of every page is **Attention**: what agents ask now, then the decisions of your work as [Mission Control](/legato/using/mission-control/) ranks them, then alerts. Each entry says what kind it is (Approval, Question, Merge, Plan, Alert…), which work it is of and since when, and what is needed. The title of a decision opens its work's page. A command or slash command has **Copy**, a link has its address to open, and the item's actions are buttons: **Merge #12**, **Done**, an answer to a question, **Reply…**. An alert has **Dismiss**; a decision has none. The rail pushes the page aside rather than covering it. Fold it with the arrow in its header to a thin strip with the count and one icon per item; hover over an icon to read the item. It stays folded in that browser; [Mission Control](/legato/using/mission-control/) keeps a fold of its own. The header's sliders open [what the rail shows](/legato/using/attention/#the-rail), and when some kinds are switched off its foot says how many, with a link to the list of every Attention item. On an agent's page, that agent's items are marked **this agent**, and the message box says your next message closes them.

When something Legato needs is missing on the machine it runs on, such as tmux or your default agent tool, a red strip at the top of every page names it with the fix. Fix it there, then press **Check again**. It shows the same required checks as [`legato doctor`](/legato/reference/cli/#running-legato), and only once you are signed in.

While Legato is not fully set up, a **Setup n/N** chip at the top right counts what is done: the checks passing, a default agent tool chosen, a repository added, and a device paired. A ticket tracker is listed too, but it is optional and not counted. Press the chip to see the list, with a way to each item in Settings. **Hide the checklist** hides it on every device. It comes back if a required check fails later. Under the list, **More setup** has a card for each optional feature: the sandbox, credentials, workers, review passes, swarms, Learn, the Reeve and workflow templates. Each card says whether the feature is on, off, or needs something, such as bubblewrap. **Set up** takes you to its place, and **Docs** to its page here.

An empty page offers the next step. An empty board offers **New card**. With no agents, the Agents page offers **Start an agent**. With no workflows, the Workflows page links to how to write one. When nothing waits but setup is not finished, the list of every Attention item says so and opens the setup checklist, so a quiet list is not mistaken for all clear.

On a phone, a tab bar along the bottom holds **Mission**, **Board**, **Agents**, **Review** and **More**. The bell on Mission opens the rail's list as a sheet: the same entries and actions, with focus mode for agents' questions and **Close**; its foot links to the list of every Attention item. A link to an approval, or a notification, opens the sheet on it. The sheet also opens by itself when something waits, and once you close it, it stays closed for a while; see [the rail](/legato/using/attention/#the-rail). **More** opens the other pages, the server in use, and a few settings. While a sheet is open the tab bar still works: a tab goes to its page, and a tap on the dimmed page above the sheet closes it. The short messages that confirm an action at the corner of a wider screen do not show on a phone.

| Page | What it is for |
| --- | --- |
| **Mission** | Where every piece of work is, what is blocked, and what needs you. See [Mission Control](/legato/using/mission-control/). |
| **Agents** | The agent list and one agent's conversation or terminal. |
| **Ensemble** | Every running agent at once, as tiles. |
| **Board** | The kanban board. See [Board and tasks](/legato/using/board/). |
| **Review** | Review tours of what agents changed. See [Reviews](/legato/using/reviews/). |
| **Shipping** | Every pull request review loop and what its steward is watching. See [Review passes](/legato/using/review-passes/#every-review-loop-at-once-shipping). |
| **Plans** | Plans agents proposed, waiting for your decision. See [Plans](/legato/using/plans/). |
| **Designs** | Every design agents made, those waiting for your verdict first. See [Designs](/legato/using/designs/#the-designs-page). |
| **Workflows** | Workflow runs and the workflows you can run. See [Workflows](/legato/using/workflows/#runs-and-workflows-in-the-web-ui). |
| **Macros** | Saved messages for agents: the built-ins and your own. See [Macros](/legato/using/agents/#macros). |
| **Knowledge** | The knowledge base's pages, each opened in a live room to edit. See [Knowledge base](/legato/using/knowledge/#editing-a-page-in-a-room). |
| **Learning** | The Legato Learn ledger. See [Legato Learn](/legato/using/learn/). |
| **Reports** | Where agent time and tokens went. See [Reports](/legato/using/reports/) and [Time and usage](/legato/using/token-usage/). |
| **Remote** | Clones Legato made for agents. |
| **Audit** | The credential audit log. See [The credential broker](/legato/security/credential-broker/). |
| **Settings** | Repositories, resources, security, integrations, handoff, connection, appearance and updates. |

When the connection drops, the UI first says "Reconnecting…" and keeps the page as it is. After 10 seconds without a connection, a **Connection Lost** dialog offers **Retry** and a way to switch servers.

If a page fails to draw, Legato shows its error in place of the page, with **Try again** and **Reload**; the navigation stays, and going to another page leaves the error behind.

Dialogs keep keyboard focus inside their controls and return focus to the control that opened them. Escape closes the top dialog or picker first. A dialog cannot close while an operation that requires waiting is in progress.

## Board

The board works as it does in the TUI, with the same keys: `h`/`j`/`k`/`l` to move, `n` to create, `m` to move, `/` to search, `?` for the key list. You can also drag a card to another column, or within its column to reorder it; it lands where you let it go. The phone layout has no drag: **Move** in a card's menu moves it to another column, at the end, and a column cannot be reordered there. Press `enter` or double-click a card to open its detail. From 1280 pixels of width, a panel beside the board describes the selected card, with buttons for its agent, its details and its ticket or pull request.

**Import** in the header searches your ticket providers and imports a ticket, as `i` does; see [Board](/legato/using/board/#local-tasks-and-remote-tickets). **Sync providers** in the header syncs Jira and GitHub now, and pulls every [worker](/legato/using/handoff/#staying-up-to-date) this Legato hands tasks to.

In `/` search, press `Enter` as soon as a result appears to open it, including an archived task.

Once this Legato is paired with a [worker instance](/legato/running/instances/), a card's menu and its panel offer **Hand off…**, a card dragged onto the **Away** lane opens the same form, and the lane, after the columns, lists the tasks away on each worker. On a phone they are in an **Away** section above the columns. See [Hand off tasks to a worker](/legato/using/handoff/).

A card's detail has the task's notes, reviews, plans and workflow runs in tabs. When the task's agents built a stack of branches with Staccato, a **Stacks** tab shows it, with **Download stack** once every branch is pushed; see [Staccato](/legato/integrations/staccato/#taking-a-stack-home).

On a phone, the board shows one column at a time. Swipe sideways, or tap a column's chip, to change column. A new card starts in the column you are looking at. Press and hold a card for its actions. **Import ticket** and **Keyboard shortcuts** are under **More actions** in the header.

## Agents

The **Agents** page lists your running agents on the left, by state, as the TUI does. Open one to see it on the right.

Each agent in the list starts with its tool's logo (Claude Code, Codex, Chimera, Antigravity, Pi; a terminal icon for a shell), so you can tell at a glance which tool it runs. Point at the logo for the tool's name. To hide the logos, turn off **Settings › Appearance › Agent tool logos**; the choice is kept in this browser.

### Agents of one task

When several agents work on one task (an author and its reviewer, a refine run's author and its critic, a run's agent and the card's own, a swarm's conductor and workers), the list shows them together: a header with the task's key, how many agents it has, a mark when one needs you, and its title, then one line per agent, named by its slot (`main`, `reviewer`, `goldfish`, `workflow`, a worker's role) with its marks, its activity strip and its time. Point at a line for its stage, its tool and its context; point at the header for the task's work. The task's own agent (`main`, else the author, else the conductor) is always first, and the rows keep their order whatever the agents do. A task with one agent keeps its usual row.

- **Where it sits:** in the list by state, a task sits under its most pressing agent's state (an error before a question), and each state's count still counts agents.
- **Open it:** click the header to open the agent that needs you, else the task's own agent. Click a row to open that agent.
- **Collapse it:** the chevron beside the header. A collapsed task keeps its two lines, with one activity strip for all its agents (each stretch in the most pressing colour of any of them) and the mark of what needs you (red when one is in error); point at the mark to read which one and why, such as `reviewer: Waiting for your answer`. Your browser remembers which tasks are collapsed.
- **Switch between them:** with an agent of such a task open, tabs in its header name the task's agents (under the agent picker on a phone). Your switch key and `` ` `` opens the next one; with the switch key held, the numbers follow the rows shown, and a collapsed task takes one number.

While the server cannot be reached, the list stays as it was, faded, under **As of HH:MM · reconnecting** and a **Retry** button.

The spawn dialog (**Spawn agent**, or **Open agent** on a task) asks how to start an agent; [Agents](/legato/using/agents/#the-web-spawn-dialog) lists its fields. Among them, **Managed hooks** shows a ticked box for each [managed hook](/legato/agent-tools/managed-hooks/) the agent would get with the tool you picked. Untick one to start this agent without it; reloading or resuming the agent keeps it off.

### Groups

Once any agent is in a group, the list shows agents by group: the groups in `groups.defaults`, then the other groups in use by name, then **Ungrouped**. Inside a group, tasks are listed by how much they need you, a task's agents together under its header. The Reeve stays pinned above the groups. A group belongs to the agent's task, so the TUI and the web UI show the same groups, and a change in either shows in the other.

- **Move an agent:** drag it onto a group, or onto **Ungrouped** to take it out of its group. Drag a task's header to move all its agents. Or pick **Move to group…** in its right-click menu or the **More actions** menu in its header, which also has **New group…**. On a phone, use the header's menu.
- **Collapse a group:** click its header. A collapsed group shows how many agents it holds and, in amber, how many of them need you. Your browser remembers which groups are collapsed.
- **Manage groups:** **New group** under the list makes an empty group to drag agents into; your browser keeps it until you delete it. A group's `⋯` menu has **Rename group**, **Delete group** (its agents become ungrouped) and **Collapse all others**. A group in `groups.defaults` keeps its header after you delete or rename it; take it out of that setting to remove it.
- **List by state:** the button beside **Ensemble** switches between the list by group and the list by state. Your browser remembers the choice.

On a phone, the agent picker opens a list as wide as the screen, with the same groups and tasks, and a tap on a group's header collapses it. A task's header opens its agent that needs you; its chevron collapses it. The picker's line under the title names the slot of the agent in view, such as `Needs you · reviewer · 3m`. From a keyboard, Enter or ↓ on the picker opens it; ↑ and ↓ move, → and ← open and close a task, Home and End go to the ends, Enter opens, typing jumps to a task or agent by name, and Esc closes.

An agent shows in one of two ways:

- **Native panel.** Claude Code, Codex and Chimera, when Legato talks to them through its bridge, show as a conversation: your messages, the agent's replies, its tool calls as compact rows (a call to an MCP server's tool is named by the server and the tool, such as **Burnlite** · **List tasks**, with the raw name in the tooltip), and its thinking when the tool shares it. What the [Reeve](/legato/using/reeve/) said out loud is a bubble marked **◈ Said**, never folded with the tool calls. Permission requests and questions appear as cards you answer in place. A model menu and a settings dialog change the model and effort for this session; see [Model settings](/legato/agent-tools/model-settings/). You can queue a message while the agent works.

Messages Legato sends the agent are drawn apart from yours, on a tint of your theme's cyan and labelled with their kind, such as **Legato · review pass** for a review's findings and **Legato · steward** for what the [steward](/legato/using/review-passes/#after-approval-the-steward) sends after approval. A [managed hook](/legato/agent-tools/managed-hooks/)'s report to the agent is labelled **Legato · hook codeeval**. Each run of a managed hook that did not pass (a block, a failure, a timeout, a gate that gave up, or one that never answered) is a one-line **Legato · hook** row where it happened, which opens to what the hook said; a pass adds no row. While the agent's stop hooks check its work, the header reads **Running · checking codeeval**.

Each message you send is listed above the message box until the conversation shows it: `sending`, then `sent` once the agent has it. The agent reads a sent message at its next step, or as its next prompt when the turn ends first. If a message cannot be delivered, it shows as `not sent` with the reason: **Edit** puts it back in the box to send again. When the page has lost its connection to Legato, a message you send stays in the box and the panel says so.
- **Terminal.** Any other agent, or one you switched with **Downgrade to tmux**, shows its terminal. A switched agent stays on its terminal when Legato restarts. A prompt bar below it sends text and keys. **Upgrade to native panel** switches a terminal agent back when its tool supports it.

On a phone the agent's header is one line: **Needs you** while the agent waits for you (tap it to scroll to what it asks), its stage, its subagents and any notes, then **More actions**. A stage or a note too long for the screen ends in `…`; tap the stage for its history. **More actions** also holds what a wider screen shows as buttons: **Ask the Reeve** while the agent needs you, **Related work**, **Artifacts**, **Studio**, and the subagent view. A dot on it means there are artifacts you haven't seen.

An agent you open from a workflow run has **Back to workflow** above its header. On a phone, **Needs you** sits on the same line.

When a native agent starts subagents, a **Sub-agents** switch appears in its header beside **Related** and **Artifacts**. **Inline** shows each subagent as a card in the conversation. **Tiles** keeps the conversation in the left half and gives each subagent a tile in the right half: what it is doing, its newest steps, how long it has run and how many tools it called. Running subagents share the space; finished ones move to a list underneath, newest first. A Claude Code subagent that has ended its turn but still has shells running stays with the running ones, marked ◌ *waiting on 3 shells* with the shells listed in its tile, and moves to the list once they end. The list shows the newest three: **Show more** lists the rest, and its **Finished** heading folds it away. Click a tile, or the subagent's line in the conversation, to open it in full with the prompt it was given; **All tiles** or `Esc` goes back. On a phone the switch is in the header's **More actions** menu, as **Sub-agents as tiles** or **Sub-agents in the conversation**. On a phone or a narrow window, the tiles are a strip under the header: tap one to open it as a sheet, and swipe or use the arrows to move between subagents. The browser remembers your choice. Tiles show Claude Code and Chimera subagents; Codex subagents are not shown yet.

Background shells get tiles in the same place. When an agent starts a command in the background, such as a dev server, a test watcher or a long build, the switch appears too, and in **Tiles** each shell has a tile beside the subagents. The tile shows the command (or its description, when the agent gave one), whether it is running, exited with a code, or was killed, how long it has run, and the last lines it printed. Open a tile to read its output in full; while the shell runs, the output follows what it prints. A shell that exited with any code other than 0 is marked as an error. Finished shells go on the **Finished** list with their exit code. After an agent is resumed, reloaded or restored, a shell its earlier run started and did not see end is marked **previous run**, on the **Finished** list: Legato can no longer tell whether it still runs, so it never counts it as running. The tile is read-only: you can't type to the shell or stop it from here. Only the newest 32 KB of a shell's output is kept; the tile says when earlier output was dropped. In the conversation, the command's line has a link to its tile.

- **Claude Code**: tiles with output, also when the agent runs in the sandbox. A shell is marked finished when Claude Code tells the agent it ended. If that happens during a long turn, the tile updates when the turn reaches that point.
- **Chimera**: tiles with the command, state, run time and exit code. Their output isn't available yet, and the tile says so. Chimera doesn't let Legato read a shell's output yet.
- **Codex**: no shell tiles.

Cards and tiles agree on whether a child is starting, running, successful, failed or interrupted. Interrupted children go on the **Finished** shelf, separately labelled from errors. With Chimera's Legato mod, background completion status also updates while the parent is idle and survives reopening the panel.

Choose **Commands and skills** in a native agent's composer, or type `/` in its message box to list its commands and skills. As you type, the best matches come first: the exact name, then names that start with what you typed, then names with a word that starts with it (`/review` finds `plugin:review`). Use `↑` and `↓` to move, and `Tab` or `Enter` to complete the highlighted one: it goes into the box and you keep typing, for example the skill's arguments. Nothing is sent until you press `Enter` again. A command that stands for a prompt puts that prompt in the box. `Esc` closes the list; type again to reopen it. The launcher also has All, Skills and Commands filters, search, full descriptions and source/plugin details. Selecting an item keeps existing draft notes and does not send. Loading and catalog failures are shown separately; Retry keeps the draft.

Type `@` in the message box to mention another agent. The list shows agents from the same worktree as the open agent; in the Reeve's conversation it shows every active agent, across worktrees and repos, including agents without a repo. As you type, the list narrows by agent ID or display name. Use `↑` and `↓` to move, and `Tab` or `Enter` to insert the reference: it goes into the box as `@<agent-id>` and you keep typing, so nothing is sent until you press `Enter` again. `Esc` closes the list. Tapping a row inserts it the same way. Typing `@` inside an email address, or a path such as `@src/…`, does not open the list.

When a native agent's terminal shows a numbered menu (an update notice, a trust question), the panel draws it as a card with a button for each choice.

The **More actions** menu in the agent's header holds **Rename**, **Refresh from snapshot**, notifications, **Reload agent**, **Reload without sandbox** (or **Reload in sandbox**, for an agent you started outside it), **Reload with host network** (or **Reload without host network**), **Disconnect** and **Kill agent**. The sandbox entry is there only while Legato's sandbox is on. The host network entry is there only for a sandboxed agent, with Docker in the sandbox on, and never for the Reeve; see [Sandbox](/legato/security/sandbox/#the-host-network-for-one-agent). Right-click an agent in the sidebar for the same actions.

**Agent info**, in the same menus, shows what Legato knows about the agent: the directory it was started in (for an agent in a job clone, the clone's folder, with its repository and the branch it was made on), its task, tool, slot, status and start time, whether it runs in the sandbox, the resources it was given, how its clone's [clone hook](/legato/integrations/yggdrasil/#clone-hooks) last ran (the files it gave, and those it could not, with **Run hook again** and **Show output**), its managed hooks (each one on, or off and why, and their recent runs), and its execution ID and tmux session. The copy button beside the working directory, and beside each ID, copies the exact text. A page not served over HTTPS cannot use the clipboard: the text is then selected for you to copy with Ctrl+C (⌘C). The dialog changes nothing; Escape closes it. For an agent you have not opened, the actions that act on the open terminal (refreshing it, prompt detection) are left out. **Rename** renames the agent's task, so it works for local tasks; a task from a provider keeps its title. Asking before **Kill agent**, **Reload agent** and similar actions uses a small dialog in the app, not the browser's. See [Agents](/legato/using/agents/) for reloading and stopping.

To switch agents from the keyboard, hold the switch key and press `1` to `9`. The numbers follow the visible list order, ready as soon as the agents appear. The key is Control on Linux and Alt on a Mac unless you change it in **Settings › Input and terminal**. Press `M` for the agent's macros. A draft you type for one agent is kept when you switch to another.

### Terminal mode

An agent that runs in tmux opens on the Agents page as a real terminal on its tmux session, set in a frame. Type straight into it (menus, arrow keys, Ctrl keys), scroll with the wheel or a drag to read tmux's own history; it resizes with the window. The strip along the top of the frame names the session. If the connection drops, it says **Reconnecting** and when it will try again, and **Retry now** tries at once. **Refresh terminal** in the agent's menu reconnects it too. Agents with a native panel keep their panel.

When voice is enabled, press `v` outside a text field to start dictation in a terminal session with a message box, as soon as the selected agent appears; `Esc` cancels it.

On a computer there is no message box: the terminal is where you type, and the agent's menu is in the header. A phone keeps the message box, with a row of the keys its keyboard lacks: **Esc**, **⇧Tab**, **↑** and **↓**, and **Ctrl**, which sends the next character you type, in the box or the terminal, with Ctrl. When the agent asks something, such as a yes-or-no menu, its answers appear as buttons above the box.

Use Tab or the arrow keys to focus a terminal prompt choice, then press Enter to select it. **Dismiss** closes the choices without sending terminal keys.

Choose terminal colours in **Settings › Appearance › Terminal theme**: **Follow app**, **Legato**, **Night**, **Solarized Dark**, **Classic**, **Dracula**, **Ocular Light**, **Ocular Dark**, **Ocular Light Vivid** or **Ocular Dark Vivid**. The default follows your app theme; an existing saved terminal choice stays as it was. A change updates open terminals without reconnecting or clearing their screens. Programs that emit their own truecolour backgrounds can override the terminal palette.

While a terminal is open in the web UI, the session has mouse mode on and no tmux status line, which a desktop `tmux attach` sees too. Hold Shift to select text with the mouse there.

### Artifacts and cards

An agent can show you things through its [MCP tools](/legato/agent-tools/mcp-tools/):

- A **card** appears in the conversation where the agent made it, in place of text: a chart, a table, a status.
- An **artifact** opens in the **Artifacts** panel beside the conversation (a full-screen sheet on a narrow screen). The panel keeps each artifact as a tab, with its revisions, **Copy source** and **Download**.

HTML an agent wrote runs in a closed frame that cannot reach the network beyond the hosts in `agents.mcp.resource_domains`. A card can offer text for your message box, but it never sends anything for you.

The **Related** switch beside **Artifacts** shows the task's card, its pull request, and its plans, reviews and workflow runs. An agent a workflow started shows the card it works for, not the run's own task. Its workflow runs are every run the card takes part in: a run given the card as its `task` input, a run whose step started or messaged the card's agent (with `task:` or `on:`, a card the run made with `ticket.import` among them), and the runs above each of those that started it with `workflow.run`. A run below one of them that names no card, such as the review loop of a run for the card, is listed too.

A run and the runs its steps started are one piece of work, shown as one card under **In progress**. The card names the top run, with one state for all of it: **Needs you** when any run inside waits for you, else the state of the innermost run. The runs inside hang from it as a tree, each named by its workflow with the step it is at (`3/4`). A ring on the line marks a run that waits on the run it started; the innermost run has its state on the line, says what it is doing, and shows its steps. When a run inside needs you, the card says why and **Open run** opens that run. Two or more finished runs inside fold into one line, and a line deeper than four runs folds its middle into **N runs between**; click either to open it. A review being recorded is one line, **Recording changes**. Finished work is one row under **Linked**, with **Runs inside** to list its runs. The **Related** count counts each piece of work once.

The **Changes** switch shows what the agent's work has changed: each file with the lines added and removed, the totals, and what isn't committed yet apart from what is. The totals are on the switch too. **Compared with** chooses what the work is compared with: where the branch left the repository's base branch, or the commit that was checked out when Legato started the agent. Legato reads the files again when you open the agent, when it stops working, and when you press **Refresh**. For a task away on a worker the files are on the worker, so open the agent there.

A [plugin](/legato/agent-tools/plugins/) you add puts a button of its own beside these switches. It opens the plugin's page over most of the window.

When the agent takes part in a [review loop](/legato/using/review-passes/), **Related** also lists the agent on the other side under **Agents**. An author sees **Reviewer · pass N** with the loop's state; a reviewer sees **Author**, or **Linked task** for a run that no agent authors. Click a running agent's row to switch to it. A reviewer that has ended stays in the list, marked ended, until its loop ends; its row opens the loop instead.

### Review briefings on the branch

If the agent's branch carries a review briefing (HTML pages under `.review/` that the branch adds or changes), the **Artifacts** panel shows each page as a tab before the pull request exists. Legato checks for changes every 15 seconds.

### Images

When an agent reads an image file, its row in the conversation opens to show the image. Click the image to see it full size. This includes images in a sandboxed agent's private temporary folder: Legato shows the image from that agent's own run, not a same-named file on the host.

To give an agent an image, paste it into the message box, drop an image file on the box, or press **Attach image** (the picture icon under the box) and choose one. On a phone, **Attach image** opens your photos. Legato stores the image in a temporary folder and puts the file's path in your message, where the agent can read it. An image at the very start of the message comes in as `Image: <path>`, because Claude Code, in its conversation view, turns away a message from Legato that starts with `/`. A thumbnail above the box stands for each image. Legato keeps a task's newest 20 images, up to 10 MiB each, in PNG, JPEG, GIF, WebP or BMP.

If the agent's session would not take a message, the message is marked **not sent** with the reason, and the agent no longer shows as working. A message to an agent on its terminal that could not be typed into the terminal shows as an error; one that could not leave the page because it had lost its connection stays in the box.

If you copied text with the image, the text is pasted too. A task that is away on a worker takes images only from the worker's own page, where its agent runs.

### Context fill

For a native agent, a meter in the agent list and on each ensemble tile shows how full its context window is. Legato pushes the reading as it changes, and re-reads it at the end of each turn, so a reading an update event missed does not linger. While the fill is unknown — for example after a compaction that reports no size — the meter shows nothing rather than holding an older number. A terminal agent has no meter.

### Swarms

Select any agent of a [swarm](/legato/using/swarms/) and the page shows the swarm as one unit: the conductor, and every worker in a stack beside it. Click a worker to open it next to the conductor. A **Swarm events** panel lists what the workers reported.

## Ensemble

**Ensemble** shows every running agent as a tile, the ones that need you first. A tile shows the agent's state and time, its task and tool, the end of its conversation or terminal, its recent activity and its context fill. Type in a tile's box and press Enter to message that agent; **Open** takes you to it. Press `e` on the Agents page to switch between the list and the ensemble.

## Attention, plans, reviews and workflows

- **Attention** (**All in Attention** at the foot of the rail) lists every item, in the rail's order, with what is for information last. See [Attention and approvals](/legato/using/attention/).
- **Plans** is the queue of plans waiting for your decision; open one to read it, comment, answer its questions and approve it. See [Plans](/legato/using/plans/).
- **Designs** lists every design, those waiting for your verdict first, then those changed in the last 7 days, then the rest; search by title or task, filter by status, and open one on its canvas. See [Designs](/legato/using/designs/#the-designs-page).
- **Shipping** lists every review loop of pull requests, whichever workflow or handoff started it: what waits for you first (briefs first of all), then what is ready to merge, what is in progress and what ended. Each row says why it is not ready and who acts next, with its passes, its review preset, the steps left and a history that explains a second approval or a step back to draft. A loop's run page also opens what each pass was given: its manifest and the full prompt (see [What each pass was given](/legato/using/review-passes/#what-each-pass-was-given)). **Refresh** reads GitHub again. See [Review passes](/legato/using/review-passes/#every-review-loop-at-once-shipping).
- **Review** is the queue of review tours; open one to step through the changes and ask the agent about them. See [Reviews](/legato/using/reviews/).
- **Workflows** shows workflow runs, those that need you first, and the workflows you can run. The runs an eval started are left out unless you turn on **Eval trials**; a shadow run's page shows what it captured beside what the real run sent (see [Evals](/legato/using/evals/#shadow-runs)). Select a workflow's title to see it drawn as a graph of its steps; on a phone the graph runs top to bottom, a run keeps its list of steps with a **Graph** button, and a step's details open in a sheet from the bottom. See [Workflows](/legato/using/workflows/#runs-and-workflows-in-the-web-ui).

A plan, a design, a review, a review brief, a workflow run and a work item each have **Go to agent** first among the buttons at the top of the page while the agent behind them runs. It opens that agent on the Agents page: a brief's author agent, the agent of the step a run is on, otherwise the main agent of the item's task. Once that agent has ended, the button stays, greyed out, as **Agent ended**.

Requests from agents that wait for you (permissions, questions, credentials) are in the rail on the right of every page, the **Attention** sheet on a phone. See [Approvals](/legato/using/attention/#approvals).

## Reports, learning and audit

- **Reports** shows agent time by day, week or month, and token usage. See [Reports](/legato/using/reports/) and [Time and usage](/legato/using/token-usage/).
- **Learning** lists and searches the learning ledger, and holds its decisions. See [Legato Learn](/legato/using/learn/).
- **Audit** lists which agent asked for, was given, was refused or used which credential, and the grants you made that still stand, each with **Revoke**. Credential, Event and Agent’s task ID narrow the log; **Clear filters** returns to all entries when a filter has no matches.

## Remote

**Remote** lists the clones Legato made for agents (with `repository_cache.enabled`): each clone's repository, branch, path, tasks, whether an agent works in it, and when Legato will remove it. **Clone hook** opens how the clone's hook last ran, with **Run hook again** and **Show output**. **Remove** deletes a clone's whole folder, changed and untracked files included, after you confirm. You cannot remove a clone while an agent works in it.

The header shows **Updated …** beside **Refresh**, with the exact time on hover. With no clones, the page says **No managed clones**.

## Command palette

Press `/` anywhere outside a text field, code editor, terminal or open dialog (or `⌘K` / `Ctrl+K` outside a terminal) to open the command palette. On wide screens you can also select the Search `/` button at the top of the left rail; on a phone, tap the Search button in the top bar or **Search agents** in **More**.

Type to filter running agents across their task key, title, agent tool (for example `grav` finds Antigravity agents), repository, branch, working folder, slot, stage, status, workflow run, engram, account and group. Matched fields are highlighted inline, and secondary matches (such as a branch, folder or workflow run) show why the row matched. With an empty query, the palette lists your recent agents above those that need you or are active. Use ↑ and ↓ to move, **Enter** to open the agent, and **Esc** to close.

## Settings

Settings is split into sections, grouped by what you are doing. On a wide screen the sections stay on the left, and the open section lists its groups under its name so you can jump within it. On a phone, Settings opens on the list of sections; open one, and **Back to Settings** returns to the list. The header shows the server in use (select it to open **Connections**) and the search, which finds a setting by its label, key or help.

On a phone, search sits below the title. **Cancel** clears the search and returns to the section. In Connections, **In use** marks the server this browser shows.

| Group | Sections |
| --- | --- |
| You | **Appearance** (app and terminal theme, motion, the agent list's tool logos, this Legato's theme and tint, the TUI's theme and icons), **Attention** (what the rail shows, notifications in this browser, on the desktop and by ntfy, and what notifies), **Input and terminal** (the switch key, prompt detection, dictation, the TUI's editor and keys, tmux options) |
| Agents | **Agents** (defaults, Claude Code, Codex and Chimera, what agents get, [skills](/legato/agent-tools/skills/), [managed hooks](/legato/agent-tools/managed-hooks/), resources, engrams), **Repositories** (repositories, directory presets, guidance, fresh clones, worktrees), **Sandbox**, and **Macros**, which opens its own page |
| Features | **Reeve**, **Swarms**, **Review passes**, **Learn**: each feature's own switch comes first |
| Services | **Board and tickets** (workspaces, columns, Jira, Burnlite), **Integrations** (GitHub, Argus, MCP servers, Home Assistant, Manticore) |
| Access | **Security** (approval devices, credentials, credential channels, integration tokens), **Connections** (this browser's servers, pairing, TLS, workers and main instances, the network) |
| System | **System** (restart, updates, moving settings out of config.yaml, export and import, the settings only config.yaml holds) |

Search finds a setting by its label, its config key, a word of its help, or its value. Results are grouped by section, and each section in the list shows how many it has. Focus the search box to filter, then use ↑ and ↓ to move through the results, **Enter** to open one and **Esc** to clear. On a phone, search is a page of its own; **Cancel** returns to the sections.

Beside a section's name, **On** or **Off** says whether a feature is on, a dot on **Security** means no approval device is enrolled, and a number on **System** counts the changes that wait for a restart. Links to settings from Attention, the docs and the Reeve open the setting in its section.

Choose **Follow server** to use the active server’s **Preferred theme**. Set that preference in Settings › Appearance › This Legato, or use the [Home Assistant select](/legato/integrations/home-assistant/#control-the-server-theme). **No preference**, an older server or an unsupported theme uses your saved local choice. A lost connection keeps that server’s last known preference; switching to another offline server uses only its own cached preference, otherwise your local choice. Selecting a named theme leaves Follow server. Older native apps may need an update before they offer it.

**Ocular Light Vivid** and **Ocular Dark Vivid** keep the matching original backgrounds and surface depth, with stronger action, focus and status highlights. Dark Vivid uses brighter, clearer accents; Light Vivid uses richer, deeper accents. The originals remain available. Vivid is a visual alternative, not a proven eye-strain treatment.

Each setting has a plain label and a line on what it does. Its control shows the value Legato uses: a default is greyed, and a number has its unit beside it. Where the value comes from shows only when it is not the default, in the words `legato config show --sources` uses: **Set here** with **Reset to** the default, or **config.yaml** with a lock. A setting `config.yaml` sets is read-only here; its **⋯** menu offers **Move out of config.yaml** and **Copy key**. Settings only `config.yaml` can hold sit in their topic, read-only, with their value and **config.yaml only**. Settings kept in this browser are marked **This browser**.

Each group's heading says when its changes apply: **Applies now**, **Applies to new agents** or **Applies at restart**; when a group's settings differ, each row says its own. A saved change that waits for a restart is marked **Restart to apply**, and says the value Legato uses until then. While any change waits, a bar across the top of Settings names them and has **Restart Legato**. **System › Restart** lists each with its value before and after, and **Undo** puts one back. After each save, its notice says how that change applied: now, to new agents, or at restart, with the reason. An edit of `config.yaml` that does not load is not used, and Attention names the error; see [When a change takes effect](/legato/reference/configuration/#when-a-change-takes-effect).

A setting's config key shows when you point at its row or move into it; select it to copy. **Show config keys**, below the sections, shows every key.
All Ocular themes use purple for actions and identity, green for activity and success, and blue for links. Agent-to-agent messages and Legato notices are marked by an icon and a label rather than a hue; change-set results, restarts and agent notification batches are one line labelled Legato that opens to the whole text. Voice and signing keep the purple-and-green character. Text selection and the reading background remain separate, and the message box keeps its rounded inset focus indicator.

To tell your Legatos apart at a glance, give each a tint in **Settings › Appearance › Tint**: red, orange, yellow, green, teal, blue, purple or pink. The tint is saved on the server, so every browser and phone that uses it shows it: a band across the top of the window, a wash on the rail, and a dot beside the server in the switcher. A tint takes priority over the app canvas for the browser's address-bar colour.

Agents, their models and tiers, board columns, workspaces and skills are chosen from menus of what this Legato has; an agent's model or tier sits beside it as one setting. A saved value that is no longer there shows as an error on its menu. A setting that names a secret (a token, a key) shows the secret's name and **Stored** or **Not found**: whether Legato can read it. To store or replace one, run the command the row shows, `legato secret add <name>`, on the machine Legato runs on; Settings never takes a secret's value. A list of words is edited as tags: type one and press **Enter**, or select **×** to remove one. Switches and menus save at once. A typed value shows **Save** and **Cancel** only once you change it; **Enter** saves and **Esc** cancels, and leaving the field does not save it. If Legato refuses a value, your draft stays with its reason. When the Reeve, the CLI or another browser changes the value while you edit it, choose to use theirs or keep yours before saving. One of the Reeve's own rules is marked **Signed**: a change to it waits for your signature.

Lists live in their section, not a separate Lists page. Each entry is edited with a form: workspaces with a name, a colour and a folder, tmux options with an option and a value, sandbox folders with read or write access, credential sources with a vault and a profile. **Edit as YAML** shows the whole entry as `config.yaml` has it, fields the form does not show included. Entries `config.yaml` sets are read-only, with a lock. Credentials use secret references, never pasted secrets. **Export and import settings**, in System, downloads the server settings or proposes an import for approval.

## Message delivery safety

Terminal messages and keys are refused unless Legato can verify the agent tool
is in the foreground. A pane back at a shell receives nothing. Native agents
never fall back to terminal typing when their connection fails; use their
native message and approval controls. A terminal-only dialog in a native
session needs deliberate terminal attachment, not a raw-key action button.
Voice with auto-send uses the native connection; without auto-send, use the
native composer's dictation rather than asking the server to type a draft.
