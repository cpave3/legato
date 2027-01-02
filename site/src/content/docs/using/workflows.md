---
title: Workflows
description: Reusable recipes of Legato steps and agent assignments, with typed inputs, outputs and artifacts.
sidebar:
  order: 70
---

A workflow is a recipe you write once in YAML and run many times: a list of steps that Legato carries out in order. Some steps are fixed operations, such as checking out a pull request, moving a task or adding a note to it. Others hand an assignment to an agent and wait for it to report its results. Use a workflow for work you repeat, such as reviewing a pull request or triaging a new task, so that every run is done the same way and leaves a record.

Each run keeps its inputs, the progress of every step, each attempt, the outputs and files the steps produced, and the agents that worked on it. You start a run from the command line, the web UI or a board card, or let Legato start it when a task enters a column.

For the connected path from a ticket to reviewed pull requests and a merge, start with [Deliver work through review](/legato/using/delivery/). This page is the workflow authoring and operations reference.

## Definition locations

Legato discovers YAML definitions from:

1. `$XDG_CONFIG_HOME/legato/workflows` (normally `~/.config/legato/workflows`)
2. `.legato/workflows` in the checkout of each [repository preset](#repository-presets) that has a `primary_dir`
3. `.legato/workflows` in the current project

Legato ships example workflows; `legato workflow add` lists them, and `legato workflow add <name>` writes one to your global folder (or `.legato/workflows` with `--project`), keeping a file of that name unless you add `--force`:

```bash
legato workflow add review-pr
legato workflow run review-pr --input repo=acme/widget --input pr_number=12
```

A run started from a shell can end before the agent it started is ready for its prompt. While Legato runs (`legato serve` or the TUI), it delivers that prompt itself, within about 20 seconds; with no Legato running, the prompt goes out when Legato next starts.

The templates Legato ships use your default agent tool and your [macros](/legato/using/agents/#macros), need no extra tools, and arrive with any triggers paused (`enabled: false`). Templates without triggers run only by hand; automatic starts need you to enable a trigger:

| Template | What it does |
| --- | --- |
| `triage` | When a card enters **Triage**, an agent triages it in the repository's checkout; the triage becomes a note, the task is marked triaged and moves to **Ready**. Skips a task already triaged. Needs a repository preset with a `primary_dir`. |
| `review-pr` | Reviews a pull request (`repo`, `pr_number`) in a fresh clone with your **Review** macro, then stays open for your questions. The run ends when the agent does. |
| `discuss-pr` | An agent in a fresh clone gets across a pull request's change set and answers your questions about it. |
| `address-feedback` | When someone requests changes on a pull request one of your tasks owns, gives the task's agent your **Address feedback** macro, starting it if none is running. |
| `learn` | When a card enters **Review**, asks the card's running agent what it learned; a curator and a critic agent turn that into candidate learnings on the **Learning** page. See [Legato Learn](/legato/using/learn/#setting-it-up). |
| `handoff` | On a worker: the process a task a main [hands off](/legato/using/handoff/) goes through, as the built-in one does it: the handoff's agent works on its brief, then the card moves to **Done**. It runs only when a main names it, until you add `default: true`; then edit it to change what this worker does with handed-off work. See [When this worker accepts a handoff](#when-this-worker-accepts-a-handoff). |
| `ticket-to-merged-pr` | Takes a card (`task`) from its ticket to a merged pull request: the card's own agent works in a fresh clone of `repo` on your `macro` (**Implement** unless you give another; it must open a pull request) and stays. Then it runs `review-loop` on that pull request and its whole stack: reviewed in passes while the agent fixes the findings, its drafts marked ready once approved, and looked after until they merge. When they merge, it closes the card's Burnlite ticket (a card not from Burnlite is skipped) and stops the agent. Otherwise it notes the card and leaves the ticket open: a closed pull request, or seven idle days, also stops the agent; a stuck review, or one you end, leaves the agent running for you to take over. If the review loop cannot start or fails, the run pauses for you: **Retry**, **Skip** or **Stop**. Its column trigger starts paused; once enabled, it asks for confirmation when a card enters **Doing**. Needs review passes, GitHub access, and Burnlite connected with write access for the close. |

To review pull requests in passes posted to GitHub, run the built-in `review-loop`, which every Legato has with nothing to add (see [Reviewing pull requests: review-loop](#reviewing-pull-requests-review-loop)). It replaces the `review-pr-passes` template, which `legato workflow add` no longer offers. A `review-pr-passes` copy you added earlier still runs unchanged, but its review step is deprecated: the **Workflows** tab says so and links to each workflow that uses it, and [Moving off the inline review step](#moving-off-the-inline-review-step) shows the one-command change.

In the web UI, **New workflow** on the **Workflows** tab (and the tab itself when you have no workflows) shows the templates: each says what starts it, what it asks for and what it does. Choose one to see its outline, then **Use this template** to open it in the editor. Nothing is written until you press **Create**, in the folder you pick (yours, the project's, or a repository's checkout). If a workflow already has the template's name, the new one gets another.

The browser extension starts `review-pr` and `discuss-pr` with the repository and number only; a workflow of yours of the same name that declares a `primary_dir` input still gets the matching repository preset's folder.

Legato also reads `~/.legato/workflows` for compatibility. Precedence is legacy global, XDG global, each repository's folder in the order the presets are listed, then project-local. A folder that is more than one of these is read once, at its highest precedence. A later definition overrides an earlier definition with the same `name`. The Workflows tab shows only the one that wins, with a note that it replaces the others. The selected source path is stored on every run.

An `evals` folder beside each workflows folder holds the [evals](/legato/using/evals/) that measure your workflows; the **Evals** tab lists them, each opening [its page](/legato/using/evals/#the-evals-page) with its scorecard. A workflow's page has a folded **Evals** card with the evals that measure it.

## Describing a workflow

A workflow's `description` is how people and agents choose it, as a skill's description is: the [Reeve](/legato/using/reeve/) and other agents search the workflows by what they are for, and read the description to decide whether one fits. Write it as the answer to "when should I run this?":

- **what it does**, in a sentence, naming the agents and the outcome
- **when to pick it**: the situation or trigger it is for
- **what it needs**: its key inputs, and anything that must be set up first

```yaml
name: review-pr
title: Review pull request
description: >-
  Review a pull request in a fresh clone with your Review macro, then keep
  the agent open for your questions. Use it for a one-off review you want to
  talk through; for reviews posted to GitHub in passes, run review-loop.
  Needs repo and pr_number.
```

Descriptions that help nobody choose:

| Description | What is wrong |
| --- | --- |
| `Review pull request` | It repeats the title. |
| `Built-in review workflow.` | It says what it is, not when to use it. |
| `Runs agent.run then task.note.` | It lists the steps, which the workflow's page already shows. |
| (none) | Nothing to search or read. |

A workflow with no description, or one that only repeats its title or name, still loads and runs. `legato workflow validate`, the editor and the **Workflows** tab warn of it. The built-in workflows and the templates Legato ships all have one.

## Repository presets

Repositories you use often can be configured once, and then chosen in the web UI's workflow and agent forms:

```yaml
repositories:
  - name: Legato
    repo: cpave3/legato
    primary_dir: /home/cameron/Projects/legato
    base_branch: main
```

You can also add repositories in the web UI, under Settings › Repositories. An older configuration may list them under `workflows.repositories`; Legato reads that list only when the top-level `repositories` list is absent. See the [configuration reference](/legato/reference/configuration/).

For older workflows, the preset control appears when a definition declares at least one of `repo`, `primary_dir`, or `base_branch`, and fills in only those fields. New workflows can declare one typed `repository` input instead. It accepts an existing preset name or Custom values (`repo`, `primary_dir`, and optional `base_branch`) and exposes the resolved snapshot as `${{ workflow.inputs.repository.* }}`.

The web dialogs for spawning an agent, or opening an agent for an existing task, offer each preset that has a `primary_dir` as a tile beside the directories you saved. Picking one puts its folder in the path field, which you can still edit.

## Schema version 1

Version 1 executes steps in declaration order and supports these executors. Legato writes version 2 now, and still reads version 1 files; [Schema version 2](#schema-version-2) says what changes and how to upgrade a file. The executors are the same in both:

- `github.pr.prepare`: deterministically fetch an exact GitHub PR head, create a Yggdrasil worktree, and link the workflow task to the PR.
- `agent.run`: launch a workflow-owned Legato agent with an explicit assignment and completion contract. Set `with.name` to name the agent in lists of agents (workflow input references are supported). It names that agent only: the run and its task keep the run's title. The agent is removed after completing its step, unless `with.keep_agent: true`: then its outputs are collected and the run moves on as usual, but the agent keeps running on the workflow task, for you to go on talking to. Follow it with a step with `trigger: agent_ended` to end the run (and remove a worktree) when that agent ends. Set `with.engram` to start the agent as one of your [engrams](/legato/agent-tools/engrams/), such as `engram: mneme` or `engram: ${{ workflow.inputs.engram }}`; without it the agent has none. A step that names an engram the engram tool does not know fails before the agent starts. Workflows do not use or change the engrams bound to a repository.
- `agent.run` accepts `with.account` to select a configured Claude account, such as `account: work` or `account: ${{ workflow.inputs.account }}`. Use `default` for the implicit account. Without an account (an empty one, as an optional input gives, counts as none), the step uses its macro's account, else the usage profile's when the step's tool is the profile's tool; selecting a different agent tool clears that inherited account. An explicit account overrides the macro's tool and tier defaults. The account must exist on the instance that runs the workflow and requires Claude Code. With `on:` a task and `reuse: true`, an existing agent keeps its account.
- `agent.run` works in `with.working_dir`, in a fresh clone of `with.repo`, or in a scratch folder. A folder is for persistent work: a repository or project the agent changes, which outlives the run. Work that is about no folder, such as a daily digest, a summary or a check of a dashboard, sets `with.scratch: true` instead. Each attempt then works in a new, empty folder of its own (`<data_dir>/workflow-scratch/<attempt>`), which the sandbox shows the agent, as it shows a job clone. Legato removes the folder when the step completes. A step that fails, or keeps its agent, keeps its folder for a look, and Legato removes it a week later once nothing works in it. A retry gets a new folder. Nothing left in the folder is kept, so the step's result goes in its declared outputs: an artifact output copies a file out before the folder goes, and the agent's brief says so. `scratch` cannot be given with `working_dir` or `repo`.

  ```yaml
  - id: check-news
    title: Write the AI news digest
    type: agent.run
    with:
      prompt: Write a short digest of today's AI news.
      scratch: true
    outputs:
      digest: {type: string}
  ```
- `agent.run` with `with.task` (a task input or a task ID) runs the agent as that task's own agent instead of the workflow's: it shows on the task's card, reads that task's context, keeps its stage on the card, and its conversation can be resumed like any agent on the card. With `with.repo` it works in a fresh clone on the task's branch (`legato/<task>`), as an agent started on the card would; a live clone of the task is used again. A macro is sent as one started on the card is: the task's key and title, then the macro's text. The step still waits for the agent to complete it with its outputs, and removes the agent then unless `keep_agent` is set. A step whose task already has an agent running fails without touching it: stop that agent first, or use `on:` with `reuse: true` (below). `task` cannot be given with `working_dir`, `scratch` or `name`.
- `agent.run` with `with.task` and `with.slot` runs the agent in a named slot of that task's card, such as `triage`, `plan` or `review`, beside the card's own agent instead of in its place. It shows on the card and in the agents list and graph as "<card> · triage", keeps its stage there, and is removed after its step like any other, unless `keep_agent` is set. With `with.repo` it gets a fresh clone of its own on the branch `legato/<task>-<slot>`, so it never works in the card's agent's clone or pushes the card's branch, and the card's next agent never works in its clone. It leaves the card's repository and branch as they were. A step whose slot already has an agent running fails without touching it. A slot is named with lowercase letters, digits and dashes, starts with a letter, and is at most 32 characters long. It is written as it is, with no `${{ }}`, and is checked when the file loads. `main`, the default, is the card's own agent, and `reviewer` and every slot that starts `reviewer-` or `review-shadow-` are kept for review passes. `slot` needs `task`. For example:

  ```yaml
  - id: triage
    title: Triage
    type: agent.run
    with:
      task: ${{ workflow.inputs.task }}
      slot: triage
      repo: ${{ workflow.inputs.repo }}
      prompt: Triage this task and write what you find in a note.
  ```

  ```yaml
  - id: implement
    title: Implement the ticket
    type: agent.run
    with:
      task: ${{ workflow.inputs.task }}
      macro: Implement
      repo: acme/widget
      keep_agent: true
    outputs:
      pr_number: {type: integer}
  ```
- `agent.run` with `with.on` says where its agent lives. `on: run`, the default, is an agent of the workflow, as above; `keep: true` (the same as `keep_agent: true`) leaves it running once its outputs are in. `on:` with a task, or a task ID, is that task's own agent, in its main slot: an ordinary agent on its card, started as you would start it, which keeps running after its step completes, for you or a later step to go on with. `stop: true` stops it once its outputs are in instead. The step still waits for the agent to complete it with the outputs it declares. A task whose agent is running already fails the step, unless `reuse: true`, which sends that agent the step's work instead: a prompt, or a macro as one started on the card is, and the completion contract. Cancelling the run never stops a task's own agent. `on:` with a task takes no `task`, `slot`, `working_dir`, `scratch`, `name` or `keep`; `reuse` and `stop` need it. A workflow that takes a ticket to a pull request can run the card's own agent and stop it at the end:

  ```yaml
  - id: implement
    title: Implement the ticket
    type: agent.run
    with:
      on: ${{ workflow.inputs.task }}
      macro: Implement
      repo: acme/widget
    outputs:
      pr_number: {type: integer}
  # … review and wait for the merge …
  - id: stop
    title: Stop the agent
    type: agent.stop
    with:
      agent: {from: implement}
  ```
- `agent.message`: send a prompt, a macro or a skill to a running agent: the one an earlier step used, `agent: {from: <step>}`, or a task's own agent, `task: …`. A prompt reaches the agent opening with `[legato workflow]`, so it reads as Legato's; a macro is sent as your own words, as when you send it yourself, and so is a skill's command (see [Running a skill on an agent](#running-a-skill-on-an-agent)). The step does not wait for the agent unless it says `wait_for`, declares outputs or runs a skill (see [What ends an agent step](#what-ends-an-agent-step)), and fails when the agent is not running. Its outputs are those Legato fills on every agent step, `task` and `session_id` among them.

  ```yaml
  - id: push
    title: Push the stack
    type: agent.message
    with:
      agent: {from: implement}
      prompt: Push every branch of the stack and open its pull requests.
  ```
- `agent: {from: <step>}` names the agent an earlier `agent.run`, `agent.message` or `agent.dispatch` step used: for an `agent.run` step the agent it started or reused, for the others the agent they reached. It is checked when the file loads: the step must come before, and run an agent.
- `agent.dispatch`: send a prompt to the selected task's ordinary durable agent, or spawn that task-linked agent in `with.working_dir` (where agents start by default when empty) when none is active. It is read as `agent.run` with `on:` the task and `reuse: true` that does not wait, so workflows that use it run as before; a prompt to a running agent now opens with `[legato workflow]`. New workflows use `agent.run` with `on:` or `agent.message`. With a macro, `with.repo` and `with.pr_number` name the pull request in the message. The workflow does not own or tear down this session. Outputs include `agent_session_id`, `created`, and `working_dir`.
- `agent.run`, `agent.message` and `agent.dispatch` take what to ask either as `with.prompt` or as `with.macro`, the name of one of your [macros](/legato/using/agents/#macros), not both. A macro is read when the step runs, so an edit applies to the next step that reads it, even in an existing run. A step that names no `agent` or `tier` uses the macro's. A step that reaches a task's own agent sends it as a macro started on the task would be: the task's key and title, then the macro's text.

  ```yaml
  - id: review
    title: Review
    type: agent.dispatch
    with:
      task: ${{ workflow.inputs.task }}
      macro: Review
      working_dir: ${{ steps.clone.outputs.working_dir }}
  ```
- `agent.stop`: idempotently stop the active agent of `with.task` (the task's own agent, in its main slot), or the agent an earlier step used, `with.agent: {from: <step>}`. In a version 2 file, `wait_for: [ended]` waits for the agent to end instead of stopping it, for a step that leaves the agent with you. The `learn` template does not use it, because its interview borrows the card's own agent; its curator and critic run under the run's own task.
- `agent.compact`: compact the running agent of `with.task` with its tool's own compaction, as `/compact` in its panel does (see [Compacting an agent](/legato/using/agents/#compacting-an-agent)). `${{ workflow.task }}` is the agent an `agent.run` step with `keep_agent: true` left running. `with.instructions` says what the summary must keep; only Claude Code takes them. An agent still in its turn is compacted when the turn ends, which is the usual case right after an `agent.run` step, since the agent completes that step from inside its turn. The step then waits for the compaction to finish. Outputs: `tokens_before` and `tokens_after`, when the tool reports them. The step fails at once when the task has no agent running, when Legato cannot compact the agent's tool or shows the agent only in its terminal, or when a Codex or Chimera agent is given instructions. It fails when the compaction fails, and when 15 minutes after the step started the agent is still working or Legato has seen no end to the compaction (for example because Legato restarted meanwhile); **Retry step** compacts again.

  ```yaml
  - id: compact
    title: Compact before the review
    type: agent.compact
    with:
      task: ${{ workflow.task }}
      instructions: Keep the plan, the decisions and the failing tests
  ```
- `worktree.remove`: validate and remove the shared task's worktree through Yggdrasil, then clear task metadata.
- `file.remove`: idempotently remove one regular file beneath an explicit working directory. Absolute paths, traversal, symlink escapes, and directories are rejected.
- `chimera.session.remove`: remove the exact Chimera session retained by the selected task, then clear its resume and native binding data. The action is idempotent when no session exists, refuses a running agent or a parent session with children, and returns `removed` and `metadata_cleared` booleans. Use an explicit `agent.stop` step first when the workflow should stop an active agent.
- `task.context`: render the selected task's full Markdown context, including structured fields, effective provider/local description, and task notes, as the `content` output. `task` may also be a task ID as text, such as another step's output (`${{ steps.card.outputs.task }}` after a `ticket.import` step `card`).
- `task.working_dir.resolve`: choose a selected task's linked worktree when present, otherwise use the required `with.fallback` repository path. Outputs are `path` and `source` (`worktree` or `repository`). `task` may also be a task ID as text, such as another step's output (`${{ steps.card.outputs.task }}` after a `ticket.import` step `card`).
- `task.note`: add Markdown to a selected task. Pass a resolved `task` input plus either inline `body` or a managed/file `body_path`. Notes are stored locally in Legato and shown in task detail, including for provider-backed tasks; they are not published to Jira. On a task that is away on a worker, the note is kept here and the step still succeeds, but its outputs say so (`away_on`, `warning`): the worker's agent will not see it. `task` may also be a task ID as text, such as another step's output. With `optional: true`, a step whose task is empty adds no note and succeeds, with `skipped: true` in its outputs; without it, an empty task fails the step.
- `plan.publish`: publish a Markdown file as the next revision of a named plan on a task, which its **Plans** tab shows with a diff between revisions. See [Publishing a plan](#publishing-a-plan-planpublish).
- `plan.read`: read a revision of a named plan on a task, by default its latest, into the run: its Markdown as text and as a file, for a later step such as `agent.run`. See [Reading a plan](#reading-a-plan-planread).
- `knowledge.read` and `knowledge.search`: read a page of the [knowledge base](/legato/using/knowledge/) into the run, or find pages, for a later step such as `agent.run`. See [Reading the knowledge base](#reading-the-knowledge-base).
- `knowledge.write`: create a page of the knowledge base, add a section to one, or replace one's text, without an agent. See [Writing to the knowledge base](#writing-to-the-knowledge-base).
- `task.metadata.set`: atomically set one or more dotted local metadata paths on a task. Provider sync preserves this metadata. A task that is away on a worker is read-only, so the step fails with "away on <worker>". `task` may also be a task ID as text, such as another step's output (`${{ steps.card.outputs.task }}` after a `ticket.import` step `card`).
- `task.move`: move the required `with.task` (a task, or a task ID as text, such as another step's output) to the required non-empty, exact case-sensitive configured column named by `with.column`. A real move appends the task to the end of that column and uses normal transitions, events, and column-entry triggers; use trigger conditions to avoid authoring loops. Moving to the current column is an idempotent local no-op with no new transition or event. With a ticket provider such as Jira configured, Legato may still queue the mapped Jira transition, so a remote push that failed earlier can recover. A successful step means the move is saved locally and queued, not that Jira has accepted it.
- `github.pr.review_passes` (**deprecated**: call `review-loop` with `workflow.run` instead; see [Moving off the inline review step](#moving-off-the-inline-review-step)): run a [review loop](/legato/using/review-passes/#review-any-pull-request) on an open pull request (`with.repo`, `with.pr_number`): passes posted as GitHub reviews from the reviewer App until a clean one approves it. The step waits on the loop rather than on an agent, and outputs `outcome`, `passes`, `findings`, `reviews`, `approval_withheld` (true when the loop is approved but a pull request whose author is outside the repository got a comment instead of an approval), `summary_path` and `linked_task`. It publishes GitHub reviews; other steps can also write to external services, such as ticket and chat steps. The old `review-pr` example used it. `with.max_passes` and `with.reviewer` (`tool` or `tool:tier`) override this Legato's review-pass settings for the loop; empty, the setting holds. `with.scope` is `stack` (the default: every open pull request of the stack the named one is in, in one loop) or `pr` (that pull request alone).
- `github.pr.wait`: wait until a pull request (`with.repo`, `with.pr_number`) merges. Legato reads the pull request from GitHub when the step starts, so one that merged already goes straight on, then after each refresh of a card's pull requests and every 2 minutes while the board or `legato serve` runs. With `until: merged` (the default), a pull request closed without merging fails the step. With `until: closed`, a merge or a close completes it. Outputs: `state` (`merged` or `closed`), `merged`, `merged_at` and `url`. The step needs Legato's GitHub access (see [GitHub](/legato/integrations/github/)). A pull request that Legato cannot read when the step starts fails the step, and **Retry step** reads it again. A read that fails later, while the step waits, is tried again at the next check.

  While it waits, the step asks you to merge. Once only you can move the pull request on, it is a decision of the card: **Merge #n** or **Review #n** on [Mission Control](/legato/using/mission-control/) and in [Attention](/legato/using/attention/). The run's page has **Open PR** and **Resume agent…** throughout, and says where the pull request stands. It goes away when the pull request merges or closes. `with.task` names the card (a task input, or a task ID); without it, the card is the run's task input. `with.notify: false` has the run's page not ask; the card's decision is the pull request's, so it stays.

  **Resume agent…** picks a macro from those for tasks and for pull requests, your favourites first and the rest behind **Show all**, and starts the card's own agent with it, such as **Rebase and repush** when the pull request conflicts. The agent resumes its conversation in its clone. If that clone is gone, the agent starts a new conversation in a fresh clone of the pull request's branch, and a note on the task says so. While the card's agent runs, the action is **Send a macro…**: the macro becomes the agent's next message. While the agent waits for you (a permission prompt or a question), the item offers only **Open agent**. The run goes on waiting for the merge. An agent that **Resume agent…** started is stopped when the pull request merges or closes; one that you started yourself is left running. The card stays in its column and its ticket is not changed.

  ```yaml
  - id: merged
    title: Wait for the merge
    type: github.pr.wait
    with:
      repo: acme/widget
      pr_number: ${{ steps.implement.outputs.pr_number }}
      task: ${{ workflow.inputs.task }}
  ```
- `chat.message.send`: post a message as a chat bot. `with.bot` is `slack` or `discord`; `with.channel` is a channel ID (empty: the bot's default channel); `with.text` is the message; `with.thread_id` replies to a message: a chat trigger's `${{ event.thread_id }}` or `${{ event.message_id }}`, an earlier step's `message_id` or `thread_id` output, or any message's ID in the channel. On Slack the reply goes into that message's thread (give a thread's parent, which `event.thread_id` is); on Discord it is a reply to that message. The text can carry emoji: Slack shows `:eyes:` names itself, and on Discord Legato turns the common names (`:eyes:`, `:white_check_mark:`, `:tada:` and so on) into the emoji, outside code; an emoji written as itself works on both. `with.buttons` puts up to five buttons under the message, each a `label`, a `value`, an optional `style` (`primary` or `danger`) and an optional `if:` that leaves it out; a click starts the workflows whose [`chat.button`](#chat-buttons) trigger matches it. Outputs: `message_id`, `channel` and `thread_id` (what replies in the same thread). The step fails at once when the bot is not set up, is switched off, or its platform refused it. See [Slack](/legato/integrations/slack/) and [Discord](/legato/integrations/discord/).
- `chat.reaction.add` and `chat.reaction.remove`: add the bot's emoji reaction to a message, or remove it. `with.bot` and `with.channel` are as in `chat.message.send`; `with.message_id` is the message: a chat trigger's `${{ event.message_id }}` (with its `${{ event.channel }}`), an earlier `chat.message.send`'s `message_id` output, or any message's ID in the channel; `with.emoji` is an emoji's name without colons, such as `eyes` or `white_check_mark`, or the emoji itself (`👀`), and on Discord also a custom emoji as `name:id`. Slack takes any name it knows, its custom emoji too; Discord takes any emoji written as itself, and the common names. A reaction that is already there, or already gone, is not an error. Output: `ok`. A missing Slack scope (`reactions:write`) or Discord permission (**Add Reactions**, **Read Message History**) fails the step, naming it. See [React to a message](#react-to-the-message-that-started-a-run).
- `chat.thread.read`: read the thread a chat message is in, as a chat bot, for a later step. `with.bot` and `with.channel` are as for `chat.message.send`; `with.thread_id` is the thread, such as `${{ event.thread_id }}` from a chat trigger. `with.limit` (1 to 200, default 50) is how many messages to keep, the parent included; `with.include_bots: true` also keeps other bots' messages. Outputs: `transcript`, `messages` and `count`. See [Reading the thread](#reading-the-thread).
- `burnlite.task.close`: close the Burnlite ticket a task was imported from (`with.task`), as `completed` (the default) or `not_planned` (`with.reason`), with a one-line `with.summary`. With `optional: true`, a task that is not a Burnlite ticket is skipped (`skipped: true`) instead of failing the step. Outputs: `key`, `closed` and `skipped`. Legato must be connected to Burnlite with write access; see [Burnlite](/legato/integrations/burnlite/#close-a-ticket-from-a-workflow).
- `ticket.create`: create a Jira issue or a Burnlite task with `with.project` (a Jira project key such as `AG`, or a Burnlite project such as `LEG`), `with.summary` (one line, at most 255 characters), and optionally `with.description` (Markdown) and `with.labels` (a list). `with.provider` is `jira` or `burnlite`; left empty, it is the only one set up, and the step fails when both or neither are. For Jira, `with.type` is the issue type (`Bug` when empty), `with.priority` a priority's name, and `with.fields` more fields as Jira names them. For Burnlite, `with.size` and `with.uncertainty` are required for a Work task, `with.kind` is `work` (the default) or `meta`, and `with.milestone` is a Milestone's key. A field meant for the other provider fails the step. `with.assignee` assigns the new ticket, with the values `ticket.update` takes (not `none`): a Jira issue is assigned as it is made, and an assignee no one matches fails the step before anything is made. A Burnlite task is claimed as `legato` after it is made, and a claim that fails is a warning, not a failure. Outputs: `key`, `url`, `id`, `provider`, `created` and `warnings`. The step uses Legato's own Jira settings or Burnlite connection, so no agent sees the token. A retry of the step returns the ticket it already created (`created: false`). If an attempt failed before it learned whether the ticket was made, the retry looks for the ticket first. See [Jira](/legato/integrations/jira/#create-a-ticket-from-a-workflow) and [Burnlite](/legato/integrations/burnlite/#create-a-ticket-or-add-a-note-from-a-workflow).
- `ticket.comment`: add a Markdown comment (`with.body`) to a Jira issue, or a Note to a Burnlite task, by its key (`with.key`). `with.provider` works as it does for `ticket.create`. Outputs: `url`, `id` and `key`. A retry does not comment twice. If an attempt failed before it learned whether the comment was added, the step asks you to check the ticket, and the retry after that adds it.
- `ticket.update`: assign a Jira issue or a Burnlite task, move it to a status by name, or both, by its key (`with.key`). `with.provider` works as it does for `ticket.create`. Give `with.assignee`, `with.status` or both; an empty one is left as it is.
  - `with.assignee` is `me` (Legato's own Jira user, the one of `jira.email`), an email, a Jira account ID, or `none` to unassign. An email must match exactly one Jira user. Jira hides the email of a user who keeps it private: give that user's account ID instead. For Burnlite, `me` claims the task as `legato`, and `none` releases whoever holds the claim. Other Burnlite values fail the step.
  - `with.status` is the status's name, such as `In Progress`, in any case. For Jira, the step runs the transition that leads to that status. When no transition does, the step fails and lists the statuses the issue can move to. For Burnlite, it is a stage: `idea`, `exploring`, `ready`, `building`, `done` (or `closed`) or `dropped`. `done` and `dropped` close the task, which releases its claim. The step never reopens or claims a closed task.
  - A ticket already assigned that way, or already in that status, is left alone. So a retry changes nothing twice.
  - With `optional: true`, the step carries on past a missing ticket, a status it cannot reach, an assignee no one matches, or a change Jira or Burnlite refuses. It succeeds and puts each problem in `warnings`. An outage, a timeout or a refused token still fails the step.
  - Outputs: `key`, `url`, `status` (after the step), `assignee` (the display name after the step; empty when unassigned), `changed` and `warnings`.
  - See [Jira](/legato/integrations/jira/#assign-a-ticket-and-move-it) and [Burnlite](/legato/integrations/burnlite/#claim-a-task-or-change-its-stage-from-a-workflow).
- `command.run`: run a command with no agent, in a fresh clone or a folder, inside Legato's sandbox; only in a workflow in your own workflows folder. See [Running a command: command.run](#running-a-command-commandrun).
- `repo.ensure`: prepare what a job works in. With an empty `with.repo` it does nothing and outputs `working_dir` as given in `with.working_dir`. With a repository (`owner/name`) it makes Legato's cache of it ready (cloning or fetching with the `github` credential, so a repository Legato cannot read fails here) and outputs `repo`, `ref` and `branch` for the agent step; giving both `repo` and `working_dir` is refused. `agent.run` with `with.repo` (and `with.ref`, `with.branch`) starts its agent in a fresh clone made for the agent's execution, on its own branch.
- `agent.interview`, `learning.packet.prepare` and `learning.proposals.submit`: the steps of [Legato Learn](/legato/using/learn/), for your own workflows too. See [Learn steps](#learn-steps) below.

Task inputs expose `${{ workflow.inputs.task.metadata.<path> }}`. Metadata is arbitrary JSON, local to Legato, and separate from provider-owned `remote_meta`. `${{ workflow.inputs.task.description }}` is effective Markdown: local tasks receive their description unchanged, while provider-backed tasks receive provider Markdown followed by editable local content under `## Legato details`.

Definitions may set `run_title` to distinguish individual runs while keeping `title` as the reusable workflow label:

```yaml
title: Review pull request
run_title: Review PR #${{ workflow.inputs.pr_number }}
```

`run_title` supports declared `workflow.inputs` references, including expanded task fields and metadata, but not step outputs or `${{ workflow.task }}`. The intrinsic workflow task does not exist until after the run title resolves, so using it here is rejected as circular. The title resolves after typed input and task/repository expansion and must produce a non-empty string. The resolved value is stored on the run and used for its Workflows execution task. Without `run_title`, a run is named by the definition's `title`, with ` · <card>` added when the workflow takes a `task` input: the card's ticket key, such as `LEG-603`, or its ID for a local card. An `agent.run` step's `with.name` never renames the run.

Set `after_start` to control web navigation after a manual launch: `workflow` (the default) opens the run, `stay` closes the dialog without changing pages, and `agent` opens Agents focused on the selected task. `agent` requires exactly one required task input. This is presentation-only; it does not change workflow execution or automatic trigger behavior.

### Learn steps

The steps of [Legato Learn](/legato/using/learn/) work in any workflow, so you can use part of it: a reflection with no curation, say, or a curation on a column of your own. The `learn` template uses all three, with two `agent.run` steps (the curator and the critic) between the packet and the submit; read it for a full example (`legato workflow add learn`).

- `agent.interview`: ask a task's running agent (`with.task`, a task or a task ID) what it learned, with Legato's reflection prompt or your own `with.prompt`. The agent answers with `legato learn reflection submit`, and each observation becomes evidence on the task. The step waits for that answer. It fails when the task has no agent running; it never starts or stops one. Outputs: `available` and `request_id`. When the question cannot be delivered to the agent, the step succeeds at once with `available: false` and the `reason`, and there is nothing new to curate.
- `learning.packet.prepare`: gather the task's evidence and the learnings it may touch into a bounded packet for a curator (`with.task`; `with.limits` with `max_items` and `max_bytes`; optional `with.project` with `key` and `label`, found from the evidence otherwise). Outputs: `generation_id`, `packet_digest` and `packet` (JSON), which a curator's prompt quotes.
- `learning.proposals.submit`: check a curator's operations (`with.operations`) against the packet (`with.generation`, the packet step's `generation_id`) and keep them as candidates. It accepts nothing for you. Outputs: `status`, `replayed` and `summary`.

A workflow whose steps include any of these is a Learn run: its own task is marked `legato.learning_workflow`, and the `learn` template's trigger skips such tasks, so a run never starts another. Use the same condition in a trigger of your own.

A reflection alone, kept as evidence for a later `legato learn curate`:

```yaml
schema_version: 1
name: reflect
title: Keep a reflection
inputs:
  task: {type: task, required: true}
on:
  task.entered_column:
    column: Done
    enabled: false
    inputs: {task: "${{ event.task }}"}
    conditions:
      field: task.metadata.legato.learning_workflow
      not_equals: true
steps:
  - id: interview
    title: Ask what it learned
    type: agent.interview
    with:
      task: ${{ workflow.inputs.task }}
```

### Writing workflows in your own editor

Legato publishes a JSON Schema of version 2 workflow files at <https://cpave3.github.io/legato/schemas/workflow-v2.schema.json>, and keeps version 1's at <https://cpave3.github.io/legato/schemas/workflow-v1.schema.json>. A running Legato serves version 2's at `GET /api/workflow-schema`, and version 1's at `GET /api/workflow-schema?version=1`. An editor with the YAML language server, such as VS Code with the Red Hat YAML extension, completes keys, checks values and shows each field's description when the file starts with:

```yaml
# yaml-language-server: $schema=https://cpave3.github.io/legato/schemas/workflow-v2.schema.json
schema_version: 2
```

Point a version 1 file at version 1's schema instead.

The schema knows each step type's `with` fields. It cannot check `${{ }}` references or the rules that depend on earlier steps, so run `legato workflow validate <file>` as well. A `with` key that a step's type doesn't read is flagged by the schema and is a warning from `legato workflow validate`. Legato ignores such keys for now, and a later release will refuse them, so remove any you find, such as a misspelt `promt:`.

Workflow definitions do not support `notify_on_complete`. A run that succeeds stays in workflow history and raises nothing. Attention lists what a run needs from you as the decision of its card: a gate, a manual step, a review that stopped, or a stall only you can move. Remove this field from older workflow YAML because schema parsing is strict.

### Runs and workflows in the web UI

**Workflows** opens on **Runs**, with the number of runs that need you on its tab. The runs that need you come first, under **Needs you**, then the runs in progress, then the finished runs under the day they started (**Today**, **Yesterday**, then the date), newest first. Each run says its state (**Running**, **Needs you**, **Done**, **Failed**, **Stopped**, **Suspended** or **Cancelled**; **May need you** for one that did when last known; **Waiting at a gate**, **Waiting at a manual step** or **Paused** for one that waits there and is tied to no card), the task it is for, what it is doing in a sentence, a bar with one segment per step that shows how far through it is and where it stopped, and how long it has run or ran. The chips above the list show only the runs that need you, those waiting at such a step, those running, failed or done, each with its count, and **Any workflow** narrows the list to one workflow's runs. A run that a `workflow.run` step started sits folded under its parent's run (**1 run inside**, with how many failed) instead of in the list on its own, and its own runs under it. The chips and **Any workflow** count and find those runs too: a run under another that needs you puts its parent under **Needs you**, opened to it. The runs an [eval](/legato/using/evals/) started (its shadow and pure trials) are left out of the list; turn on **Eval trials** to list them too, each marked **Shadow trial** or **Pure trial**.

A run's page says the same in its header, with the run's ID and file, and under it, in the **Now** card, what you can do now:

- an agent at work: **Open agent**, and **Show on agents graph**, which opens the [agents graph](/legato/using/agents/#the-graph) on that agent with this run's graph open
- an agent that completed its step while managed hooks check its work: what checks it, and **Open agent**
- an agent that went idle or is waiting for an answer: **Open agent** and **Prompt to continue**
- a manual step: what it will do (such as "Moves LEG-42 to Ready") and **Run step**
- a step that waits for the agent to end: **Open agent**, **Show on agents graph**, and **End now** to run the step without waiting
- a failed step: its error and **Retry step**
- a finished run: the files it produced, with **Preview** and **Download**, and the values its agents reported
- a finished run whose agent step finished with no output: **No output**, and what became of the agent. An agent step's conversation is not kept: when the step completes, Legato removes its agent, and anything it wrote in chat goes with it, unless `keep_agent` kept it. The run's row in **Runs** says so quietly too, after how long it took, and `legato workflow show` gives it as `output_warning` on the step and the run.

**Needs you** lists what the run's work needs you to decide, as [Mission Control](/legato/using/mission-control/) and the card say it, each with its action:

- a step that waits for you: **Start**, and a gate: its options
- a permission request or question from one of the run's agents: its choices (**Allow once**…) and **Deny…**, or the agent's own item with its actions
- a stuck review loop: **Run another pass** (or **Watch again**), **Message the author**, **End the review**
- a stall that two nudges did not move: **Prompt to continue**, or **Retry**, **Skip** and **Stop** of a paused step; of a review loop, what its step takes then
- a pull request the run waits to merge, a plan or a review brief: a link to it

A row marked **Last known** rests on something that could not be read lately: it has no buttons but **Check**, which opens it. An agent that has only just gone idle, or a step that just paused, is not there yet: Legato tries by itself first. **Now** always has the step's own controls. A run that is tied to no card needs you on Mission Control, under **Not tied to any work**.

Click a row to centre the graph on its step and select it. The list is hidden when nothing waits on you, and keeps up as that changes.

On a wide screen the run's **workflow graph** fills the page under the header, and the rest of the run floats over it as cards in a column on the left: **Now**, **Needs you**, **Inputs** (a long value is cut to three lines, with **Show all**) and **Steps**, which lists the steps with their state and time; choose one to select its node and centre the graph on it. Click a card's title to fold it to that line, or open it again; the page remembers which cards you folded. **Inputs** starts open on a large screen and folded on a smaller one, and **Steps** starts folded. The graph opens on the step the run is at, at 80%, unless the whole flow fits at a readable size; **Fit** at the bottom left shows the whole flow, **Where it is** goes back to the run's step, and − and + zoom. **Panels** (or the `.` key) hides every card for an unobstructed view, and brings them back. Zoomed out below 60%, each step shows only its state and its title, kept a readable size. The overview at the bottom right colours each step by its state. A step that waits on a child run has a **Child run** link under its node.

The graph updates as the run moves while its nodes stay in place. Each step says its state in a word with an icon and a colour (**Waiting**, **Running**, **Needs you**, **Failed**, **Done** or **Skipped**), how long it has run, its attempts folded into a count (**×3**) and the agent tool. The review loop shows its pass (**Pass 2 of 5**). A loop is a box with its pass's steps inside it, each in the state of its newest pass with its pass number; the box has a dot for each pass so far, coloured by how it went, and says **Pass 2 of 5**. A step with `if:` is reached by an arrow labelled with its condition, and a dashed arrow labelled **skipped** goes past it. Selecting a step of a loop shows it at its newest pass. The trigger that started the run is marked **Started this run**, and the others are dimmed. Select a step to see, in a panel on the right of the graph (close it with ✕ or Escape), its inputs and outputs, every attempt with its times, error, agent tool and tier, folder and **Open agent**, its files, a review loop's passes with a link to each review, and the step's YAML. The graph is the run's own copy of the workflow: when the file has changed since, the page says **This workflow has changed since this run**, or **This workflow's file is gone**. On a phone the steps are listed one to a line with how long each took; open one to see its inputs, outputs and agent. **Graph** above the list shows the graph full screen instead, drawn top to bottom, with **Now**, **Needs you** and **Inputs** in a sheet at the bottom and the zoom buttons, **Fit** and **Panels** at the top right (**List** goes back), and a step's details open in a sheet from the bottom of the screen; close it with ✕ or a tap outside. **Cancel run** stops a run in progress, or gives up a failed one: a failed run keeps what it holds (a review loop and its pull requests) for **Retry step** until you cancel it.

The **Workflows** tab lists the workflows in a table, one row each:

- the workflow's title and name, **built in** for one of Legato's own, and its other tags
- under them, the width of the row, its [description](#describing-a-workflow) (**No description** when it has none) and how much it runs: its runs in all, in the last 30 days, and how many are running now
- **Starts**: what starts it on its own and when, such as **Every 15 minutes** with its next time, **Card enters Ready** with **asks first**, a chat mention, a chat button or a pull request; **Run by hand** for a workflow with no trigger
- **Triggers**: **On**, **Paused**, or **1 of 2 on** for a workflow whose triggers differ. Select it to switch a workflow's only trigger on or off here; for several, it opens the row to switch each
- **Last run**: how its newest run ended and when, linked to the run, or **Never run**
- **Last 7 days**: a bar for each day, red on a day a run failed, with how many runs there were and how many failed
- **Run**, which opens the form for its inputs, and ⋯ for **Open**, **Edit**, **Tags…** and, for a built-in, **Copy to my workflows**

The arrow at the start of a row opens it: the workflow's description, its steps (**waits for you**, with a hand icon, marks one that waits for you or for its agent to end), what it takes, each trigger's switch with a schedule's next and missed runs, and its file. The values of secret inputs are never shown. Sort by **Workflow** or by **Last run**. Search finds a workflow by what it is for: it keeps the workflows whose title, name, description or tags hold every word you type, so `review pr` finds the workflows that review pull requests. **Starts** keeps the workflows a manual run, a schedule, a chat message, a chat button, a board column or a pull request starts, and **Triggers** those with a trigger on, or one paused. **Clear search and filters** brings every workflow back.

The rows are grouped by tag, a group to each tag in name order with **Untagged** last; select a group's heading to fold it. A workflow with two tags is listed in both groups. A workflow that has no trigger of its own and that other workflows run with `workflow.run`, such as `review-loop`, is folded at the end of its group under **Run by other workflows**, and its row says which workflows run it. **Group: None** lists every workflow once, without groups. Workflows remembers the tab you used last and how you grouped the list. On a phone each workflow is its title and its triggers, then what starts it and its last run, then two lines of its description and its runs; **Filter** shows the filters, and Run is in the ⋯ menu.

### The map

**Map**, beside **List** at the top of the **Workflows** tab, fills the page as a workflow's own graph does, under the same page header as the list: the **Runs** and **Workflows** tabs, when the page last read with **Refresh**, **List | Map** and **New workflow**. It draws every workflow as a box and a line from each workflow to each workflow it runs with `workflow.run`, a call inside a loop included. Callers sit above the workflows they call, so `review-loop` sits under every workflow that reviews. A box shows the workflow's title and name, **built in** for one of Legato's own, its tags, and a small icon for each kind of trigger (a schedule, a board column, a pull request, chat), faint while it is paused here, and a crossed-out shield when it turns managed hooks off for its agents; a dot says whether its triggers are on (green), paused (grey) or some of each. A workflow with no trigger that nothing calls has ▷, run by hand. A line is labelled when several steps make the call (**2 calls**), when one is in a loop (**in a loop**), or when the workflow it runs is one of an input's `choices` (**one choice**, drawn dashed, to each choice). A file that does not parse is a red box that says **does not parse**, and a name a call gives that no file defines is a dashed box, **no such workflow**. The workflows that call none and that none call are in a box of their own at the foot, **Stand alone**.

Hover a workflow to light everything it calls and everything that calls it, through every level, and dim the rest, and the **Workflow** card beside the map gives its description and its runs (in all, in the last 30 days, running now); click it to open its page. Clicking a red or dashed box opens the side panel on what is wrong with it: the file and why it does not parse, or that no workflow has that name (on a phone, a sheet). Escape or ✕ closes it. On a phone, tap once to light a workflow and again to open it. Drag to pan, pinch or scroll to zoom, and use the toolbar (at the bottom left, at the top on a phone) to zoom or **Fit**. The cards on the left hold **Tags**, whose chips keep the workflows with that tag and, faintly, the workflows they call or are called by, and **How to read it**. **Panels** in the toolbar, or `.`, hides and shows them. A workflow file that cannot be read is listed in a **Problems** card above them, and other notices, such as a failed refresh, float over the map. Workflows remembers whether you used the list or the map.

### Tags

Tags group workflows on the **Workflows** tab. They are a list in the workflow's file:

```yaml
schema_version: 2
name: prod-health-check
title: Prod health check
tags: [autopilot, ops]
```

A tag is lower-case letters, digits and `-`, starting with a letter or digit, at most 32 characters; a workflow has at most eight, none twice. **Tags…** in a row's ⋯ menu, or **Add tag** in the header of the workflow's page, offers the tags other workflows have and adds a new one; **Save** writes the `tags:` line into the file and leaves every other line, comments included, as it was. On the workflow's page ✕ beside a tag removes it. A built-in workflow, or a file this Legato does not edit, shows its tags without a way to change them: copy a built-in to your workflows to give the copy its own. The built-ins come tagged: `review-loop` is `reviews`, and the learning workflows are `learning`. So are the templates: the pull request ones are `reviews`, **Ticket to merged pull request** and **Triage a task** are `tickets`, and **Learn from a task** is `learning`.

### A workflow's page

Select a workflow's title on the **Workflows** tab to open its page. Its **workflow graph** fills the page: the workflow drawn as nodes, built from its YAML, laid out as a run's page lays out a run. The header above it has the workflow's title, its name and file, its [tags](#tags), what its triggers are doing here (such as **2 triggers on**, **1 on · 1 paused** or **Run by hand only**), and its actions: **Edit** opens the workflow's file in the editor (see [Create and edit in the web UI](#create-and-edit-in-the-web-ui)), **Copy to my workflows** makes your own copy of a built-in one, and **Run** opens the form for its inputs. The graph itself is read-only.

The rest of the workflow floats over the graph as cards in a column on the left:

- **Triggers**: each trigger with its switch, which turns it on or pauses it on this Legato. Choose a trigger to select its node.
- **Inputs**: what a run asks for, with each input's type, whether it is required, its default and its description. A secret input's default is never shown.
- **Outputs**: what a run gives back (see [A workflow's outputs](#a-workflows-outputs)), with the expression each comes from.
- **Steps**: the steps in order. Choose one to select its node and centre the graph on it.
- **Recent runs**: the workflow's last ten runs, each a link to its run's page.
- **About**: the description, the file, the file it replaces and why it is read-only here, when it is.

Click a card's title to fold it to that line, or open it again; the page remembers which cards you folded, apart from a run's page. **Inputs** starts open on a large screen and folded on a smaller one; **Outputs**, **Steps** and **About** start folded. A file's warnings float over the graph.

- **Run by hand** is the node every workflow starts from when you run it yourself.
- Each trigger the workflow declares is a node too, leading into the first step: when it fires (**Card enters Triage**, **Every weekday at 09:00**, **Changes requested on a PR**), whether it is **on here** or **paused here**, and its loop stop (**3/day**).
- Each step is a node with an icon, its kind (**Agent**, **Send to agent**, **Note**, **Move card**, **Review in passes**…), its title and the one value that says what it does: the prompt's first line or the macro, the column, the repository or pull request.
- Arrows lead from one step to the step that runs after it.
- A **Review in passes** step is drawn as a box holding its loop: **Review pass**, then **Author fixes**, and an arrow back round to the next pass, until a pass approves.
- A **gate** is a step that does not start by itself. It carries a mark: **you**, with a hand icon, for a step that waits for you to start it, **agent ends**, with an hourglass, for one that waits for the agent before it to end.
- Select a step to see which steps feed it: dashed arrows, labelled with the outputs used, lead from each step whose outputs it uses, and from it to each step that uses its own. They are hidden while nothing is selected, so the graph stays readable.

Drag to pan and scroll to zoom. A small workflow opens fitted to the page; a long one opens at its triggers, at a readable size. The buttons at the bottom left zoom (− and +), and **Fit** shows the whole flow. **Panels** (or the `.` key) hides every card for an unobstructed view, and brings them back. Zoomed out below 60%, each step shows only its title, kept a readable size. The overview at the bottom right shows where you are in a long workflow. Click a node, or move to it with Tab and press Enter, to select it.

Select a step to see its own YAML in a panel on the right of the graph, with **Copy** and the file it is in, to find and reuse its exact definition. The values of secret inputs are hidden there too. Close the panel with ✕ or Escape.

Select a trigger to see its settings in that panel: whether it asks before each run, its loop stop, what its file says, and the trigger as its YAML declares it. Its switch turns it on or pauses it on this Legato, as on the **Workflows** tab; a schedule also lists its next due times and its missed runs.

On a phone the graph fills the screen, drawn top to bottom, with the cards in a sheet at the bottom and the zoom buttons, **Fit** and **Panels** at the top right. A node's details open in a sheet from the bottom of the screen; close it with ✕ or a tap outside.

A file that can't be parsed shows its error instead of a graph.

### Create and edit in the web UI

**New workflow** on the **Workflows** tab starts from one of four places: a template, **Blank** (nothing yet: add the first step), **Paste YAML** (it says what you pasted is, such as "Starts when a card enters Review · asks for 2 inputs · 3 steps", and marks its problems), or **Copy one of yours**. Each opens the editor, unsaved. Pick the folder it goes in (yours, a repository's checkout or the project's) and press **Create**. **Edit** on a workflow's page opens its file in the same editor, as the file says it, comments and all. **Save** writes exactly what you typed.

The editor has two sides, **Visual** and **YAML**, and you can switch between them at any time without losing work: both edit the same file. The YAML is coloured in your theme's own syntax colours (Settings › Appearance), so keys, strings and comments read on a dark theme as well as a light one.

- **Visual** shows the workflow as its graph, filling the page as on the workflow's page, with the outline in cards on the left and the part you choose open on the right.
  - The outline reads from top to bottom: **Triggers** (running by hand, which every workflow can, then its triggers, a paused one marked), **Inputs**, **Steps** (in order) and **About** (its name, title, description, run title, and what the web UI opens after a run starts). Fold a card by its title; the card of the row you choose opens by itself.
  - Choose a row, or a node of the graph, to edit it in the panel on the right; choosing a row also centres the graph on its node. ✕ or Escape closes the panel. **Panels** (or the `.` key) hides the cards and the panel for a view of the whole graph. Where the page has no room for the cards, the panel and a good part of the graph side by side (as on a 1440px screen with Needs you open), the cards step aside while the panel is open: **Show panels** brings them back. The header's problems count opens a **Problems** card above the outline.
  - Choose a row to edit it on the right. A step has three tabs: **Setup** (its ID, how it starts, and the fields of its type), **Outputs** (the outputs it declares) and **YAML** (that step's own YAML). A trigger and an input have **Setup** and **YAML**. A change in the YAML tab changes only that part of the file, and is written once it is valid YAML.
  - The row you have open is in the page's address (such as `#steps/review`), so a reload or Back keeps it.
  - **Add trigger**, **Add input** and **Add step** add one and open it. A new trigger starts paused. Renaming an input changes every `${{ workflow.inputs.<name> }}` that reads it, and the triggers' mappings of it.
    - A step's **Setup** shows the fields that matter most first. The rest are folded under **More options**, whose heading names those that are set. Switches read as sentences, the agent tool is a choice of yours, and long text such as a prompt has a **Larger** editor. **How it starts** (right after, when you start it, or when the agent ends) and the step's ID, which later steps use to read its outputs, are at the foot. **Outputs** lists what later steps can read: what the step's type gives, then the outputs it declares.
    - Each step has its ID, title and how it starts, then the fields of its type: text, a prompt, switches, numbers, choices, your macros, agent tools and tiers, board columns, and the workflow's task or a task input. The fields that matter most come first, each named in plain words (such as **What it should do** or **Works in**) with its name in the file beside it. **Prompt** or **Macro** is a choice. **Insert** beside a field, or typing `${{` in it, lists the values it can read: this run's inputs and task, what started the run, and the outputs of each earlier step, by its title. The one you choose goes in where your cursor is. A value of the wrong type for the field is dimmed, saying why. Under the field, each `${{ }}` it holds is shown, in red if Legato can't read it there. A number, switch or choice field has **Use a value from…** instead.
    - Each step's row says in one line what it does, such as its prompt, its macro or the column it moves a card to. The line before it says how it starts: **then** (right after the step before), **waits for you** (you start it), or **when Review's agent ends**.
    - The **+** on that line adds a step there; **Add step** adds one at the end. Type to find a step type: they are grouped as Agents, Code, Board and Cleanup, and Enter adds the first match. The new step opens with its first field ready to fill in. A new step's ID is made from its title, and follows the title until you save.
    - A step's **⋮** menu duplicates, moves or deletes it, and on a computer you can drag a row to move it. A move that would make a step read the outputs of one after it is refused, with the reference named. Deleting a step that others read asks first.
    - Renaming the ID of a step that others read asks whether to change their references too.
    - A field the step's type doesn't know is kept, and named, for you to edit in YAML.
    - Each trigger in **Triggers** reads as a sentence, such as "A card enters **Review** · priority is **high**" or "Every **weekday** at **09:00**", with **on** or **paused** beside it as this Legato runs it. You can always run a workflow by hand too.
    - A column-entry trigger offers to add a task input filled from the card that entered the column; that input shows as "from the card" under **Inputs**.
    - After you save a workflow whose trigger is paused, the editor says **Saved · paused** and offers **Turn on**, which asks first, as it will start runs by itself. A new workflow with a paused trigger stays open in the editor after **Create** for this.
    - A trigger maps the workflow's inputs from what it gives, says whether it starts runs by itself in the file, whether it asks you first, and its runs a day at most. A column-entry trigger also takes its column, handed-off cards and conditions; a schedule is **Every** or **Cron**, with its next three runs.
  - A part of the file the forms can't show, such as a step written with a YAML anchor, is marked **Edited as YAML** and opens in its YAML tab. The rest stays as forms. Only a file whose YAML doesn't parse opens in YAML alone.
  - A change touches only what it changes: the rest of the file, comments included, stays as you wrote it.
  - Problems Legato finds show on their fields, and as a count beside each row and in the header.
  - Keys: **j** and **k** move through the rows, across the cards, **Enter** opens one, Escape closes it, **.** hides or shows the panels, **y** switches between Visual and YAML, and Ctrl+S (⌘S on a Mac) saves.
  - On a phone, the outline is the screen and Save is at the bottom. Tapping a row opens it full screen; Back returns to the outline. **Graph**, above the outline, shows the graph in its place, top to bottom; tapping a step or a trigger opens its row.
- **Undo** and **Redo** go back and forth through your changes on both sides. In YAML, Ctrl+Z (⌘Z on a Mac) and Ctrl+Shift+Z (⌘⇧Z) do the same, so they also undo a change made in Visual. A pause in typing starts a new step. A change made in Visual leaves your place in the YAML where it was.
- The side you used last is remembered on this device.

The graph is read-only: you change the workflow in the outline and the panel. While the file has an error, the graph is of the last version Legato could read, and says so; until Legato has read the file once, it says the graph will show then.

In YAML, the text fills the page under the header, with the outline beside it and the problems under it. Choose a row to go to its part of the file; as you move through the file, the row you are in is marked. **Graph**, above the outline there, shows the graph in its place. On a phone it is a **Jump to** menu.

If the YAML stops parsing, Visual keeps the outline as it last was, greyed out, and says on which line Legato can't read the YAML; **Show** takes you there. The forms come back once it parses.

Pasting YAML on the forms (not into a field) does what you'd expect: a whole workflow asks whether to replace this one, and steps are added after the step you have open.

The YAML side knows the workflow format, from the same schema Legato checks files with:

- As you type, it offers the keys that fit where you are: the top-level fields, the trigger kinds under `on:`, the step types (with what each does), and each step type's `with` fields. It also offers the values of fields that take one of a few, such as `catch_up` or `scope`, and `true` and `false`.
- Hover over a key to read what it is for.
- Inside `${{ }}` it offers what can be read at that place:
  - in a step's `with`: the workflow's inputs, a task input's fields (`.title`, `.metadata.`…), `workflow.task`, the outputs that earlier steps declare, and the step's own file outputs;
  - in `run_title`: the inputs alone;
  - in a file output's `path`: the inputs, the task, and the outputs of earlier steps;
  - in a trigger's `inputs`: what that trigger gives, such as `schedule.time`, `event.pr_number` or `task.title`.

  Hover over an expression to see what it reads. One that Legato would refuse, such as a later step's output, is marked as you type.
- Problems are marked on their lines and listed beside the editor, as you type and again when Legato checks the file, which also checks the `${{ }}` references and each step's rules. A `with` key that the step's type doesn't read is a warning: Legato ignores it for now and a later release will refuse it.
- **Save** stays off while the file has an error.

When you save, these rules apply:

- If the file changed on disk since you opened it, the save is refused. Choose **Reload** to see the file as it is now, or **Keep my edits** to save yours over it.
- A save that would switch on a trigger, so that it starts runs by itself, asks first: **Save and switch on** goes ahead. A trigger you paused on this Legato with its switch doesn't ask.
- A workflow's `name` can't change once it is made. Make a new workflow to give it another name. A new workflow can't take a name another workflow has, a built-in's included.
- Runs that have started keep the definition they started with. Their page says that the workflow has changed since.

If you leave the editor with unsaved changes, a link to another page opens Legato’s **Leave without saving?** dialog. **Cancel** keeps the editor open; **Leave** follows the link. Legato keeps the changes in this browser either way: the next time you open the workflow it offers them back.

**Delete** on the editor removes the file. The workflow's runs are kept, and this Legato forgets its trigger switches. A built-in workflow, such as `legato-job`, has no file: **Copy to my workflows** on its page writes it to your workflows folder as a file of the same name, which then replaces the built-in and can be edited. A file in `~/.legato/workflows` can be edited, but new workflows are never put there. A file that is a link to somewhere outside its folder is read-only.

### Run from a board card

Press `c` on a selected TUI board card, or right-click a web board card, and open **Workflows** to list the definitions with exactly one `task` input. On a web card you can also use its action button, from the keyboard or on a touch screen. The input key can have any name and receives the selected card automatically. Definitions with zero task inputs are unrelated to the card, while definitions with multiple task inputs are ambiguous, so neither is shown. Column-entry triggers do not exclude an otherwise eligible workflow.

Declared defaults and unambiguous repository context are prefilled. The form collects remaining string, integer, boolean, JSON, and repository values, honors choices, masks secret values, and leaves validation to the normal workflow start path. Discovery and launch failures remain visible in the menu/form for correction.

### Which pages offer a workflow

The [browser extension](/legato/integrations/browser-extension/)'s sidebar offers your workflows on the page you are reading. A value from the page fills an input of the same name and type: `repo` and `pr_number` on a GitHub pull request, `repo` and `issue_number` on an issue, `repo` on a repository, `ticket` and `provider` on a Jira or Burnlite ticket, `page_url`, `page_id` and `space` on a Confluence page. An input of type `task` is filled by the page's card, and one of type `repository` by the repository preset of the page's `repo`, whatever their names. A workflow the page fills is offered as ready, or as needing more input when it still asks for some; the rest are listed apart.

`page:` at the top of a workflow changes where it is offered:

```yaml
page: {kinds: [github.pr]}   # only pull requests fill it
page: {off: true}             # no page offers it, for a workflow only Legato starts
```

The kinds are `github.pr`, `github.issue`, `github.repo`, `<provider>.<noun>` for a ticket provider's tickets (`jira.issue`, `burnlite.task`), and `site:<host>` for any other site, such as `site:localhost:5173`. On another kind of page, a workflow with `kinds` takes nothing from the page. The built-in `review-loop` has `page: {kinds: [github.pr]}`: its `pr_number` has a default, so a repository page would otherwise offer it as ready.

### Column-entry triggers and conditions

A workflow may remain manually runnable while also declaring an automatic local column-entry trigger:

```yaml
on:
  task.entered_column:
    column: Triaged
    inputs:
      task: ${{ event.task }}
      repository: ${{ task.metadata.repository }}
    conditions:
      all:
        - field: task.metadata.triaged
          not_equals: true
```

Conditions support nested `all`, `any`, and `not`, and field comparisons using `exists`, `equals`, `not_equals`, `in`, `gt`, `lt` or `empty`. Numbers compare by value, so `3` equals `3.0`; `gt` and `lt` also compare text as text. A field with no value makes `gt`, `lt`, `equals` and `in` false, and `not_equals` and `empty` true; `empty` is also true for `null`, `""`, `[]` and `{}`. In addition to task snapshot, metadata, and transition fields, `task.has_active_agent` resolves at trigger time to whether the task has an open agent session. An open session includes working, waiting, idle, and error activity states; completed/dead sessions do not match. `task.has_chimera_session` resolves from the task's current retained Chimera resume ID. Both dynamic fields are re-evaluated when a confirmed trigger starts.

On a [worker](/legato/running/instances/), a column trigger skips cards handed off from a main: they are the main's, and the main's own workflows run when the task comes home. Set `handed_off: true` on the trigger to run it on those cards too.

In the web UI's editor, the builder's **Triggers** section edits this trigger as a form: see [Create and edit in the web UI](#create-and-edit-in-the-web-ui).

### On a schedule

A `schedule` trigger runs a workflow at due times: every day, every weekday, or once a week at a time, or as a cron expression says.

```yaml
on:
  schedule:
    every: weekdays        # daily | weekdays | weekly
    at: "09:00"
    # on: monday           # weekly only
    # cron: "0 9 * * 1-5"  # instead of every/at/on
    timezone: Australia/Sydney   # optional; your machine's zone by default
    inputs:
      since: ${{ schedule.previous_time }}
```

Give either `every` and `at` (and `on` for `weekly`), or `cron`: five fields, minute, hour, day of the month, month and weekday, each `*`, a number, a range `a-b`, a list, or a step `*/15`; months and weekdays may be names. Times are in `timezone`, or your machine's zone. When the clocks go forward and a time does not exist that day, the run comes at the next minute that does; when they go back and a time comes twice, it runs once.

A run's inputs may read `${{ schedule.time }}`, its due time, and `${{ schedule.previous_time }}`, the due time before it, so a run can cover "since last time". Each due time makes one run, however many Legatos (the TUI and `legato serve`, say) share the database. The **Workflows** tab shows each schedule's next three runs and what its last one did.

In the web UI's editor, the builder's **Triggers** section edits this trigger as a form: see [Create and edit in the web UI](#create-and-edit-in-the-web-ui).

#### Missed runs

When Legato starts, the due times that passed while no Legato was running (since the last one it recorded) are recorded as **missed**, and the Workflows tab lists them with why. `catch_up` says what then happens: `once`, the default, makes one late run for all of them, whose `${{ schedule.previous_time }}` is the due time before the first missed one, so it covers them all; `skip` makes none. A restart does not record or run them again. A scheduled run that cannot start reaches [Attention](/legato/using/attention/) as a failed trigger.

### When changes are requested

A `pr.changes_requested` trigger starts a workflow when someone requests changes on a pull request one of your tasks owns. Every new changes-requested review fires: a second reviewer's, or the same reviewer's again. Your own reviews count, so you can request changes yourself to start it; reviews by your Legato's own GitHub Apps never do (name their bot logins in `github.app_logins`; Legato also learns them from the reviews it posts). Legato sees reviews when it refreshes the task's pull request, so it costs no extra GitHub calls, and the run can start up to a refresh interval after the review.

```yaml
on:
  pr.changes_requested:
    inputs:
      task: ${{ event.task }}
      repo: ${{ event.repo }}
      pr_number: ${{ event.pr_number }}
```

With no inputs to map, write `pr.changes_requested: {}`. The inputs may also read `${{ event.pr_url }}` and `${{ event.reviewer }}`. The [loop stop](#the-loop-stop) counts runs by the task.

While a `review-loop` with `agent_author: true` holds the pull request, the trigger starts nothing: the loop sends the review to the author agent itself (and its [steward](/legato/using/review-passes/#after-approval-the-steward) does after approval), so a second workflow never works on the same feedback. The Workflows tab records the request as skipped, "held by review loop rl-…", naming the loop. A pull request with no open review loop, or held by a loop without `agent_author` (a person's pull request), still starts the workflow, as does any once its loop has ended.

In the web UI's editor, the builder's **Triggers** section edits this trigger as a form: see [Create and edit in the web UI](#create-and-edit-in-the-web-ui).

### Chat messages and mentions

A `chat.message` trigger starts a workflow when a [Slack](/legato/integrations/slack/) or [Discord](/legato/integrations/discord/) bot you set up receives a message. A `chat.mention` trigger starts one only when the message mentions the bot, or is a direct message to it.

```yaml
on:
  chat.message:
    bot: slack
    channel: C0123456789
    user: U0123456789
    text: {contains: deploy}
    inputs:
      request: ${{ event.text }}
      thread: ${{ event.thread_id }}
```

- `bot` is required: `slack` or `discord`.
- `channel` and `user` narrow it to one channel and one sender, by the platform's IDs.
- `text` matches the message's text: `{contains: deploy}` ignores case; `{regex: "^deploy (\\w+)$"}` is a Go regular expression (add `(?i)` to ignore case). Give at most one of the two. `not_contains` and `not_regex` are the text the message must not have, alone or beside `contains` or `regex`; every test given must hold. Go's regular expressions cannot say "does not contain", so this is how to write it: `{regex: "(?i)investigat", not_regex: "(?i)\\bfix"}` matches "investigate the outage" and not "investigate and fix it".
- `include_bots: true` also starts runs on messages from other bots. The bot's own messages never start a run.
- `loop_item` is what the [loop stop](#the-loop-stop) counts runs by: `channel` (the default) or `thread`.
- `fallback: true` makes it fire only when no other trigger matched: see [A fallback for everything else](#a-fallback-for-everything-else).

In the web UI's builder, a chat trigger's card has the text match, an **Except** row for `not_contains` or `not_regex`, and a checkbox for `fallback`.

The inputs may read `${{ event.bot }}`, `${{ event.platform }}`, `${{ event.channel }}`, `${{ event.user }}`, `${{ event.text }}`, `${{ event.message_id }}`, `${{ event.thread_id }}`, `${{ event.forwarded }}`, `${{ event.forwarded_url }}` and `${{ event.commands }}` (see [Listing the commands](#listing-the-commands)). `event.thread_id` is what a `chat.message.send` step's `thread_id` takes to reply to the message, and what a `chat.thread.read` step's takes to [read its thread](#reading-the-thread). `event.message_id` with `event.channel` names the message itself, for a reaction step. Each message starts at most one run per trigger. A mention is a message too, so a workflow with both triggers gets a run from each.

Message text is stored with the trigger request, cut to 8 KiB. When a message forwards another, the forwarded part is cut first, and a final `> …` line shows where.

#### A fallback for everything else

Chat triggers do not know of each other: every trigger a message matches starts its own run. A trigger with `fallback: true` is the exception. It fires only when no other chat trigger on the same bot matched the message, so a help workflow can answer whatever the others do not:

```yaml
on:
  chat.mention:
    bot: slack
    fallback: true
    inputs:
      thread: ${{ event.thread_id }}
      commands: ${{ event.commands }}
```

- Legato matches the other triggers first, then the fallbacks. A trigger "matched" when its `channel`, `user`, `text` and `include_bots` filters passed. What became of its run after that (held by the loop stop, waiting for you, failed) does not matter.
- The other triggers are every chat trigger on that bot, of either kind, in any workflow, the fallback's own workflow included. A `chat.message` trigger that matched stops a `chat.mention` fallback, and the other way round.
- A paused trigger never matches, so it never stops a fallback. A paused fallback does nothing.
- The fallback's own filters still apply: with `user: U0123456789` it answers only that person.
- Several fallbacks may fire for one message: fallbacks never stop each other.
- When a fallback fires, its trigger request records why. When another trigger matched, the fallback's request is **skipped** and names the triggers that matched, such as `fallback: matched by investigate (chat.mention)`.

A trigger with no `channel`, `user` or `text` on the same bot matches every message, so a fallback beside it can never fire: a `chat.message` trigger stops every fallback on its bot, and a `chat.mention` trigger every `chat.mention` fallback. The editor and `legato workflow validate` warn of such a fallback. `legato workflow validate` reads no database, so it goes by each file's `enabled`, not by triggers paused in the web UI.

#### Listing the commands

`chat_help: true` at the top of a workflow lists it in `${{ event.commands }}` on the bots its chat triggers run on:

```yaml
name: investigate
title: Investigate
description: Investigates an alert and replies with what it found
chat_help: true
```

`${{ event.commands }}` is one line per such workflow, sorted by title: `• Title — the first line of its description`. Each description is cut to 200 characters, and the whole list to 4 KiB (1,500 bytes on Discord, which refuses a message over 2,000 characters, so your reply has room for its own words), with `… and N more` for the workflows that did not fit. It is plain text, which Slack and Discord both show as written. A workflow is listed when it has a chat trigger on the message's bot that is enabled and is not a fallback, so a help workflow with only a fallback trigger does not list itself. The list is empty when no workflow is listed. The editor and `legato workflow validate` warn of `chat_help` on a workflow with no chat trigger.

#### Forwarded and shared messages

When someone forwards or shares a message to the bot, `event.text` is their own text, if they wrote any, then the forwarded message as a quote:

```text
can you look at this?

> Forwarded from alice in #alerts:
> checkout is returning 500s
```

The `text` filter matches all of it, so `{contains: "500"}` matches a forwarded alert. `event.forwarded` is `true` for such a message and `false` for any other, and `event.forwarded_url` is the forwarded message's link (empty otherwise). `event.message_id`, `event.channel` and `event.thread_id` are those of the forwarding message, in the bot's channel, not of the original: a reply goes under the forward.

A forward to the bot's direct messages is a mention, as every direct message is. In a channel, a forward is a mention only when the sender's own text mentions the bot. A mention inside the forwarded message does not count.

#### Reading the thread

A trigger gives the run one message. When someone mentions the bot in a thread, the question is often in the messages above: a forwarded alert, or what someone asked before. A `chat.thread.read` step reads the thread, and a later step uses it:

```yaml
on:
  chat.mention:
    bot: slack
    inputs:
      channel: ${{ event.channel }}
      thread: ${{ event.thread_id }}
      request: ${{ event.text }}
steps:
  - id: thread
    title: Read the thread
    type: chat.thread.read
    with:
      bot: slack
      channel: ${{ workflow.inputs.channel }}
      thread_id: ${{ workflow.inputs.thread }}
  - id: investigate
    title: Investigate
    type: agent.run
    with:
      prompt: |
        You were asked: ${{ workflow.inputs.request }}

        The thread this was asked in:
        ${{ steps.thread.outputs.transcript }}
```

`transcript` is the thread as plain text, oldest first. Each message gives its author and time (UTC) on a line, then its text, with what it forwards quoted as in `event.text`:

```text
cameron · 2026-11-25 04:12 UTC
> Forwarded from alice in #alerts:
> checkout is returning 500s

bob · 2026-11-25 04:13 UTC
what changed?

cameron · 2026-11-25 04:15 UTC
@legato can you look at this thread?
```

What the step reads:

- **On Slack**, the thread: its parent, then its replies. Channel events such as joins are left out. It reads at most 1,000 messages, so a longer thread ends at the 1,000th.
- **On Discord**, a thread: its starter message, then its messages. A message outside a thread gives the chain of replies it ends, root first, up to 50 messages. A forward followed by a separate comment in a channel is two messages that do not reply to each other, so mention the bot in a thread, or in a reply to the forward, for the forward to be part of what the step reads.
- A message in no thread is a thread of one: `count` is 1 and the transcript is that message.

What the step keeps:

- The thread's parent, always.
- Other bots' messages, the bot's own included, only with `include_bots: true`.
- The newest replies, up to `limit` messages in all.
- At most 16 KiB of transcript. The oldest replies go first to fit, and a line after the parent says how many replies were left out, the limit's too: `[… 12 earlier replies left out]`. Each message's text is cut to 8 KiB, as `event.text` is.

`messages` is a JSON list of the messages in the transcript, each with `id` (the Slack `ts` or Discord message ID), `author_id`, `author_name`, `at` (RFC 3339), `text`, `forwarded`, `forwarded_url`, `parent` and `from_bot`. `count` is how many there are. Mentions inside texts stay as the platform writes them, such as `<@U0123456789>`.

A workflow that both listens to and posts in a channel cannot start itself, since the bot ignores its own messages. Two bots answering each other can still loop: the loop stop holds the fourth run in a day for one channel and asks you.

#### React to the message that started a run

Pass the message's channel and ID in as inputs, and a reaction step can show that the run picked it up. This one reacts 👀 as the run starts and swaps it for ✅ when it is done:

```yaml
inputs:
  channel: {type: string}
  message: {type: string}
on:
  chat.mention:
    bot: slack
    inputs:
      channel: ${{ event.channel }}
      message: ${{ event.message_id }}
steps:
  - id: seen
    title: Show the request was picked up
    type: chat.reaction.add
    with: {bot: slack, channel: "${{ workflow.inputs.channel }}", message_id: "${{ workflow.inputs.message }}", emoji: eyes}
  # ... the work ...
  - id: unseen
    title: Take the eyes off
    type: chat.reaction.remove
    with: {bot: slack, channel: "${{ workflow.inputs.channel }}", message_id: "${{ workflow.inputs.message }}", emoji: eyes}
  - id: done
    title: Mark it done
    type: chat.reaction.add
    with: {bot: slack, channel: "${{ workflow.inputs.channel }}", message_id: "${{ workflow.inputs.message }}", emoji: white_check_mark}
```

The emoji are the workflow's choice: any emoji works, on any message the bot can see. To react to a message the run posted, give the `chat.message.send` step's `channel` and `message_id` outputs.

If a workflow names a bot that is not set up on this Legato, or is switched off, the editor warns you; a bot name Legato does not know is an error.

### Chat buttons

A `chat.message.send` step can put buttons under its message, and a `chat.button` trigger starts a workflow when someone clicks one. Use them to offer the next step, such as a fix, on a message a workflow posts:

```yaml
# investigate.workflow.yaml: the reply ends with buttons.
steps:
  - id: reply
    title: Reply with the findings
    type: chat.message.send
    with:
      bot: slack
      channel: ${{ workflow.inputs.channel }}
      thread_id: ${{ workflow.inputs.thread }}
      text: ${{ steps.investigate.outputs.findings }}
      buttons:
        - {label: "🛠 Fix it", value: "fix:${{ workflow.task.id }}", style: primary}
        - {label: "🎫 File ticket only", value: "ticket:${{ workflow.task.id }}"}
        - {label: "✖ Dismiss", value: "dismiss:${{ workflow.task.id }}", style: danger}
```

```yaml
# fix.workflow.yaml: a click on Fix it starts it.
on:
  chat.button:
    bot: slack
    user: U0123456789
    value: {regex: "^fix:(?P<task>.+)$"}
    inputs:
      investigation: ${{ event.match.task }}
      thread: ${{ event.thread_id }}
```

- A message takes at most five buttons. A `label` is at most 75 characters and a `value` at most 100, and no two buttons of a message may have the same value: these are the limits both platforms keep. The `value` is yours to choose; only the triggers read it.
- A `label`, `value` or `style` may use `${{ }}`. Legato checks the limits again once it has filled them in, and the step fails, naming the button, when a value comes out longer than 100 characters, a label longer than 75, or two values the same.
- A button's `if:` is a [condition](#running-a-step-only-sometimes-if), written as a step's is: when it is false, the button is left out. The list may then hold up to 25 buttons, but at most five without `if:`, and at most five may be shown at once: more fails the step. When every button is left out, the message goes without buttons.
- `bot` is required. `channel` narrows the trigger to one channel and `user` to one person, by the platform's IDs. Without `user`, anyone who can see the message can start the workflow, and the editor and `legato workflow validate` warn of it. A click by someone else starts nothing and gets no reply.
- `value` matches the clicked button's value: `{contains: "fix:"}` ignores case, `{regex: "^fix:(?P<task>.+)$"}` is a Go regular expression. A regex's named groups can be read as `${{ event.match.<name> }}`, here `${{ event.match.task }}`.
- The inputs may read `${{ event.bot }}`, `${{ event.platform }}`, `${{ event.channel }}`, `${{ event.user }}` (who clicked), `${{ event.value }}`, `${{ event.label }}`, `${{ event.message_id }}` (the message with the buttons), `${{ event.message_text }}` (that message's text, cut to 8 KiB, so the message can carry what the next workflow needs), `${{ event.thread_id }}` (what a `chat.message.send` step's `thread_id` takes to reply to that message) and `${{ event.match.<name> }}`.
- Each click starts at most one run per workflow, even when the platform sends it twice. The [loop stop](#the-loop-stop) counts runs by the message with the buttons.

When a workflow takes a click, Legato changes the message so no one clicks again: on Slack the buttons give way to a line such as **🛠 Fix it — chosen by @alice**; on Discord the buttons are greyed out and the same line goes under the text. When the run has not started yet (it waits for an input, a confirmation or the loop stop), the line ends **· waiting in Legato**. A click no workflow takes, a paused trigger's included, leaves the message as it was, so give **Dismiss** a workflow of its own if it should close the message.

A click is not a message: it never fires a [fallback](#a-fallback-for-everything-else) or stops one, and a workflow that starts only on a button is not listed in `${{ event.commands }}`.

One step can offer different buttons for different cases. Here the buttons depend on whether an earlier step found a ticket for the issue (its `ticket` output, empty when there is none):

```yaml
      buttons:
        - label: "🛠 Fix with ${{ steps.find.outputs.ticket }}"
          value: "fix:${{ steps.find.outputs.ticket }}"
          style: primary
          if: {field: steps.find.outputs.ticket, empty: false}
        - {label: "Fix with a new ticket", value: "new-fix", if: {field: steps.find.outputs.ticket, empty: false}}
        - {label: "Ticket + fix", value: "new-fix", style: primary, if: {field: steps.find.outputs.ticket, empty: true}}
        - {label: "Ticket only", value: "new", if: {field: steps.find.outputs.ticket, empty: true}}
        - {label: "Dismiss", value: "dismiss", style: danger}
```

Two buttons may share a value when their conditions never hold together, as **Fix with a new ticket** and **Ticket + fix** do. The web editor keeps a button's `if:` and marks the button; write the condition in YAML.

On Slack, buttons need **Interactivity** turned on for the app: see [Slack](/legato/integrations/slack/#buttons). Discord needs nothing more.

### Pausing a trigger

Every trigger is on unless it says `enabled: false`, which makes it start paused: a shared workflow then runs nothing until someone switches it on.

```yaml
on:
  task.entered_column:
    column: Triage
    enabled: false
```

On the **Workflows** tab, each trigger has a switch that says **on here** or **paused here**, in the row opened with its arrow; a workflow with one trigger can also be switched from its row. It turns the trigger on or off in this Legato only and never changes the file; another Legato that reads the same file keeps its own switch. A trigger you have not switched follows its file. A paused trigger makes no requests while it is paused, and moves made then are not caught up later.

### The loop stop

A trigger starts at most three runs of its workflow for the same item in a day: the same task for a column trigger, the same pull request, the same due time of a schedule. A fourth is held instead, and [Attention](/legato/using/attention/) says it **stopped to prevent a loop**, with **Run anyway** and **Pause trigger** (which pauses it here, as the switch does). A busy trigger can allow more with `max_runs_per_day`:

```yaml
on:
  task.entered_column:
    column: Triage
    max_runs_per_day: 10
```

Set `confirm: true` on any trigger to require explicit approval after its conditions match and inputs resolve. Existing triggers without it continue to start automatically. Confirmable requests remain recoverable in Attention: closing the immediate prompt means **Not now** and makes no state change, while **Skip** terminates the request. Conditions are re-evaluated when the user confirms, so a session that closes while the prompt is pending causes the trigger to skip without creating a workflow run.

Automatic triggers run for explicit local moves, including local moves of provider-backed tasks, and for a task [handed off to a worker](/legato/using/handoff/) that comes home into another column than it left (its Return or Recall is a move like any other); pull-sync status changes do not trigger workflows. Trigger requests are durable and idempotent. Missing required inputs leave the card in its destination column and create a recoverable Attention item; for confirmable triggers, supplying those inputs advances to confirmation instead of starting immediately. The workflow can always be started manually as a separate run.

For example, this user-defined workflow offers to stop an open task agent and remove its retained Chimera session when the task enters Done. Put it in a discovered workflow directory; it is not built into Legato. Confirmation is recommended because session deletion cannot be undone. A parent session with child or fork sessions fails safely and retains its resume data until the children are removed.

```yaml
schema_version: 1
name: close-active-agent
title: Close agent and remove Chimera session
description: Stop the task agent and remove retained Chimera history when a task moves to Done.
inputs:
  task: {type: task, required: true}
on:
  task.entered_column:
    column: Done
    confirm: true
    inputs:
      task: ${{ event.task }}
    conditions:
      any:
        - field: task.has_active_agent
          equals: true
        - field: task.has_chimera_session
          equals: true
steps:
  - id: close
    title: Close active agent
    type: agent.stop
    with:
      task: ${{ workflow.inputs.task }}
  - id: remove-session
    title: Remove Chimera session
    type: chimera.session.remove
    with:
      task: ${{ workflow.inputs.task }}
    outputs:
      removed: {type: boolean}
      metadata_cleared: {type: boolean}
```

```yaml
schema_version: 1
name: review-pr
title: Review pull request
description: Prepare and review a GitHub pull request.
inputs:
  repo:
    type: string
    required: true
  pr_number:
    type: integer
    required: true
steps:
  - id: prepare
    title: Prepare exact PR head
    type: github.pr.prepare
    with:
      repo: ${{ workflow.inputs.repo }}
      number: ${{ workflow.inputs.pr_number }}
      primary_dir: /path/to/local/repository
      base_branch: main
    outputs:
      worktree_path: {type: string}
      head_sha: {type: string}
      metadata: {type: json}

  - id: review
    title: Run three-tier review
    type: agent.run
    with:
      name: PR Review - ${{ workflow.inputs.pr_number }}
      agent: chimera
      tier: large
      working_dir: ${{ steps.prepare.outputs.worktree_path }}
      prompt: |
        Run the `3-tier-review` skill against this pull request. Do not modify
        or publish to the PR. Write the consolidated review to
        `${{ outputs.review.path }}` and report structured findings.
    outputs:
      review:
        type: file
        path: review.md
        media_type: text/markdown
      findings:
        type: json
```

Inputs can restrict values with `choices`, and `secret: true` hides a value where runs are shown:

```yaml
inputs:
  environment: {type: string, default: staging, choices: [staging, production]}
  access_code: {type: string, secret: true}
```

`secret` is display masking, not a credential grant or a secret store. Do not put credentials in workflow files or defaults; use the [credential broker](/legato/security/credential-broker/).

Inputs support `string`, `integer`, `boolean`, `json`, `task`, and `repository`. A task input is supplied as an existing Legato task ID and resolves to structured `id`, `title`, `description`, `status`, `priority`, `provider`, `remote_id`, `working_dir`, and local `metadata` fields. A repository input accepts a configured preset name or Custom JSON and resolves to `name`, `repo`, `primary_dir`, and `base_branch`. The web form groups selectable tasks by workspace and hides Done and archived tasks by default; enable **Show done and archived tasks** in the selector to include them. Outputs support scalar/JSON types plus `file`. File output paths support declared workflow input references and resolve separately for each run; for example, `path: "task-triage-${{ workflow.inputs.task.id }}.md"` prevents concurrent task runs from sharing a source file. File outputs infer a media type from known filename extensions when `media_type` is omitted, including `text/markdown` for `.md` and `.markdown`; unknown or extensionless files use `application/octet-stream`. Declare `media_type` when the format is known—an explicit value always overrides inference. Steps default to `trigger: automatic`; set `trigger: manual` to pause the run before that executor starts. A manual step creates no attempt until explicitly triggered with `legato workflow trigger <run-id> <step-id>`. While waiting, the run is non-terminal and contributes to the Workflows attention badge. Set `trigger: agent_ended` to wait the same way for the agent of the workflow task (`${{ workflow.task }}`, such as one started by `agent.dispatch`) to end: when that agent is killed or exits, the step starts by itself, and it can still be triggered by hand. A restart (**Reload agent**) is not an end. A run that reaches such a step with no agent running goes straight on, a Legato that starts finds and starts steps whose agent ended while it was not running, and a run waiting on a running agent does not count toward the Workflows attention badge. Unknown definition fields, unsupported executors, unsafe paths, forward references, and undeclared references fail validation before a run starts. Unknown keys inside `with` are the exception: they warn and are ignored, so fix those warnings too.

Templates support only:

- `${{ workflow.task }}`, `${{ workflow.task.<field> }}`, and `${{ workflow.task.metadata.<path> }}` for the generated workflow execution task
- `${{ workflow.inputs.<key> }}`
- `${{ workflow.inputs.<task-key>.<field> }}` and `${{ workflow.inputs.<task-key>.metadata.<path> }}`
- `${{ workflow.inputs.<repository-key>.<name|repo|primary_dir|base_branch> }}`
- `${{ steps.<earlier-step>.outputs.<key> }}`
- `${{ steps.<earlier-step>.outputs.<file-key>.path }}`
- `${{ outputs.<current-file-output>.path }}`

Whole-field references preserve native types. Values interpolated into text use scalar or canonical JSON formatting. `${{ workflow.task }}` is intrinsic and is not declared or supplied as an input; it has the same task fields as a declared task input and is reloaded before each step so mutable fields reflect earlier changes. It identifies the generated execution task, while `${{ workflow.inputs.task }}` identifies a workflow's selected subject.

A task-triage workflow can remain manually runnable while also reacting to a local column entry:

```yaml
inputs:
  task: {type: task, required: true}
  repository: {type: repository, required: true}
on:
  task.entered_column:
    column: Triaged
    inputs:
      task: ${{ event.task }}
      repository: ${{ task.metadata.repository }}
    conditions:
      all:
        - field: task.metadata.triaged
          not_equals: true
steps:
  - id: triage
    title: Investigate task
    type: agent.run
    with:
      working_dir: ${{ workflow.inputs.repository.primary_dir }}
      prompt: Write actionable triage for ${{ workflow.inputs.task.title }} to `${{ outputs.report.path }}`.
    outputs:
      report: {type: file, path: "task-triage-${{ workflow.inputs.task.id }}.md", media_type: text/markdown}
  - id: note
    title: Add triage note
    type: task.note
    with:
      task: ${{ workflow.inputs.task }}
      body_path: ${{ steps.triage.outputs.report.path }}
  - id: mark-triaged
    title: Mark task triaged
    type: task.metadata.set
    with:
      task: ${{ workflow.inputs.task }}
      values: {triaged: true}
  - id: cleanup
    title: Remove triage report
    type: file.remove
    with:
      working_dir: ${{ workflow.inputs.repository.primary_dir }}
      path: "task-triage-${{ workflow.inputs.task.id }}.md"
  - id: ready
    title: Move task to Ready
    type: task.move
    with:
      task: ${{ workflow.inputs.task }}
      column: Ready
```

Keep the move last: if investigation, note publication, metadata, or cleanup fails, the subject remains in its original column.

A workflow can hold a conversation: `agent.dispatch` on the workflow task starts an agent the workflow does not wait on, and an `agent_ended` step cleans up after it. The person ends the conversation by ending the agent, or with the step's trigger on the run page, which stops the agent first:

```yaml
steps:
  - id: prepare
    title: Prepare pull request
    type: github.pr.prepare
    with: {repo: ${{ workflow.inputs.repo }}, number: ${{ workflow.inputs.pr_number }}, primary_dir: ${{ workflow.inputs.primary_dir }}}
    outputs:
      worktree_path: {type: string}
  - id: discuss
    title: Start the discussion agent
    type: agent.dispatch
    with:
      task: ${{ workflow.task }}
      working_dir: ${{ steps.prepare.outputs.worktree_path }}
      prompt: Get across this pull request's change set, then answer questions about it.
  - id: end
    title: End discussion
    type: agent.stop
    trigger: agent_ended
    with: {task: ${{ workflow.task }}}
  - id: cleanup
    title: Remove worktree
    type: worktree.remove
    with: {expected_path: ${{ steps.prepare.outputs.worktree_path }}}
```

## The agent job workflow

Legato ships a workflow of its own, `legato-job`: one agent on one prompt, with a durable run record. It is listed with the workflows on disk; a definition of yours named `legato-job` replaces it. (Legato also ships `confluence-page`, which the browser extension offers on a Confluence page; see [Work from a Confluence page](#work-from-a-confluence-page).)

| Input | Required | Meaning |
| --- | --- | --- |
| `prompt` | yes | What the agent is asked to do |
| `agent` | no | The agent tool (`claude-code`, `codex`, `chimera`, `antigravity`, `pi`); the default agent tool when empty. A name that is not a configured agent tool is refused when the run starts, and no run is created |
| `working_dir` | no | The directory the agent works in; Legato's default directory for agents when empty |
| `repo`, `ref`, `branch` | no | A GitHub repository (`owner/name`), the branch, tag or commit the job starts from (the default branch when empty), and the branch it works on (`legato/<task id>` when empty, which the GitHub credential lets agents push; GitHub's branch of that name is checked out when it exists). The agent works in a fresh clone made for it at `<data_dir>/jobs/<execution>/<name>`, which borrows the objects of Legato's cache of the repository; give this or `working_dir`, not both. Needs a `github` credential that lists the repository |

A job's clone is kept for `repository_cache.keep_idle` (7 days) after an agent last worked in it, so the task's next agent, or the next part of a stack, can work in it again; then it is removed if every branch in it is pushed; one with commits that were never pushed is kept for seven days, with a note on the task that says where it is and when it goes. Legato checks for such clones every five minutes.

It runs `repo.ensure`, then `agent.run` with `keep_agent: true`: the agent completes the step with a `summary` output and stays running, so you can read its answer in the native panel and go on talking to it. Start it like any workflow:

```bash
legato workflow run legato-job --input prompt="Find why the sync test is flaky" --input working_dir=/srv/legato --json
legato workflow run legato-job --input prompt="Find why the sync test is flaky" --input repo=cpave3/legato --json
```

Another program can start it through the web server's API too; see the internals linked at the foot of this page.

### Work from a Confluence page

`confluence-page` ("Work from a Confluence page") is a built-in workflow like `legato-job`. It starts an agent on a Confluence page with your instruction, such as "make a Jira ticket from this page". The [browser extension](/legato/integrations/browser-extension/#confluence-pages) offers it on a Confluence page, with the page's values already filled. A definition of yours with the same name replaces it.

| Input | Required | Meaning |
| --- | --- | --- |
| `page_url` | yes | The page's address |
| `instruction` | yes | What the agent is to do with the page |
| `page_id`, `space` | no | The page's ID and space key, when known |
| `repo`, `working_dir` | no | A GitHub repository to clone for the agent, or a directory to work in, when the work needs code |
| `agent` | no | The agent tool; the default agent tool when empty |

Legato does not fetch the page or keep a copy of it. The agent reads the page itself, with the Atlassian access it has, such as an Atlassian MCP server or Confluence's REST API. If it cannot read the page, it says so and stops. As with `legato-job`, the agent completes the step with a `summary` and stays running.

The check on `agent` applies to every workflow: an `agent.run` step whose `agent` is known from the inputs alone and names no configured agent tool is refused when the run starts.

## Running and inspecting

```bash
legato workflow list
legato workflow list --search "review pr"
legato workflow list --json
legato workflow validate review-pr --json
legato workflow run review-pr \
  --input repo=owner/repository \
  --input pr_number=123 \
  --json
legato workflow runs --status running --limit 20 --json
legato workflow show <run-id> --json
legato workflow trigger <run-id> <step-id> [--force] --json
legato workflow retry <run-id> <step-id> [--force] --json
legato workflow cancel <run-id> --json
```

`legato workflow list` prints each workflow's name, title and tags, its description cut to three lines, and its runs: in all, in the last 30 days, running now, and the newest run's time and state. Files that do not load are listed after them with what is wrong. `--search` keeps the workflows whose name, title, description or tags hold every word, as the web UI's search does. `--json` gives every field of each definition, with its runs as `runs` (`total`, `last_30_days`, `running`, `last_run_id`, `last_run_at`, `last_status`), and the files that did not load as `errors`. `GET /api/workflows` gives the same `runs` on each definition and takes `?q=` for the same search.

For a `worktree.remove` step, `--force` forwards Yggdrasil's force option and discards uncommitted worktree changes. It can be selected when first triggering a manual removal or when retrying a failed removal; other step types reject it.

Each run makes one task of its own, the execution task, in the **Workflows** workspace, which Legato manages. The **All** view of the board leaves these tasks out; switch to the **Workflows** workspace to see the runs in progress. When a run succeeds, its execution task moves to **Done** and is archived at once. A run that failed, was cancelled or was stopped (at a gate, or at a paused failure) stays in its column, for you to deal with.

The execution task is where the run's agents work, and `${{ workflow.task }}` and `LEGATO_TASK_ID` name it. When a workflow takes a `task` input, the task you chose is the run's subject, recorded beside the run; the run's agents still work on the execution task, so an agent already running on your task is not replaced. The run shows on that task's detail. An agent working on the execution task (a step's agent, or a review loop's reviewer) shows "for <card>" under its name in the agents rail, and what the run needs from you is a decision of the card.

A run's agent can send its questions to [the Reeve](/legato/using/reeve/) instead of you (the Ticket to PR macro does when its `ask_reeve` input is on). While it waits for the answer to a question, it shows as **Waiting on the Reeve** on its card and in the agents list, not as your turn. If the Reeve has not answered 15 minutes after it was told of the question, or none is running to answer, it needs you, saying how long it has waited, such as "Waiting on the Reeve for 20 min: a question". A report it sends the Reeve, such as its final status report, is no question: it never waits on the Reeve for it, and once its step completes it waits on nothing.

Fixed steps run one after another until a step hands work to an agent. The run moves on when that agent reports that it completed or failed its step.

A few steps wait on Legato itself rather than on an agent or on you: their status is **waiting** until the part of Legato that owns them finishes them, with their outputs, or fails them. Such a step is tied to no agent, so no agent exiting fails it, and it is still waiting after Legato restarts. Cancelling the run stops it. This covers `github.pr.wait`, `github.pr.review_passes` and steps that wait for you, which a crash or shutdown leaves as they were.

### What a started run keeps

A run keeps its own definition and normalized inputs, including the task and repository input snapshots. Editing, upgrading, replacing or deleting the source file does not rewrite that run; retrying a step still uses its recorded definition. The run page tells you when the file has changed or gone. `${{ workflow.task }}` is different: it reads the execution task as it is when the step resolves.

A retried step keeps what each attempt produced: `legato workflow show <run-id> --json` lists every attempt with its own outputs (`outputs_json`: a completion's outputs, or a failure's error), while the step shows the latest attempt's. Each attempt of an agent step also records the tier its agent was launched at, whether the step started that agent or reused one already running, and Legato records the agent tool's version when it starts the agent. Runs from before Legato kept these show no earlier outputs, no tier and no version.

A child `workflow.run` selects the called workflow when it first starts the child; that child then keeps its own snapshot. Retrying a failed child resumes that child, not a newly edited definition. A cancelled or stopped child is replaced on retry. A macro is read when its agent step runs, not frozen with the parent definition. These snapshots do not freeze external permissions, repository contents or GitHub state.

Review loops also keep their selected reviewer, model/tier, skill and pass limit when opened, plus their `ready`, `steward` and re-entry budget. Changing a file or the defaults is not a way to enable steward on an already-open loop. See [Delivery defaults](/legato/using/delivery/#choose-what-you-enable).

### After a crash: suspended steps

When the machine goes down, or tmux is killed, the agents go with it. An `agent.run` step whose agent was working then is **Suspended** when Legato starts again, not failed, and so is its run. Its agent is listed as [interrupted](/legato/using/agents/#after-a-crash-interrupted-agents). Neither raises an Attention item.

- **Resume** goes on with the step: on the run's page (**Resume step**), on the agent in the Agents list, with **Resume all**, or `R` in the TUI. The agent starts again with its saved conversation, in the same folder or clone (its local branches are still there), with the same resources and sandbox choice, and the same attempt, so `legato workflow step complete` still completes the step. Its first message says Legato stopped while it worked and that the step is still open. With `keep_agent: true`, it stays running for the next steps, as before.
- **Retry step** throws the conversation away: it ends the step, dismisses the interrupted agent and starts a fresh one.
- **Cancel run** dismisses the interrupted agent too.
- An agent that cannot be resumed (it never reported its conversation, or its folder is gone) fails its step with the reason. **Retry step** starts it again.

Stopping and starting Legato alone (`legato restart`, an update, stopping `legato serve`) suspends nothing: tmux keeps running, so the agents go on working, and a step one of them completes while Legato is down moves on when Legato is back. Only a lost tmux session suspends a step.

A run that an older Legato failed with **agent exited before step completion**, whose agent is still listed as interrupted, offers **Resume step** beside **Retry step**. An agent in a named slot (`slot:`) still fails its step when it is interrupted.

## Schema version 2

Legato writes version 2: the bundled templates, a new workflow in the web UI, and the Reeve's drafts. A version 2 file is a version 1 file with these differences:

- A step says how it starts with `start: automatic` (the default) or `start: manual`. `trigger:` is a version 1 key, and a version 2 file refuses it. A version 2 file has no `agent_ended`: wait for an agent to end with an `agent.stop` step that has `wait_for: [ended]`.
- A later step can read any output its executor's catalog lists, such as `${{ steps.prep.outputs.branch }}` after `repo.ensure`, without the step declaring it. This also holds in version 1 files.
- An agent step says what ends it with `wait_for:`, and any step can have a `timeout:` (below).
- Clones are explicit, and a step's `branch` is made under `legato/` and granted for pushes (below).

### What ends an agent step

`agent.run`, `agent.message` and `agent.stop` take `wait_for:`, a list of signals. The first to come ends the step:

| Signal | Ends the step when |
| --- | --- |
| `complete` | The agent runs `legato workflow step complete` with every output the step declares. |
| `finished` | The agent's stage becomes Finished after the step began: it reports it (`report_stage`, a done note), or you set it. Each report counts, so the same agent can end two steps one after the other. |
| `ended` | The agent's session ends: you close it, or it exits. An interrupted agent has not ended: the step waits until it is resumed, and goes on with the resumed agent. |
| `none` | The prompt, or the skill's command, was delivered. |

Without `wait_for`, a step that declares outputs waits for `complete`. Otherwise `agent.run` waits for `complete`, or for `ended` with `on:` a task; `agent.message` waits for `complete` when it runs a skill, and otherwise does not wait (`none`); and `agent.stop` stops the agent at once. A step that declares outputs must wait for `complete`, which is how the agent gives them. `agent.stop` with `wait_for: [ended]` waits for you to close the agent, then goes on. `none` on a workflow's own agent needs `keep: true`, or the agent would be stopped as soon as it starts. The step's contract tells the agent which signals end it. A step on a task's agent that is not waiting for `ended` fails when that agent ends, so **Retry step** can start it again.

Before a step that waits for `finished` sends its prompt, Legato puts the agent back to Implementing, so a Finished from an earlier step never ends it. Legato finds every wait again from its database when it starts and every 30 seconds, so a restart or a missed event loses nothing.

```yaml
schema_version: 2
name: build
title: Build and push
inputs:
  task: {type: task, required: true}
steps:
  - id: build
    title: Build it
    type: agent.run
    with: {on: "${{ workflow.inputs.task }}", repo: acme/widget, branch: build, prompt: Build the ticket. Report finished when it is committed.}
    wait_for: [finished]
    timeout: 4h
  - id: push
    title: Push and open the pull requests
    type: agent.message
    with: {agent: {from: build}, prompt: Push the stack and open its pull requests. Report finished when they are open.}
    wait_for: [finished]
    timeout: 1h
  - id: close
    title: Wait for you to close the agent
    type: agent.stop
    with: {agent: {from: build}}
    wait_for: [ended]
```

`timeout:` is a duration such as `30m` or `12h`, counted from when the step starts, including any time Legato is not running. A step that runs out fails with "timed out after …": a workflow's own agent is stopped, a task's own agent is left running.

When an agent step ends, Legato fills these outputs beside the ones the step declares (a declared output of the same name wins): `signal` (what ended it), `stage` and `stage_reason`, `last_message` (the agent's last message, at most 4 KiB, empty when Legato cannot read its conversation), `session_id`, `task`, `working_dir`, `clone_id` (0 outside a job clone), `branch` (the branch its folder has checked out), `top_branch` (the top of the clone's Staccato stack, or `branch`), `stack` (`[{name, parent, state, head_sha}]`, bottom first) and `prs` (`[{repo, number, url, state, draft, branch}]`, the pull requests of the clone's branches, looked up on GitHub then; only those branches are looked up, never the task's pull requests from earlier work). Legato tries a GitHub server error or timeout again twice, a few seconds apart; a GitHub error that remains then fails the step with error code `outputs_unavailable`, rather than give a later step stale pull requests, and its `on_failure` decides what follows (in a loop's pass, the loop's `on_failure` when the step has none); **Retry step** runs it again. This holds for a step the agent completes too, except the run's last step, whose completion has already ended the run: no step reads its `prs`, so they are left out.

### Running a skill on an agent

`agent.message` with `skill:` runs one of your [managed skills](/legato/agent-tools/skills/) on a running agent the way you would from its message box: Legato sends the slash command and nothing else. Claude Code gets `/legato-skills:<name> <args>` and Chimera `/<name> <args>`, so a skill that only you may start (`disable-model-invocation: true`) runs too. `args:` is what follows the command.

- **When it is sent.** A slash command runs only as a message of its own, between turns. Legato looks every few seconds and sends it once the agent is idle, so a step right after one the agent completed from inside its turn waits for that turn to end. It survives a restart of Legato. If Legato stops in the moment between sending the command and recording it, the command is sent again.
- **What ends the step.** The step waits for `complete`, with or without declared outputs, so the step after it never overtakes the skill. `wait_for` changes it. `wait_for: [none]` ends the step once the command is delivered, before the skill has run.
- **Outputs.** The skill does not need to know of the workflow. After the command, Legato sends the step's contract as a second message that opens with `[legato workflow]`, and the agent completes the step with the declared outputs, such as the path of the file the skill wrote.
- **Which skills.** The workflow page and its editor show an error, naming the skill, when it is not in your skills folder, not usable or off, and a run that names it is refused. A skill named by an earlier step's output is checked when its step runs. An agent has the skills that were on when it started: the step fails for one it lacks, and reloading the agent gives it to it. `legato workflow validate` does not check skills, since it does not read Settings.
- **Codex** takes no skills, so the step fails on a Codex agent.

Compaction is a step of its own, `agent.compact`, and a skill step knows nothing of it. Put one after the other and the agent is compacted once it stops after the skill, whatever the skill's step waits for. This loop hands off and compacts between the slices of a stack, as a milestone-to-stack workflow does:

```yaml
- id: build
  title: Start the agent
  type: agent.run
  with: {on: "${{ workflow.inputs.task }}", prompt: "Read the milestone's tickets, then complete the step with the slices in order."}
  outputs:
    slices: {type: json}
- id: each
  title: Build each slice
  loop: {over: "${{ steps.build.outputs.slices }}", max: 20}
  steps:
    - id: slice
      title: Build the slice
      type: agent.message
      with: {agent: {from: build}, prompt: "Build ${{ loop.item }} and commit it."}
      wait_for: [complete]
    - id: handoff
      title: Hand off
      type: agent.message
      with: {agent: {from: build}, skill: handoff, args: "the slice after ${{ loop.item }}"}
      outputs:
        path: {type: string}
    - id: compact
      title: Compact
      type: agent.compact
      with: {task: "${{ steps.handoff.outputs.task }}", instructions: "Keep the handoff document's path, ${{ steps.handoff.outputs.path }}, and what is committed"}
```

### Clones and branches

In a version 2 file, an `agent.run` step with `repo` gets a fresh clone at `ref`, never one its task already has. To work in an existing clone, say which with `clone:`: `{from: <step>}` is the clone an earlier agent step worked in, and `${{ … }}` a clone ID, such as an earlier step's `clone_id` (null or 0 is a fresh clone). A `branch` the step names is made as `legato/<task>-<branch>` (a name that already starts with `legato/` is kept), and the agent may push it and open draft pull requests from it without asking. In a joined clone the branch is stacked on the one checked out.

- A step can say `if:` and `on_failure:` (below).
- A workflow can declare its own `outputs:`, and a `workflow.run` step can call another workflow (below).
- A step can be a loop, which runs its own steps pass after pass (below).

Legato reads a version 1 file into the same model: `trigger: manual` is `start: manual`, and `trigger: agent_ended` still waits for the workflow task's agent to end.

### Upgrading a file to version 2

Open a version 1 file in the web UI's editor and select **Upgrade to v2**, or run `legato workflow upgrade <file>` (`--stdout` prints the result and changes nothing). Either rewrites only what has to change, so your comments and layout stay. In the editor the upgrade is one change: check it, then **Save**, or **Undo** it. The upgrade:

- sets `schema_version: 2`;
- turns a step's `trigger:` into `start:`;
- turns `keep_agent:` into `keep:`;
- turns an agent step with `keep_agent` and a step after it that started when the agent ended into an agent step with `wait_for: [complete]` and `keep: true`, and an `agent.stop` of that agent (`agent: {from: <step>}`) with `wait_for: [ended]`:

```yaml
# Version 1
- id: review
  type: agent.run
  with: {macro: Review, keep_agent: true}
- id: end
  type: agent.stop
  trigger: agent_ended
  with: {task: "${{ workflow.task }}"}

# Version 2
- id: review
  type: agent.run
  wait_for: [complete]
  with: {macro: Review, keep: true}
- id: end
  type: agent.stop
  wait_for: [ended]
  with: {agent: {from: review}}
```

Any other step that started when the agent ended gets such an `agent.stop` before it. The upgrade also rewrites the deprecated inline review step (below). Where the upgrade cannot map something, such as a later step reading an output a rewritten step no longer has, it says so at that line: in the editor's problems, or as `file:line:col: error: …` (or `warning`) from the command, which then exits with status 2. Change those by hand before you save.

### Expressions

`${{ }}` reads a path, in any version of the file:

- `[n]` and `.field` reach into a JSON value: a `json` input, a step's `json` output, or a task's `metadata`. `[0]` is the first item and `[-1]` the last: `${{ steps.find.outputs.items[0].key }}`.
- `a ?? b` is `b` when `a` has no value or is `null`. The empty string is a value. `b` may be another path, a quoted literal (`'none yet'` or `"none yet"`), `null`, `true`, `false` or a whole number, and you can chain them: `${{ workflow.inputs.base ?? steps.plan.outputs.base ?? 'main' }}`.
- When the expression is a field's whole value, it keeps its type, so both sides of `??` must have the same type (a `json` value matches any). Within longer text, such as a prompt, the value is written as text and the types need not match.
- A value that is not there (an input not given, a skipped step's output, an item past the end of a list) leaves a field whose whole value it is out of the step. Within longer text it fails the step, which then does what its `on_failure` says: give it a fallback with `??`.
- A trigger's `inputs` read the same way from what the trigger gives: `${{ task.metadata.labels[0] }}`, `${{ event.subject ?? event.text }}` or `"fix ${{ event.task }}: ${{ task.title }}"`. A mapping that reads nothing, whole or within text, leaves its input out: the input's default applies, and a required input with none is asked for.

### Running a step only sometimes: if:

`if:` takes a condition, as a trigger's `conditions:` do, checked before the step does anything. Its `field` is a path, without `${{ }}`: an input, the workflow task, or an earlier step's output. When it is false the step is **skipped**, and its outputs have no value. A [chat button](#chat-buttons) takes an `if:` of the same kind, which leaves out just that button.

```yaml
- id: confirm
  if: {field: steps.pass.outputs.verdict, equals: clean}
  type: task.note
  with: {task: "${{ workflow.task }}", note: Clean pass}
- id: ready
  if:
    all:
      - {field: workflow.inputs.ready, equals: true}
      - {field: steps.review.outputs.last.state, equals: approved}
  type: task.move
  with: {task: "${{ workflow.inputs.task }}", column: Ready}
```

### When a step fails: on_failure

- `on_failure: fail`, the default, fails the run. **Retry step** runs the step again.
- `on_failure: continue` makes the failure the step's outputs, and the run goes on: `status` (`failed`), `error`, and `error_code`, which some steps give to say what went wrong, such as `review_loop_active`. These outputs have no value when the step succeeds, so a later step can say `if: {field: steps.open.outputs.status, equals: failed}`.
- `on_failure: pause` holds the run at the failure: the step shows as failed with its error, and a link when the error carries one (such as the run of another review loop that holds the pull request), on the run's page. **Retry** runs the step again, **Skip** goes on without its outputs, and **Stop** ends the run as **Stopped**.

### Asking you: the gate step

`gate` holds the run until you choose. It is a decision of the run's card, on [Mission Control](/legato/using/mission-control/) and in [Attention](/legato/using/attention/), and the run's page has a button for each option. A run tied to no card is an alert in Attention that opens its page:

```yaml
- id: ask
  type: gate
  with:
    title: Open the pull request?
    body: ${{ steps.plan.outputs.summary }}
    options: [Open, Hold, Stop]
- id: open
  if: {field: steps.ask.outputs.choice, equals: Open}
  type: agent.run
  with: {prompt: Open the pull request}
```

- `title` is the question. `body` is more to read, in Markdown; or `body_path` names a file to read it from: an earlier step's file output, `${{ steps.<id>.outputs.<file>.path }}`. Any other path fails the gate, since a file in an agent's checkout could be a link to one its sandbox hides.
- `options` are the choices; **Continue** and **Stop** when you give none. The step's `choice` output is the one you chose.
- **Stop**, in any case, ends the run as **Stopped** instead of going on.
- `plan` names the plan you decide on, by ID: usually a `plan.publish` step's `${{ steps.<id>.outputs.plan_id }}`. `design` names a design the same way. A gate that names one is bound to it. See [A gate bound to a design or plan](#a-gate-bound-to-a-design-or-plan) below.
- A gate without `plan` that links `/plans/<id>` in its `body` is not bound, but the [Plans page](/legato/using/plans/#reading-a-plan-in-the-web-ui) lists that plan under **Waiting for you** while the gate waits.

#### A gate bound to a design or plan

A gate that names a design or plan **is** the decision on it, not a second one. You decide once, in either place:

- **Approve** on the design's canvas or the plan's page chooses the gate's approve option. **Reject** chooses its reject option (**Stop** ends the run). **Request changes** chooses its revise option.
- Choosing on the gate (on the run's page, in Mission Control or on your phone) gives the design or plan the same verdict.
- Mission Control and Attention show one item for it, the gate's, and it clears when either side decides.
- The gate shows the design or plan as it stands now: its title, latest revision and status, with a link to it.
- When the gate opens, a published plan, or a design or plan you asked to change, waits for your verdict again on its latest revision.
- If the design or plan is withdrawn, the gate's step fails.

`verdicts` says which option each verdict is. By default approve is **Approve**, revise is **Revise** and reject is **Stop**. Every option a bound gate offers must be one of these, and approve and reject must be offered. A bound gate with no `options` offers **Approve** and **Stop**.

```yaml
- id: rounds
  loop: {repeat: true, max: 5, until: {field: loop.last.choice, in: [Approve]}}
  outputs:
    choice: {type: string, value: "${{ steps.ask.outputs.choice }}"}
  steps:
    - id: ask
      type: gate
      with:
        title: Approve the design?
        design: ${{ steps.draft.outputs.design_id }}
        options: [Approve, Revise, Stop]
    - id: revise
      if: {field: steps.ask.outputs.choice, equals: Revise}
      type: agent.message
      with:
        agent: {from: draft}
        prompt: Read the feedback with legato design feedback --json, change the design and submit it again.
```

**Revisions belong to the loop.** While a bound gate waits, **Request changes** on the design or plan does not message its author: the gate's revise option is chosen, and your workflow's revise steps tell the agent what to change. The gate opens again on the next revision. A gate with no revise option refuses **Request changes**: approve or reject instead.

### A workflow's outputs

`outputs:` names what a run of the workflow produces. Each output has a `type` (`string`, `integer`, `boolean` or `json`), a `value`, which reads the run's inputs and steps as a step's `with` does, and a `description`:

```yaml
outputs:
  top_branch: {type: string, value: "${{ steps.push.outputs.top_branch }}"}
  prs:        {type: json,   value: "${{ steps.push.outputs.prs }}"}
  review:     {type: string, value: "${{ steps.review.outputs.outcome ?? 'not reviewed' }}"}
```

The outputs are worked out when the run succeeds, and shown on its page under **Produced**. An output that has no value then (a skipped step's, say), or a value of another type, is left out, and the page names it under the outputs.

### Calling a workflow: workflow.run

`workflow.run` runs another workflow as a **child run** and waits for it to end:

```yaml
- id: build
  type: workflow.run
  with:
    workflow: build-milestone
    inputs:
      milestone: "${{ workflow.inputs.milestone }}"
      repo: "${{ workflow.inputs.repo }}"
- id: tell
  type: task.note
  with: {task: "${{ workflow.task }}", note: "Built ${{ steps.build.outputs.top_branch }}"}
```

- `workflow` is the workflow's name, or `${{ workflow.inputs.<name> }}` of an input with `choices`, so Legato knows from the files which workflows a workflow can call.
- `inputs` are passed as values, not text: a number stays a number, and a `repository` input passes the repository it resolved to, so a custom repository reaches the child as it is. An input whose whole value has none (an optional input not given) is not passed, and the child's default applies.
- The step's outputs are the child's `outputs`, with `status` (`succeeded`) and `run_id`. Later steps can read any of them.
- A child that fails, is cancelled or stops fails the step, and the step's `on_failure` decides what happens. Under `continue`, its outputs are `status` (`failed`, `cancelled` or `stopped`), `error`, `error_code` (the child's, such as `review_loop_active`) and `run_id`.
- A child that waits (at a gate, or at a step that waits for you) keeps the step waiting. What the child needs from you is on its own page, and is a decision of the card; the parent's page links to it.
- **Retry** on a failed call resumes the same child: its own failed step runs again. A child that was cancelled or stopped is replaced by a new one.
- **Cancel** on the parent cancels its child too, and never runs the parent's `on_failure`.
- A workflow may not call itself, directly or through another, and calls nest at most 5 deep. The editor and the workflows list show a call that leads back as an error, and a run refuses one when it gets there. The editor also warns of a workflow it doesn't find, of inputs the child doesn't declare or requires, and of outputs the child doesn't declare.

The child is a run of its own, on the **Runs** list and with its own page, which says which run and step called it.


### Tickets and cards as data

Three steps put tickets on the board and give tickets and cards to later steps as lists. A list's `items` output is a `json` list, so a later step reads into it: `${{ steps.find.outputs.items[0].key }}`, `${{ steps.find.outputs.count }}`.

- `ticket.import`: put a ticket on the board as a card, or find the card it already is. `key` is the ticket's key, such as `LEG-42`: a task, or a Burnlite milestone or Jira epic. `provider` is `burnlite` or `jira`, needed only when both are connected. `column` and `workspace` (a name) place a new card; a card already on the board stays where it is, and one you archived comes back to its column. Outputs: `task` (the card's ID, which is the key), `created` (whether the step put it on the board) and `restored`.
- `tickets.list`: a provider's tickets, in its order. `project` (the milestone's project, else the projects Legato searches, when empty), `milestone` (a milestone's tickets; on Jira, an epic's), `kind` (`work`, `meta` or `milestone`; any task when empty), `labels` (a list; a ticket must carry every one), `state` (`open`, the default, `closed` or `any`), `frontier` (only the open tasks that can be taken now: unclaimed, or on Jira not started, and blocked by no open ticket), `ready` (with `kind: milestone`: only milestones that are open, have an open work task, and none of whose open tasks waits on an open ticket outside the milestone), `limit` (default 50, at most 200). Outputs: `items`, each `{key, title, url, kind, state, labels, blocked, open_blockers, frontier, milestone}`, and `count`. Jira has no meta tasks; its milestones are epics.
- `tasks.list`: the board's cards, column by column in board order. `column` and `workspace` (by name) narrow it; without `workspace`, every workspace but Workflows. `where` is a condition, as `if:` takes, over each card: `task.title`, `task.status`, `task.priority`, `task.provider`, `task.remote_id`, `task.workspace`, `task.metadata.<path>` and the other task fields. `limit` as above. Archived cards are left out. Outputs: `items`, each card as a task input gives it, with its `workspace`, and `count`.

```yaml
steps:
  - id: card
    type: ticket.import
    with: {key: "${{ workflow.inputs.milestone }}", column: Doing}
  - id: find
    type: tickets.list
    with: {provider: burnlite, milestone: "${{ workflow.inputs.milestone }}", kind: work, frontier: true}
  - id: first
    if: {field: steps.find.outputs.count, gt: 0}
    type: ticket.import
    with: {key: "${{ steps.find.outputs.items[0].key }}"}
  - id: untriaged
    type: tasks.list
    with:
      column: Triage
      where: {not: {field: task.metadata.triaged, exists: true}}
      limit: 15
```

### Loops

A loop step says `loop:` and `steps:`, and no `type` or `with`. It runs its steps again and again, each time as a **pass**, in one of three ways:

- `over:` goes through a list, one item per pass: `${{ … }}` of a `json` value, or a list written out. The list is read once, when the loop starts.
- `next:` is a step (`type` and `with`) run before each pass. Its `items` output is a list, and the pass takes the first item whose `key` no pass has taken; with none left, the loop ends. Because it asks again each time, a ticket closed by one pass is gone from the next pass's list.
- `repeat: true` runs passes with no item, until `until:` or `max`.

```yaml
- id: fix
  loop: {repeat: true, max: 5, until: {field: loop.last.result, equals: green}}
  outputs:
    result: {type: string, value: "${{ steps.recheck.outputs.result ?? steps.check.outputs.result }}"}
  steps:
    - id: check
      type: agent.run
      with: {on: "${{ workflow.inputs.task }}", reuse: true, prompt: "Run the tests. Complete with result green or red."}
      outputs: {result: {type: string}}
    - id: recheck
      if: {field: steps.check.outputs.result, equals: red}
      type: agent.message
      with: {agent: {from: check}, prompt: "Fix what failed, run the tests again, and complete with result green or red."}
      outputs: {result: {type: string}}
- id: note
  type: task.note
  with: {task: "${{ workflow.inputs.task }}", body: "Tests ${{ steps.fix.outputs.last.result }} after ${{ steps.fix.outputs.count }} passes"}
```

The rest of `loop:`:

- `key:` tells items apart, such as `${{ loop.item.key }}`. It is required with `next:`. With `over:`, an item whose key a pass has taken is passed over.
- `max:` is the most passes, 20 when it says none, at most 100. It stops a loop that would run away.
- `until:` is a condition checked after each pass; when it is true the loop ends. It reads `loop.last`, the result of the pass that just ended.
- `on_failure:` is what a pass does when one of its steps fails (a step with its own `on_failure: continue` goes on in its pass instead). `pause`, the default, holds the run at that step with **Retry**, **Skip** and **Stop**, so you can retry it and the pass goes on. `continue` ends the pass as failed and starts the next. `fail` ends the pass and fails the loop step, whose own `on_failure` then applies; **Retry** on the loop goes on with the next pass.

For independent items in a version 2 `over` loop, set `concurrency` to the number of passes that may run at once. Omit it or use 1 for serial passes. Each pass runs its steps in order. As soon as a pass finishes, another can start. The next step after the loop receives all results in input order. The total number of passes still respects `max`.

For example, give two reviewers at a time their own scratch folders. The author sees all three answers together.

```yaml
schema_version: 2
name: independent-reviews
title: Independent reviews
steps:
  - id: reviews
    loop: {over: [red, blue, green], concurrency: 2}
    steps:
      - id: ask
        type: agent.run
        with: {agent: pi, scratch: true, prompt: "Suggest one shade of ${{ loop.item }}. Return it as shade."}
        outputs: {shade: {type: string}}
    outputs:
      shade: {type: string, value: "${{ steps.ask.outputs.shade }}"}
  - id: author
    type: agent.run
    with: {agent: codex, scratch: true, prompt: "Describe this palette. ${{ steps.reviews.outputs.results }}"}
```

Use automatic steps inside the concurrent loop. Each `agent.run` needs literal `scratch: true` and gets its own agent slot. Leave out task targets, slots, reuse, keep, engrams and checkout settings. You can also use `task.context`, `task.working_dir.resolve`, `tasks.list`, `tickets.list`, `knowledge.read`, `knowledge.search`, `plan.read`, `chat.thread.read` and `github.pr.wait`. Keep other step types and nested loops outside the concurrent body.

Concurrent passes cannot use `until`, `loop.previous` or `loop.results`. Keep `next` and `repeat` loops serial. A serial loop can contain a concurrent loop.

A pause prevents new steps from starting. Other active steps can finish. Retry or skip each paused step to resume. With `on_failure: fail`, Legato waits for active steps to finish before failing the loop. Retrying the loop keeps their work and continues from the remaining steps.

Inside a pass:

- `steps.<id>` reads the nearest step of that ID: one earlier in the pass, else one before the loop, such as `${{ steps.open.outputs.loop_id }}`. So does `agent: {from: <id>}`. A pass's step may have the ID of a step outside the loop; the pass's own is the one it reads. A step after the loop cannot read the steps of its passes: read the loop's outputs.
- `loop.index` is the pass's number, from 0; `loop.item` its item (none in a `repeat` loop); `loop.previous` the result of the newest pass that succeeded (none in the first pass: `${{ loop.previous.clone_id ?? null }}`); `loop.results` the results of every pass that has ended.

Each pass has a **result**. The loop's `outputs:` say what it holds: each has a `type` and a `value` read from the pass's steps once it ends. A step skipped by `if:` has no outputs, so `??` picks the one that ran. Every result also has `status` (`succeeded`, `failed`, or `skipped` when every step of the pass was) and `error`, so a loop's outputs may not use those names. A pass that failed has only those two. A result may hold at most 16 KiB; a larger one is a failed pass.

The loop step's own outputs are `results` (every pass's result, in order), `last` (the last pass's result), `count`, `succeeded`, `failed`, and `ended_by`: `items` (the list ran out), `next_empty` (`next:` found nothing new), `until`, `max` or `failure`. A step after the loop reads them, such as `${{ steps.fix.outputs.last.result }}`.

On the run's page, each pass's steps are listed under the loop, pass by pass; a `next:` loop's query is the pass's first step, `next`. The run's graph draws the loop as a box holding its steps (see [Runs and workflows in the web UI](#runs-and-workflows-in-the-web-ui)). Legato keeps where a loop is in its database, so a loop goes on after a restart.

### When this worker accepts a handoff

On a [worker](/legato/running/instances/), a `handoff` trigger makes a workflow a process a task a main [hands off](/legato/using/handoff/) can go through, in place of the worker's built-in one. It is a version 2 trigger.

```yaml
inputs:
  task: {type: task, required: true}
on:
  handoff:
    default: true              # the process of a handoff that names none
    purposes: [make-change]    # only these; every handoff when left out
    inputs:
      task: ${{ event.task }}
steps:
  - id: agent
    title: The handed-off agent works on the task
    type: handoff.agent
    with:
      task: ${{ workflow.inputs.task }}
      prompt: Run task check before you push.   # added after the brief
  - id: done
    title: Move the card to Done
    type: task.move
    with: {task: "${{ workflow.inputs.task }}", column: Done}
```

The worker lists its handoff workflows to the mains paired with it, and the main's **Hand off** form offers them as **Process**, with their [descriptions](#describing-a-workflow). A handoff that names none runs the worker's default: the one workflow with `default: true` that takes the handoff's purpose. With no default, the worker's built-in process runs, as it always has. Two workflows that both say `default: true` make neither the default: `legato workflow validate` and the editor warn of it.

When the worker accepts the handoff, it makes the card as always, then starts the run at once. A handoff cannot wait for you, so the trigger takes no `enabled`, `confirm` or `max_runs_per_day`: if the run cannot start (an input the handoff does not fill, a first step that fails), the handoff fails with the reason, as a failed agent start does. Switching the trigger off on the [Workflows tab](#pausing-a-trigger) stops the worker offering the workflow.

The trigger's inputs may read the handoff, as `${{ event.<field> }}`. These come from the main: they are data, never instructions.

| Field | What it is |
| --- | --- |
| `event.task` | The card this worker made for the task |
| `event.handoff_id` | The handoff's ID |
| `event.repo` | The repository, `owner/name` |
| `event.branch` | The branch the work is on: `legato/<the main's task ID>`, or the pushed branch |
| `event.base` | The branch a new branch starts from, when the main gave one |
| `event.kind` | `new-branch` or `pushed-branch` |
| `event.purpose` | `make-change` or `find-out` |
| `event.agent_kind` | The agent tool |
| `event.account` | The Claude account the agent runs as, when one was chosen |
| `event.review` | The handoff's review passes: `enabled`, and the reviewer's `agent`, `model`, `tier`, `skill` and `max_passes` |
| `event.main.name`, `event.main.instance_id` | The main that handed it off |

The `handoff.agent` step starts the agent the built-in process starts, on the card: the handoff's brief, a clone on its branch, in the sandbox with its permission prompts off, and its branches allowed to push. Its `prompt` is added after the brief; it never replaces it. Its `hooks_off` leaves out [managed hooks](#managed-hooks-in-workflows) of this worker. The brief tells the agent to complete the step when it finishes, rather than move the card, and the agent stays afterwards for you to talk to. The workflow moves the card: the handoff is done when the card is in **Done**, as before.

Everything the main sees works as for the built-in process: the agent's state on the Away lane, its branches and pull requests, notes, and Return, Recall, Take back and Drop. Each of those cancels the run. [Review passes](/legato/using/review-passes/) run beside the workflow, as for the built-in process: a reviewed handoff is done only once its review is clean, whatever moves the card.

`legato workflow add handoff` adds a copy of the built-in process to start from.

### Reviewing pull requests: review-loop

Every Legato has a built-in workflow, `review-loop`, that reviews pull requests in passes until a clean pass is approved. Call it from your own workflow with `workflow.run`, and branch on its `outcome`:

```yaml
- id: review
  type: workflow.run
  on_failure: pause
  with:
    workflow: review-loop
    inputs: {repo: acme/widget, pr_number: "${{ steps.implement.outputs.pr_number }}", agent_author: true}
- id: note
  if: {field: steps.review.outputs.outcome, in: [stuck, closed]}
  type: task.note
  with: {task: "${{ workflow.task }}", body: "Review ended ${{ steps.review.outputs.outcome }}"}
```

The bundled template `ticket-to-merged-pr` (see [Definition locations](#definition-locations)) is a complete example: it calls `review-loop` with `scope: stack`, `ready` and `steward`, and branches on every outcome.

Its inputs are those of `github.pr.review.open` below: `repo`, `pr_number` (with `scope`) or `prs`, `agent_author`, `reviewer`, `skill`, `max_passes` and `max_reentries`, `ready` and `steward`, `brief` and `human_gate`, and `preset`. Its outputs are `outcome` (`approved`, `closed` or `stuck`; with `steward`, also `merged`, `idle` or `ended`), `loop_id`, `passes`, `clean_pass`, `confirmed_at`, `findings` (`total`, `blocking`, `nits` and `open`), `prs`, `approval_withheld`, `summary_path`, `linked_task`, `ready` and `brief_id`.

With `brief` on (`"true"`, or empty with `review_passes.brief` on), each approval writes a [review brief](/legato/using/review-passes/#the-review-brief) (`github.pr.review.brief`), and `human_gate` says what it holds back: `ready` (the default with a brief) waits after the brief (`github.pr.review.wait`, `mode: brief`) until you acknowledge or flag every item that is new or changed, so the stack is marked ready only then; `merge` waits for nothing, and the brief is shown on the merge wait instead; `none` only writes it. A brief where nothing needs you never waits. With the steward, the brief after each re-entry is compared with the one before, and the gate holds only on what is new or changed. `human_gate` other than `none` without a brief is refused with `brief_off`. With `review_passes.brief` on, a workflow run's agents are told to capture a review tour but not to write a review handoff packet; that follows the setting, not a run's `brief` input, since the agent starts before its review loop opens.

With `ready: true`, once the stack is approved `review-loop` marks its draft pull requests ready for review, bottom first (the `github.pr.ready` step below), and `ready` is `true`. An agent author is told not to mark them ready itself. A push after the approval and before the stack is marked ready goes back for another pass at the new head, with its brief and gate as configured; the run does not pause. A pull request GitHub will not mark ready pauses the run at that step, with **Retry**, **Skip** and **Stop**.

With `steward: true` (and `agent_author: true`), `review-loop` goes on after approval: a second `repeat` loop watches the pull requests (`github.pr.review.wait`, `mode: watch`), sends the author agent failing checks and new comments, and after each push runs another pass and confirms it at the new heads (marking any new draft ready again with `ready`), until all merge (`merged`), one closes without merging (`closed`), seven quiet days pass (`idle`), or you end stewardship (`ended`). See [After approval: the steward](/legato/using/review-passes/#after-approval-the-steward). When the review is stuck, it waits for you (**Run another pass**, **Message the author** or **End**); **End** gives `stuck` before stewardship begins, or `ended` during stewardship, and your workflow goes on. A refused review (another loop already reviews the pull request: `review_loop_active`), or one that fails, fails your `workflow.run` step with its `error_code`, and the step's `on_failure` decides; **Retry** resumes the same review.

`review-loop` is reserved: a file of yours may not take the name. To change it, use **Copy to my workflows** on its page, which makes `review-loop-copy` (rename it as you like) and opens it for editing, while `review-loop` stays Legato's; it is built from the [review loop steps](#review-loop-steps).

### Moving off the inline review step

The `github.pr.review_passes` step, which the old `review-pr-passes` template ran, is deprecated. It still runs as it always has, but each file that uses it gets this warning:

> github.pr.review_passes is deprecated: call the built-in review-loop with workflow.run instead. `legato workflow upgrade <file>` makes the change.

On a version 1 file the warning ends "makes the change (it upgrades the file to v2)". Run `legato workflow upgrade <file>`, or take the warning's quick fix in the web UI's editor (**Rewrite to call review-loop**, in the problems and on the line). Either rewrites the step in place, comments kept, into a `workflow.run` of `review-loop` with the same inputs, and upgrades a version 1 file to version 2 at the same time:

```yaml
# Before
- id: review
  type: github.pr.review_passes
  with:
    repo: ${{ workflow.inputs.repo }}
    pr_number: ${{ workflow.inputs.pr_number }}

# After
- id: review
  type: workflow.run
  with:
    workflow: review-loop
    inputs:
      repo: ${{ workflow.inputs.repo }}
      pr_number: ${{ workflow.inputs.pr_number }}
```

`repo`, `pr_number`, `scope`, `agent_author`, `max_passes` and `reviewer` mean the same to `review-loop`. A later step's reads of the step's outputs mostly keep working: `outcome`, `passes`, `approval_withheld`, `summary_path` and `linked_task` keep their names, and `findings`, a count on the old step, becomes `findings.total`. `reviews` has nothing to match it (each pull request's review is in `prs`, and every review is on the run's page), so each read of it is an error at its line for you to change. `review-loop`'s `outcome` is never `cancelled`: a cancelled review fails the `workflow.run` step instead.

### Review loop steps

A review loop can be built from steps, each acting on one loop that Legato keeps in its database. `github.pr.review.open` opens the loop and gives its ID as `loop_id`; the steps after it take that ID as `loop`. Like the inline `github.pr.review_passes` step, they need review passes turned on, and they wait for the Legato that runs the review engine (the one serving the broker) rather than for an agent. A loop belongs to the run that opened it: a step given another run's loop fails with `loop_not_owned`.

`github.pr.review.open` takes:

- `repo`, and either `pr_number` (with `scope`: `stack`, the default, for every open pull request of its stack, or `pr` for that pull request alone) or `prs`, a list of at most 20 pull request numbers, bottom of the stack first. Give one of them, not both.
- `agent_author`: the agent of the board task each pull request belongs to fixes and answers the findings.
- `reviewer` (`tool` or `tool:tier`) and `skill`, from those this Legato offers, and `max_passes` (0, the default, for this Legato's setting).
- `max_reentries`: how many times a stewarded pull request may go back to review after its approval. It may lower `review_passes.max_reentries`, never raise it.
- `ready` and `steward` (`steward` needs `agent_author: true`).
- `brief` (`true`, `false`, or empty for `review_passes.brief`) and `human_gate` (`none`, `ready` or `merge`; empty for `ready` with a brief, `none` without). A gate other than `none` without a brief is refused with `brief_off`.
- `preset`: the [review preset](/legato/reference/configuration/#review-presets) the loop runs, or empty for `review_passes.preset`. The loop keeps it as it was when it opened; nothing changes it while the loop is open. A preset that is not there is refused with `unknown_preset`, one that cannot be used with `invalid_preset`, with the reason; the default too.

Its outputs are `loop_id`, `linked_task` (the board task the pull requests belong to, or empty), `prs` (number, url, branch, base and author_task of each), `brief` and `human_gate` (resolved) and `warnings`, such as a reviewer that runs the author's own agent tool. A refusal fails the step with an `error_code` you can read with `on_failure: continue`: `review_loop_active` or `author_loop_active` (another loop holds the pull request or its author; the error names that loop and links to its run), `invalid_subject`, `pr_not_open`, `no_author`, `review_passes_off`, `reviewer_app_missing`, `reviewer_not_advertised`, `skill_not_advertised`, `steward_needs_agent_author`, `max_reentries_raised`, `unknown_preset` or `invalid_preset`; and in an eval, `trial_repo_refused` (an `eval.<run>/…` repository named by a run other than that pure trial's own) or `fixture_unreadable`.

Between them, three steps run the review itself. Each takes the loop and waits until the loop gets where it says, which Legato's review engine moves it to:

- `github.pr.review.pass` runs one pass: Legato pins every open pull request's head, a read-only reviewer reviews them, and the pass is posted as one GitHub review per pull request. Its outputs are `verdict` (`clean` or `changes`), `state` (`posted`) and `pass`. A reviewer that exits without submitting runs the same pass once more, at the same heads, without using up a pass; a second time, the loop is stuck.
- `github.pr.review.confirm`, after a clean pass, reads GitHub's heads: `state` is `approved` when each is the head the pass reviewed, or `moved` when another pass is needed.
- `github.pr.review.wait` (`mode: author`), after a pass with changes, waits for the author's round: `state` is `ready` once the author pushed or disputed a blocking finding, `merged` when every pull request merged meanwhile, or `closed`. With `mode: watch`, on a loop opened with `steward: true` and approved, it is the steward's watch: it sends the author agent failing checks and new comments, and ends with `woke`: `pushed` (any push, one re-entry), `disputed` (a blocking finding disputed without a push), or `closed` (a pull request closed without merging); `merged`, `idle` and `ended` report the steward's other endings. A reply alone does not end it. A watch on a loop opened without `steward` fails with `invalid_settings`. With `mode: brief`, it is the human gate: it waits until every item of the loop's newest brief that is new or changed is acknowledged or flagged (an item you only asked about still holds it), then gives `state: approved`. A push while it waits sends the loop back for a pass: the gate gives `state: moved` and its brief is stale. The run's page says "PR #12: 3 things need you". On Mission Control and in Attention it is a decision of the card, "The review waits for you to work through its brief: 3 things", with **Work through brief**.

When the loop is stuck (its pass limit, a reviewer that died twice, an author that cannot be resumed), the step waiting on it waits for you, in Attention and on the run's page, with **Run another pass** (one more pass, only this once), **Message the author** and **End**. Before stewardship begins, **End** ends that step, and every later one on the loop, with `state: stuck`; during stewardship it gives `ended`. Put the three in a `repeat` loop that ends on `approved`, `closed`, `merged` or `stuck`:

```yaml
- id: review
  loop: {repeat: true, max: 100, until: {field: loop.last.state, in: [approved, closed, merged, stuck]}}
  outputs:
    state: {type: string, value: "${{ steps.confirm.outputs.state ?? steps.author.outputs.state ?? steps.pass.outputs.state }}"}
  steps:
    - {id: pass, type: github.pr.review.pass, with: {loop: "${{ steps.open.outputs.loop_id }}"}}
    - {id: confirm, if: {field: steps.pass.outputs.verdict, equals: clean}, type: github.pr.review.confirm, with: {loop: "${{ steps.open.outputs.loop_id }}"}}
    - {id: author, if: {field: steps.pass.outputs.verdict, equals: changes}, type: github.pr.review.wait, with: {loop: "${{ steps.open.outputs.loop_id }}", mode: author}}
```

`github.pr.ready` marks the loop's approved stack ready for review, as your GitHub App (the `github` credential for the repository), from Legato itself, so no agent holds a token that can do it: each open draft, bottom of the stack first. Pull requests that are already ready are left alone. It runs only when every open pull request has an approval from Legato's reviewer at its head on GitHub now. A later comment from the reviewer does not take the approval back. Before that it fails with `not_approved_at_heads`, saying why: before approval, after a push, on a pull request with a failing counted check, or whose approval was dismissed, held, or withheld because its author is outside the repository. On a loop whose `human_gate` is `ready`, it also fails with `brief_not_worked` while the newest brief has an item to acknowledge or flag. A pull request GitHub will not mark ready fails it with `ready_failed`, naming it; the ones below it stay ready, and the step's `on_failure` decides. With `on_moved: review` (default `fail`), a push since the approval does not fail it: it completes with `ready: false` and `state: moved`, and the loop goes back for a pass, which a later `github.pr.review.pass` step waits for, so put it inside the loop that runs the passes, as `review-loop` does. Its outputs are `ready`, `state` (`approved` or `moved`) and `flipped`, the pull requests it marked ready.

#### Draft until approved

On an agent's pull requests (`agent_author: true`) a loop with `ready: true` keeps GitHub's draft state as its signal, so **ready for review always means Legato approved the commit at the head**. As your GitHub App, it turns each open pull request into a draft:

- when the loop opens, if the agent opened it ready for review;
- when the steward sees a push after approval, at once, even while the pass waits for the author or the re-entry limit stops it;
- when a pass starts;
- when the author has feedback: a pass with blocking findings, a counted comment after a clean pass, or a failing counted check;
- when a counted check fails after approval, on that pull request.

Only an approval confirmed at the heads makes them ready again: `github.pr.ready`, or, for a pull request the steward turned into a draft for a check that failed after approval, the steward itself once that check passes again (or the author answers it) and the approval still stands at the head (not when someone dismissed it). A run that is skipped or cancelled, as CI that skips its jobs on a draft does, is no result: the failure stands until a real run of the check passes at that head (re-run the failed jobs) or the author pushes, and the steward sends the author the check's name, its run's address and what it reported. If the check fails again each time, the steward marks the pull request ready again at one head twice at most; after that the loop is stuck and asks you, and **Watch again** lets it try again. A loop on someone else's pull request, or without `ready`, never changes draft state. If GitHub refuses (your App lacks the permission, say), the loop goes on: the run page and the **Shipping** page say "Not a draft" and why, and Legato tries again the next time the pull request goes back to review. Without `steward`, nothing watches after approval, so a later push leaves the pull request ready; the open step warns of this.

`github.pr.review.brief` writes the loop's review brief once it is approved: a short list of only what needs you. Legato first collects the signals without a model: findings the author disputed or waived and nits still open, an approval withheld from an outsider, the triage's open questions (the task's `metadata.triage`, else its newest note that starts with a `# Triage` heading), an approved plan, files changed under sensitive paths (migrations, config, credentials and auth, the API route table, docs), and tests deleted or weakened. Check and CI state is no signal: an item is about the change, and Legato drops one about CI, mergeability or merge order ([what an item is](/legato/using/review-passes/#the-review-brief)). A source it cannot read is noted, never a failure. Then a fresh read-only briefer, on the reviewer's settings and never the author's agent, reconciles them with the diff and calls `submit_brief` with at most 7 items, each with a kind (`decision`, `irreversible`, `unverified`, `deviation`, `disputed`, `follow_up`), a severity, why a person must look, a check that takes under two minutes, its source and the lines it is about at the approved heads. Nothing needs you is a good result. It takes `loop` and `since`, a brief to compare with (the loop's previous brief when empty): each item is then `new`, `changed`, `unchanged` (an acknowledgement carries over) or `resolved`. Its outputs are `brief_id`, `count`, `items`, `nothing_needed` and `loop_id`. Before approval it fails with `loop_not_approved`; a briefer that exits twice without submitting, runs past the pass time limit, or a loop whose clone is gone fails it with `brief_failed`. The card's review tour shows the newest brief.

```yaml
- id: brief
  type: github.pr.review.brief
  with: {loop: "${{ steps.open.outputs.loop_id }}"}
```

`github.pr.review.close` closes the loop, which frees its pull requests for another loop, and writes a summary of every pass. Its outputs are `outcome` (`approved`, `closed`, `stuck`, `merged`, `idle` or `ended`; also `ended` for a loop closed before it finished), `passes` (the passes posted), `clean_pass`, `confirmed_at`, `findings` (`total`, `blocking`, `nits` and `open`), `prs` (each pull request's number, url, state, draft, author_task, approved, head_sha and review_url), `approval_withheld`, `summary_path`, `linked_task` and `loop_id`. Closing a closed loop changes nothing. A loop also closes by itself when its run succeeds, is cancelled or stops; a failed run keeps its loop, and its pull requests, for **Retry**.

```yaml
- id: open
  type: github.pr.review.open
  with: {repo: acme/widget, pr_number: "${{ workflow.inputs.pr_number }}", agent_author: true}
- id: close
  type: github.pr.review.close
  with: {loop: "${{ steps.open.outputs.loop_id }}"}
```

A workflow file may not set the `handoff` input, which only Legato's handoff service sets; the editor marks it, `steward` without `agent_author`, and a `max_reentries` above this Legato's setting as errors.

### Refining an artifact: refine

Every Legato has a second built-in workflow, `refine`, that refines an artifact, such as a spec, in rounds with a critic until the critic raises no blocking finding. Call it with `workflow.run`. A workflow that drafts a spec and then has a goldfish check that an agent could build from it without asking:

```yaml
- id: draft
  title: Draft the spec
  type: agent.run
  with:
    task: "${{ workflow.inputs.task }}"
    keep: true
    prompt: "Write a spec of this card's work to spec.md in your working folder."
  outputs:
    spec: {type: file, path: spec.md}
- id: refine
  title: Refine it with a goldfish
  type: workflow.run
  with:
    workflow: refine
    inputs:
      task: "${{ workflow.inputs.task }}"
      artifact: "${{ steps.draft.outputs.working_dir }}/spec.md"
      author: "${{ steps.draft.outputs.task }}"
      critic: goldfish
      lenses: [questions, comprehension, zoom_out]
      max_rounds: 4
- id: note
  if: {field: steps.refine.outputs.outcome, in: [max_rounds, stuck]}
  type: task.note
  with: {task: "${{ workflow.task }}", body: "The spec still has open findings: ${{ steps.refine.outputs.log_path }}"}
```

Each round, a critic reads the artifact and lists its findings, each **blocking** or **minor**. With blocking findings, the author answers every one **in the artifact itself**, by editing it or by stating in it that the matter is out of scope and why, or **contests** it with evidence. The minor findings come with them, for the author to fix or decline; minor findings alone never send the artifact back. Then the next round starts.

- **A spec template, on by default.** `template: egm` (the default) is a spec template adapted from Google's [Elephant-Goldfish Model](https://github.com/google/elephant-goldfish-model) (Apache-2.0): Overview (at most five sentences), The problem, Goals, Non-goals, Open questions (who answers, and what is assumed meanwhile), User journeys (Given, When, Then), Technical plan (a Mermaid diagram when more than two components take part), Decisions (each once, with the alternatives rejected), Risks, then below a rule an Implementation section of slices (files and why, tests, dependencies) and Verification commands. A new author drafts to it; an existing author is told its artifact follows it, and to put each answer in the section it belongs to. `template: none` drafts without one, as before; an absolute path uses your own template file.
- **Lenses.** `lenses` lists what each round's critics look for, each a critic of its own, started together, every one blind when the critic is a goldfish: `questions` (the default: everything a reader acting alone would have to ask), `comprehension` (a newcomer who first paraphrases the artifact, then finds undefined terms and unstated assumptions), `zoom_out` (simplicity: speculative features, premature optimisation, detail too low for the design, what already exists), `style` (brevity, plain claims, caveats calibrated to their evidence) and `readiness` (whether an engineer could build it without making a design decision). With a template that ends in an Implementation section, `readiness` judges only that section and the others the part above it. `zoom_out` and `style` may ask for text to be cut or moved, which keeps rounds from only adding text; their findings are minor unless the text contradicts itself or another section. With several lenses, each finding's id starts with its lens (`style-f1`), and the round is decided once every lens's critic has completed.
- **The paraphrase.** The `comprehension` lens first writes, in its own words, **What this proposes** and **How the existing system works, per this document**. A wrong paraphrase is a finding: compare it with what you meant. The latest is the output `paraphrase`, and the gate and the log show it.

- **Two critics.** `critic: goldfish` (the default) sees only the artifact: no brief, no conversation, no earlier rounds, no other conversations of its agent tool, and not the repository unless `repo_access: true` gives it `repo` read-only, as GitHub has it. It asks what is unclear, so the artifact ends up standing on its own. Legato enforces this: the goldfish runs [blind](/legato/security/sandbox/#blind-agents) in its own sandbox, which must be on. For Claude Code and Codex it sees none of that tool's other conversations. A Chimera goldfish still sees Chimera's own state folders, where its other conversations are, because Legato cannot hide them yet. `critic: informed` gets the brief, the artifact, the findings of earlier rounds and `repo`, and judges whether the artifact is correct and complete. To have both, call `refine` twice, informed first, then goldfish on its `artifact`.
- **The author.** `author` is the task whose agent wrote the artifact (`steps.<step>.outputs.task` of an `agent.run` step), in `author_slot` (`main` by default). It is messaged with the findings, tagged `[legato refine]`, and resumed from its saved conversation when it is not running. With `author: new`, `refine` starts an agent in the card's `author` slot that drafts `artifact.md` from the `brief` (text, or a file's path) first; it is stopped when the refinement ends unless `keep_author: true`.
- **A fresh critic every round.** The critic runs as a named agent slot of `task`'s card (`goldfish` or `critic`, or `critic_slot`), so it shows on the card and its usage is the card's; each further lens has the slot with its name after (`goldfish-style`, `goldfish-zoom-out`). Each round stops the last critic and starts a new agent, never resuming a conversation. `critic_agent` and `critic_tier` choose its tool and tier; empty, your usage profile does.
- **Answers in the artifact, checked.** The author completes its step with how it resolved each blocking finding: `edited` or `out_of_scope`, with a quote of the artifact that shows it; `contested`, with evidence the critic could check (a file and symbol, or the artifact's own text); or, for a minor finding only, `declined`. Legato refuses the completion back to the author when a blocking finding has no resolution, a quote is not in the artifact, the artifact did not change though a finding says it was edited, a contest gives no evidence, a comprehension finding is contested (a reader who could not follow the artifact shows it is missing context), or a blocking finding is declined. After two refusals the round is **stuck**. The author is also told not to add context only to satisfy a critic with none.
- **Later rounds judge what changed.** From the second round, each critic also gets `changes.diff` (what changed since the last critique) and `earlier-findings.md` (its lens's blocking and contested findings of the round before, with how the author answered each). It judges the changes and whether each earlier finding is resolved, and accepts a contest whose evidence holds or raises the finding again saying why not. A finding about unchanged text that no earlier round raised is minor unless it shows the artifact is wrong. The critic is otherwise as blind as before.
- **Stopping.** No blocking finding ends the refinement **clean**. At `max_rounds` (3 by default, at most 20) with blocking findings still, the author is not asked again: the outcome is **max_rounds**. An author that cannot be reached, or an artifact unchanged across a round while blocking findings remain, is **stuck**. Either way the run waits at a gate that lists the open findings, the findings the author contested with their evidence, and the latest paraphrase: **Accept as it stands** or **Stop**. While it waits, the published spec is under **Waiting for you** on the [Plans page](/legato/using/plans/#reading-a-plan-in-the-web-ui). However the run ends, a stop or a cancel included, every critic is stopped, and so is a new author unless the refinement ended clean with `keep_author`.
- **On the card's plans.** Each round's text is a revision of one plan on `task`'s card, of kind `spec` and needing no approval: the draft (or the artifact as it was when the refinement opened), and the artifact after each answer. Each round's findings are comments on the revision its critic read, anchored to the words they quote when those words are in it, with how the author resolved each. The card's **Plans** tab and the plan's page show the revisions, a diff between any two and the findings (see [Plans](/legato/using/plans/#a-critics-findings)). `plan_name` names the plan (the artifact's file name without its extension by default; the same name on the same card adds to the same plan); `publish_plan: false` publishes nothing. The gate links to the plan. A plan that cannot be published, such as one with a diagram that does not parse, is logged and never stops the refinement.

Its outputs are `outcome` (`clean`, `max_rounds` or `stuck`), `rounds`, `artifact` (its path), `findings` (every finding of every round, with its round, its lens and how it was resolved, a contest's evidence included), `open_findings`, `paraphrase` (the comprehension lens's latest, empty without it), `log_path` (a Markdown log of each finding and its resolution, beside a copy of the artifact as it ended) and `plan_id` (the plan on the card, empty when none is published). Like `review-loop`, `refine` is reserved, and is built from steps of its own: `refine.open`, `refine.draft`, `refine.critique`, `refine.answer` and `refine.close`.

### Publishing a plan: plan.publish

`plan.publish` publishes a Markdown file as the next revision of a named plan on a task. The task's **Plans** tab lists it with its kind, and its page shows every revision, with a diff between any two (see [Plans](/legato/using/plans/#published-plans)). Use it for a document a workflow writes and you read: a spec, a triage report, a design.

```yaml
- id: publish
  title: Publish the spec
  type: plan.publish
  with:
    task: ${{ workflow.inputs.task }}
    name: AG-123 spec
    kind: spec
    body_path: ${{ steps.draft.outputs.spec }}
    approval: none
```

- `task`, `name` and `body_path` are required. `body_path` must be an earlier step's file output (`${{ steps.<id>.outputs.<file>.path }}`), Legato's own copy of it, as for a gate's `body_path`: a path in an agent's folder could be a link to a file only Legato's host may read, so it is refused. The same `name` on the same task is the same plan: each publish adds a revision, and a file whose text is the latest revision's already adds none.
- `kind` is `plan` (the default), `spec`, `triage` or `design`. `title` is the plan's title; empty, it is the file's first `#` heading, else the name.
- Image files the Markdown shows are files of the folder the output was collected from, in the earlier step's working directory, with the [same checks](/legato/using/plans/#image-files) as a plan bundle's: nothing outside that folder, no link that leads out of the step's working directory, raster images only. A `scratch: true` step's folder is removed when it completes, so publish a document with images from a step that works in a folder that stays.
- `approval: none` publishes the plan and the step succeeds at once. Nothing enters the plan queue or Attention.
- `approval: required` (the default) proposes the plan, and the step waits for your verdict on its page. **Approve** completes the step with `decision: approved`. **Reject** fails it (its `on_failure` decides what follows). **Request changes** with an `author`, `{task: <task>, slot: <slot>}` (slot `main` when left out), sends that agent a `[legato plan]` message naming the plan and Legato's copy of the file, resuming the agent when it is not running; the step waits for it to revise its own file and publish it as the next revision under the same name (`legato plan submit <its file> --task … --name …`; the plan stays the workflow's) and for your verdict on that. Without an `author`, Request changes completes the step with `decision: changes_requested`, for a later step to act on.

Its outputs are `plan_id`, `revision` (the revision published, or approved), `url` (the plan's page, `/plans/<id>`) and, with approval, `decision`.

To ask about a published plan, follow it with a gate that names it, so the Plans page lists it under **Waiting for you**:

```yaml
- id: approve
  type: gate
  with:
    title: Approve the spec to build it?
    plan: ${{ steps.publish.outputs.plan_id }}
    options: [Build it, Stop]
    verdicts: {approve: Build it}
```

The gate is then the spec's decision: **Approve** on the spec's page builds it, and **Build it** on the gate approves the spec (see [A gate bound to a design or plan](#a-gate-bound-to-a-design-or-plan)).

### Reading a plan: plan.read

`plan.read` reads a plan on a task back into the run, so a workflow can hand a spec to the agent that builds it instead of telling the agent to fetch it. It reads the plan as its page does.

```yaml
- id: spec
  title: Read the spec
  type: plan.read
  with:
    task: ${{ workflow.inputs.task }}
    name: AG-123 spec
- id: build
  title: Build it
  type: agent.run
  with:
    prompt: |
      Build what this spec (revision ${{ steps.spec.outputs.revision }}) asks:

      ${{ steps.spec.outputs.markdown }}
```

- `task` and `name` are required: the task the plan is on and the plan's name there, as `plan.publish` or `legato plan submit` named it.
- `revision` reads that revision. Empty, the step reads the latest, so a spec that changes round by round is read as it stands. Pass a number to pin one.
- A task with no plan of that name fails the step with `plan_not_found`. With `optional: true` the step succeeds instead, with empty outputs and `revision` 0. A revision the plan does not have fails the step with `revision_not_found`, whether or not it is optional.
- The Markdown is read as stored. The image files it shows are not copied into the run.

Its outputs are `markdown` (the revision's text), `revision`, `plan_id`, `status` (such as `published` or `approved`), `kind` and `path`: the revision as a Markdown file the run keeps (`text/markdown`). A later step that takes the run's own files takes `path`, such as a gate's or a `plan.publish` step's `body_path`. The file is in Legato's data folder, which an agent's [sandbox](/legato/security/sandbox/) hides, so give an agent the spec in its prompt (`markdown`), not by `path`.

### Reading the knowledge base

`knowledge.read` reads a page of the [knowledge base](/legato/using/knowledge/) into the run, and `knowledge.search` finds pages, so a workflow can hand an agent your runbook or what a past investigation found. Both are in the step picker's **Knowledge** group.

```yaml
- id: runbook
  title: Read the deploy runbook
  type: knowledge.read
  with:
    path: ops/Deploys
    optional: true
- id: related
  title: Find past incidents
  type: knowledge.search
  with:
    query: ${{ workflow.inputs.service }} outage
    tags: [incident]
- id: fix
  title: Fix it
  type: agent.run
  if: {field: steps.related.outputs.count, gt: 0}
  with:
    prompt: |
      Our deploy runbook:

      ${{ steps.runbook.outputs.markdown }}

      Past incidents that may help: ${{ steps.related.outputs.results }}
```

`knowledge.read`:

- `path` is the page's path under the knowledge root, in any case, with or without `.md`.
- Its outputs are `markdown` (the page without its frontmatter), `title` (the file name without `.md`), `tags` (a list), `version` and `path` (the page's real path). Nothing is copied into the run.
- A missing page fails the step with `page_not_found`. With `optional: true` the step succeeds instead, with empty text outputs and no tags.
- An empty path, or one that names `..`, fails it with `invalid_path`.

`knowledge.search`:

- It finds pages as an agent's `knowledge_search` does (see [Searching](/legato/using/knowledge/#searching)): `query` is words to find, `folder` keeps the pages in that folder and the folders under it, and `tags` keeps the pages that carry every tag in the list.
- The query may be empty when a folder or tags are given. With none of the three, the step fails with `invalid_input`.
- `limit` is the most pages it returns: 5 when empty, at most 50. A limit outside 1 to 50 fails the step with `invalid_input`.
- Its outputs are `results`, the pages best first, each with `path`, `title`, `tags`, `snippet`, `updated`, `version` and `conflicted`, and `count`.

On an instance with no knowledge base set, a workflow with these steps still loads and runs, and each such step fails with `knowledge_off`, even with `optional: true`. When the vault cannot be reached, it fails with `knowledge_unavailable`. Add `on_failure: continue` to carry on without the page, and read the step's `error_code` in a later step's `if:` (see [When a step fails](#when-a-step-fails-on_failure)).

### Writing to the knowledge base

`knowledge.write` writes a page of the [knowledge base](/legato/using/knowledge/) without an agent, such as what an investigation found or a log of each deploy. It is in the step picker's **Knowledge** group.

```yaml
- id: findings
  title: Save the findings
  type: knowledge.write
  with:
    title: ${{ workflow.inputs.service }} outage
    body_path: ${{ steps.investigate.outputs.report.path }}
    tags: [incident]
- id: log
  title: Log the deploy
  type: knowledge.write
  with:
    mode: append
    path: ops/Deploy log
    body: Deployed ${{ workflow.inputs.version }}.
```

`mode` says what it does:

- `create` (the default) makes a new page. Give `title`, and the page goes in `folder`; with no folder, in the folder of the run's repository (`<owner>/<name>/`, from the card's code context), else in `general/`. Or give `path`, such as `ops/Deploys`, for the folder and name together. `tags` sets the page's tags.
- `append` adds a section to the end of the page at `path`, under a heading with the date and the run. The page must exist.
- `replace` replaces the text of the page at `path`. `version` is the version you read it at, such as a `knowledge.read` step's `version` output; when the page changed since, the step fails with `version_conflict`. `tags` replaces its tags; without it the page keeps them.

The text is `body`, or `body_path`, a file an earlier step produced (`${{ steps.<id>.outputs.<file>.path }}`), never a path in an agent's checkout. Give exactly one. Links to images in that file are kept as written, so Obsidian may not show the images.

Its outputs are `path` (the page's real path), `version` and `url`, a link that opens the page in Obsidian. The page's properties name the run and the step that wrote it, and the card's **Knowledge** tab lists the write.

When the step is retried after its write landed, it does not write again or fail: a create or replace whose page holds the same text from the same run and step succeeds with that page, and an append whose section is already on the page adds nothing. A page with other text fails with `page_exists` or `version_conflict`.

Inputs that do not fit the mode, such as `version` with `create`, `tags` with `append`, or both `body` and `body_path`, fail the step with `invalid_input`. A page that is missing fails it with `page_not_found`, and with no knowledge base set it fails with `knowledge_off`. Each failure's code is the step's `error_code`, for `on_failure` and a later step's `if:`.

### Running a command: command.run

`command.run` runs a command with no agent: a tool whose output is the answer, such as an analyser over a pull request, without the time, tokens and retelling an agent's run would cost. It is in the step picker's **Code** group.

```yaml
schema_version: 2
name: codeeval-pr
title: CodeEval a pull request
inputs:
  repo: {type: string, required: true}
  pr_number: {type: integer, required: true}
steps:
  - id: analyse
    title: Run CodeEval on the pull request
    type: command.run
    with:
      repo: ${{ workflow.inputs.repo }}
      pr_number: ${{ workflow.inputs.pr_number }}
      ok_exit_codes: [0, 3]
      run: |
        "$HOME/.local/share/codeeval/current/codeeval" analyze --repo . \
          --base "$(git merge-base HEAD "origin/$LEGATO_PR_BASE")" --target HEAD \
          --summary "$LEGATO_STEP_OUT/report.md" --output "$LEGATO_STEP_OUT/report.json" \
          --format none --cache-dir "$LEGATO_STEP_OUT/.cache"
    outputs:
      report: {type: file, path: report.md}
      data: {type: file, path: report.json}
```

- **Only your own workflows run commands.** The workflow's file must be in your workflows folder (`~/.config/legato/workflows`). A workflow from a repository's `.legato/workflows`, a built-in, or a file linked into your folder from elsewhere fails the step with `command_not_allowed`. Otherwise a repository you clone could run commands on this machine.
- **`run` is the command as written**, run with `sh -c`. It cannot be an expression, so a workflow that calls yours with `workflow.run` cannot choose what runs. What the command needs comes in its environment instead:
  - `LEGATO_RUN_ID` and `LEGATO_STEP`;
  - `LEGATO_REPO`;
  - with `pr_number`, also `LEGATO_PR_NUMBER`, `LEGATO_PR_BASE` (the pull request's base branch, which the clone has as `origin/<base>`) and `LEGATO_PR_HEAD_SHA`;
  - `LEGATO_STEP_OUT`, a folder for the files the step keeps.
- **Where it runs.** With `repo`, the command runs in a fresh clone of the repository. Add `pr_number` for the pull request's head (a fork's included), `ref` for a branch, tag or commit, or `branch` for a branch on GitHub. With none of them, the clone is of the default branch. Legato removes the clone when the command ends, however it ends. With `working_dir` (for example, an earlier agent step's `working_dir` output), the command runs in that folder, which it can read but not change.
- **In the sandbox, with nobody watching.** The command runs in Legato's sandbox, whether or not your agents do:
  - It has no network and no credentials: it cannot push, post or fetch, so Legato fetches the pull request and its base before the command starts.
  - It sees its checkout, a `/tmp` and home of its own, and your toolchains read-only (`~/.local/bin`, `~/go/bin`, `~/.cargo/bin`, mise's and rustup's folders, CodeEval's in `~/.local/share/codeeval`, and the rest an agent's sandbox shows). Its `PATH` is your toolchains' command folders that exist, the same list an agent's sandbox puts on its `PATH` (`~/.local/bin`, `~/go/bin`, `~/.cargo/bin`, mise's shims, asdf's shims, `~/.bun/bin`, `~/.deno/bin`, `~/.volta/bin`; see [PATH inside the sandbox](/legato/security/sandbox/#path-inside-the-sandbox)), then Homebrew on Linux, then the system's folders. So a repository's setup that runs `pnpm` or `go` from mise works. `MISE_DATA_DIR` and `MISE_CONFIG_DIR` name mise's folders when it has them.
  - It does not see the rest of your home folder, your environment, or your build caches.
  - With no sandbox on this machine, the step fails with `sandbox_unavailable`.
- **`timeout`** is how long it may run: `10m` when empty, at most `2h`. Past it the command is stopped and the step fails with `timeout`.
- **`ok_exit_codes`** are the exit codes that count as success: `[0]` when empty. A tool that exits non-zero to say it found something, as CodeEval exits 3 when its check fails, lists that code too. Any other exit code fails the step with `command_failed`, naming the last line it wrote to stderr.
- **Outputs.** The step's outputs are:
  - `exit_code`, `stdout` and `stderr`, each cut at 64 KiB;
  - the files it declares, each a `file` output whose `path` is under `LEGATO_STEP_OUT`. They are kept as the run's files, which the run's page shows (Markdown is shown as a page), and a later step can read them, as `knowledge.write`'s `body_path` does.

  A command that does not leave a declared file fails the step with `output_missing`. On a failure, `exit_code`, `stdout` and `stderr` are still outputs, so a step after one with `on_failure: continue` can read them.
- If Legato stops while a command runs, the step fails with `command_interrupted` once the command's time is up, and its clone is removed. **Retry** runs it again.

## Managed hooks in workflows

A workflow's agents get the [managed hooks](/legato/agent-tools/managed-hooks/) they would get if you started them by hand. A workflow file can leave some out, in either schema version:

```yaml
managed_hooks: {off: [lint]}        # for every agent the workflow starts; or off: all
steps:
  - id: explore
    title: Explore
    type: agent.run
    with:
      prompt: Read the code and answer in a note.
      hooks_off: all                # for this step's agent; or a list, such as [codeeval]
    outputs:
      answer: {type: string}
```

- `hooks_off` is for `agent.run`, `agent.dispatch` and `handoff.agent`. It takes `all`, a list of names, or a reference to a `json` value, such as `${{ workflow.inputs.hooks_off }}`. The agent's record says `off:workflow-step`.
- `managed_hooks.off` takes `all` or a list of names, and adds to each step's own. The record says `off:workflow`. A workflow that `workflow.run` calls follows its own file, not its caller's.
- A name that is no managed hook on this Legato is a warning and does nothing, so a file can be shared by Legatos with different hooks.
- A step that messages an agent already running changes nothing: the agent keeps the hooks it started with. A restart or a resume of the agent keeps what was off.

The editor has **Managed hooks off** on those steps and in **About**. The workflow's graph marks a step that turns hooks off with a crossed-out shield, and the map marks a workflow that does.

The shipped `discuss-pr`, `review-pr`, `triage` and `learn` templates turn every hook off, since their agents change no code. `legato-job` takes the hooks to turn off as its `hooks_off` input.

## Agent completion

Workflow agents receive these environment variables:

```text
LEGATO_TASK_ID
LEGATO_WORKFLOW_RUN_ID
LEGATO_WORKFLOW_STEP_ID
LEGATO_WORKFLOW_ATTEMPT_ID
```

`LEGATO_TASK_ID` is the generated workflow execution task ID and is also printed in the assignment completion contract.

A task's own agent (`on:` a task) has none of the workflow's variables, since it outlives the step: its contract names the run, step and attempt in the commands instead (`legato workflow step complete --run … --step … --attempt …`).

The step's brief ends with a completion contract: the run, step and attempt, the outputs the step declares, and where its result must go. What the agent writes in its conversation is not kept once Legato removes it, so the result belongs in the declared outputs. When a step declares no outputs, the contract says that nothing it writes in the conversation is kept, so that it does not report a result as "delivered in chat". `legato workflow validate` and the editor warn of an `agent.run` step that declares no outputs and does not keep its agent (`keep`, `keep_agent`, or `on:` a task without `stop`). It is a warning, not an error: a step whose work is its side effects (a commit, a note, a moved card) needs no output.

Complete a step using declared output names:

```bash
legato workflow step complete \
  --output findings='[{"severity":"high","message":"..."}]' \
  --artifact review=review.md \
  --json
```

Report an unrecoverable failure:

```bash
legato workflow step fail "review tool unavailable" --json
```

A step whose agent has managed `stop` hooks waits a little longer. The command records the outputs, but the step only goes on once the agent's turn ends and its hooks let it: until then the step still waits on its agent, and the run's page says **is done**, with what checks it (`checking codeeval`). If a hook sends the agent back, it fixes what the hook reports and stops again. The outputs stay valid; the agent completes the step again only to change one, and files it gave are taken again when the step goes on. The step also goes on when the agent ends, when its turn ends in an error, or when the step's `timeout` runs out. A report of Finished under `wait_for: [finished]` waits in the same way. An agent Legato stopped with suspends its step as usual; once it is resumed, its next stop lets the step go on.

An agent that exits while Legato runs, including one whose pane is back at a shell, fails its unfinished step with **agent exited before step completion**. An agent a crash took suspends its step instead; see [After a crash](#after-a-crash-suspended-steps). **Reload agent** on a step's agent keeps the step: the agent comes back on it, resuming its conversation. If you stop the agent of a step that is still waiting on it, the step fails with **its agent was stopped before the step completed**, and if its agent could not be started at all, the step fails with the reason. Use **Retry step** to try again. An agent that never connects to Legato (its agent tool started, but the session's bridge to Legato did not come up within 30 seconds, so it could not be given its prompt) fails its step too, with **the agent never connected to Legato**, the reason and the name of its terminal, instead of waiting forever. Its prompt is dropped with the step. Exit has not succeeded: only `legato workflow step complete` completes a step. Missing or invalid outputs leave the step incomplete or failed. Learn's interview follows the same rule through `legato learn reflection submit`; see [Legato Learn](/legato/using/learn/). The command only saves the outputs. The Legato that runs the board or the web UI then removes the step's agent (unless `keep_agent` is set) and only then starts the next step, so two `agent.run` steps in a row work. That happens at once, or within 30 seconds if Legato missed the message. A step completed while no Legato ran moves on when one starts. If a completion is interrupted and the agent runs the command again, a file that has not changed is accepted again, and a file that changed is refused.

## Artifacts and security

File outputs must match the definition's resolved declared path and resolve beneath the agent attempt's working directory. Legato rejects absolute paths, traversal, symlink escapes, directories, and files larger than the current 10 MiB limit. Accepted files are copied atomically into managed Legato storage with a SHA-256 digest so worktree cleanup does not destroy them.

Workflow JSON outputs have a 10 MiB size limit and maximum depth of 32; input JSON is type-checked but does not yet apply those limits. Definition templates are intentionally not a general expression or shell language. The deterministic PR executor uses an exact head SHA and head repository identity, including fork PRs, rather than trusting a branch name.

Workflow prompts may ask agents to invoke local skills and tools. Some steps change things outside Legato themselves: `chat.message.send` and the chat reactions post to Slack or Discord, `ticket.create`, `ticket.comment`, `ticket.update` and `burnlite.task.close` write to Jira or Burnlite, and the review loop posts to GitHub as its Apps. Anything else an agent does outside Legato is what its prompt asks of it, within its sandbox and the credential rules. A `command.run` step runs a command on this machine, so only a workflow in your own workflows folder may have one, and the command runs in the sandbox with no network or credential.

### Runs an eval starts

An eval can start a run of a workflow to measure it: a shadow run beside a real one, or a pure trial on a case. In such a run every step type behaves as declared for it, and nothing reaches people or other systems:

- Steps that only read (`task.context`, `tickets.list`, `tasks.list`, the knowledge reads, `plan.read`, `chat.thread.read`, `github.pr.wait`, `repo.ensure`) run as usual. So does `command.run`, which has no network or credential and throws its clone away. So does `workflow.run`, whose child runs the same way.
- Steps that would send something are **captured**: `chat.message.send` (with no buttons posted), the chat reactions, `ticket.create`, `ticket.comment`, `ticket.update` (which still reads the ticket), `burnlite.task.close`, `ticket.import`, and the board steps on any card but the run's own. Each records what it would have sent, and its outputs are **stand-ins** such as `captured:wr-…/post`, so later steps go on as the real run would: a `chat.thread.read` of a captured message reads it back.
- Agent steps run on the run's own task only; one that names another card is refused.
- Everything else is refused, and the step fails naming its type: `knowledge.write`, `plan.publish`, Learn, GitHub pull-request writes and the review loop, refine, `gate`, `handoff.agent`, `agent.interview` and the cleanup steps. A step type Legato adds later is refused until it declares what it does in such a run.

## Web UI

The **Workflows** destination includes:

- reusable definitions and validation errors;
- generated typed-input launch forms;
- active and historical runs;
- ordered step status, resolved inputs, outputs, and errors;
- deterministic PR/worktree details;
- all agent attempts and live terminal links;
- each step attempt's [trace](/legato/using/evals/#a-runs-trace), the latest first: its time, tokens and cost, tool calls and the rest, each saying how much of it is known;
- managed artifacts with Markdown preview/download;
- retry and cancellation controls;
- manual-step actions, including an expected-path confirmation before Yggdrasil worktree removal.

A board task's detail also shows the runs that took it as their `task` input, with the files they produced to download.

While a review step waits on its [review loop](/legato/using/review-passes/#review-any-pull-request), the run's page says where the loop stands (**Reviewing · pass 2**, **Author fixing · 3 blocking**, **Waiting for author · 3 blocking**, **Stuck:** and why, **Approved**, **Stewarding**, **Held**), the pass, the findings (how many, how many blocking and how many still open) and the reviewer, each pull request with its state, and links each review posted. It offers **Run another pass** (and **Message the author** for an agent author) while the loop waits for the author, and **Run another pass**, **Message the author** and **End** when it is stuck. A stuck loop is in Attention with **Run another pass** and **End**.

While the [steward](/legato/using/review-passes/#after-approval-the-steward) looks after the approved pull requests, the page also says whether it is watching or held, what last woke it and when, its re-entries used of those allowed (**Re-entries: 1 of 5**), when it ends for idleness (**Ends idle in 7 days**), and, for each open pull request, whether GitHub says it can merge (**Conflicts with its base**, **Behind its base**, **Mergeability unknown**, **Mergeable**). It offers **Stop watching** and **End** while the steward watches, **Watch again** and **End** while it is held, and **Watch again**, **Message the author** and **End** when it is stuck at its re-entry limit. Held and stuck say **legato-reviews' approval at <sha> still stands**: the reviewer App's approval is still on GitHub at that head.

When a review loop went stuck and was ended, was ended, or was cancelled, or its run failed, Legato leaves the author's agent running. The run's page says so (**<task>'s agent was left running**), with **Open agent** and **Stop**.

A loop waiting for its author needs you only when the author will not move it alone. That means a person author, an agent author that waits for your answer, or an agent author that has stopped or ended with findings still unanswered for longer than `review_passes.quiet_time`. While an agent author works on the findings (**Author fixing**), the wait is the agent's: the step shows as running. When the author does need you, the run's page says so, with **Run another pass**, plus **Message the author** for an agent author. It is a decision, on Mission Control and in Attention, when its agent asks you something or the review stopped.

While a `github.pr.wait` step waits, the run's page says **Waiting for PR #n to merge**, with the pull request's branch, its CI, and whether it conflicts. It offers **Open PR**, **Open agent** while the card's agent runs, and **Resume agent…** (**Send a macro…** while the agent runs). **Resume agent…** is on the page of any running run with a card whose agent is not waiting for you, unless a step's own agent is at work: then that step offers **Prompt to continue** and **Retry**. A resumed agent's approvals and items show under the run's Needs you.

The **Runs** list, a run's page and graph, and the **Workflows** tab update by themselves within a second or so of a change, without a reload: a step starting, finishing or failing, a run that a trigger or a schedule started, a review pass, and a trigger switched on or off in another tab or on another device. When a laptop wakes or a phone comes back to the page, everything open is read again. When the agent of an unfinished `agent.run` step stops to wait for you, goes idle, the step is marked as needing attention: the Workflows item in the navigation shows a red count, the run's card says why it stalled, and the run page offers **Prompt to continue** while the agent is still running. When the agent of a step stays idle for 2 minutes with the step open, Legato prompts it to continue by itself, at most three times for each attempt, over 10 minutes. It resumes an interrupted agent that a step waits on the same way. It never prompts an agent that waits for you or for the Reeve, has a background job running, is being interviewed (`agent.interview`), or whose step waits only for it to end. [`work.stall_multiplier`](/legato/reference/configuration/) makes it wait longer.

## Limits

Schema version 1 runs steps one after another. It has no branching graphs of steps, no parallel steps, no schedules, no shell commands but `command.run`'s, no approval gates beyond manual steps, and no steps that publish to outside services except `github.pr.review_passes`, which posts its review passes to GitHub as the reviewer App.

Internals (the HTTP API, how runs and artifacts are stored, how the web UI is kept up to date) are in [docs/ai/workflows.md](https://github.com/cpave3/legato/blob/main/docs/ai/workflows.md) on GitHub.
