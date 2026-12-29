# Codex native integration

Codex sessions that Legato launches are connected to Legato directly, not only through their tmux pane. Legato can start and steer turns, interrupt them and answer approvals without send-keys, and the web UI shows the session in the same native panel it uses for Chimera and Claude Code.

Unlike Claude Code, Codex needs no mod: it serves a protocol of its own. `codex app-server` holds the conversation, and the Codex terminal UI can run as one client of it (`codex --remote`). Legato's bridge is a second client of the same server. The app-server protocol is marked experimental and changes between Codex releases; the integration was built and verified against Codex 0.157.1, and resuming was checked again against 0.179.0 (see Task launch resumption).

## How it fits together

```mermaid
flowchart TB
  launcher[legato agent codex] -->|starts| bridge[Codex bridge]
  launcher -->|exec| terminal[Codex remote terminal]
  bridge -->|starts and connects| app[Codex app-server]
  terminal -->|WebSocket with token| app
  legato[Legato server] -->|native HTTP and SSE| bridge
```

1. **Launch.** With the bridge enabled, `CodexAdapter.LaunchCommand` types `<legato> agent codex -- <codex arguments>` into the pane instead of `codex <arguments>`. The arguments are the same as before: the role prompt as `-c developer_instructions=…`, `launch_args`, the role model, the tier's args.
2. **Launcher.** `legato agent codex` starts `legato agent codex-bridge <task-id>` as a child in its own process group, with its diagnostics going to `<runtime dir>/codex-bridge/<task-id>.log`, and waits for one line on its stdout: `{"type":"ready","url":"ws://127.0.0.1:<port>","token":"…"}`.
3. **Bridge.** The bridge starts `codex app-server --listen ws://127.0.0.1:0 --ws-auth capability-token --ws-token-file <file>` plus the session's configuration arguments, reads the address the server prints (`listening on: ws://…`), joins it as a client, serves the native agent protocol on a loopback port under a secret path, binds itself to the task's agent session, and only then announces `ready`.
4. **Terminal.** The launcher replaces itself (`exec`) with `codex --remote <url> --remote-auth-token-env LEGATO_CODEX_REMOTE_TOKEN <codex arguments>`, the token passed in the environment. The pane's foreground process is `codex`, exactly as in a session without the bridge. Because `exec` keeps the process ID, the bridge's parent is now Codex itself: it exits when Codex does, and takes the app server with it.
5. **One conversation, two views.** The terminal UI opens a thread on the server. The bridge follows that thread, so the terminal and the panel show the same turns, and either can drive them.

If anything on the way fails (no `codex` able to share an app server, the bridge not ready within 30 seconds, the bridge exiting), the launcher says why on stderr and starts plain `codex <arguments>`: the session is then driven through its terminal, as it always was.

### Why the configuration goes to the app server

A terminal UI attached with `--remote` does not apply its own `-c` overrides to the thread: the server owns the configuration. `-c developer_instructions=…` given only to the terminal has no effect, verified. So the launcher gives the app server every `-c`/`--config`, `--enable` and `--disable` argument of the session (and still passes them all to the terminal, harmlessly). `--model` does work from the terminal, which sends it with the thread it opens.

Hooks from `~/.codex/hooks.json` run inside the app-server process, not the terminal's. The app server is a child of the bridge, which is a child of the launcher in the pane, so it inherits `LEGATO_TASK_ID` and `LEGATO_EXECUTION_ID` and the activity hooks keep working. This is also why each agent session has an app server of its own.

### The update notice

Codex opens with a menu when a newer version is out, and nothing gets past it until a person answers. An agent Legato starts may have nobody at its terminal, so the launcher passes `-c check_for_update_on_startup=false` ahead of the session's own arguments. `launch_args: ["-c", "check_for_update_on_startup=true"]` turns it back on (a later override wins).

## Packages

