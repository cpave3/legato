---
title: Agents
description: Start AI coding agents on tasks, watch and talk to them, reload or stop them, and let them coordinate with each other.
sidebar:
  order: 20
---

An agent is an AI coding tool, such as Claude Code, Codex or Chimera, that Legato starts in its own tmux session. You start one on a task, and its state shows on the task's card. On the web board, a card whose agent waits for you says why, such as **Needs you · permission to run a command**, with a way to answer. You can watch every agent at once, attach to one, send it a message or a macro, reload it, or stop it.

Each tool has its own page under Agent tools: [Claude Code](/legato/agent-tools/claude-code/), [Codex](/legato/agent-tools/codex/) and [Chimera](/legato/agent-tools/chimera/). Agents need tmux.

Legato keeps an agent listed while its launch shell still has child processes,
including a sandboxed agent. A shell name alone does not mean the agent exited.
Messages are never typed into that shell. Once the original shell has no children,
Legato can mark the session ended; a failed process check does not mark it ended.
In a native web conversation, focusing the message field highlights the rounded composer boundary in the current theme. Use `tab` to move to its toolbar buttons; each button has its own focus indicator.

At launch, Legato waits up to three seconds for the new terminal's shell before
it types the agent's launch command. If the shell is not ready, it refuses the
launch and logs the failure instead of sending the command to another program.

## Starting an agent on a task

