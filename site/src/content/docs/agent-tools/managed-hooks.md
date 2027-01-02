---
title: Managed hooks
description: Keep hooks such as a CodeEval quality gate in one folder, and Legato gives them to the agents it starts, with a switch to turn each off.
sidebar:
  order: 66
---

A managed hook is a hook you keep in Legato's managed-hooks folder. Legato gives it to the agents it starts, translated for each agent tool, and it is on until you turn it off. Use one when every agent should meet the same check, such as CodeEval's net-debt gate when an agent ends its turn.

A hook in `~/.claude/settings.json` reaches every Claude Code session on the machine, including ones Legato did not start, and no agent of another tool. A managed hook reaches the agents Legato starts, and you can turn it off without deleting it.

:::caution
Managed hooks arrive in stages. Read [Phase 1 limits](#phase-1-limits) before you rely on one.
:::

## Add a hook

Put a folder in `~/.legato/managed-hooks` with a `HOOK.yaml` and the scripts it runs:

```text
~/.legato/managed-hooks/
  codeeval/
    HOOK.yaml
    stop-check.sh
```

A link to a folder elsewhere works too. CodeEval's hook you need not add: Legato installs CodeEval and links its hook in as `codeeval`, and keeps it current. See [CodeEval](/legato/agent-tools/codeeval/).

Legato reads the folder each time it lists hooks and each time it starts an agent, so a hook you add, change or remove counts at once: no restart. Legato writes nothing else into the folder: only the `codeeval` link of a CodeEval it manages, and the empty folder when it is missing.

To keep hooks somewhere else, set `managed_hooks.dir` (it takes effect at the next restart):

```yaml
managed_hooks:
  dir: ~/Projects/my-hooks
```

## Write HOOK.yaml

```yaml
name: codeeval
description: CodeEval net-debt gate at the end of each turn
agent_tools: [claude-code, chimera]
requires:
  paths:
    - name: codeeval
      path: ~/.local/share/codeeval/current
  commands: [git]
events:
  stop:
    command: ./stop-check.sh
    timeout: 120
```

- `name` is the folder's name: lowercase letters, digits and hyphens, at most 64 characters.
- `description` says what the hook does. Settings shows it.
- `events` names what to run and when. Each event has a `command`, run from the hook's folder, and an optional `timeout` in seconds.
- `agent_tools` limits the hook to some agent tools: `claude-code`, `chimera`, `codex`, `antigravity`, `pi`, `quaver`. Leave it out for every tool Legato can give hooks to. A Legato older than the one that runs hooks for Antigravity does not know `antigravity`, and turns the whole hook off for every tool when it is named.
- `read_only: true` gives the hook to read-only agents and reviewers too. They get no managed hooks otherwise.
- `requires` names what the hook's scripts need from your machine: `paths`, files and folders such as the CodeEval release, and `commands`. See [Requirements](#requirements).
- `resources` is deprecated: it names [resources](/legato/agent-tools/resources/) the hook's scripts need. Use `requires` instead. See [Resources in HOOK.yaml](#resources-in-hookyaml).
- `yields_to` names the same check in a repository's own hooks, so that the repository's runs instead of yours: `claude_code_command` is a regular expression matched against the commands of a repository's Claude Code hooks, `chimera_hook` a glob matched against the file names in its `.chimera/hooks/` folders.

| Event | When it runs | Default timeout | Longest timeout |
| --- | --- | --- | --- |
| `session_start` | The agent's session starts | 10 s | 30 s |
| `pre_tool` | Before a tool call | 10 s | 30 s |
| `post_tool` | After a tool call | 30 s | 120 s |
| `stop` | The agent ends its turn | 120 s | 600 s |

`pre_tool` and `post_tool` may take `match`, a list of the tool calls they run for: `shell`, `file_edit`, `file_read`, `search`, `web`, or `mcp:<server>` for an MCP server's tools. Without `match` they run for every call.

Legato checks the whole file. A hook with any mistake, such as a timeout over the longest, an unknown event or matcher, a bad pattern in `yields_to` or an unknown agent tool, is listed with the mistake and given to no agent. Hooks beside it are not affected.

## Turn hooks on and off

**Settings › Agents › Managed hooks** lists every hook in the folder with its description, events, agent tools and path, and what it requires, each marked **found** or **missing**. A new hook is on. Turn one off with its **Give agents** switch, and agents started from then on do not get it. A hook with a mistake is marked **error** with what is wrong and has no switch; fix the file and it is listed as a hook at the next look.

Agents that are already running keep the hooks they started with.

The Reeve can turn a hook on or off too: it proposes the change, and you approve it.

## Which agents get a hook

Each time Legato starts an agent, it checks every hook in the folder and records which the agent has, and why each other one is off. A hook is off if any of these says so, and every reason that applies is recorded:

| Reason | When |
| --- | --- |
| `off:global` | You turned the hook off in Settings. |
| `off:invalid` | `HOOK.yaml` has a mistake. |
| `off:unsupported-tool` | The hook's `agent_tools` leaves out the agent's tool, or Legato cannot give hooks to that tool yet. |
| `off:spawn` | You left the hook out when you started the agent. |
| `off:read-only` | The agent may look but not change its checkout, and the hook does not say `read_only: true`. |
| `off:reviewer` | The agent reviews a pull request, and the hook does not say `read_only: true`. |
| `off:reeve` | The agent is the Reeve. `read_only: true` does not change this. |
| `off:find-out` | The agent works on a find-out task handed from another Legato. |
| `off:workflow-step` | The [workflow step](/legato/using/workflows/#managed-hooks-in-workflows) that started the agent turns it off (`hooks_off`). |
| `off:workflow` | The workflow that started the agent turns it off (`managed_hooks: {off: …}`). |
| `off:handoff` | The main that handed the task off turned it off in the Hand off form. |
| `off:missing-dependency` | A path or command the hook requires is not on your machine. |
| `off:missing-resource` | A resource the hook names is not defined, or none of its paths exists. |

To leave a hook out of one agent, untick it in the web UI's [spawn dialog](/legato/using/agents/#the-web-spawn-dialog), which shows a ticked box for each hook that agent would get with the tool you picked (none for a tool that cannot run managed hooks). Or start the agent with `hooks_off`, a list of hook names, on `POST /api/agents/spawn` or `POST /api/tasks/{id}/agent`.

An agent that a workflow starts gets the hooks it would get if you started it. Its workflow file can [turn hooks off](/legato/using/workflows/#managed-hooks-in-workflows), for one step or for all of them.

An agent on a [handed-off task](/legato/using/handoff/) gets the worker's hooks, from the worker's own folder. The Hand off form lists them, each ticked; untick one and the agent starts without it. A main can turn a worker's hook off, never on.

The hooks left out stay out when the agent is started again: reloaded, switched in or out of the sandbox, resumed after a crash or started new in its place, restored or started fresh from the session history. Everything else is worked out again then, so a hook you turned off in Settings meanwhile is off, and one you turned back on is on. A name that is no hook is ignored, with a note on the task. `GET /api/agents/{task_id}/managed-hooks` lists what an agent has and why the rest are off. An agent started before managed hooks existed has none recorded.

## What agents get

| Tool | Gets managed hooks |
| --- | --- |
| Claude Code | Yes, as a plugin named `legato-hooks` |
| Antigravity | Yes: Legato's bridge runs them. See [Antigravity](/legato/agent-tools/antigravity/#managed-hooks) |
| Pi and Quaver | Legato’s Pi bridge runs them. See [Pi](/legato/agent-tools/pi/#managed-hooks) |
| Chimera | Not yet: skipped with a note on the task |
| Codex | Not yet: skipped with a note on the task |

When a Claude Code or Antigravity agent starts, Legato copies each hook it has into a folder of that agent's own, so a hook you change later reaches the agents started after the change, and an agent that is reloaded. Only what is inside the hook's folder is copied: a link to something outside it is left out. Scripts stay executable.

Each hook's command runs from its copy, with these variables:

| Variable | What it holds |
| --- | --- |
| `LEGATO_HOOK_NAME` | The hook's name. |
| `LEGATO_HOOK_DIR` | The hook's copy. It is read-only. |
| `LEGATO_HOOK_STATE_DIR` | A folder for the hook to keep state in during the agent's session: `/tmp/legato-hooks/<execution>/<name>`. |
| `LEGATO_HOOK_SEED` | A JSON file saying where the agent's checkout was when it started (below). |
| `LEGATO_HOOK_PATH_<NAME>` | Each path the hook requires (below). |
| `LEGATO_HOOK_RESOURCE_<NAME>` | The path of each resource the hook names (below). |

The seed file holds the commit checked out when the agent started (`head`), its branch, the repository, the task, the agent's execution, its folder and the time:

```json
{"version": 1, "head": "3f2c…", "branch": "feature", "repo": "github.com/acme/widget",
 "task_id": "a1b2c3d4", "execution_id": "ex-…", "work_dir": "/home/me/widget", "time": "2026-11-29T10:00:00Z"}
```

A hook such as CodeEval's compares the working tree with `head`, so it judges only what the agent changed. An agent that is restarted or resumed is a new start: its seed names the commit at that moment.

## How a hook answers

When an event comes, Legato runs every hook the agent has for it at the same time, each from its copy, with the variables above.

On standard input a hook gets what Claude Code gave the hook, such as `session_id`, `cwd`, `last_assistant_message` and, at `stop`, `stop_hook_active` (true when the agent is already carrying on after a block). Legato adds a `legato` object:

```json
"legato": {"version": 1, "tool": "claude-code", "event": "stop",
  "task_id": "a1b2c3d4", "execution_id": "ex-…", "slot": "main", "role": "",
  "repo": "github.com/acme/widget", "work_dir": "/home/me/widget",
  "workflow": {"run_id": "", "attempt_id": "", "step_id": ""},
  "seed": "…/seed.json", "state_dir": "/tmp/legato-hooks/<execution>/<name>",
  "stop_id": "", "turn": 3, "stop_blocks_this_turn": 1}
```

`turn` counts the operator's prompts in this session, and `stop_blocks_this_turn` how many times the agent's stop was blocked in this turn before now.

A hook answers with its exit code:

| The hook | What happens |
| --- | --- |
| Exits 0 | It passes. If it prints Claude Code's JSON, Legato reads it: `{"decision": "block", "reason": "…"}` blocks, and `additionalContext` (alone or in `hookSpecificOutput`) adds context at `session_start`. |
| Exits 2 | It blocks, and what it wrote to standard error is the reason. |
| Exits with any other code, runs out of time, or cannot start | It failed. The agent carries on as if it passed, and Legato records the failure. |

A block at `stop` keeps the agent working: it is told every blocking hook's reason, each starting `[legato hook <name>]`, in name order, cut to fit 10,000 characters in all. At `session_start` a block cannot stop anything, so its reason reaches the agent as context, the same way.

**Time limits.** Each hook gets its event's `timeout` from `HOOK.yaml` (the table above). A hook that runs out of time is recorded `timeout`, then it and every process it started in its process group are killed.

**Caps.** A stop is blocked at most 3 times in one turn and 20 times in one session. After that the agent's next stop in that turn (or session) runs no hooks and goes through, recorded `capped`. Your next prompt starts the turn's count again; the session's count never starts again. A reload or a restart is a new session.

A hook that fails, runs out of time or cannot start lets the agent carry on, and so does any failure of Legato's own runner.

## While a stop is checked

While an agent's `stop` hooks run, the agent stays working, and its card, list row and `GET /api/agents` (`hook_gate`) say what it waits on, such as `checking codeeval`. A block keeps it working with no notification. You get one "finished" notification when a stop goes through: its hooks passed, failed, ran out of time, or the cap let it through. The time between a blocked stop and the next counts as working time.

### Workflow steps

A workflow's agent completes its step in the middle of a turn, and the stop at the end of that turn may still be blocked. So the step waits: its outputs are recorded, and the run's page says what is checked, such as **Build is done · checking codeeval**. When a stop goes through, the step succeeds and the next one starts. While a hook sends the agent back, the step keeps waiting, and the files it gave as outputs are taken again when it goes on. See [Agent completion](/legato/using/workflows/#agent-completion).

A review loop waits too: an author whose stop is blocked is still at work, so no review pass starts and no new findings are sent.

## When a hook cannot do its job

[Attention](/legato/using/attention/) tells you when a managed hook could not check an agent's work:

- its stop gate gave up: it blocked as often as Legato allows (3 times in a turn, 20 in a session), and the agent stopped without its check;
- it failed or ran out of time three times in one agent session;
- it never answered a stop: if a stop's hooks have not answered within their longest timeout and 5 seconds more, Legato lets the agent stop, with its one "finished" notification, and records the run as `unreported`;
- it was off when the agent started because something it requires, or a resource it names, was missing.

## What Legato records

Legato records every run of a managed hook: the hook, the event, its outcome (`pass`, `block`, `failed`, `timeout`, `capped`), how long it took, the turn, and the start of its reason or error. Each agent session keeps its newest 200 runs. When an agent starts, a run with no hook named, the canary, says its hooks are live.

If the agent cannot reach Legato when a hook has run (Legato is restarting, say), the decision is not held up: the run is kept in the session's `/tmp` folder and sent with the next one.

`GET /api/agents/{task_id}/managed-hooks` lists the agent's newest 50 runs as `runs`, newest first, beside the hooks it has and why the others are off.

In the web UI, each run that did not pass is a one-line **Legato · hook** row in the agent's conversation, where it happened; open it to read what the hook said. **Agent info** has a **Managed hooks** section: the hooks the agent has, each one that is off and why, and its recent runs, passes included. While a stop is checked, the agent's card, its row in the agents list and the chat header say so: `working · checking codeeval`.

## Requirements

A hook's tools often live outside its folder: CodeEval's hook runs the `codeeval` binary, which is not on the agent's `PATH`. Say what the hook needs in `HOOK.yaml`:

```yaml
requires:
  paths:
    - name: codeeval                            # LEGATO_HOOK_PATH_CODEEVAL
      path: ~/.local/share/codeeval/current
  commands: [git]
```

- A path's `name` is letters, digits, `_` and `-`. The hook finds the path in `LEGATO_HOOK_PATH_<NAME>`: the name in capitals, with `_` for `-`.
- `path` is a file or a folder. It is absolute or starts with `~/`, and is not inside the managed-hooks folder. A path that goes through a link is given as the place the link leads to when the agent starts, so `current` above stays at one release for as long as the agent runs.
- `commands` are names Legato looks for on its own `PATH`. It only checks that they are there. A command that the [sandbox](/legato/security/sandbox/) does not show must be a path.

Required paths are for the hook, not the agent. In the sandbox they are mounted read-only, even where the agent could write otherwise. The agent is not told about them: they are not in its launch prompt, its resources or its environment.

If a path does not exist or a command is not found, the hook is off for that agent (`off:missing-dependency`), and Legato writes a note on the task naming the hook and what is missing. The agent starts without that hook. **Settings › Agents › Managed hooks** shows the same for each hook before you start an agent.

## Resources in HOOK.yaml

:::caution[Deprecated]
Resources are context for agents. Use [`requires`](#requirements) for what a hook needs. Hooks that name resources still work, and a hook may use both.
:::

Define a [resource](/legato/agent-tools/resources/) for what the hook needs, in the configuration's `resources` or under **Settings › Resources**, and name it in `HOOK.yaml`:

```yaml
resources: [codeeval]                       # LEGATO_HOOK_RESOURCE_CODEEVAL
# or
resources: [{name: code-eval, as: CODEEVAL}]
```

When Legato starts an agent, it looks each one up. The hook then finds the path in `LEGATO_HOOK_RESOURCE_<NAME>`, where `<NAME>` is the entry's `as`, else its name in capitals. A resource with several paths gives them all, separated by `:`. A path that goes through a link is given as the place the link leads to, which is what the sandbox mounts.

A hook's resources are for the hook, not the agent. In the [sandbox](/legato/security/sandbox/) they are mounted read-only, whatever access the resource gives. The agent is not told about them: they are not listed in its launch prompt or among its resources, and are not in its environment.

If a resource is not defined, or none of its paths exists, the hook is off for that agent (`off:missing-resource`), and Legato writes a note on the task naming the hook and the resource. The agent starts without that hook.

## What the sandbox shows

A sandboxed agent never sees the managed-hooks folder, also when a wider mount, such as a resource that holds `~/.legato`, would include it. This holds before you add your first hook too: Legato makes the empty folder when it starts a sandboxed agent, so an agent cannot make it and put a hook there. Its hooks run from a read-only copy in a folder of its own, so an agent cannot change the hooks that later agents get. A hook whose required path is inside the managed-hooks folder is listed with an error. A resource inside that folder, or anything the [sandbox](/legato/security/sandbox/) never shows, such as `~/.ssh`, cannot be mounted, and a sandboxed agent whose hook needs it fails to start: keep a hook's tools elsewhere.

## Phase 1 limits

- Only Claude Code and Antigravity agents get managed hooks.
- `pre_tool` and `post_tool` hooks are checked and listed, but not run yet. An agent given a hook that has them gets a note on its task.
- There are no per-repository offs and `yields_to` is not acted on yet. A repository whose own `.claude/settings.json` already runs CodeEval's Stop hook, or a `~/.claude/settings.json` that does, runs it twice: once there and once as the managed hook. The code-evaluator repository is one. Untick `codeeval` when you start the agent, send `hooks_off: [codeeval]`, or turn it off in the workflow.
- A `disableAllHooks` setting in Claude Code turns the gate off without a warning: the hooks do not run and nothing records it. A workflow step of such an agent does not wait for a stop.
- Legato does not yet warn you when an agent's hooks never ran.
- Only the web spawn dialog has the boxes; the TUI's spawn dialog does not.