- `internal/engine/codexbridge/` — the bridge. `client.go` is a JSON-RPC client over WebSocket (Codex omits the `jsonrpc` member). `session.go` keeps the conversation in the shape the panel reads; `tools.go` maps Codex items to native tool calls; `requests.go` maps approvals and questions; `commands.go` delivers messages and interrupts; `describe.go` and `model.go` serve models and settings; `stream.go` stamps each native event and serves the SSE stream through `internal/leaf/replaystream`, the replay ring both bridges share; `lockfile.go` advertises the bridge through `internal/leaf/bridgelock`. Engine packages may not import each other, so what bridges share with the same meaning lives in leaf packages ([ADR 1](../adr/0001-stdlib-leaf-packages.md)): the replay ring, the lockfile, and the call summaries (`internal/leaf/toolsummary`, shared with `acpbridge`). Look-alikes with different behaviour, such as `claudebridge`'s own summary keys, stay in their package.
- `internal/engine/codexprovider/` — the provider adapter: `translate.go` and `translate_response.go` hold the bidirectional flat-name map and both translation directions; `server.go` serves them on loopback, routing by provider id (see The provider adapter).
- `internal/cli/codex_bridge.go` — `RunCodexBridge`: starts the app server, hosts the bridge, binds and unbinds the agent session, broadcasts `agents_changed` IPC. `CodexAppServerAddress` reads the server's banner.
- `internal/cli/codex_provider.go` — `RunCodexProvider`: hosts the adapter for one session and logs only provider ids and the task.
- `cmd/legato/agent_codex.go` — the `legato agent codex` launcher and the `legato agent codex-bridge` host. `startSessionChild` starts and waits for either long-running child.
- `cmd/legato/agent_codex_provider.go` — the `legato agent codex-provider` host, the provider map read from `LEGATO_CODEX_PROVIDERS`, and the launcher's overrides.
- `internal/service/codex_bridge.go` — re-discovery from the lockfile, and `RecoverNativeEndpoints` (see Recovery).
- `internal/engine/hooks/codex.go` — `SetNativeBridge` switches the launch command; `BindsNativeEndpoint` makes launch messages wait for the bridge.

## Following the terminal's thread

The bridge does not create the thread; the terminal UI does, and the bridge learns of it from the server.

- **`thread/started`** is sent to every client. A thread that is not `ephemeral` and has no `parentThreadId` is the session's conversation; Codex also runs short-lived helper threads on the same server (one names the session, `threadSource: "thread_title"`) and subagent threads, which are ignored.
- **Joining.** `thread/resume` subscribes a client to a thread's events and returns its history, but fails with `no rollout found` until the thread's first turn has started: a new thread has nothing saved. So the bridge joins when the thread turns `active` (`thread/status/changed`, which unjoined clients do receive), retrying for about three seconds, or at once when the terminal resumed a thread with history (`codex resume`). One join runs at a time; a join asked for while one is in flight (the thread turning `active` during the first try on `thread/started`) adds its retries to that one rather than being dropped. Until joined it hears only `thread/started`, `thread/status/changed` and `thread/name/updated`.
- **After joining** it receives `turn/started`, `item/started`, `item/completed`, `item/agentMessage/delta`, `thread/tokenUsage/updated`, `turn/completed`. The history returned by the join is announced as events too, since nothing of it was known before.
- **A new thread in the terminal** (`/new`) replaces the conversation: the bridge clears its state and emits `run_finished` with reason `reset`, on which the panel re-reads the snapshot. The binding is under the Legato task ID, not the thread's, so it survives this.

## Task launch resumption

Legato saves the selected top-level thread ID and working directory through the bridge. The task launch dialog and TUI offer Resume/New when that provider has a saved conversation. Resume launches `legato agent codex -- resume <saved-thread-id> ...`. The terminal selects that thread on its app server, and the bridge joins it through the existing `thread/resume` path.

Resume restores the saved directory and `CODEX_HOME`. It does not inject fresh-session onboarding or replay the brief kickoff. A terminal thread change updates the saved record without changing the task-ID panel binding. Helper threads and child agents do not replace the record. An ephemeral agent saves its thread too, for **Reload agent** (see [Claude Code native integration](claude-code-native.md) § Reloading an agent). Saved IDs survive bridge shutdown. A missing provider transcript produces a visible error rather than a fresh conversation. Legato does not import previously stopped sessions whose IDs it never recorded.