1. Select the task's card on the board.
2. Press `a`. The spawn dialog opens.
3. Choose the agent tool with `h` and `l`. `default` comes first: the tool the [usage profile](/legato/using/usage/) for this work chooses, which can depend on its repository. Then every tool as an explicit choice, then `shell`.
4. Optionally move to **model** to choose a launch-scoped model for the selected tool (`h`/`l` cycles offered models, or type a custom ID when the tool allows it; leave on `default` to keep the tool or profile default). See [Choosing a model at launch](/legato/agent-tools/model-settings/#choosing-a-model-at-launch) for per-tool limits.
5. With engram installed, choose an [engram](/legato/agent-tools/engrams/) on the `engram` row with `h` and `l`, or leave it on `no engram`. Press `r` there to remember the choice for the repository.
6. Tick any [resources](/legato/agent-tools/resources/) to give the agent, with `space`.
7. Choose where the agent starts, then press `enter`.

`tab` and `shift+tab` move between the fields, and `enter` spawns from any of them. A line above the keys says what `enter` will do, such as `→ chimera in ~/Development/autopilot · for f41p6uf0`.

With named Claude accounts configured, selecting Claude adds an **account** row. Use `tab` to reach it and `h`/`l` or the arrow keys to choose an account by its display name. The default-agent choice follows the usage profile for new work. Explicit Claude keeps the usage profile's account when the profile's tool is Claude Code too (**usage profile** on the account row); choose **default** for the default login. Resuming a conversation keeps its saved account and refuses a conflicting selection.

Without tmux, Legato still starts, with agents off: the TUI says `tmux not found: agents are off` in its status bar, `a` and every other way of starting an agent show that reason with the fix, and `legato serve` logs it and keeps serving the board. Install tmux and restart Legato.

Before it starts the agent, Legato checks that the agent tool is installed and runs, as [`legato doctor`](/legato/reference/cli/#running-legato) does. When it is missing or broken, the spawn is refused with the reason and the fix, in the status bar or the web spawn dialog, rather than leaving `command not found` in a terminal. The check reuses a result from the last few minutes and never holds a spawn for more than a fraction of a second.

When the task's agent tool has a saved conversation, Legato then asks whether to resume it (`enter` or `r`) or start a new one (`n`).

In the web UI, press **Open agent** in the task's detail, or press `s` with the card selected on a wide screen. If the task's agent already runs, this takes you to it.

To open the terminal of a task's running agent from the board, press `t`.

### Where the agent starts

The list under **where** starts with the directory the agent would use without a choice: the task's worktree or the directory you used last for it, else the directory Legato runs in. Then come your directory presets, then `custom path…`.

- Move with `j`/`k` or the arrow keys, or press a preset's number.
- Press `/`, or `enter` on `custom path…`, to type a path.
- While you type, Legato lists the directories that complete the path: presets and Git repositories first. `tab` completes to the highlighted one, `ctrl+w` goes up a directory, and `esc` goes back to the list.
- Press `ctrl+s` to save the typed directory as a preset.

Presets are the `repositories` in your configuration that have a `primary_dir`, then the directories you saved in the TUI or the web UI. You cannot remove a saved preset yet.

### Without the sandbox

When `agents.sandbox.enabled` is on, every agent runs inside Legato's [sandbox](/legato/security/sandbox/). To start one agent outside it, press `ctrl+u` in the spawn dialog. The web dialog has a **Run without sandbox** box, which is unticked each time it opens.

An agent started as an [engram](/legato/agent-tools/engrams/) shows it beside its tool, such as `claude · hestia`, in the agents list, over its terminal, on its ensemble tile, in the board's panel about the task, and in the tooltip of its card's strip in the web UI (`Claude Code · hestia`).

With [Docker in the sandbox](/legato/security/sandbox/#docker-in-the-sandbox) on, `ctrl+n` in the spawn dialog (or **Allow the host network for its containers** on the web) lets that agent's containers use the host's network. This weakens the agent's isolation; see [The host network for one agent](/legato/security/sandbox/#the-host-network-for-one-agent) for how. Such an agent is marked with `⇄` beside its ID (a sitemap glyph with Nerd Fonts) and **host network** over its terminal. In the web UI, **Reload with host network** and **Reload without host network** change it for a running agent.

An agent that runs outside the sandbox is marked in amber: with `⊘` beside its ID in the agents list (an open padlock with Nerd Fonts), and with **unsandboxed** over its terminal and on its tile in the ensemble. When the sandbox is off, no agent is marked.

An agent an [eval](/legato/using/evals/) started (a shadow's, a pure trial's or a judge's) is tagged **Eval**: after its tool in the agents list, over its terminal and on its tile in the ensemble, and beside its key in the web UI's lists. It is not your work, and nothing asks you about it.

### The web spawn dialog

The web UI's dialog asks the same questions and adds these:

- **Agent**: each tool with its logo, three to a row (the logo above the name on a phone): **Default** with a gauge, as it follows the usage profile, then Claude Code, Codex, Antigravity, Chimera, Pi and any other tool your Legato has, then **Shell** with a terminal. A tool Legato has no logo for shows a robot. The arrow keys move the choice. If Legato cannot list the tools, the dialog says why and offers **Retry**; Default and Shell still start. The same logos lead the agent choices in Macros, a workflow step's agent, Hand off, an eval's judge and Settings' usage profiles.
- **Model**: an optional launch-scoped model driven by the chosen tool's capabilities (enumerated options, configured models, or custom input; disabled while resuming a saved session, and shown as unavailable for **Shell**). Switching tools clears any previous model choice. A model picked while the agent is on **Default** pins the agent to that default tool, so the launch runs on the tool whose models were listed — with a repository-scoped usage profile, that can be a different tool than **Default** alone would have chosen for the task. See [Choosing a model at launch](/legato/agent-tools/model-settings/#choosing-a-model-at-launch).

- **First message**: text the agent gets as its first message once it is ready. `Ctrl+Enter` spawns from any field.
- **Engram**: with the engram command installed, start the agent as one of your [engrams](/legato/agent-tools/engrams/), or as **No engram** for a normal session. The engram's summary is shown under it.
- **Managed hooks**: a ticked box for each [managed hook](/legato/agent-tools/managed-hooks/) the agent would get: one that is on in Settings, has no mistake, and is for the tool you picked, when that tool can run managed hooks (Claude Code for now). The boxes change with the tool, and there are none for Codex, Chimera or a shell. Untick a hook to start this agent without it. Reloading the agent, switching its sandbox, resuming it after a crash, **Start new**, **Restore** and **Start fresh** all keep it off.
- **Clone**: with `repository_cache.enabled`, a **Folder | Clone** switch lets the agent start in a fresh clone of a repository on a branch of its own, instead of a folder. The agent appears under **Starting** while Legato copies and sets up the clone.

## Agents with no task

An ephemeral agent belongs to no card. Press `s` in the agents view, or **Spawn agent** in the web UI, and give it a title. Without one it is called "Ephemeral session".

## Account names

For a named Claude account, the web UI shows the account label you configured beside **Claude Code** in an agent row's tooltip. If you left the label blank, it shows the account name. Right-click the agent and choose **Agent info** to see its **Account** and **Agent tool** separately; a Claude Code agent on the default login shows **Default account** there. The unnamed default account keeps the **Claude Code** label. A workflow run's page names each agent step's account beside its tool, and a task away on a worker shows the tool and account the worker started it with.

## The Reeve in the list

The [Reeve](/legato/using/reeve/), the agent of your Legato itself, is pinned first in the web UI's Agents list, above the groups, with a violet edge. It takes one line: its name, this instance's name, how many of its changes wait for your approval, and what it is doing and for how long. When no session runs it stays in the list, quieter; picking it starts one, or resumes the one that was suspended. On a phone it leads the agent picker. Its conversation's status bar says it runs in the sandbox, and on which instance.

In the TUI the Reeve is on the first row of the agents view, above the groups, with a violet wash. Press `R` in any view to open it: Legato goes to its session, resuming or starting one. In the agents view `R` still reloads the selected agent; there, `a` asks the Reeve about the selected agent instead, with a brief of what it is and what it is doing.

## Stages

Each agent has a **stage**: where its work stands, apart from what it is doing right now.

| Stage | Means |
|---|---|
| Exploring | Reading, searching, answering. Nothing changed yet. A new conversation starts here. |
| Planning | A plan waits on you. |
| Implementing | Changing the code. |
| Reviewing | The work is up for review. A reviewer agent is always here. |
| Finished | The work is done. |

Legato works the stage out for itself. An edit in the agent's working folder or a push makes it Implementing. A plan submitted makes it Planning, and approved makes it Implementing. A pull request opened, a review tour marked ready or a review pass started makes it Reviewing. A pull request that was already open when the agent started does not count, so an agent started on a branch with an open pull request stays Exploring until it pushes to that branch, and merging that pull request does not make it Finished. An agent with no card links no pull requests, so it reports Reviewing itself. Review feedback delivered to it makes it Implementing again, and every pull request it opened merged makes it Finished. Agents also report their own stage, and a done note means Finished. You can set it yourself from the agent's **⋯** menu › **Set stage**, which shows "set by you" until something later moves it. The [Reeve](/legato/using/reeve/) has no stage.

In the web UI's Agents list, agents are grouped so you see at a glance which need you:

- **Needs you**: waiting for your answer, stopped on an error, with something it posted for you, or with a plan waiting for your approval. A mark beside its ID says which: point at it to read it.
- **Your turn**: idle, with its work not finished. It stopped mid-work and waits for your reply.
- **Working**: working, or waiting on work it started. An agent that asked [the Reeve](/legato/using/reeve/) a question and ended its turn is here too, marked with the Reeve's crown, **Waiting on the Reeve** (or on its name, when you named it) with how long it has waited. It does not need you while it waits. If the Reeve has not answered 15 minutes after it was told of the question (an hour after the agent asked, if the Reeve was too busy to be told), or no Reeve is running to answer, it moves to **Needs you**: **Waiting on the Reeve for 20 min: a question**. A report to the Reeve is no question and never makes an agent wait. The wait ends when the Reeve answers, you write to the agent, or the agent is finished.
- **Finished**: its stage is Finished. A done note it left marks it unread, with a blue dot.

Click a group's heading to fold it away.

Each row takes two lines: the agent's ID, its marks and a strip of its recent activity, then its title and how long it has been in its state. The strip has a cell for each stretch of the last few minutes, green for work, amber for waiting and red for an error; the newest stretch is in full colour, the others paler. The marks are small icons for what is out of the ordinary: something that needs you, a context window 70% full or more, sub-agents still running, an agent outside the sandbox, notifications on, a note to read. Point at a mark to read it.

Point at a row for the rest: its stage and why, the state of the work it belongs to, its tool and account, and how full its context is. The selected agent's conversation header shows them too, with the work's decision as a button, such as **Review #2379**. The work's state can differ from the agent's own group: an agent can be working on something that needs you.

A card with several agents (its author and a reviewer, or a swarm) is one entry: the card's ID, how many agents it has and what needs you, then its title. Under it, each agent takes one line: its slot, its marks, its strip and its time. Fold the card with its chevron, and its strip shows all its agents at once: each stretch in the most pressing colour of any of them.

The chat header shows the stage as its **track**, five small bars lit up to the stage (one for Exploring, up to all five, in blue, for Finished), with the stage's name and why. Blue is kept for finished work: an agent working in the background is green, as a working one is. **Stage ▾** in the header filters the list by stage: it lists every stage with how many agents are at it, and while a filter is on it shows that stage, with ✕ to clear it, and the header says `Agents 1 of 3`. The Reeve is left out of every count. Your choice is kept in this browser and in the address (`?stage=reviewing`), so a link opens the same filter. While a filter is on, a notice says how many agents need you outside it, so a filter never hides urgent work. Click the stage in the chat header for the agent's stage history. On a phone, the agent picker at the top reads the agent's group, stage and time, such as `Needs you · Implementing · 42m`, with the stage's track before its name, and its list, as wide as the screen, has the same groups and rows. The phone has no **Stage** filter: its list shows every agent, whatever stage you chose on a wider screen.

## The agents view

Press `A` on the board to open the agents view. Agents are listed in the same groups as the web UI (see [Stages](#stages)), the ones that need you first:

- **Needs you**: waiting for you, stopped on an error, with something it [posted for you](/legato/using/attention/#operator-items) still open (a done note aside), or with a plan waiting for you, even when it is idle.
- **Your turn**: idle with its work not finished: it waits for your reply.
- **Interrupted**: a crash stopped it (see below).
- **Working**: working (while its [managed stop hooks](/legato/agent-tools/managed-hooks/) check its work, the line over the terminal says so, such as `working · checking codeeval`), or in the background: the turn ended, but something it started still runs and will wake it (a shell, a Monitor, a subagent or a scheduled prompt). The line over the terminal says what: `background · 2 jobs`, or the one job by name. When the agent's subagents run subagents of their own, every level is counted: `background · 3 sub-agents working`. In the web UI the agent's row has a line such as `◌ 7 sub-agents · 1 working · 6 waiting on shells`, a subagent that has ended its turn counted as waiting on the shells it started; click it to see each one under the one that started it, with its shells under it.
- **Finished**: its stage is Finished.
- **Ended**: the session is over.

Each entry has a line with its stage, such as `◑ implementing · 6 files changed` (○ exploring, ◔ planning, ◑ implementing, ◕ reviewing, ● finished). Press `f` to filter the list by stage, and again for the next stage; the list then says how many agents need you outside the filter. In the ensemble, each tile names its stage, and the panel of what changed lists stage changes too, such as `LEG-405 finished · PR #212 merged`.

Chimera sessions using Legato's mod report their state directly: permission prompts and questions show **Needs you** until the last open request is answered. A normal turn ending with background shells or background subagents still running shows **Background**, with those jobs listed. Errors show **Needs you**; an interrupted, timed-out or otherwise cancelled turn shows **Idle**, even if jobs remain. Old hook scripts and terminal prompt detection cannot override a session after its first mod report. These mappings follow Chimera's event spec; recorded fixtures are not available yet.

Inside one state, a swarm's agents stay together with the conductor first, then grouped agents, then the rest. Each entry shows the agent's ID and the time in its state, its tool and task, and a bar of its recent activity.

The selected agent's terminal is beside the list. When another agent needs you, a line above the foot names it; press `w` to select it.

### The ensemble

Press `e` to see every agent at once as tiles, and `e` again to go back to the list. In the ensemble, `h` and `l` move between tiles.

A tile shows the agent's state, its task, and what it is doing. For a native agent (Claude Code, Codex or Chimera through Legato's bridge), that is the end of its conversation: what you sent, what it said, its tool calls, and any request it has open. A line the [Reeve](/legato/using/reeve/) said out loud shows as `◈ said "…"`. For an agent Legato drives through its terminal, it is the last lines of the terminal. The foot of a tile shows how full the agent's context window is, such as `ctx ▰▰▰▱▱ 60%`, in amber from 70% and red from 85%.

From 120 columns of width, a panel lists what changed among the agents, newest first.

The web UI has the same ensemble at **Ensemble** in the navigation, or `e` on the Agents page. Each web tile has a message box and **Open**, and names the agent's stage beside its state. Its header counts the agents that need you, whose turn it is, that are working and that are finished. **By stage** lays the agents out in a band for each stage, Exploring to Finished, so you see the whole pipeline at once: each band is as tall as its agents, and stages with no agents shrink to one line that names them, such as `Exploring · Planning · none`. A card in a band does not repeat its stage. It leads with what the agent needs from you and for how long, then its ID, title, why it is at its stage and its tool, then one thing to read: what it asks you, with **Allow** and **Deny** or **Review plan**, what it is doing now, or the first four lines of its last reply. **Reply** opens a message box on the card. Finished agents are one line each, with a blue dot when they left you a note. On a phone the bands stack and empty stages are left out. Only agents that need you, or whose turn it is, get a card; a working agent is one line with what it is doing. **Finished** starts collapsed, showing how many new notes it holds, and opens on a tap; the phone remembers whether you left it open. Tap a band's header to close or open it; a band opens by itself when one of its agents comes to need you. The web UI remembers the layout you chose on each device.

### The graph

**Graph**, beside Tiles and By stage in the web ensemble, draws your whole fleet on one graph: the Reeve above, a box for each repository below it, and the lines between them. Its address is `/agents?view=graph`, so you can link to it.

- **A box for each repository** holds the agents working in it, oldest first, except that agents working together sit together: a reviewer under the agent it reviews, a run's agents in the order of its steps, a swarm's workers under their conductor. Boxes sit side by side in rows, in name order, with **No repository** (agents outside Git) last. Click a box's name to close it to one line, and again to open it.
- **Nodes keep their places.** The graph moves only when the fleet changes: an agent or sub-agent starts or stops, or a link comes or goes. A change of state, stage or time never moves anything. A new agent or box slots in after those already drawn, a restarted agent keeps its place, and an agent that stops leaves its place empty for a minute before its box closes up, so a reviewer that comes back for its next pass lands where it was. The rare move slides into place. The ⤢ button tidies the graph too, closing up those empty places at once.
- **An agent's border is its state**, in the tiles' colours: green while it works (dashed while only its background work runs), amber when it needs you, red on an error, grey when idle. A node shows the state and for how long, the ID, the title and the stage. **from erebus** marks a task another Legato handed you, **Argus case** one Argus delegated.
- **Sub-agents** hang under the agent that started them, each indented under its parent, so a sub-agent never moves the boxes beside its agent. More than three under one agent fold into one **+N more** node; click it to see them all. Sub-agents show for Claude Code agents (see [Claude Code](/legato/agent-tools/claude-code/)).
- **The Reeve** stands above the boxes, centred over the first row.
- **Links** join agents that work together, each kind drawn its own way and named in the legend: a swarm's conductor and its workers, a task's reviewer and its author, an agent in another named slot of a card (such as a workflow's triage agent) and its card (**card slot**), a review run's reviewer and the agent whose pull request it reviews, the agents the Reeve watches, agents that messaged each other in the last 30 minutes (with how many times, fading as the messages age), agents that work for the same workflow run (**same run**, in the order of their steps), and, faintly, agents that share a worktree and could message each other. Lines never run through a box they don't end in: a line inside a box runs down its left side, and a line from outside comes in through the box's top edge and down its right side. The Reeve's lines to one box share one trunk. They are faint until you select the Reeve or an agent it watches.
- **An agent that works for a [workflow](/legato/using/workflows/) run** shows its step on its node, with the step's number (**Implement it 2/5**, amber when the run needs you), and a strip along its foot with one segment per step of the run, as the runs list draws it. That covers an agent a step started, an agent a step interviews, a review loop's reviewer and the agent whose pull request it reviews, and a task's agent that the run waits on to end. Only runs in progress count: an agent whose run has finished shows nothing of it. An agent in two runs shows the one that needs you first, then the newest, with **+1**.

Click an agent, or Tab to it and press Enter, to select it: its links stay lit, the rest of the graph dims, and a card says what it is at and who it is linked to, with a message box and **Open**. Double-click an agent to open it. For an agent that works for a run, the card also names the run (a link to its page), its state and its strip, what the agent does there (**Reviewer in "Review in passes" · pass 2**), and where the run is when it has moved past the agent's step. **Show run graph** opens the run's own workflow graph along the foot of the screen, with the same live states as the run's page and the agent's step selected, and **Open run page**. Escape closes the run's graph, then the card. On a phone the run's graph fills the screen, top to bottom, in place of the card; ✕ goes back to the card.

A run's page links here too: **Show on agents graph**, beside **Open agent**, opens the graph with that agent selected and its run's graph open (`/agents?view=graph&task=<agent>&workflow=<run>`), clearing a **Stage** filter that would dim it, and **Back to workflow** above the graph goes back to the run. The buttons along the top are the agents that need you; click one to go to it. The graph follows the agents list's **Stage** filter, and its own **Stage ▾** menu changes it: agents at other stages stay in their places, dimmed. The ⤢ button fits the whole graph in view; drag to move around and pinch or scroll to zoom. On a phone the boxes stand one under another, below the Reeve, and the card sits at the foot of the screen.

## When an agent exits

Legato checks that the agent tool is in the foreground before sending terminal
messages, macros or keys. If the pane is back at a shell, it sends nothing and
reports the failure; messages are never run as shell commands. The agent is
marked ended once exit is confirmed. Starting tools have a short grace period,
but receive no keys until verified. A shell-only session is not a message target.

Native agents use their native connection only: a failed connection does not
fall back to typing. Launch messages remain pending until accepted. Native TUI
macros must submit text (end in a newline); raw key macros are refused. To work
in the shell yourself, attach to the terminal deliberately.

## Attaching to an agent

Press `enter` (or `tab`) in the agents view to attach your terminal to the agent's tmux session. Press the escape key to detach and come back to Legato. The key is `ctrl+]` unless you set another:

```yaml
agents:
  escape_key: "ctrl+]"
```

In the web UI, open an agent from the Agents page. A native agent shows as a conversation; another agent shows its terminal. See [The web UI](/legato/using/web-ui/).

A long conversation opens at its newest messages, and earlier ones load as you scroll up. Only the part near what you are reading is on the page, so the browser's find-in-page does not find words further away. A long tool result shows in full once you open its row.

## A task with more than one agent

A task has one agent of its own, and Legato may run others beside it: a reviewer that checks a handoff's pull requests, a refine run's critic, a workflow step's agent. The TUI's agents view lists each as its own row, the reviewer as "Task title · reviewer". The web UI lists them together under the task; see [Agents of one task](/legato/using/web-ui/#agents-of-one-task). Attaching, messages and stopping act on that row's agent only. You cannot start an agent in the reviewer's place yourself, and Legato refuses to reload it, since it starts the reviewer with the settings its review needs.

## Reloading an agent

Reloading stops an agent and starts it again with the same tool, directory, resources and sandbox choice, and the [managed hooks](/legato/agent-tools/managed-hooks/) you left out when you started it, and resumes its conversation. The agent then reads its MCP servers, plugins and hooks again.

- In the TUI, press `R` in the agents view.
- In the web UI, choose **Reload agent** in the agent's **More actions** menu.

Legato tells the reloaded agent that its session was reloaded. The web UI shows that as a message from Legato.

Legato refuses to reload an agent that a swarm runs, and one that has not reported its conversation yet. The agent keeps running. A workflow's agent can be reloaded: it comes back on the step it was on, which stays open and goes on waiting on it, and it is told so. A reload Legato would refuse to start (such as **Reload with host network** for a workflow's agent) is refused before the agent stops. If a reload stops the agent and cannot start it again, the agent is kept as **Interrupted**, with its step, and **Resume** starts it again where it was.

Press `U` to reload an agent on the other side of the sandbox: out of it when it runs inside, and back in when it runs outside. Use it when the sandbox blocks something the agent needs.

In the web UI, **Resume on account…** reloads a Claude Code agent on another of your Claude accounts, for when the account it is on has run out of usage. Its conversation is copied to that account and goes on there. See [Moving a conversation to another account](/legato/agent-tools/claude-code/#moving-a-conversation-to-another-account).

## Compacting an agent

Compacting replaces an agent's conversation with a summary, which frees its context window. Legato asks the agent's tool to use its own compaction:

| Tool | What Legato uses | Focus words |
| --- | --- | --- |
| Claude Code | its `/compact` | Yes |
| Codex | its compaction (`thread/compact/start`) | No |
| Chimera | its compact command | No |

To compact an agent, type `/compact` in its panel's message box and press Enter, or choose **compact** in **Commands and skills**. With Claude Code you can add focus words, which say what the summary must keep, for example `/compact keep the plan and the failing tests`. Legato does not send `/compact` to the agent as a message.

While the agent compacts, the panel shows **Compacting the conversation…**. When it is done, the panel shows **Compacted** with the context size before and after, for example **Compacted: 66.8k → 48.9k tokens**, and the context meter goes down. The next message to the agent clears the notice. When a tool compacts on its own because its context is nearly full, the panel shows that too.

Legato refuses to compact:

- An agent that is working. Compact it when its turn ends. (Codex would stop the turn to compact, so Legato waits for the turn to end with every tool.)
- An agent that Legato shows only through its terminal. Type `/compact` in the terminal.
- With focus words, a Codex or Chimera agent. Their tools cannot take focus words. Send `/compact` alone.

The panel shows why under the message box. Scripts and the Reeve can compact an agent through the API: `POST /api/agents/{task_id}/compact`, with `{"instructions": "…"}` for focus words. See the [API reference](/legato/reference/api/).

A workflow can compact an agent with an `agent.compact` step, which waits for the agent's turn to end. See [Workflows](/legato/using/workflows/).

### Compacting agents automatically

Each tool compacts itself when its context window is nearly full. To make Legato compact agents earlier, set **Settings › Agents › Compaction › Compact an idle agent at % full** (`agents.compact.auto_percent`), for example to `60`. When an agent in Legato's panel is idle and its context is at least that full, Legato compacts it. If the compaction fails, or leaves the context over the threshold, Legato tries again only after the context has grown. The default is `0`, which turns it off.

## After a crash: interrupted agents

When the machine goes down, or tmux is killed, the agents' tmux sessions go with it. When Legato starts again, it keeps each agent that was running and whose session is gone as **Interrupted**, so you can bring it back. Stopping and starting Legato alone, as `legato restart` does, leaves agents running, so they are not marked.

Interrupted agents are listed in their own group: **Interrupted** at the top of the web UI's Agents list, and **INTERRUPTED** in the TUI's agents view. Legato resumes by itself only an agent that an open [workflow](/legato/using/workflows/) step waits on, or that a review loop waits on as its author; any other waits for you. The group has **Resume all**. Nothing is raised in Attention: an interrupted agent is work that stopped, and [Mission Control](/legato/using/mission-control/) says when it needs you.

- **Resume** starts the agent again as it was: the same tool, folder, resources, sandbox choice and [engram](/legato/agent-tools/engrams/). Its conversation resumes, and its first message tells it that it was interrupted, since its last step may not have finished. The web UI shows that message as one from Legato. In the TUI, select it and press `R`.
- **Resume on account…** resumes a Claude Code agent on another of your Claude accounts instead (web UI only). See [Moving a conversation to another account](/legato/agent-tools/claude-code/#moving-a-conversation-to-another-account).
- **Resume all** resumes every interrupted agent that can be resumed. In the TUI, press `A`.
- **Dismiss** marks it ended. Its conversation stays in the [session history](#session-history), where you can restore it later. In the TUI, press `X`.

Some agents cannot be resumed, and the list says why:

- An agent that never reported its conversation has nothing to resume. **Start new** (`R` in the TUI) starts a new agent on its task, set up as it was.
- When its folder, worktree or clone is gone, Legato does not start it.
- An agent that a swarm runs is only shown. The swarm hears that it died, as it does of any agent that ends. A reviewer is ended, and its review pass handles it.

An agent that a [workflow](/legato/using/workflows/#after-a-crash-suspended-steps) step was waiting on is resumed like any other, and the list names its step (**Workflow step build · Ship v1**; in the TUI, **· step build** after its title). Its step is **Suspended** meanwhile, not failed, and resuming the agent goes on with the step: its conversation, its folder or clone, and the same attempt, so the step completes as if nothing had stopped. Its first message says the step is still open. **Dismiss** fails the step. A workflow agent that cannot be resumed is not kept: its step fails saying why, and **Retry step** starts it again.

The Reeve's session resumes the same way, with a fresh snapshot of Legato. An interrupted agent on a task [handed off](/legato/using/handoff/) to a worker resumes there, unattended in its clone, and your main shows **Interrupted on worker** in the Away lane.

## Session history

Legato keeps every conversation its agents have had on this Legato in its **Session history**, with each time it ran. It keeps one after its agent is stopped or dismissed, after `/clear` starts another, and after its task is deleted. You can bring back any of them, not only an interrupted one. A dismissed agent stays in the history.

An entry keeps the conversation's first prompt and last message, so you can search for what an agent did. Legato keeps an entry for 180 days after it was last used; set [`agents.history.keep`](/legato/reference/configuration/#agents) to change that.

**Restore** starts the conversation again in its task, as it last ran: the same tool, folder, sandbox choice, [engram](/legato/agent-tools/engrams/) and resources (any removed since are left out). Its first message tells it that it was restored and that files, branches and other agents may have changed since. The web UI shows that message as one from Legato. Restoring the task's interrupted agent resumes it; restoring another conversation of that task dismisses the interrupted agent first. A Reeve conversation is resumed as the Reeve's.

**Restore on account…** restores a Claude Code conversation in its task on another of your Claude accounts. See [Moving a conversation to another account](/legato/agent-tools/claude-code/#moving-a-conversation-to-another-account).

**Restore into a new task** starts it in a new task instead: a card titled as the old one, in its workspace and the board's first column, or an agent with no task when the original had none. Use it when the task's own agent is busy, or when the task is deleted or archived. Its earlier runs stay listed with it.

When a conversation cannot be restored, because its folder or its transcript is gone, **Start fresh** starts a new conversation in its place, in a folder you pick (its old one when that is still there). The new agent's first message hands over what Legato knows of the old one: the task, folder, repository and branch, when it last ran and how it ended, its first prompt and its last message, and where its transcript is. Legato never makes a folder again or moves a transcript. For a Chimera conversation, **Start fresh** is offered beside **Restore**, because Legato cannot tell beforehand whether Chimera still has it.

Legato does not restore a conversation that is running, or one whose folder or tool is gone. It also does not restore into a task whose agent is running, or into a task that is deleted, archived or [away on a worker](/legato/using/handoff/): restore into a new task instead. In each case it says why.

In the web UI, open **Session history** at the foot of the agents list (on a phone, under the agent picker). Search by title, folder or what was said, and filter by tool, state or repository. Select a session to see its first prompt, its last message, the newest messages of its transcript and each time it ran, with **Restore** and **Forget**. Legato reads Claude Code's and Codex's transcripts where those tools keep them; when one is gone, the session cannot be restored. **Forget** removes a session from the history only: the tool's own transcript stays, and so does the task's **Resume**. A task's detail panel lists its **Earlier sessions**, each one a link into the history. A session marked "found by folder and time" is one Legato matched to an agent's run by its folder and when it started, because that agent never reported it. Legato looks for these when it starts and after each agent ends, among Claude Code's and Codex's transcripts, and only for runs Legato itself started: a conversation you started outside Legato is never listed. When two agents worked in one folder at once, each run lists both conversations it may have had.

In the TUI, press `H` in the agents view for the history: `/` searches, `enter` restores the selected conversation into its task and `n` into a new task; the selected one's first prompt and last message show under the list.

The Reeve can search the history and restore from it too. A restore or a Forget is a change, so the Reeve asks you first.

## Stopping an agent

Press `X` in the agents view, or choose **Kill agent** in the web UI's **More actions** menu. Stopping a swarm's conductor from the web UI cancels the whole swarm; see [Swarms](/legato/using/swarms/).

## Macros

A macro is a saved message for an agent, such as "run the tests and fix what fails". Run on a task, it starts the task's agent with the macro as its first message, or becomes the running agent's next message. An agent a macro starts resumes the task's saved conversation in its own folder when there is one. Otherwise it starts in the task's worktree, else in the task's job clone of the pull request's repository (the task's own repository for a task macro), else in the folder the task last worked in, and only with none of these in Legato's default folder.

Manage them on the **Macros** page of the web UI (in the side rail after **Workflows**; on a phone, under **More**). Use **New macro** in the page header to add one; an empty **Yours** section keeps the same action. Four are built in: **Plan** and **Implement** for a task, **Review** and **Address feedback** for a pull request. Edit one to make it yours, for example to point Review at your favourite review skill; **Reset** puts it back as shipped. A built-in can't be deleted or renamed. Your own macros can be renamed and deleted; a workflow that names a macro by its old name fails until you change it. Deleting a macro asks first and shows the workflow warning in full, including on a phone. A macro set in `config.yaml` is locked on the page.

### Favourites

Star the macros you use by hand: press the star before a macro's name on the Macros page, built-ins included. Every macro menu in the web UI is the same picker, so it lists your starred macros first and keeps the rest behind a **Show all (N more)** row at the bottom; choose it to see them all. Use this to keep macros that exist only for workflows or the Reeve out of the way. It covers the Agents page's **Macros** menu and `M` (the numbers `1` to `9` go to the starred macros), a card's menu and each of its pull requests, **Resume agent…** on a pull request waiting to merge, and the TUI's `m` picker and `c` › **Macros ›**. The spawn dialog's **Start with macro** lists the starred macros in one group and the rest in another. Until you star a macro, every menu lists every macro, as before. A star never stops a macro working: `legato macro run` and workflows still run any macro by name. In `config.yaml`, set `favorite: true` on a macro; to star a built-in without changing its text, give just its name and `favorite: true`. A macro starred or unstarred in `config.yaml` can't be changed on the page.

Each macro has:

| Field | Required | What it does | Default |
| --- | --- | --- | --- |
| **Name** | Required | What menus, `legato macro run` and a workflow's `with.macro` call it. | none |
| **Message** | Required | The text the agent gets, as written. Run on a task or a pull request, it comes below the task's key and title (and the pull request's link). | none |
| **Offer it on** | Optional | Which menus list it. Tasks: a card's menu and the spawn dialog. Pull requests: a card's menu, under each pull request. **Resume agent…** on a pull request waiting to merge lists both. The Agents page and the TUI picker list every macro. | Tasks and pull requests |
| **Agent to start** | Optional | The agent (Claude Code, Codex or Chimera) started when the task has no agent running. Ignored when one is running. | Your default agent |
| **Model tier** | Optional | One of that agent's [tiers](/legato/reference/configuration/#adapters), usually choosing its model. Used only when the macro starts the agent. Offered only for an agent that has tiers. | None |

Set `account` on a macro in `config.yaml` to choose a local Claude account for fresh starts. Without `agent`, this selects Claude Code. A resumed conversation keeps its original account, even if you change the macro. A macro sent to an agent already running does not change its account.

In `config.yaml`, the same fields are `name`, `message` (or `keys`, its older name), `applies_to` (`task` or `pr`), `agent` and `tier`, plus `favorite` for the star:

```yaml
macros:
  - name: run tests
    message: Run the tests and fix what fails.
  - name: Deep review
    message: Review this pull request in depth.
    applies_to: pr
    agent: claude-code
    tier: large
```

Legato sends the message exactly as written: it does not expand environment variables. A macro is sent as a message, as if you typed it, so it needs no final new line. A change applies the next time you use the macro, with no restart. Legato never adds its own tag to a macro: it reaches the agent as your words.

Where to run one:

- On the board: a card's menu (the task's macros, then each open pull request's). See [Board](/legato/using/board/).
- In the spawn dialog, under **Start with macro**: it fills the first message, and the agent and model tier when the macro sets them.
- On the Agents page, press `M`, then `1` to `9` for the first nine macros listed (your favourites first). Click a later macro, or **Show all**, to reach the rest. The keys do nothing while you type in a field.
- In the TUI, press `m` in the agents view, or `c` on a card and choose **Macros ›**.
- From a script: `legato macro run Plan <task-id>`.
- In a workflow step, with `with.macro`. See [Workflows](/legato/using/workflows/).

## Guidance for a repository

To have agents open a repository's pull requests as drafts or ready for review, use a [`pull_requests` rule](/legato/reference/configuration/#pull-requests) (Settings › Repositories › Pull requests) rather than guidance: the agent is told in its launch prompt, and with **As drafts** Legato also refuses any pull request that is not a draft.

You can give every agent that works in a repository the same instructions, such as "run the prove-it skill when the work is done". Legato adds them to the agent's launch prompt. It finds the repository from the origin remote of the folder the agent starts in, so the guidance applies in every checkout and worktree of that repository, wherever it is on disk.

Add guidance in the web UI under **Settings › Repositories › Repository guidance**, or in `config.yaml`:

```yaml
agents:
  guidance:
    - repo: acme/web-app
      text: |
        When a piece of work is done, run the prove-it skill
        and show its result before you say the work is finished.
```

`repo` takes `owner/name` (a GitHub repository), `host/owner/name` for another host, or a Git remote address. Guidance from `config.yaml` is shown in Settings but can only be changed in the file. Agents started after you save guidance get it. An agent that is already running does not, and neither does a conversation that is resumed.

## Agents that work together

Agents started anywhere in the same Git worktree are peers. A peer can list the others and message them, so two agents can agree who edits which file. Separate worktrees stay apart.

When an agent starts, Legato tells it about its peers, and tells the peers it joined. To turn these notices off:

```yaml
agents:
  peer_awareness: false
```

Agents always have the tools to talk to peers: `list_peers`, `message_peer` and `broadcast_peers` among Legato's [MCP tools](/legato/agent-tools/mcp-tools/), and the same as commands:

```bash
legato agent peers
legato agent message <task-id> "Done with the parser; you can edit it now."
legato agent broadcast "Working on internal/service/agent.go."
```

Legato keeps who messaged whom and when (never what was said) for a day, so the web ensemble's [graph](#the-graph) can link two agents that talk. You can run `legato agent message` yourself to message any running agent. Peer messages are hints, not locks: nothing stops an agent from editing a file another one works on. A [swarm](/legato/using/swarms/) is the way to split work with owned files.

## Your own shell beside an agent

To look at or change what an agent is working on yourself (open Neovim on a file, run a test, read the git log), open your own shell in its folder: **Shell** in the agent's header in the web UI, or `$` in the TUI's agents view, which attaches you to it as `enter` does. The shell opens in the folder the agent works in, a job clone included. When Legato has no folder recorded for the agent, the button is disabled and says why.

It is your shell, not an agent's:

- It runs as you, outside the sandbox, as a login shell (`$SHELL -l`), so your profile, `PATH`, `$HOME` and editor configuration are those of your own terminal. Legato's own settings for agents (its prompt, tools, hooks and credentials) are not given to it.
- It sits in the card's `shell` slot, listed as "Task title · shell" with a terminal icon. A card has one: opening it again from any of the card's agents goes to the open one. You cannot start an agent in that slot.
- It is never working, waiting or stalled, never in Attention, and does not hold up a workflow step or a review loop. The Reeve and agents cannot start it or type into it.
- Stopping the card's agent leaves it open. Type `exit`, or press **Close shell**, to end it; the card's agents keep running. Its tmux session is `legato-<task>_shell`.

For a task handed off to a worker, open it from the worker's agent in the web UI: the shell starts on the worker, where the agent's folder is.

In the web UI the shell is a terminal like any other, so Vim's keys (`Esc`, `Ctrl-w`, `Ctrl-o`, `:wq`) reach it. A browser tab keeps a few keys for itself and never passes them to a page: `Ctrl-w`, `Ctrl-t` and `Ctrl-n` close the tab or open a new one. Installed as an app (the PWA or the desktop app), Legato receives them. Where the browser takes a key you need, attach from a terminal instead: `tmux attach -t legato-<task>_shell`.

## Other keys in the agents view

| Key | Action |
| --- | --- |
| `$` | Open your own shell in the agent's folder and attach to it; see [Your own shell beside an agent](#your-own-shell-beside-an-agent) |
| `g` | Put the agent's task in a group. The web UI lists agents by these groups; see [Groups](/legato/using/web-ui/#groups) |
| `n` | Turn notifications for the agent on or off, with [notifications](/legato/integrations/notifications/) set up |
| `v` | Dictate a message, with voice input on |
| `o` | Open the cards and artifacts the agent showed in the web UI |
| `M` | Swarm actions: message a worker, close it, or finish the swarm |

See [Keyboard shortcuts](/legato/reference/keyboard/) for the rest.

## Subscription usage

The head of the agents list shows, in one line, the subscription closest to its usage limit; click it for every subscription and when each resets. In the TUI it is at the foot of the agent list. See [Subscription usage](/legato/using/usage/).

## Token usage

With [Manticore](/legato/integrations/manticore/) set up, the agents view shows how many tokens were used today, with what went in and what came out. The ensemble draws the tokens of each of the last 24 hours. The numbers cover everything your Manticore instance records, not only this Legato.
