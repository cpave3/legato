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