**No permission overrides on a resume.** Since 0.179 the Codex terminal UI ends at once when it resumes a thread on a remote app server with a permission choice on its own command line: `Error: Permission overrides are not supported when resuming a remote task.` (`ResumePermissions` in Codex's `tui/src/resume_permissions.rs`). It counts a `-c`/`--config` for `approval_policy`, `approvals_reviewer`, `default_permissions`, `sandbox_mode`, `sandbox_workspace_write.*`, `permissions.*` or `network.*`, and the flags `-s`/`--sandbox`, `-a`/`--ask-for-approval`, `--approve-for-me` and `--dangerously-bypass-approvals-and-sandbox`. Legato writes such arguments itself: `PromptsOffArgs` for an unattended agent (a reviewer resumed for a later pass, a handed-off task), `sandbox_mode` under Seatbelt, and whatever `launch_args` or a tier holds. So on a resume the launcher leaves them out of the terminal's command line (`codexTerminalArgs` in `cmd/legato/agent_codex.go`) and names them on stderr; the app server still gets the `-c` ones, which a thread opened later with `/new` starts with. A new conversation's terminal keeps them all, and so does a session started without the bridge. Codex restores the permissions the thread was saved with, whatever the app server's configuration says (checked: a thread first started with `approval_policy="never"` and `sandbox_mode="danger-full-access"` resumes as Full Access); to change a saved conversation's permissions, change them in its terminal (`/permissions`) or start a new conversation. `config.toml` is not an override: `approval_policy` and `sandbox_mode` in `~/.codex/config.toml` or a trusted project's `.codex/config.toml` do not stop a resume (checked).

The storage root is the captured `CODEX_HOME`, or the launching user's `~/.codex`. A deleted transcript leaves the saved ID intact and reports the provider's error in the terminal. Choose **Start new session** to replace it after the new thread reports its identity. Missing or mismatched workspaces and conflicting session/workspace launch flags are launch errors, not permission to start fresh.

**Transcripts in the session history.** The session history reads a Codex thread's rollout, read only and bounded (`internal/engine/transcript`): `<CODEX_HOME or ~/.codex>/sessions/YYYY/MM/DD/rollout-*-<thread id>.jsonl`, its `session_meta` line for the thread ID, folder and start, and `response_item` messages for the first prompt and last answer (user turns that open with `<`, Codex's environment and instructions, are skipped). This is Codex's documented layout; it was not checked against an installed Codex. See [Database](database.md) § Session history.

## Behaviour

**Messages.** To an idle thread a message is `turn/start`; during a turn it is `turn/steer` with the turn's ID, which folds it into the turn. A steer the server refuses (the turn ended meanwhile) becomes a `turn/start`. `turn/start` works on a thread the bridge has not joined, which is how a message can open a thread's first turn; the bridge joins right after. The bridge never answers "busy".

**Messages before the terminal is ready.** The agent is bound before the terminal is even started, so the panel is native from the first moment and can show what the terminal asks on its way up. A message sent before the terminal has opened a thread is held, shown in the conversation at once, and delivered as one turn when the thread appears. The bridge reports the directory it was launched in as the session's working directory until the thread says where it works; without one, Legato's message path refuses a message before it reaches the bridge.

**What the person typed.** Codex reports a turn's input back as one `userMessage` item: every piece of text that was sent, run together. The bridge remembers what it sent, so a held message is not shown a second time and context attached to a message (`@path` snapshots, appended with `?append=true` and sent as extra text inputs of the next turn) is not shown as part of what the person wrote.

**Tool calls.** `commandExecution` becomes a native `bash` call with the login-shell wrapper removed (`/usr/bin/zsh -lc 'git status'` → `git status`), its output and exit code. `fileChange` becomes a `patch` call carrying each file's path, kind (`add`, `delete`, `update`) and diff, which the panel draws as a diff per file. `mcpToolCall` and `dynamicToolCall` keep their name (`server.tool`) and arguments; `webSearch` is `web_search`. `agentMessage` and `plan` items are assistant text. Review-mode items are not shown; a `contextCompaction` item is not drawn but reported as `compaction_started`/`compaction_finished`, and the bridge serves `POST /v1/sessions/{id}/compact` as `thread/compact/start` (see [Compacting an agent](compaction.md)).

**Reasoning.** A `reasoning` item is what the model thought before a reply or a call. The bridge shows its summary: `item/reasoning/summaryTextDelta` as it streams (`reasoning_text_delta`, with a paragraph break where `item/reasoning/summaryPartAdded` opens a further part), and the completed item's `summary` as the thought's final text (`reasoning_text_done`, and a `reasoning` part in the snapshot, ahead of the reply or the calls it led to). A model that lets its reasoning itself be read sends `item/reasoning/textDelta` and a `content` list; that is shown when there is no summary. History read on joining a thread carries its reasoning items too.

