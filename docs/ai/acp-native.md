# ACP native integration

Some agent tools speak the [Agent Client Protocol](https://agentclientprotocol.com) (ACP): Google's Antigravity CLI does (`agy acp`). Legato drives such a tool as an ACP client and serves the session to its native panel, the same way it serves Chimera, Claude Code and Codex. The client is `internal/engine/acpbridge`. It is generic: what differs between ACP agents is in a `Profile`.

The bridge targets ACP v1 (schema `v1.35.0`). ACP v2 is in preview with a different turn model, and the bridge does not speak it.

## The protocol, as the bridge uses it

ACP is JSON-RPC 2.0 over the agent's stdin and stdout, one message per line. stderr is the agent's log. Both sides make requests.

| Legato | ACP |
|---|---|
| Starts | `initialize {protocolVersion: 1, clientCapabilities: {elicitation: {form: {}}}, clientInfo}`. No `fs` and no `terminal`: the agent reads, writes and runs commands itself, inside Legato's sandbox, so it never asks the client to do them. |
| Opens the session | `session/new {cwd, mcpServers, additionalDirectories?, _meta?}`. The role prompt goes where the profile says (`Profile.SystemPromptMeta`, a `_meta` object); a profile without one sends it ahead of the first prompt. |
| Resumes | `session/load {sessionId, cwd, mcpServers}` when the agent advertises `loadSession`. The agent replays the history as `session/update`s before it answers, and the panel shows it again. A session the agent no longer has (`-32002`) starts anew, and the panel says so. |
| Sends a message | `session/prompt {sessionId, prompt: [text blocks]}`. The answer (`stopReason`) ends the turn. During a turn, a profile with `SteerWhileBusy` sends the message at once (the agent folds it into the turn, and the turn ends when every prompt is answered); otherwise it waits and opens the next turn. |
| Interrupts | `session/cancel`, and every request still open answered cancelled, as ACP requires. |
| Stops | `session/cancel`, `session/close` (if advertised), then the agent's stdin closed, which tells it to save and exit. |
| Model, effort, mode | `session/set_config_option` for the config options of category `model` and `thought_level`; `session/set_mode`. |

`session/update` variants:

- `agent_message_chunk` and `agent_thought_chunk`: a reply and a thought, streamed (`assistant_text_delta`, `reasoning_text_delta`). Any other update closes the text it was joining.
- `user_message_chunk`: shown only while `session/load` replays. Live, the bridge is the only client and shows what it sends as it sends it.
- `tool_call` and `tool_call_update`: a native tool call. An update sends only what changed, and its `content` and `locations` replace the earlier ones. The kind decides the card: `execute` is `bash` (the command from `rawInput.command`, else the title), `edit`, `delete` and `move` are `patch` (each `diff` content as a unified diff, the whole text for a file made or removed), `read` is `read`, and a call whose `name` or `title` is `server.tool`, `mcp__server__tool` or `mcp_server_tool` is that MCP tool (`legato.speak` is `speak`, `legato.show_card` renders inline). Other kinds keep their name (`search`, `fetch`, `think`, `other`) with the title as the summary. `failed` gives an error result. A call that settles closes any request still open on it. An `execute` call marked `IsDaemon`/`run_in_background` (or still open when the agent resumes thinking or replying) settles its launch call and is promoted to a background shell (`background_shell` / `background_shell_output`, listed in `backgroundShells`) until its final `tool_call_update` settles it.
- `plan`: the whole list each time, shown as a settled `plan` call with the checklist as its output, once per change.
- `usage_update {used, size}`: the context fill.
- `current_mode_update`, `config_option_update`: the panel's mode, model and effort.
- `available_commands_update`: the agent's slash commands, listed at `/commands`.
- Anything else is ignored, as ACP asks.

Requests from the agent:

- `session/request_permission` becomes a native permission card. The `allow_*` options are its ways to allow, once before always; a denial takes `reject_once` (else `reject_always`, else cancels). The answer is `{outcome: {outcome: "selected", optionId}}`.
- `elicitation/create` in form mode becomes a native question card, one question per property of the form: `enum`, `oneOf` and `anyOf` are options, `boolean` is Yes/No, `array` is multiple choice, anything else is typed. The answer is `{action: "accept", content}` with each value of the type its schema asks for; Dismiss is `decline`; an interrupt is `cancel`. URL mode is declined.
- Anything else is refused with `-32601`.

## Subagents

ACP has no subagents of its own. Antigravity's (captured from agy 1.5.27 for LEG-1053; the captures, trimmed to their first turn, are `internal/engine/acpbridge/testdata/agy-subagents-*.ndjson`: permissions allowed, denied, two subagents in parallel, a subagent's question, and a cancel) are mapped in `acpbridge/subagents.go`:

