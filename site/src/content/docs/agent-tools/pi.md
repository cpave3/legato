---
title: Pi
description: How Legato starts the Pi coding agent, drives it over Pi's RPC mode, and shows it in the web UI's native panel.
sidebar:
  order: 26
---

Legato can start the [Pi coding agent](https://pi.dev/), `pi`, as an agent for a task. It drives Pi over Pi's own RPC mode, so the whole session goes through Legato: you read and drive the conversation in the web UI's native panel, and you answer Pi's questions from Legato.

Pick **Pi** in the spawn dialog, or name it where a setting takes an agent tool: `agents.default_tool: pi`, `agent: pi` in a [workflow](/legato/using/workflows/)'s `agent.run`, a [swarm](/legato/using/swarms/) role, a usage profile, or `review_passes.reviewer.agent`.

## Set up

1. Install Pi: `npm install -g @earendil-works/pi-coding-agent`. Legato looks for `pi` on its own `PATH`, then in `~/.local/bin`. If it is anywhere else, name it:

   ```yaml
   adapters:
     pi:
       command: /opt/pi/bin/pi
   ```

2. Give Pi a model provider. Any one of these works:
   - Run `pi`, then `/login`, to sign in to a subscription provider.
   - Set a provider's API key in the environment Legato runs in, such as `ANTHROPIC_API_KEY` or `OPENAI_API_KEY`.
   - Add a provider to `~/.pi/agent/models.json`, for example a local OpenAI-compatible server:

     ```json
     {
       "providers": {
         "local": {
           "baseUrl": "http://127.0.0.1:8080/v1",
           "api": "openai-completions",
           "apiKey": "none",
           "models": [{ "id": "my-model" }]
         }
       }
     }
     ```

3. Run `legato doctor`. Its **Pi** check says whether `pi` is found and whether it has credentials in `auth.json`, a provider in `models.json`, or a provider key in the environment.

`PI_CODING_AGENT_DIR` moves Pi's folder from `~/.pi/agent`; Legato follows it.

## How Legato starts Pi

```bash
legato agent pi -- pi --mode rpc <arguments>
```

`legato agent pi` is the pane's own process. It starts Pi as its child, sends the brief as the first message, and serves the session to Legato. Both keep running when Legato restarts, and Legato finds them again.

- Legato's launch prompt is added to Pi's system prompt with `--append-system-prompt`.
- [Legato's tools](/legato/agent-tools/mcp-tools/) are given to the session through a small extension Legato loads with `-e`, for this session only. Nothing is written to Pi's own `mcp.json`.
- Your Legato-managed [skills](/legato/agent-tools/skills/) are added the same way, as `/skill:<name>`.
- `adapters.pi.launch_args` are added to `pi --mode rpc`.

To start on a model, name it with its provider. Spaces are allowed:

```yaml
adapters:
  pi:
    tiers:
      local:
        description: The local model.
        launch_args: ["--model", "local/my-model", "--thinking", "medium"]
```

The launch dialog's **Model** field offers the models from `models.json` and from `adapters.pi.models`. Legato checks an explicit choice before the agent starts: a model's `name` from `models.json` resolves to its ID, and Legato rejects a provider that `models.json` does not configure or a model that a provider listing models does not declare — Pi itself warns and carries on instead of failing when the model is unknown, so a bad choice would otherwise start silently on Pi's default. An exact entry in `adapters.pi.models` is accepted as written, and a `models.json` that exists but cannot be read refuses explicit choices until it can be read again.

Legato never passes `--approve`. An agent nobody watches, such as a handed-off task or a reviewer, gets `--no-approve`, which declines Pi's project-trust prompts.

## The native panel

- Read the conversation as it streams, with Pi's thinking.
- See each tool call: a command as a shell card, an edit as a diff.
- Send a message. During a turn it steers that turn.
- Interrupt the turn.
- See how full the context window is, and token usage on the [Usage](/legato/using/token-usage/) page.
- Pick a model and a thinking level.
- Compact the conversation, with focus instructions if you like.

When a Pi extension asks you to confirm something, Legato raises an approval. When it asks you to choose or type, the panel shows a question card. An interrupt cancels both. Pi's built-in tools do not ask.

## Resume a conversation

Legato saves Pi's session ID for each task. Starting an agent on that task offers to resume it; resume opens the same session with `--session` and does not send the brief again. Pi resumes only in the folder the session was started in. If Pi no longer has the session, the agent shows an error with Pi's message, and you can start a new session.

## Managed hooks

`session_start` and `stop` [managed hooks](/legato/agent-tools/managed-hooks/) run in Legato's bridge, as for Antigravity. Name `pi` in a hook's `agent_tools` to limit it to Pi.

## Engrams

A Pi agent can be started as an [engram](/legato/agent-tools/engrams/).

## Troubleshooting

| What you see | Why, and what to do |
| --- | --- |
| `No session found matching '<id>'` | Pi no longer has the saved session. Start a new session. |
| The agent errors at once | Read `<runtime dir>/pi-bridge/<task>.log`, Pi's own log. Often no provider is set up: see Set up, step 2. |
| Legato's tools are missing | `agents.mcp.enabled` is off, or the session was started before it was turned on. |
| `pi` is not found in the sandbox | Upgrade Legato: it mounts the `node_modules` folder npm installs Pi into. |

## Not yet

- [Blind sessions](/legato/security/sandbox/) and the eval judge.
- `pre_tool` and `post_tool` hooks.

For how the bridge works inside, see [Pi native integration](https://github.com/cpave3/legato/blob/main/docs/ai/pi-native.md).

## Quaver

Pick **Quaver** in the task agent picker or pass `agent_kind: quaver`. Choose a configured Pi model. Quaver uses the same Pi installation and permissions. Its sessions live in `quaver-sessions` under the Pi agent directory. Resume them through Quaver. Plain Pi keeps its existing sessions.

Quaver shortens older tool output as the context fills. It saves checkpoints in Pi's session file and reuses them when you resume. You can also compact between turns without focus instructions. Neither operation asks a model for a summary.

When space is tight, Quaver keeps recent examples of tool use and can omit older actions and the assistant replies that described them. It keeps your messages intact. Check the session file before relying on an excerpt or repeating an operation, especially if Quaver reports an unresolved tool call.

Your instructions and the remaining evidence can eventually fill the window. Quaver stops with an error if the request is too large. Use a larger window or start a fresh session and carry over the rules and open work you need.

Start from the host with `legato agent start <task-id> --agent-kind quaver --model local/coder`. Use your provider and model. Set `with.agent` to `quaver` in an `agent.run` workflow step. Both adapters use `adapters.pi` and the Pi doctor checks.

The target is 262,144 tokens, with 131,072 as the supported minimum. Larger windows keep their capacity. A 32,768 window is experimental. Configure Pi with the actual server limit. Counts are estimates and the final request must leave room for output. See [the controlled eval example](/legato/using/evals/#controlled-pure-sessions).