Codex makes a summary only when told to. By default the item arrives with an empty `summary` and no deltas (checked with GPT-6-Astra), and nothing is shown. To have summaries:

```toml
# ~/.codex/config.toml
model_reasoning_summary = "detailed"   # or "concise"
```

Codex 0.179 deprecates `-c` for this key (it still applies, with a warning in the terminal at each start), so it is no longer the example for `adapters.codex.launch_args`.

**Approvals.** The app server sends an approval to every client as a request (`item/commandExecution/requestApproval`, `item/fileChange/requestApproval`); whichever client answers first settles it, and the others are told by `serverRequest/resolved`. The bridge raises each as a native permission request, so the panel's card and the terminal's own dialog are up together. A command approval lists the server's `availableDecisions` as options: **Allow once** (`accept`), **Allow for this session** (`acceptForSession`), **Allow, and don't ask again for commands that start with …** (`acceptWithExecpolicyAmendment`), handed back to the server unchanged. A file-change approval shows the change and offers once or for the session. Denying sends `decline` where the request can be declined; a request that offers only `cancel` is cancelled, which ends the turn. Unlike a Claude Code request, an approval is raised whether or not a viewer is attached: it is in the snapshot for a panel opened later.

**Denial feedback.** Codex's decisions carry no message, so feedback is sent as the person's next message: into the turn still running after a decline, or as a new turn once a cancelled turn has ended.