- agy starts one with its own call `invoke_subagent` (`rawInput` `Role`, `TypeName`, `Prompt`; kind `other`), answered within ~40 ms because it always runs in the background. The bridge makes it a `spawn_agent` call (`args` `purpose` = Role, `agent` = TypeName, `prompt`, `background: true`), the subagent ID is that call's ID, and it sends `subagent_spawned`. The call's answer carries no `reason`, so the card stays running.
- The subagent has no session. Its tool calls arrive on the agent's session with `toolCallId` `<child conversation ID>:<its call ID>`, and its permission requests as the agent's (ordinary `session/request_permission`, the same prefixed ID). Nothing else ties them to the `invoke_subagent` call, and two children's first calls can come in the same millisecond in either order (the parallel capture). A conversation ID first seen is given to a running subagent with no conversation yet (`subagentOf`): with several, the only one whose prompt names the call (`asked`: a backtick span of the prompt that the call's command or path holds, or the path's file name in the prompt), else the one started longest ago. A prefixed call with no such subagent stays the agent's own call. The calls become `subagent_event`s (`tool_call_start` with the mapped name and summary, a `patch` with only its paths; `tool_call_result`, or `tool_call_error` for `failed`), kept on the record (`internal/leaf/subagentview`, which the Claude Code bridge shares; `EventLimit`, 200) for the snapshot's `toolCalls[].subagent`, never items of the conversation. A request on such a call is raised as any other: a permission, or an `elicitation/create` form (a child's `ask_question` call, then the form with the call's prefixed `toolCallId`). A cancel fails the child's running call at once, and agy sends the failure again after the `cancelled` answer; the second changes nothing.
- agy sends no words, thoughts or end of a subagent. It holds the `session/prompt` that started one open until it ends (agy changelog), and stops it on `session/cancel` or `session/close`. So `finishTurn` ends every running subagent with the turn's reason (`subagent_finished`, `stop` → finished, `interrupted`, else error), and a `session/load` replay ends those it replayed with `stop`.
- `Options.OnSubagents` is told the running subagents (`Subagent`: call ID, role, `working` or `waiting` while a request on one of its calls is open) each time the list changes, on the same ordered channel as `OnActivity`, so a turn's end reports them gone before idle. `legato agent acp` reports them through `BridgeHost.Subagents`: the hook event `Subagents` (`HookSubagents`, `agent.hook` over the broker) replaces the session's subagent jobs (`background_jobs`, other kinds kept, `StartedAt` kept) and leaves its activity alone. The sidebar's `SubagentTree` reads them.

Limits: two subagents whose prompts name nothing of their first calls, or the same thing, are bound by order and can swap; a subagent's replies are not shown; `subagent_activity` (sub-agent time in reports) is not recorded.

## Activity

ACP has no hooks. The bridge reports the agent's activity through `Options.OnActivity` as it changes: `working` once a prompt is sent, `waiting` while a permission or question is open, `idle` when the last prompt is answered. A turn that ends other than cleanly (`cancelled`, `refusal`, `max_tokens`, `max_turn_requests`, an error) is also told to `OnTurnEnded` as `interrupted` or `failed`. A turn stays open while the agent's background work runs, so such work shows as `working`, never `background`.

## Snapshot and restarts

The snapshot (`GET /v1/sessions/{id}`) carries every open permission and question. A Legato that restarts finds the bridge again from its lockfile (`<runtime>/acp-bridge/<task>.json`), reads the snapshot and shows the open requests again; answering them reaches the agent, since the bridge and the agent live in the agent's pane, not in Legato (LEG-875's lesson).

## Known limits

- Elicitation URL mode, `session/fork`, HTTP MCP servers, and ACP's `fs/*` and `terminal/*` client methods are not supported.
- A tool call's arguments as the agent completes them reach the panel through the snapshot; the live card shows them as the call opened.

## Antigravity

Antigravity (`agy acp`, agy 1.5.25) is the first ACP tool, kind `antigravity`. Its profile (`cli.ACPTools["antigravity"]`) gives the role prompt in `session/new`'s `_meta.antigravity.systemPrompt.append` (agy ignores a `systemPrompt` without `append`), steers a running turn with a further `session/prompt` (agy's changelog), names its models `google/<model>`, and tells the person to run `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 agy acp --login` when `session/new` answers `-32000`.

### Launch

`AntigravityAdapter.LaunchCommand` types `<legato> agent acp --tool antigravity [--system-prompt-file "$LEGATO_ROLE_PROMPT_FILE"] [--mcp] [--model m] [--mode m] -- <agy> acp <launch_args> <tier args>`. `--model` and `--mode`, from the spawn or a tier, are the bridge's to set through ACP (`agy acp` has no such flags); every other argument is agy's. The adapter is a `NativeBindingAdapter`: the brief kickoff and the launch messages go over the endpoint, which holds them until the session is open. It has no hooks, no send-keys and no `InterruptAdapter` (interrupt is `session/cancel`). `agentForeground` is false for the kind, so a message is never typed into the pane, where the bridge would read it as the operator's line. Unattended agents get `--dangerously-skip-permissions` (`PromptsOffArgs`).

`legato agent acp` is the pane's foreground process, so the bridge and agy survive a Legato restart; Legato binds the agent again from `<runtime>/acp-bridge/<task>.json` (`discoverACPBridge`, from `DiscoverChimera` and `RecoverNativeEndpoints`). It binds before `session/new`, so the panel shows the start and any sign-in error.

