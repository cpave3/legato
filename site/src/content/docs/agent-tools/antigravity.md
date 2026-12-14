---
title: Antigravity
description: How Legato starts Google's Antigravity CLI (agy), drives it over the Agent Client Protocol, and shows it in the web UI's native panel.
sidebar:
  order: 25
---

Legato can start Google's Antigravity CLI, `agy`, as an agent for a task. It drives agy over the [Agent Client Protocol](https://agentclientprotocol.com) (ACP), which `agy acp` speaks, so the whole session goes through Legato: you read and drive the conversation in the web UI's native panel, and you answer agy's permission requests and questions from Legato, your phone or the TUI.

Pick **Antigravity** in the spawn dialog, or name it where a setting takes an agent tool: `agents.default_tool: antigravity`, `agent: antigravity` in a [workflow](/legato/using/workflows/)'s `agent.run`, a [swarm](/legato/using/swarms/) role, or a usage profile.

## Set up

1. Install agy. Legato looks for it on its own `PATH`, then in `~/.local/bin`, where agy's installer puts it. A service's `PATH` often lacks `~/.local/bin`, which is why Legato also looks there. If agy is anywhere else, name it:

   ```yaml
   adapters:
     antigravity:
       command: /opt/agy/bin/agy
   ```

2. Sign in once on the machine Legato runs on, with the login kept in a file:

   ```bash
   AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 agy acp --login
   ```

   agy keeps its Google login in the OS keyring by default. Legato's [sandbox](/legato/security/sandbox/) hides the keyring and the session bus that reaches it, so a keyring login works when you run agy yourself, but every sandboxed agent answers **Authentication required**. With `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1`, agy keeps the login in a file under its own state folders, which the sandbox mounts. Legato starts every agy agent with that variable set.

3. Run `legato doctor`. Its **Antigravity (agy)** check says whether agy is found, whether it is signed in, and whether the login is in a file a sandboxed agent can read. It asks agy for its quota as a sandboxed agent would, without the session bus, and reads no file. When the login is only in the keyring, it says so and gives the command above.

If an agent starts while agy is not signed in, the panel and the agent's terminal both give the same command, and the agent shows an error until you stop it.

## How Legato starts Antigravity

When you start an agent, Legato opens a tmux session in the agent's folder and runs:

```bash
legato agent acp --tool antigravity -- agy acp <arguments>
```

`legato agent acp` is the pane's own process. It starts `agy acp` as its child and is its ACP client: it opens the session, sends the brief as the first message, and serves the session to Legato. Because both live in the pane, not in Legato, they keep running when Legato restarts, and Legato finds them again.

The pane shows a plain transcript: what you and the agent said, each tool call, and what waits for you in Legato. A line you type there and send with Enter goes to the agent as a message. Everything else happens in Legato.