**Questions.** `item/tool/requestUserInput` becomes a native question request (the same card as Claude Code's `AskUserQuestion`), answered with `{answers: {<id>: {answers: […]}}}` or, when dismissed, with no answers. This path follows the protocol's types; no live session produced such a request during verification.

**Other requests.** `mcpServer/elicitation/request`, `item/permissions/requestApproval` and requests about other threads (a subagent's) are not answered by the bridge. The terminal shows each of them, and the panel shows the terminal's prompt (see below).

**Interrupt.** `turn/interrupt` with the turn's ID. The turn completes as `interrupted`.

**Context usage.** `thread/tokenUsage/updated`: the last request's `totalTokens` is the fill, `modelContextWindow` the window.

**Model and effort.** The selector lists `model/list` (hidden models left out), the thread's own model first. Codex takes a model and an effort with a turn, so a choice made in the panel goes with the next turn Legato starts (`turn/start` `model`, `effort`) and holds for the thread from then on; a turn typed at the terminal before that still uses the thread's own. `thread/settings/updated` keeps the panel in step with a change made in the terminal. Effort levels offered are the chosen model's own.

**Not supported from the panel.** Chimera-style modes: the bridge lists none and answers `409` to a change.

## Legato's tools in a session

With `agents.mcp.enabled`, `CodexAdapter.LaunchCommand` defines Legato's MCP server for the session through configuration overrides, ahead of the person's `launch_args`: `-c mcp_servers.legato.command="<legato>"`, `-c mcp_servers.legato.args=["mcp","serve"]` and `-c mcp_servers.legato.env_vars=[…]`. Nothing is written to `~/.codex/config.toml`. Because the launcher gives every `-c` to the app server, the server process that starts MCP servers gets them, bridge or no bridge.

Checked against Codex 0.157.1:

- Codex starts an MCP server with a short list of variables. `env_vars` names the ones to pass on; a name that is not set is skipped. Legato passes the session IDs and what locates the same Legato (`LEGATO_CONFIG`, `LEGATO_HOME`, the XDG directories, tmux).
- The tools run without an approval request (they are annotated as not destructive and closed-world).
- Codex does **not** give a server's MCP `instructions` to its model, and it keeps MCP tools out of the model's tool list until they are looked up. So the guidance about the tools is part of the launch prompt (`developer_instructions`), through `service.ToolsPromptAdapter`; a plain session, which had no launch prompt, now has one.
- The bridge names an MCP call `<server>.<tool>` (`legato.show_card`), which is what the native panel recognises.

See [Agent tools](agent-mcp.md).

## The provider adapter (local models)

Codex sends each MCP server's tools to the model as one Responses API tool of `type: "namespace"` holding the nested functions. Providers built on llama.cpp — LM Studio among them — accept that tool and silently drop it, so the model never sees any MCP tool, Legato's or any other server's, while the launch prompt still tells the agent to use them (openai/codex#23186, closed *not planned*: "a provider that only accepts flat function definitions needs to translate both the schema and the returned call name"; ggml-org/llama.cpp#24295). Codex has no setting that flattens them.

`adapters.codex.flatten_namespace_tools` fixes it per session, for a provider the operator has already defined in `~/.codex/config.toml` with `wire_api = "responses"`:

```yaml
adapters:
  codex:
    flatten_namespace_tools:
      lmstudio: http://127.0.0.1:1234/v1   # the provider's own base URL
```

With the setting on, every Codex session's launcher starts one more child beside its bridge, `legato agent codex-provider <task-id>`: a loopback proxy (`internal/engine/codexprovider`) that

- flattens every namespace tool into plain function tools named after Codex's legacy flat naming (`mcp__legato__show_components`), sanitised and de-collided, preserving the nested tool's schema and `defer_loading`;
- restores the model's calls to the namespaced shape Codex's tool router dispatches — in the streamed answer, event by event, and in whole bodies — and rewrites the namespaced history items Codex replays in later requests;
- routes `/<provider-id>/<rest>` to that provider's configured upstream origin, forwarding every header untouched: it holds and learns no credential, forces `Accept-Encoding: identity` because it rewrites the bodies, and logs only method, path, status, duration and translation counts.

The launcher then appends, after every other argument so it wins, `-c model_providers.lmstudio.base_url="<adapter>/lmstudio/v1"` — the upstream's own path rides behind the adapter's address. Both the terminal and the app server carry the override, and a resume keeps it (`base_url` is not a permission key). The override is inert for a session whose model is not on that provider, which is why it is always appended: a provider chosen by the operator's own `model_provider`, a `--profile` or `models.<slug>.provider` is covered too, without Legato reading `~/.codex/config.toml`. Nothing is ever written to that file; auth (`env_key`) and the rest of the operator's definition stay theirs.

An MCP call made this way is a real `mcpToolCall` — the bridge names it `legato.show_components` and the panel draws the card in the conversation, unlike the shell workaround of piping MCP JSON to `legato mcp serve`, which needs an approval per call and never draws inline.

- The adapter listens on `127.0.0.1` only, works inside Legato's sandbox (bwrap shares the host network), and ends with its session.
- If it does not come up, the launcher says why on stderr with its log and starts the session without it: exactly the session it would have been without the setting.
- With `adapters.codex.native_bridge: false` the launcher does not run, so a session on such a provider keeps today's behaviour (no Legato tools): a known limit.
- Hosted tool types the provider also drops (`web_search` and friends) pass through the adapter untranslated, as they do without it.

## Prompts only the terminal shows

Some prompts never reach any client as a request: the update notice, a directory or hook trust question on a new repository, a picker opened in the terminal. The native panel asks the server every two seconds what the agent's terminal is showing (`detect_prompt`), and the prompt detector reads any numbered menu with a cursor on one of its options (`internal/engine/prompt/menu.go`, prompt type `menu`), whichever tool drew it. The panel shows it as **`<Tool> is asking in its terminal`** with the text above the menu and a button per option; choosing one sends `answer_terminal_prompt` with the keys that move the cursor there and confirm (`Down Down Enter`), which the server presses only if the screen still offers them, and only while `codex` is in front; **Cancel (Esc)** is offered when the menu's hint mentions it. The card stays until the screen moves on (see [web UI](web-ui.md) § Terminal prompts in the native panel). **Open terminal** switches the agent to its terminal view.

The card is hidden while the agent has a request of its own open, since the terminal shows that same request as a dialog. It applies to every native session, so Claude Code's workspace trust question and pickers are covered too. A prompt that is not a numbered menu (free text, a form) is not detected: use the terminal.

## Recovery

- **Legato restarts.** The app server and the bridge are children of the pane, not of Legato, and the binding is stored in the database, so a session stays native across a restart of the TUI or the web server. When Legato starts, `RecoverNativeEndpoints` runs once in the background over every running agent, for Chimera, Claude Code and Codex alike: a binding whose endpoint still answers is left alone; an agent with no usable binding is bound to the endpoint its session advertises (a bridge lockfile, a Chimera instance lockfile) when that endpoint is alive and serves the agent; a binding to an endpoint that is gone is cleared, so the agent is shown through its terminal. An agent downgraded to its terminal on purpose is bound again by this pass if its endpoint is still running: Legato keeps no record of the choice.
- **Codex exits.** The bridge notices its parent is gone, clears its binding, removes its lockfile and token file, and stops the app server (on Linux the kernel also signals the app server if the bridge is killed).
- **Downgrade and upgrade.** "Downgrade to tmux" clears the binding while the bridge keeps running. It also marks the session `native_off` (`NativeDowngrader.DowngradeToTmux`, migration 097), so a restart of Legato (`RecoverNativeEndpoints`) leaves it on its terminal; binding it again clears the mark. "Upgrade to native panel" (`POST /api/agents/{task_id}/chimera/discover`) re-binds from `<runtime dir>/codex-bridge/<task-id>.json` after verifying the endpoint is loopback, alive and serving that task.
- **Snapshots.** The web server passes a pending request's `plan` and `options`, and `pendingQuestions`, through from the endpoint's snapshot, so a panel that opens or re-reads while the agent is waiting draws the same card a live event would.

## Configuration

```yaml
adapters:
  codex:
    native_bridge: false   # default true; false starts plain `codex`, driven by send-keys
    launch_args: ["--search"]
    flatten_namespace_tools:
      lmstudio: http://127.0.0.1:1234/v1   # see The provider adapter (local models)
```

## Debugging

- `<runtime dir>/codex-bridge/<task-id>.log` holds the bridge's stderr. `<task-id>.json` is its lockfile (the endpoint is in `url`) and `<task-id>.token` the app server's token.
- `<runtime dir>/codex-provider/<task-id>.log` holds the provider adapter's: one line per request — method, path, status, duration and translation counts — never a body, header or credential.
- `curl <endpoint>/v1/sessions/<task-id>` shows the bridge's snapshot.
- `codex app-server generate-ts --out <dir>` writes the protocol's types for the installed Codex: the reference for every method and notification named here.
- A second client is easy to attach by hand: any WebSocket client that sends `Authorization: Bearer <token>`, then `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"x","title":"x","version":"0"},"capabilities":{"experimentalApi":true}}}` and `{"method":"initialized"}`.

## Known limits

- LEG-686's host-owned operator-key boundary is Claude-first. Codex's app-server token still reaches the terminal through `LEGATO_CODEX_REMOTE_TOKEN` and a runtime token file; protecting Claude's bridge does not close this upstream access path or establish Codex isolation from self-authorization. The shared native client supports private Basic-auth URLs and refuses credential-bearing redirects, but that alone does not secure Codex's app server.
- The provider adapter rides on the launcher, which runs only with the native bridge on. With `native_bridge: false` and a provider that drops namespace tools, a session keeps today's behaviour: no MCP tools on such a provider (see The provider adapter).
- An adapter that does not come up leaves the session without Legato's tools on that provider, and the launch prompt's tools guidance is then wrong for that session: the launcher says so on stderr rather than fail the launch.

- A resumed conversation keeps the permissions it was saved with: permission arguments are not sent with a resume (see Task launch resumption). So a conversation saved outside Legato's Seatbelt sandbox and resumed inside it keeps Codex's own sandbox, which cannot start there. Not exercised.
- The app-server protocol is experimental. A Codex without `app-server`, `--remote` and `--remote-auth-token-env` is started without the bridge.
- A model or effort chosen in the panel takes effect with the next turn Legato starts, not at once.
- Reasoning is shown only when Codex makes a summary of it, which it does not by default (see Reasoning).
- `requestUserInput` questions, MCP elicitation and wider-permission requests were not exercised against a live session; the last two are left to the terminal.
- Subagent threads are not shown in the panel.
- Resolved approval cards are appended after the conversation when the panel re-reads its snapshot, as they are for the other native agents.
- The shell hooks from `legato hooks install --tool codex` still own activity (working, waiting, idle). The bridge adds only a turn that did not complete: `turn/completed` with status `interrupted` or `failed` is reported as `TurnEnded` (`Options.OnTurnEnded`, after `TurnEndedDelay` and only when no new turn has begun), which moves a session still working or waiting to idle or `error`. See [Agent states](agent-states.md).
- Each user message it sees reach the thread live (not the history loaded on joining) goes to `Options.OnUserMessage`, which `legato agent codex-bridge` reports as `BridgeHost.OperatorTurn`: an untagged one closes the agent's operator items. See [Agent states](agent-states.md) § Operator items beside activity.