### Sign-in and the sandbox

agy keeps its Google login in the OS keyring (Secret Service over D-Bus) unless `AGY_CLI_FORCE_FILE_TOKEN_STORAGE` is set. The sandbox hides the session bus (`DBUS_SESSION_BUS_ADDRESS` is unset) and `~/.local/share/keyrings`, so every agy Legato starts gets `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` (`ACPTool.Env`), sandboxed or not, and the operator signs in once with the same variable. The sandbox mounts `~/.gemini` (conversations under `antigravity-cli/`, settings under `config/`) and `~/.config/antigravity` (plugins' secrets) read-write (`agentState["antigravity"]`), and agy's binary read-only (`ToolInstalls`). agy's own `--sandbox` is never added. `legato doctor`'s `antigravity` check runs `env -u DBUS_SESSION_BUS_ADDRESS AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 agy usage --json`, then plain `agy usage --json` to tell a keyring-only login (warned, with the command) from none; it reads no file.

### What each surface does

| Surface | Antigravity |
|---|---|
| Spawn dialog, TUI, API, workflows (`agent: antigravity`), swarm roles, usage profiles, `agents.default_tool`, Argus delegations | yes |
| Native panel: conversation, thinking, tool calls, diffs, plan, permissions, questions, messages, interrupt, context fill | yes |
| Activity, progress clock, stages (from native `bash` and `patch` calls) | yes; no `background` |
| Legato's MCP tools (`legato mcp serve` in `mcpServers`, every `LEGATO_*` variable passed) | yes |
| Survives a Legato restart, open requests included | yes |
| Handoff advert (`agy` installed), `legato doctor`, setup | yes |
| Resume (session/load), Reload, interrupted agents | yes: `SupportsTaskResume`, `nativeResume` (no brief, no role prompt file), `LEGATO_SESSION_POLICY=resume` and `LEGATO_RESUME_SESSION_ID` read by `legato agent acp`; a session agy no longer has (-32002) starts anew with a notice |
| Models (config option `model`), effort (`thought_level`), modes (`session/set_mode`) from the panel; tiers (`--model`/`--mode` set over ACP at open) | yes (agy 1.5.25 offers 8 models, 4 thought levels, modes `default`, `accept-edits`, `plan`) |
| `/compact` | yes: `Profile.CompactCommand` sends agy's `/compact` as a prompt between turns, framed by `compaction_started`/`compaction_finished`; no focus words (`compactTools`) |
| Review-loop reviewer | yes: `review_passes.reviewer.agent: antigravity` (advertised by `review_passes_runtime.go`); it reports with `submit_review` through Legato's MCP server |
| Subscription usage | yes, opt in (`usage.antigravity.enabled`): `agyusage` reads `agy usage --json`, meters `antigravity.five_hour` and `antigravity.weekly` (see [Subscription usage](usage.md)) |
| Token usage report | not yet: the `session/prompt` result carries `usage`, which could be reported as Chimera's `agent.usage` is |
| Managed hooks, the hook gate | yes (LEG-979): the bridge runs `session_start` at open and `stop` at each clean turn end, holds the stop (`agent.stop_hold`, "checking <names>"), and sends a block back as the next prompt of the turn; `pre_tool`/`post_tool` are not run (see [Managed hooks](managed-hooks.md) § ACP agents) |
| Managed skills | not yet: agy has skills and plugins of its own, their format not researched |
| Accounts | no: one Google login per home |
| Session history | listed; transcripts not read (`transcript.ErrUnsupported`): agy's store is not documented |
| Engram | yes (LEG-1046): the packet heads the launch prompt, which the bridge gives agy in `session/new`'s `_meta`; the `ENGRAM_*` variables reach agy and its commands through `legato agent acp`'s environment; a resume keeps the engram session without a packet; a resume agy can no longer load boots the engram again in the kept session and gives its packet as the new session's system prompt (`Options.NewSessionPrompt`, `cli.ACPEngramNewSessionPrompt`, `engram` on the session's `PATH`); a failure is a notice in the panel |
| Subagents | yes (LEG-1053): `invoke_subagent` as a `spawn_agent` card with the subagent's tool calls as its activity, ended with the turn; running ones listed as the agent's subagent jobs (see § Subagents) |
| Blind sessions, sub-agent time | not yet |

### Known limits of Antigravity

- `/compact` relies on agy expanding the slash command in a prompt; that it compacts was not checked against a long session.
- A resumed session is opened with `session/load`, which takes no `_meta`: whether agy keeps the role prompt it was given at `session/new` is not documented. The resume skips the role prompt, as Codex's does.
- The lockfile is per task, as Codex's: a named slot's Antigravity agent (a reviewer) would share it with the task's main agent.
- `internal/server/chimera_stream.go` refreshes stream bindings for the main slot only (LEG-875), so a reviewer slot's panel loses its stream after a Legato restart.
- On macOS, Seatbelt mounts the same state folders; untried.