- Legato's launch prompt (the role prompt of a swarm part, the guidance about [Legato's tools](/legato/agent-tools/mcp-tools/), your [resources](/legato/agent-tools/resources/)) is added to agy's own system prompt.
- [Legato's tools](/legato/agent-tools/mcp-tools/) are given to the session as an MCP server, `legato mcp serve`, for this session only. Nothing is written to agy's own configuration.
- `adapters.antigravity.launch_args` are added to `agy acp`. Useful ones are `--disable-telemetry` and `--add-dir <folder>`.

```yaml
adapters:
  antigravity:
    launch_args: ["--disable-telemetry"]
```

Legato never adds agy's own `--sandbox`: it cannot run inside Legato's sandbox. `--dangerously-skip-permissions` is added only for an agent nobody watches, such as a task handed off to a worker, which always runs in Legato's sandbox. Telemetry stays at agy's default.

## The native panel

The web UI shows an Antigravity agent in the native panel from the moment it starts. In the panel you can:

- Read the conversation as it streams, with agy's thinking.
- See each tool call. A command is a shell card, a file change a card with a diff for each file, and agy's plan a checklist that updates as it goes.
- Send a message. During a turn, a message steers that turn: agy reads it before its next step.
- Interrupt the turn.
- See how full the context window is.
- Pick a model and how hard it thinks. The selector lists the models agy offers on your account, and a choice applies at once.
- Switch agy's mode: `default`, `accept-edits` (file edits without asking) or `plan`.
- Type `/compact` to have agy compact its conversation with its own command, between turns.

To start agents on a model or in a mode, name it in a tier, which the conductor of a [swarm](/legato/using/swarms/), a usage profile or a reviewer can pick:

```yaml
adapters:
  antigravity:
    tiers:
      pro:
        description: The strongest model, for hard work.
        launch_args: ["--model", "<a model agy lists>"]
```

`--model` and `--mode` in a tier are set through ACP as the session opens; any other argument goes to `agy acp`.

### Subagents

When agy starts a subagent, the panel shows it as a subagent card, as it does for Claude Code's, named by the role agy gave it. The card follows what the subagent does: each command it runs and each file it changes, and the ones that failed. It shows the subagent as running until it ends. The agent's row in the sidebar lists the subagents that run, and marks one that waits on you.

A subagent's permission requests and questions come to you as the agent's own do, and while one waits, the sidebar marks that subagent as waiting on you.

What agy does not send, Legato cannot show:

- agy sends a subagent's tool calls but not its words or thinking, so the card has no replies.
- agy does not say when a subagent ends. It keeps the turn that started it open until it ends, so Legato ends the subagent with that turn: **finished** when the turn ends normally, **interrupted** when you interrupt it.
- Nothing in what agy sends ties a subagent's calls to the call that started it. When agy starts several subagents before any of them runs a tool, Legato gives a new subagent's calls to the one whose instructions name the command or file of its first call, else to the one started first. Two subagents asked to do much the same thing can swap cards.

### Permissions and questions

When agy asks for permission to run a tool, Legato raises an approval: in the web UI's rail, in [Attention](/legato/using/attention/), in the TUI (press `!`), and on your phone. It offers agy's own choices, such as **Allow** and **Always allow**. If you deny with a note, Legato sends the note as your next message.

When agy asks you something, the panel shows each question of its form as a card: a choice where it lists options, Yes or No where it asks a yes-or-no question, and a box where it wants your own words. Your answers go back typed as agy asked for them. **Dismiss** declines the form.

An interrupt cancels every request still open.

## As a reviewer

An Antigravity agent can review pull requests in a [review loop](/legato/using/review-passes/): set `review_passes.reviewer.agent: antigravity`, with a tier if you like. The reviewer reports through Legato's tools, which every Antigravity agent has while `agents.mcp.enabled` is on.

## Usage

Turn on `usage.antigravity.enabled` in Settings › Usage to see the 5-hour and weekly quota of agy's Google account beside your other subscriptions, and to use `antigravity.five_hour` and `antigravity.weekly` in usage rules and profiles. It is off by default, because each read may run a short model turn. See [Subscription usage](/legato/using/usage/).

## What the card shows

| Card | Meaning |
| --- | --- |
| `⠹ running` (green) | agy is working on a turn. |
| `◆ needs you` (amber) | agy waits for a permission or an answer. |
| `○ idle` (dim) | The turn is over, and nothing will wake agy but a message. |
| `error` (red) | The turn failed, or agy is not signed in. |

agy keeps a turn open while its background tasks and subagents run, so the card shows `running` for that time, not `background`.

## Resume a conversation

Legato saves the session ID agy gives each task's agent. When you start an agent on a task that has one, the web dialog and the TUI offer to resume it or start a new one. Resume opens the saved session with ACP's `session/load`, so agy replays the conversation and the panel shows it again, and Legato does not send the brief again.

If agy no longer has the session, the agent starts a new one and the panel says so.

**Reload agent** in the web UI, or `R` in the TUI's agents view, stops an agent and starts it again, resuming its conversation. After a crash, an agent whose session is gone is kept as **Interrupted** and resumes the same way. See [After a crash: interrupted agents](/legato/using/agents/#after-a-crash-interrupted-agents).

A restart of Legato itself needs none of this: the agent runs on in its pane, and Legato connects to it again, with any permission or question still open.

## Managed hooks

Antigravity agents get their [managed hooks](/legato/agent-tools/managed-hooks/), such as CodeEval's check at the end of each turn. agy runs none of them itself: Legato's bridge, which drives agy, runs them.

- `session_start` hooks run when the session opens, and what they say goes ahead of the first message.
- `stop` hooks run each time a turn ends normally. While they run, the card says `checking <hook>` and the agent stays `running`. If one blocks, Legato sends its reasons to agy as the next message of the same turn, labelled `[legato hook <name>]`, and agy carries on. When they pass, fail or run out of time, the turn ends with one "finished" notification.
- A turn you interrupt, one that fails, and a `/compact` are not checked. Interrupting while the hooks run stops them and ends the turn.
- A message you send while the hooks run waits. If a hook blocks, your message goes with its reasons; otherwise it starts the next turn.
- `pre_tool` and `post_tool` hooks are not run for Antigravity, as for every tool so far.

To limit a hook to some tools, name `antigravity` in its `agent_tools`.

## Engrams

An Antigravity agent can be started as an [engram](/legato/agent-tools/engrams/), as Claude Code, Codex and Chimera agents can: pick one in **Engram** when you spawn it. The boot packet heads the prompt Legato adds to agy's own system prompt, and agy and the commands it runs get the engram's variables, so its `engram` commands write to that engram.

A resumed conversation keeps its engram session and gets no packet. If agy no longer has the conversation, the new session it opens boots the engram again, in the same engram session, and its packet heads that session's system prompt.

## Not yet

- [Skills](/legato/agent-tools/skills/): agy has skills and plugins of its own, which Legato does not write into.
- **Claude accounts** do not apply: agy has one Google login per machine.
- **Session history** lists Antigravity conversations, but cannot read their transcripts, which agy keeps in a form of its own.
- [Blind sessions](/legato/security/sandbox/) and the report of sub-agents' time. Subagents show in the panel and the sidebar, but their time is not counted apart in reports.

## Limits

- agy's state folder `~/.gemini` is shared with Google's Gemini CLI. An Antigravity agent's sandbox mounts it, so a Gemini CLI login kept there is visible to the agent too.
- On macOS, the sandbox mounts the same folders. It has not been tried there.

For how the bridge works inside, see [ACP native integration](https://github.com/cpave3/legato/blob/main/docs/ai/acp-native.md).
