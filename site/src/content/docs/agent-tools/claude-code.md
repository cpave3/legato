---
title: Claude Code
description: How Legato starts Claude Code, reports what it is doing on the board, and connects it to the web UI's native panel.
sidebar:
  order: 10
---

Legato starts Claude Code in a tmux session for a task, shows on the card whether it is working or needs you, and connects the session to Legato directly. With that connection you read and drive the conversation in the web UI's native panel, and you answer Claude Code's permission prompts and questions from Legato, your phone or the terminal.

Three parts make this work. Legato installs all of them by itself and loads them into every Claude Code session it starts:

- **The `legato-state` plugin**, which tells Legato what the session is doing. It sets the state on the card.
- **The Legato mod**, which gives the native panel and lets Legato send messages and answer prompts.
- **The `legato-tools` plugin**, which gives the agent [Legato's tools](/legato/agent-tools/mcp-tools/) while `agents.mcp.enabled` is on, as it is by default. It also lets the agent read images you paste for it without asking you.

## What the card shows

The `legato-state` plugin hooks Claude Code's `SessionStart`, `UserPromptSubmit`, `PostToolUse`, `PermissionRequest`, `Stop`, `StopFailure`, `PreCompact`, `PostCompact`, `SubagentStart`, `SubagentStop` and `SessionEnd` events and passes each to `legato agent hook claude-code`. For a permission request, a question and a failed request it also runs `legato agent bridge-hook claude-code`, which shows them in Legato's native panel and hands back your answer from there. A question or permission request that is open when Legato restarts comes back in the panel once Legato is running again; the terminal can answer it all the while. If Claude Code ever skips Legato's hooks (it says so in the session: "legato: its … hook was skipped"), `legato doctor` warns about it. `SubagentStart` and `SubagentStop` time each subagent for the task's [reports](/legato/using/reports/#sub-agents); they do not change the card. Legato writes the plugin again each time it starts, so it always matches the Legato that reads it. It does nothing in a `claude` that Legato did not start.

| Card | Meaning | Set by |
| --- | --- | --- |
| `⠹ running` (green) | Claude is working. | `UserPromptSubmit`, `PostToolUse`, a manual `/compact` |
| `◆ needs you` (amber) | Claude waits for you: a permission or a question. | `PermissionRequest` |
| `◐ background` (cyan) | The turn ended, but something it started still runs and will wake it: a background shell, a Monitor, a subagent, or a scheduled prompt (a session cron). | `Stop` |
| `○ idle` (dim) | The session is alive, and nothing will wake it but a message. | `Stop`, `SessionEnd` |
| `error` (red) | The turn stopped on an error, such as an API error or a rate limit. | `StopFailure` |

A card shows `ready for review` in place of `idle` when the agent marked its [review](/legato/using/reviews/) ready.

When the agent is in the background, Legato lists what still runs: the agents list and the web UI's ensemble say `background · 2 jobs` or `background · subagent: Explore: find the callers`, and `GET /api/agents` has it under `background_jobs`. When a job ends and wakes the agent, the card goes back to `running`.

A background subagent can start background subagents of its own, and those can start more. Legato follows every level. Each subagent is listed under the one that started it, and it says whether it is working, needs you, or is waiting on work it started. The agent stays in the background until the last of them ends. The summary counts them by what they do: `background · 3 sub-agents working · 1 job`. In the web UI, the agent's row, its tile, its header and its card in the graph show a line such as `7 sub-agents · 1 working · 6 waiting on shells`: how many there are, how many work, how many need you, and how many have ended their turn and wait on shells they started, such as a long test run. Click it to see their tree, with each subagent's shells listed under it. A foreground subagent, which its caller waits on, is not listed: its caller is working while it runs.

In the web UI's native panel, each background shell is a tile beside the subagents. It shows the shell's output as it prints, and its exit code when it ends. See [Web UI](/legato/using/web-ui/).

An asynchronously launched subagent stays running in the native panel until its own turn ends, even though its launch tool has already returned. This includes newer Claude Code versions whose `Agent` tool always runs asynchronously, without a background flag. When its turn ends while shells it started still run, its tile stays with the running ones and its card says *waiting on 3 shells*, listing them, until the last shell ends. Then it shows as done.
Stopping a child reports it as interrupted, not failed, both live and when you reopen the panel.

When a model request fails, the native panel shows Claude Code's explanation and keeps it in the conversation while that bridge remains running. You do not need to switch to the terminal to read it. Provider URLs are hidden in that explanation.

Claude Code tells no hook when you press Escape in the terminal or answer **No** to a permission prompt there. With the Legato mod loaded (`adapters.claude-code.native_bridge`, on by default), Legato sees the turn end and sets the card to `idle`. Without the mod, the card stays on `running` or `needs you` until the agent's next turn.

### Hooks you installed before

Earlier versions of Legato asked you to run `legato hooks install --tool claude-code`. Those scripts can be older than your Legato and report the wrong state, so Legato ignores them in a session the plugin reports for. To remove them, run the same command again, or `legato hooks uninstall --tool claude-code`, in the folder where you installed them (often your home folder). Both now remove Legato's scripts and leave your own hooks and settings as they are.

## How Legato starts Claude Code

When you start an agent on a task with `a` in the TUI or **Open agent** in the web UI, Legato opens a tmux session in the agent's folder and starts its own copy of `claude` in it, the one it keeps current and can roll back (see [Claude Code](/legato/running/updates/#claude-code); set `updates.claude.command` to use your own), with these additions:

- `--append-system-prompt` with Legato's launch prompt, when there is one: the role prompt of a [swarm](/legato/using/swarms/) conductor or worker, the [resources](/legato/agent-tools/resources/) you gave the agent, and notes for a fresh clone.
- Your `adapters.claude-code.launch_args`.
- `--model`, when the spawn names a model, such as `swarm.conductor.model` or `swarm.worker.model` for a swarm.
- The `launch_args` of a tier, when a swarm conductor picks one for a worker.

```yaml
adapters:
  claude-code:
    launch_args: ["--verbose"]
    tiers:
      small:
        description: Quick, narrow changes
        launch_args: ["--model", "claude-haiku-5-5"]
      large:
        description: Hard design work
        launch_args: ["--model", "claude-opus-5-5"]
```

A tier's arguments come after `launch_args`, so a tier's `--model` wins. See [Swarms](/legato/using/swarms/) for how a conductor picks tiers, and the [configuration reference](/legato/reference/configuration/) for every setting.

The session's environment holds `LEGATO_TASK_ID` and `LEGATO_EXECUTION_ID`, which the hooks and tools use, and `CLAUDE_CODE_PLUGIN_DIRS`, which loads the mod and the plugin. A `claude` that you start by hand in the same pane loads them too.

### The folder trust question

Claude Code asks whether you trust a folder the first time it starts there. An agent may have nobody at its terminal, so Legato answers for it: before it types `claude`, it marks the folder as trusted in `~/.claude.json`, as accepting the dialog does. If that fails, Legato logs why and Claude Code asks as usual.

## The native panel

With the mod loaded, the web UI shows a Claude Code agent in the same native panel it uses for Chimera and Codex, a few seconds after Claude Code starts. In the panel you can:

- Read the conversation as it streams, with a card for each tool call and subagent.
- Send a message. A message sent during a turn joins that turn when Claude next finishes a tool call, and shows in the conversation from then. If the turn ends first (Claude's last reply calls no tool, or you interrupt it), the message becomes Claude's next prompt. Either way Claude reads it once. `/name args` runs a slash command of the session.
- Run `!command` in the agent's folder. Its output goes to the session for the model's next request, and no turn starts.
- Interrupt the turn.
- Pick a model and a reasoning effort for this session only. Legato does not change Claude Code's saved defaults.
- See how full the context window is.

The terminal stays live beside the panel. Anything you do in the terminal shows in the panel, and the other way round.

### After you stop it in the terminal

When you press Escape in the terminal to stop Claude, Claude Code takes no more messages from other programs until a person types. Legato keeps to that:

- **Your next message starts it again.** Legato types what you write in the panel into the terminal for you, new lines and `/commands` included. A draft you left in the terminal's message box is put back afterwards.
- **Messages from other agents and from Legato are held.** The panel says "Held: this session was stopped. Your next message will start it again." and lists them, and the agent's work item says so too. They go to Claude in order once you have written, or typed anything in the terminal, and they are kept when Legato restarts.

If the terminal shows a menu or a dialog, your message is marked **not sent**, with the reason: finish what the terminal shows, then send it again. Interrupting from the panel does not hold messages.

### Permissions, plans and questions

When Claude Code asks for a permission, Legato raises it as an approval: in the web UI's rail, in [Attention](/legato/using/attention/), in the TUI (press `!`), and on your phone. Claude Code's own dialog stays open in the terminal. The first answer, from either side, settles it.

- **Permissions.** Allow, deny with a note for the agent, or take Claude Code's "don't ask again" choice when it offers one. Legato saves that choice where the terminal would.
- **Plans.** A plan from plan mode shows as Markdown. You approve it and pick how edits go afterwards: accept edits without asking, or ask before each edit.
- **Questions.** When Claude asks a question with options, the panel shows a card with the options, a box for your own answer, and **Dismiss**.

Some prompts are only in the terminal, such as a picker opened with `/resume` or `/model`, or a question or permission prompt from a session started before Legato's hooks were updated. When such a prompt is a numbered menu, the panel shows it as **Claude Code is asking in its terminal**, with a button for each option and a text field for **Type something.** Choosing one answers the terminal, from a phone too. A question with several tabs is walked one at a time, then **Submit answers**. The card stays until the terminal moves on, and says so if the terminal didn't take the answer. Anything else you answer in the terminal.

### Native decision security

Legato runs the full Claude bridge on the host. Its child in the agent's sandbox only relays commands; the operator key stays in private host state, never in the agent's environment, arguments or bridge lockfile. Native answers and reads, including live streams, need that key. Only event reports and permission waits are keyless. Reports remain untrusted; a fabricated event is not an authenticated operator decision.

Your terminal can still answer its actual dialog. With no viewer attached or an unavailable bridge, the request stays in the terminal; this does not allow keyless native answers. Refused native access raises a durable, high-urgency Attention incident. Dismissing it stays effective for that run and bridge generation despite repeated refusals.

If a mod reload replaces a relay that stopped without cleanup, its replacement waits up to 20 seconds for the old lease to expire. It does not take the bridge from a relay that is still running.

Start a new agent session for this boundary. Legato does not automatically restart agents or use an unprotected compatibility bridge. An unsandboxed agent runs as your OS user and can read private host state, so the key is not isolation from it. See [Sandbox](/legato/security/sandbox/#claude-codes-native-decisions).

### Turn the panel off

```yaml
adapters:
  claude-code:
    native_bridge: false
```

With `native_bridge: false`, Legato does not load the mod. Sessions are driven only through their terminal, and messages are typed into the pane. The hooks and Legato's tools still work. A session started before the change keeps what it had until you start it again.

In the web UI, **Downgrade to tmux** in the panel's menu shows one agent through its terminal. **Upgrade to native panel** connects it again while its session runs.

### Models in the selector

The model selector lists the session's own model and the models you name:

```yaml
adapters:
  claude-code:
    models:
      - claude-opus-5-5
      - claude-sonnet-5-5
      - claude-haiku-5-5
```

Use full model IDs, not aliases such as `sonnet`: the choice is applied to each request, where Claude Code no longer reads aliases. To use a model that is not listed, type `/model <id>` in the panel's message box. `/model default` goes back to the session's own model. Effort offers `low`, `medium`, `high`, `xhigh` and `max`.

The terminal's status line still shows the session's configured model. The panel shows the model the requests use.

## Compact the conversation

Type `/compact` in the panel, with focus words if you want them: `/compact keep the plan`. Legato asks Claude Code's own compaction to run, the one its `/compact` runs, and shows its progress and the context size before and after. Claude Code compacts only between turns, so Legato refuses while the agent works. See [Compacting an agent](/legato/using/agents/#compacting-an-agent).

The size after is the size before less what Claude Code's own estimate of the context lost. Claude Code's own figure for the compacted conversation leaves out the system prompt, the tools and the files it reads back in, so the next request would be much larger than it says.

## Resume a conversation

Legato saves the Claude Code session ID and folder of each task's agent. When you start an agent on a task that has a saved conversation, the web dialog and the TUI offer to resume it or start a new one. Resume types `claude --resume <id>` in the saved folder, and does not send the launch prompt again.

If Claude Code deleted the transcript, it says so in the terminal. Legato does not start a fresh conversation in its place: start a new session yourself.

**Reload agent** in the web UI, or `R` in the TUI's agents view, stops an agent and starts it again with the same folder and resources, resuming its conversation. Use it after you change plugins, MCP servers or hooks.

After a crash, an agent whose session is gone is kept as **Interrupted** and resumes the same way, from its saved conversation. See [After a crash: interrupted agents](/legato/using/agents/#after-a-crash-interrupted-agents).

## Skills

Each Claude Code agent gets the [skills](/legato/agent-tools/skills/) you turned on in Legato as a plugin named `legato-skills`, so a skill is called `legato-skills:<name>` and sits beside any skill of the same name in the project or in `~/.claude/skills`.

## Managed hooks

Each Claude Code agent gets the [managed hooks](/legato/agent-tools/managed-hooks/) that are on for it, beside the hooks of the project and of `~/.claude/settings.json`. Legato copies them for the agent when it starts and loads them as a plugin named `legato-hooks`, which runs each hook at the session's start and at the end of each turn. A hook's `pre_tool` and `post_tool` events do not run yet: the task gets a note saying so.

A hook that fails, takes too long or cannot start never stops the agent: Claude Code carries on as if it passed.

While an agent's managed `stop` hooks run, its card stays `running` and says what it waits on, such as `checking codeeval` (`hook_gate` in `GET /api/agents`). When a hook blocks the stop, the agent carries on working and you get no "finished" notification. You get exactly one, when a stop goes through: the hooks passed, failed, ran out of time, or [gave up](/legato/agent-tools/managed-hooks/#how-a-hook-answers) after blocking three times in a turn. The time the agent spends fixing what a hook reported counts as working in [reports](/legato/using/reports/).

If the repository's own `.claude/settings.json`, or your `~/.claude/settings.json`, already runs the same check, such as CodeEval's Stop hook, the agent runs it twice. Untick the hook when you start the agent, or send `hooks_off: [codeeval]`.

## Token usage in Manticore

With a `manticore:` block in the configuration, Legato loads a second mod, `legato-manticore`, into each Claude Code session. It reports the token counts of every model request to your Manticore instance, and never the prompt or the reply. It works with or without the native panel. See [Manticore](/legato/integrations/manticore/).

## Tool calls

With the native panel on, Legato records each tool call an agent makes: its name, when it started and ended, and whether it failed. It never keeps what the call was given, only a hash and size of it, and for a file tool the file's path. These records follow `usage.retention.event_days`. Without the native panel, tool calls are not recorded as they happen; `legato eval import-tool-calls` reads them back from the transcripts of agents that have ended (see [CLI](/legato/reference/cli/#evals)).

## Judging evals

Claude Code can be the judge of an eval's model scorer, and judges fully blind: it sees only what the scorer shows it. A scorer that requires `judge: { blind: full }` accepts it. See [Evals](/legato/using/evals/).

## Limits

- The mod uses an early-access interface of Claude Code, which changes between releases. Legato was checked against Claude Code 2.1.296. If a hook of the mod fails, Claude Code skips it, and the session works through its terminal.
- Without the mod, Escape in the terminal and **No** to a permission prompt leave the card on `running` or `needs you` until the next turn: Claude Code tells no hook about them.
- A session that you send to the background with `/background` keeps its task. A `/fork` serves no task.
- Legato's tools in a backgrounded session can act for another task, or offer nothing.
- The panel shows thinking only when the model gives text for it, which current Claude models seldom do.

For how the mod and its bridge work inside, see [Claude Code native integration](https://github.com/cpave3/legato/blob/main/docs/ai/claude-code-native.md).

## Named subscription accounts

Keep your existing default login where it is. Add an extra account under **Settings › Usage › Accounts**, with a stable name, display label and separate absolute config directory. You sign in to that directory yourself with the official CLI:

```sh
CLAUDE_CONFIG_DIR='/your/extra-directory' claude auth login --claudeai
```

The path is an example; choose your own directory. Legato does not move or copy credentials. Select the account in the spawn dialog or a usage profile; profiles can select a different reviewer account. Explicit selection applies to new work only. Naming Claude Code without an account (in a macro, a workflow step, a spawn or a handoff) keeps the usage profile's account when the profile's tool is Claude Code; choose **Default account** (`default`) for the default login. Legato starts a named account as long as its directory holds a login: an access token that has expired is fine while a refresh token is there, as Claude Code renews it when it starts. Only a missing login, or an expired one with no refresh token, refuses the launch. Resume and reload keep the original account and transcript location; changing or removing its directory mapping refuses resume instead of using another login. To carry on with a conversation on another account, for example when this one has run out of usage, [move it](#moving-a-conversation-to-another-account).

### Moving a conversation to another account

When an account runs out of usage in the middle of a task, you can carry on with the same conversation on another configured account. Choose **Resume on account…** in the agent's **More actions** menu, or beside **Resume** on an interrupted agent, or **Restore on account…** in [Session history](/legato/using/agents/#session-history). Then pick the account. **Default** is the default login. From the command line, run `legato agent resume <task-id> --account <name|default>`.

Legato stops the agent if it is running, then copies the conversation into the new account's folder: the transcript, its sub-agents, the large tool outputs Claude Code saved for it, and its `/rewind` checkpoints. Then it starts the agent there with the conversation resumed. The original files stay where they were, so you can move it back later. Moving back brings the work done on the second account with it. The account's stale copy is kept beside it as `<file>.legato-replaced-<time>`.

The agent's card, usage and later resumes all follow the new account. This includes a workflow or review loop that resumes the agent as an author. Legato tells the agent that its conversation moved, and where the copied files are. The first turn on the new account rereads the whole conversation without the cache, so it uses more of that account's limit.

Legato refuses the move, and leaves the agent running, when the account is not configured, has no login, or is the one the agent is on already. It also refuses a move for an agent that is not Claude Code, for the Reeve, for a reviewer, and for a card handed off to this Legato, which keeps the account its handoff gave it. An organization that keeps conversations for a limited time may refuse to resume a conversation that another login started. Claude Code then shows its own message in the agent's terminal, and the agent ends: start a new conversation on that account instead.

Named subscriptions refuse conflicting key, helper, profile or cloud-provider overrides. Remove the override named in the error, or use your existing default setup for intentional non-subscription authentication. Legato checks local settings and file-based managed policy; it does not attest macOS MDM or policy fetched later by Claude.

On macOS, named **usage polling** requires file-backed login state. Named Keychain polling is unavailable; Legato never tries the default Keychain entry as a fallback. Your existing default account is unchanged.
