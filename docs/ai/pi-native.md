# Pi native integration

Legato drives the Pi coding agent (`@earendil-works/pi-coding-agent`, <https://pi.dev/>) over Pi's own RPC mode, `pi --mode rpc`: LF-delimited JSON commands on stdin, responses and events on stdout, diagnostics on stderr. Tested against Pi 1.12.0. Kind: `pi` (LEG-1133).

## Parts

| Part | Where | What it does |
| --- | --- | --- |
| Bridge engine | `internal/engine/pibridge` | RPC client (`rpc.go`), session model and snapshot (`session.go`), streaming blocks keyed by `contentIndex`, tool mapping (`tools.go`), `extension_ui_request` → permission/question (`requests.go`), describe routes (`describe.go`), SSE fan-out (`stream.go`), lockfile `<runtime>/pi-bridge/<task>.json` (`lockfile.go`, protocol `legato-pi-bridge/1`). Imports stdlib and `internal/leaf/*` only. |
| Adapter | `internal/engine/hooks/pi.go` | `PiAdapter`: launch line, role prompts, tools/knowledge/reviews prompt, `PromptsOffArgs` = `--no-approve`, skills (`LEGATO_PI_SKILLS_DIR`, `/skill:<name>`), managed hooks (bridge-run, as ACP), `BindsNativeEndpoint`, `TakesEngram`, `ToolCallStream`. |
| Embedded extension | `internal/engine/hooks/pimod/legato/index.ts`, `InstallPiMod` | Loaded with `-e`. Registers `legato mcp serve` with `pi.registerMcpServer(..., exposure: "direct")` when `LEGATO_PI_MCP=1` and `LEGATO_BIN` are set, and adds `LEGATO_PI_SKILLS_DIR` in `resources_discover`. Writes nothing into `~/.pi/agent/mcp.json` or `.pi/mcp.json`. Installed to `<data_dir>/pi-mod/legato/index.ts`. |
| Runner | `internal/cli/pi_bridge.go`, `cmd/legato/agent_pi.go` | `legato agent pi [--system-prompt-file p] [--mcp] [--extension f] -- pi --mode rpc …`: the pane's process. Starts Pi in its own process group (stderr → `<runtime>/pi-bridge/<task>.log`), serves the native endpoint on loopback behind a secret path, binds through `BridgeHost`, prints a plain transcript; a typed line is a message. |
| Transcript reader | `internal/engine/transcript` (`Pi`) | `<PI_CODING_AGENT_DIR or ~/.pi/agent>/sessions/--<cwd with / \ : → ->--/<ts>_<id>.jsonl`; header `{"type":"session","id","cwd"}`, then `{"type":"message","message":{role,content}}`. |
| Store | migration `20261231T044954_pi_agent_kind.sql` | Adds `pi` to the `agent_kind` CHECK of `task_native_sessions` and `agent_conversations` (same rebuild as the Antigravity migration). |

## Launch

`PiAdapter.LaunchCommand` types:

```
<legato> agent pi [--system-prompt-file "$LEGATO_ROLE_PROMPT_FILE"] [--mcp] [--extension <data>/pi-mod/legato/index.ts] -- <pi> --mode rpc <launch_args> [--model <provider/id>] <tier args>
```

The runner then appends `--append-system-prompt <file>` on a fresh start, or `--session <id>` on resume (never both: a resume does not replay onboarding), and `-e <extension>`. An explicit spawn model strips `--model`/`-m` from `launch_args`. `--approve` is never passed. Unattended agents get `--no-approve` (`PromptsOffArgs`), which declines project-trust prompts instead of trusting.

`pi` is found by `piCommand` (`cmd/legato/pi_runtime.go`): `adapters.pi.command`, else `pi` on `PATH`, else `~/.local/bin/pi`.

## Session

- **Start**: `get_state` (session ID, file, model, thinking level), then `get_available_models`, `get_available_thinking_levels`, `get_commands`, `get_session_stats`; on resume, `get_messages` hydrates the history. The session ID is saved with `OnIdentity` (store `pi`, storage `PI_CODING_AGENT_DIR` or `~/.pi/agent`).
- **Turns**: `prompt`; while busy, `steer`. A turn is over at `agent_settled`, never `agent_end` (which precedes auto-retry, overflow compaction and queued follow-ups).
- **Streaming**: `message_update` text/thinking start/delta/end, keyed by `contentIndex`. Pi may close a thinking block after text has started; the bridge tracks open blocks by index.
- **Tools**: `tool_execution_start/update/end`. `bash` → shell card (`exit_code`, output), `edit` → diff (from `details.patch` when present), `write`, `read`, `mcp__<server>__<tool>` → `<server>.<tool>`.
- **Usage**: each assistant `message_end` with `usage` is reported through `agent.usage` (`RecordChimeraUsage`, which now takes `chimera` and `pi` executions and records `Tool` = the execution's kind). The context fill is separate: `message_update`/`message_end` totals and `get_session_stats` feed `usage_updated`. At `agent_settled` the bridge refreshes `get_session_stats` *before* publishing `run_finished`, so the final fill precedes the turn's end. A stats/compaction result with no token count is unknown: the stored fill is cleared and `usage_updated` carries `usedContextTokens: null`, never a kept pre-compaction number.
- **Interrupt**: `abort`, which also cancels every open dialog. **Stop**: SIGTERM/SIGHUP → abort, close stdin, wait up to 10 s, kill the group.
- **Compaction**: `compact` with `customInstructions` (focus instructions are accepted: `compactTools["pi"].takesFocus`).
- **Model**: GET/POST `/model` maps to `set_model` (`provider`, `modelId`) and `set_thinking_level`.
- **Dialogs**: `extension_ui_request` `confirm` → native permission; `select`/`input`/`editor` → native question; answered with `extension_ui_response`. Pi's core tools never ask; only extensions do.

## Resume

`SupportsTaskResume("pi")` is true and `nativeResume` covers it, so the brief is not sent again. Pi refuses a session saved under another cwd (it asks to fork, which RPC cannot answer) and exits 1 on an unknown ID (`No session found matching '<id>'`). The runner surfaces the tail of Pi's log in the error and reports `ActivityError`; it never falls back to a fresh session silently.

## Sandbox

`agentState["pi"] = [".pi"]` (read-write), `toolStateVars["pi"] = PI_CODING_AGENT_DIR`, skills `.pi/agent/skills` and `.agents/skills`, `<data>/pi-mod` read-only. Pi's install is mounted read-only through `ToolInstalls`; `toolInstallPaths` now mounts the enclosing `node_modules` (or package root) of a symlinked `#!/usr/bin/env node` script, which is how npm installs `pi`.

## Model selection and LEG-1131

What works on this branch: a model reaches Pi through every seam `main` already has. A tier's `launch_args` (`adapters.pi.tiers`) carries `--model provider/id` — verified live against Citron — and anywhere a spawn names a direct model (`AgentSpawnOptions.Model`: the Reeve's `reeve.model`, a swarm worker's `swarm.worker.model`, an engram boot's model) `PiAdapter.LaunchCommand` strips every `--model`/`-m`/`--model=` form from the adapter's base `launch_args` and appends `--model <chosen>`, so the choice at spawn wins over the base `launch_args` (`pi_test.go`). A tier's `launch_args` come last and win over both, as with every adapter. Pi's model IDs are provider-qualified (`provider/id`, spaces allowed).

The launch-model capability contract (LEG-1131, PR #766) is implemented by `internal/engine/hooks/pi_models.go`: `PiAdapter.ModelCapabilities` reports `ProviderQualified: true`, `AllowsCustom: true`, models enumerated from `adapters.pi.models` and from the providers and their `models[].id` in `<PI_CODING_AGENT_DIR or ~/.pi/agent>/models.json`, and `ResolveLaunchModel` rejects bare names, providers a readable `models.json` does not configure, and models a provider that enumerates models does not declare — because `pi --model provider/unknown` warns and continues rather than failing, so a launch-time choice must be validated before it starts. An exact `adapters.pi.models` entry is trusted as-is, even on a provider `models.json` does not configure. A model's `name` resolves to its canonical `id` (`citron/muse-glimmer-1.5` → `citron/Muse Glimmer 1.5 30B INT4 (Q4_K)`); a missing `models.json`, or a provider enumerating no models, leaves any qualified ID to Pi's built-in catalog, while a `models.json` that exists but cannot be read (or is not JSON) refuses explicit choices instead of falling back. Discovery only decodes each model's `id` and `name`; private provider fields are ignored and no credential command is ever run. A `pi --list-models` probe can still come later; no schema, no migration, no UI change of its own.

Independently of that: #766's migration `20261231T043537_handoff_agent_model.sql` (`ALTER TABLE handoffs ADD COLUMN agent_model`) sorts before this one's `20261231T044954_pi_agent_kind.sql` and touches different tables; there is no conflict in either merge order. Both change `cmd/legato/configured_adapters.go`, a textual conflict to resolve at merge, not a design one.

## Not yet

- Blind sessions (`BlindSupported("pi")` is false) and the eval judge.
- Claude accounts do not apply.
- `pre_tool`/`post_tool` managed hooks (as for every bridge-run tool).

## Quaver

Pick **Quaver** or pass `{"agent_kind":"quaver","model":"local/coder"}` on the task agent route with a configured model. The configured adapter copies Pi's command, tier arguments, model source and capabilities. Only Quaver adds `-e <data>/pi-mod/quaver/index.ts`. Both get Legato's normal extension. The bridge takes the kind from the owning session over `endpoint.session`, requires the extension command `quaver-status` before recording a Quaver identity or submitting work, and passes `--session-dir <Pi agent directory>/quaver-sessions` on both launch and resume. The same Pi RPC process, approvals, cancellation, managed hook runner, skills, sandbox mounts and native panel apply. Quaver shares Pi's model configuration. Quaver also accepts the Pi tiers through usage profiles and evals. Readiness reuses the Pi doctor checks. Use `with.agent: quaver` in workflows. See [controlled trials](evals.md#controlled-pure-sessions).

### What Pi 1.12.0 allows

- `session_before_compact` handles manual and automatic Pi resets. The last user or assistant entry ID anchors the retained tail. Pi renders summaries as user messages, so Quaver stores a fixed marker with no transcript text. The `context` hook replaces it with earlier messages from the current JSONL branch and verifies complete tool batches before shortening anything. Pi’s stats and `get_messages` can differ from the rebuilt request.
- `context_with_system` runs after Pi restores its prompt and tool declarations. It estimates input including those messages and excluding local tool details and usage records. It starts looking for savings with one quarter of the input budget left (at most 6,144 tokens). At 32,768 with 8,192 output the soft threshold is 16,896. Until within 2,048 of the hard limit it requires savings of at least a third of that headroom to avoid frequent small rewrites.
- Pressure checkpoints use `pi.appendEntry("quaver.projection.v1", …)`. They do not start a Pi compaction, interrupt a turn or generate a summary request. The checkpoint records the excerpt and omission boundaries and the retained assistant positions, counted in the original non-system messages. The latest checkpoint on the branch applies across reopens. Pi resets save the same projection in compaction details. Older checkpoints retain their original behavior until the next reset. Between checkpoints new results do not move the boundaries. Pi, other extensions and the provider can still change the prompt or cache behavior.
- Fresh tool text gets 8,192 characters, compacted text 1,024, plus labels. Excerpts keep the head, the first diagnostic keyword region and the end. Older successful reads without diagnostics become references by call ID.
- If excerpts still exceed 55% of the input budget at a checkpoint, Quaver selects exchanges between user messages. It favors the two latest exchanges with actions and examples of other tools within 18% of the budget. It keeps up to two recent text-only exchanges within 5%. For a long exchange it can keep just complete tool batches, dropping the separate assistant report with the omitted work. If less than 2,048 tokens remain, it tries one recent action exchange with an 8% allowance. These are selection targets. The newest batches, errors, diagnostic matches and images can exceed them. Tool evidence stays in tool results. No user message is discarded or rewritten.
- Projection scans history linearly. It can miss a diagnostic or omit an earlier assistant decision or successful operation. The session retains what Pi received, which may already be truncated. A growing user history alone eventually fills any fixed window. At 32,768 with 8,192 output the serialized request ceiling is 67,584 bytes including all framing sent in the payload. For example, 120 user messages of 550 ASCII bytes each would leave just 1,584 bytes for the rest of the request, including JSON. Use a larger window or start a fresh session with explicit carryover rules when mandatory content no longer fits.
- The final `before_provider_request` guard measures the complete serialized payload in bytes divided by three. It reserves 2,048 tokens for framing plus at least 8,192 or the requested output allowance (`max_completion_tokens`, `max_output_tokens`, `max_tokens`, falling back to the model maximum). There is no fixed upper window. A large mandatory history, large tool schemas or a change during provider conversion can still stop a request. Tokenization, images and inaccurate model metadata can defeat the estimate. RPC verification uses OpenAI completions.
- Pi catches thrown hook errors. Quaver explicitly cancels compaction or notifies and aborts the turn on missing pairs or excess essential state. Context edits, branch summaries, custom messages and foreign checkpoints are unsupported for reconstruction. Use a new task session or reconcile an uncertain operation from its original transcript before continuing. Other extensions that replace compaction or rewrite the final payload are untested. A model can still choose to repeat a command. There is no exactly-once guarantee for external effects.
- The bridge refuses busy resets. Pi's manual RPC compact would abort the active operation. A correction can be steered while a tool runs, then compacted once the result is durable. Missing results block inference in the hook fixture. A controlled reopen uses Pi RPC to reload the saved file in the same process. It does not simulate a process crash.

### Reproduce the comparison

Use Node 24, Python 3 and Pi 1.12.0. From the repository root, run the following with a temporary Pi installation or substitute a matching absolute executable path.

```sh
node internal/engine/hooks/pimod/quaver/quaver.test.mjs
fixture=$(mktemp -d)
npm install --prefix "$fixture" --ignore-scripts --no-fund --no-audit @earendil-works/pi-coding-agent@1.12.0
node scripts/quaver-bench.mjs "$fixture/node_modules/.bin/pi"
```

Run focused integration checks separately. The Go bridge tests need loopback listeners.

```sh
GOMAXPROCS=4 go test -p 3 ./internal/engine/pibridge ./internal/engine/managedhooks
GOMAXPROCS=4 go test -p 3 ./internal/engine/{hooks,store,transcript} ./internal/{cli,service,server,tui/overlay} ./cmd/legato -run 'TestQuaver|TestPi|TestAPi|TestInstallPi|TestThePiKind|TestConfiguredAdapters|TestSpawnAgentResumesNativeConversationWithoutFreshKickoff|TestRunPiBridge|TestNativeSessionStorageDirPi|TestAdaptersEndpointIncludesModelCapabilities|TestTaskAgentEndpointHandlesModel|TestAgentSession'
web/node_modules/.bin/vitest run --root web --maxWorkers=2 agentKind.test.ts AgentKindBadge.test.tsx AgentSelectToolLogos.test.tsx AgentToolMark.test.tsx agentPicker.test.ts
```

Remove the temporary installation afterwards. The script creates and removes separate temporary homes, workspaces, Pi settings and sessions. It runs real Pi RPC against an isolated loopback OpenAI-compatible mock.

Seed synthetic read pairs. Pi runs a failing Python check across checkout.py and price.py. During the tool call steer a correction overriding the original file choice. Abort the next generation after it sees the correction and noisy failure. Restart by ID, explicitly compact with automatic compaction disabled for consistent timing, then prompt once. The mock proposes a specific edit only if the request contains the goal, correction, rejected approach and failure. Its Pi summary extracts known facts from the summary input. Pi executes the edit. A separate verification checks the fix and untouched checkout.py. The 128K Quaver case also reopens the checkpoint, adds a long turn, resets again and checks that an oversized prompt reaches no provider. The 512K control leaves auto-compaction enabled.

Earlier direct Pi RPC timings, one sample per row, before the script added a settled reopen. These figures measure the mock benchmark outside Legato Evals. Token estimates here use serialized UTF-8 bytes divided by four, including JSON. The pre-abort column measures the actual request after projection. Open includes process startup and RPC setup. Action measures from the start of reset (or the control prompt) to the edit tool start, excluding open. All times are milliseconds.

| Window | Agent | Pre-abort | Summary input | Next input | Open | Compact | Action |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 262,144 | Pi | 234,439 | 64,497 | 19,623 | 166 | 27 | 34 |
| 262,144 | Quaver | 11,850 | 0 | 11,869 | 172 | 3 | 33 |
| 131,072 | Pi | 121,609 | 30,808 | 19,620 | 175 | 26 | 33 |
| 131,072 | Quaver | 7,547 | 0 | 7,566 | 169 | 3 | 31 |
| 262,144 to 131,072 | Pi | 234,439 | 64,497 | 19,623 | 163 | 26 | 33 |
| 262,144 to 131,072 | Quaver | 11,850 | 0 | 11,869 | 174 | 3 | 32 |
| 524,288 control | Pi | 352,667 | 0 | 352,686 | 167 | — | 40 |
| 524,288 control | Quaver | 345,637 | 0 | 345,655 | 168 | — | 66 |

The respective saved histories were about 252,091, 130,614, 252,091 and 379,378 token equivalents. Each next request included about 601 instruction and 711 tool-schema tokens. No live Legato MCP catalog, repository prompts or large tool inventory was loaded. The control retained a sentinel beyond 262K. Both agents passed all four cases with one test tool call, one edit, zero rereads and zero repeated calls. Quaver made zero summary requests, Pi made one per reset. Full-history scanning costs time on the control. These measurements establish deterministic recovery on a read-heavy fixture. Real model judgment, prompt processing, cache behavior, end-to-end speedup and production reliability remain unproven. Continue isolated evaluation. No rollout.
