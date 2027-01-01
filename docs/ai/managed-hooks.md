# Managed hooks

Legato keeps a folder of managed hooks: hooks the operator writes once, which Legato gives to the agents it starts, translated for each agent tool, on unless something turns them off (spec LEG-687; Phase 1 milestone tickets LEG-693 to LEG-704). The first is CodeEval's net-debt gate at the end of each turn. Site page: `agent-tools/managed-hooks`.

A managed hook is never a repository's own hook (`.claude/settings.json`, `.chimera/hooks/`) nor one in the operator's agent-tool settings (`~/.claude/settings.json`): those reach every session of their tool, and Legato neither reads nor changes them here.

## Phase 1 scope

Phase 1 (this milestone) delivers managed hooks to Claude Code, with a global off switch, and LEG-979 to ACP agents (Antigravity) through their bridge (§ ACP agents). What exists so far (LEG-694):

- the setting `managed_hooks.dir` and the folder;
- the scan and full validation of `HOOK.yaml` (`internal/engine/managedhooks`), including what Phase 1 does not act on yet, so a manifest valid today stays valid later;
- the global on/off state (`managed_hook_states`);
- Settings › Agents › Managed hooks and its routes;
- the policy (LEG-695): every spawn decides and records which hooks its agent has and why each other is off, takes `hooks_off`, and notes a tool that cannot run them (§ The policy);
- the Claude Code bundle (LEG-696): a `legato-hooks` plugin per execution whose entries call the runner, with each hook's copy and `hook.env`, the seed, the context and the index (§ The bundle).
- spawn offs (LEG-702): a checkbox per hook in the web spawn dialog, and the offs chosen at spawn kept through restart and interrupted resume (§ Spawning and relaunches).
- resources and the sandbox (LEG-697): a hook's named resources mounted read-only and named in its `hook.env`, `off:missing-resource` with a note, and the managed-hooks folder hidden from every sandbox (§ Requirements and the sandbox).
- requirements (LEG-730): a hook's own `requires.paths` and `requires.commands`, the paths mounted for the hook only, `off:missing-dependency` with a note; `resources:` deprecated (§ Requirements and the sandbox).
- the runner (LEG-698): `legato agent managed-hooks run`, which runs an event's hooks in parallel, combines what they say, caps Stop blocks and reports each run to the broker op `agent.managed_hooks` (§ The runner).
- the runs (LEG-699): the broker op records each run in `managed_hook_runs`, the runner keeps a report it could not send in an outbox, and the agent's managed-hooks route lists recent runs (§ Runs).
- the stop hold (LEG-700): a Stop with managed stop hooks keeps the agent working, `hook_gate` "checking <name>", until the runner's answer, and a blocked Stop sends no "finished" (§ The stop hold).

- warnings and the backstop (LEG-701): `managed_hook_warning` in Attention, and a held stop the runner never answered settled at its deadline (§ Warnings and the backstop).

- web visibility (LEG-703): runs pushed to web clients (`managed_hook_runs`), a row in the agent's conversation for each run that did not pass, the gate on the card, the list row and the chat header, and a Managed hooks section in Agent info (see [Web UI](web-ui.md)).

- ACP agents (LEG-979) and Pi (LEG-1133): an Antigravity or Pi agent's bridge runs its `session_start` and `stop` hooks itself, with the same runner core, caps, reports, stop hold and held steps (§ ACP agents).

- workflows and handoffs (LEG-727): workflow agents get their hooks, with `hooks_off`, `managed_hooks.off` and a main's choice as offs (§ Workflow and handoff offs), and a completed step is held until its agent's stop goes through (§ Held steps).

Chimera, `pre_tool`/`post_tool` delivery and repository offs are Phases 2 and 3 (LEG-690, LEG-691).

## Phase 1 limits

Kept current by each Phase 1 ticket; the site page's section of the same name says the same.

- **Claude Code, ACP agents (Antigravity) and Pi only.** Chimera and Codex agents get no managed hooks (`off:unsupported-tool`), with one skip note per execution.
- **`pre_tool` and `post_tool` are not delivered yet.** They are validated, listed and shown, but only `session_start` and `stop` run: the bundle registers no entry for them and leaves them out of the index, and a spawn whose on hooks have any writes one launch note (§ The bundle).
- **No repository offs and no `yields_to`.** A repository whose own `.claude/settings.json`, or the operator's `~/.claude/settings.json`, already runs CodeEval's Stop hook runs it twice: once there, once as the managed hook. code-evaluator is one. The workaround is to untick `codeeval` at spawn, send `hooks_off: [codeeval]`, or turn it off in the workflow.
- **`disableAllHooks` silently turns the gate off,** with no warning: the managed hooks do not run, nothing records a run, and the agent is not held at its Stop since nothing reports one to hold.
- **No never-ran warning** (Phase 3): the canary reports, but nothing yet raises Attention when it does not.
- **The TUI's spawn overlay has no checkboxes,** only the web spawn dialog, and its Hand off has no boxes.

## The managed-hooks folder

- **Where**: `managed_hooks.dir` (`config.ManagedHooksConfig`, `config/managed_hooks.go`), else `<legato home>/managed-hooks`: `~/.legato/managed-hooks`, or `$LEGATO_HOME/managed-hooks` (`swarm.LegatoHome`). `ResolveManagedHooksDir(cfg, legatoHome)`; `cmd/legato/managed_hooks_runtime.go` (`managedHooksDir`, through `legatoHomeFolder`, which `skillsDir` shares). A set value must be absolute or start with `~/` (`normalizeFolders`, which checks `skills.dir` the same way). Registered as a `risky` string with mode `restart`, as `skills.dir`: the folder decides what runs in every agent.
- **A hook** is a subfolder holding `HOOK.yaml` (`managedhooks.FileName`). A link to a folder counts (CodeEval's `legato-hook/` is linked in as `codeeval`); the hook is named, and listed, by the link. Files at the top and folders starting with `.` are not listed. Folder names follow the skills rule: lowercase letters, digits and hyphens, at most 64 characters; `all` is refused, since it stands for every hook where hooks are turned off by name (`managedhooks.AllHooks`).
- **Scanning**: `managedhooks.Scan(dir)` returns every subfolder as a `Hook`, sorted by name. A folder that is not a usable hook (a bad name, no `HOOK.yaml`, any manifest error) is returned with `Hook.Err` and nothing else but its name, path and any description read; it is given to no agent. The scan never fails over a hook: only an unreadable folder is an error, and a missing folder holds no hooks. The package knows nothing of Legato (ADR 1: stdlib, `gopkg.in/yaml.v3` and the leaf `subfolders`, whose `List` it shares with the skills scan).
- **Finding changes**: a rescan at every list and every spawn, as skills, so a hook added, changed or removed shows without a restart. Settings asks every 10 s and on window focus.
- **Legato writes nothing into the folder but one link.** It makes the folder itself, empty, before a sandboxed spawn's plan (`sandboxPrefix`), so the sandbox covers it from the first spawn (§ Requirements and the sandbox), and, when it manages CodeEval, the link `codeeval` → `~/.local/share/codeeval/current/legato-hook` ([Releases and updates](updates.md) § CodeEval), which it never puts over something the operator made.

## The manifest

```yaml
name: codeeval                        # must equal the folder's name
description: CodeEval net-debt gate at the end of each turn
agent_tools: [claude-code, chimera]   # optional; empty is every supported tool
read_only: false                      # true: also given to read-only slots and reviewers
requires:
  paths:                              # files and folders, for the hook only
    - {name: codeeval, path: ~/.local/share/codeeval/current}
  commands: [git]                     # on the host's PATH
resources: [codeeval]                 # deprecated: named Legato resources; an entry may be {name, as}
yields_to:                            # skip when the repository already runs the same check
  claude_code_command: 'codeeval\s+check'   # RE2 against repository hook commands
  chimera_hook: '*codeeval*'                # glob against .chimera/hooks/<Event>/ file names
events:
  stop:
    command: ./stop-check.sh          # relative to the hook folder
    timeout: 120                      # seconds
  pre_tool:
    match: [shell, file_edit, "mcp:github"]
    command: ./guard.sh
```

Every rule is checked at scan time; the first broken one is the hook's error, prefixed `HOOK.yaml:`.

- **Unknown fields are errors** (the decoder's `KnownFields`), so a typo such as `timout` is caught rather than ignored.
- **`name`** and **`description`** are required; `name` must equal the folder's name.
- **`events`**: at least one of `session_start`, `pre_tool`, `post_tool`, `stop` (`managedhooks.Events()`, in that order). Each needs a `command`. Any other event is an error (`session_end`, `user_prompt` and `permission` are out of scope).
- **`timeout`** (seconds; `managedhooks.TimeLimit`): default/maximum `session_start` 10/30, `pre_tool` 10/30, `post_tool` 30/120, `stop` 120/600. Zero, negative or over the maximum is an error. `Handler.Timeout` holds the manifest's or the default.
- **`match`** only on `pre_tool` and `post_tool`: `shell`, `file_edit`, `file_read`, `search`, `web`, `mcp:<server>` (`<server>` letters, digits, `_` and `-`). Empty matches every tool call. The runner owns the table that translates them into each tool's names.
- **`agent_tools`**: names from `claude-code`, `chimera`, `codex`, `antigravity`, `pi`, `quaver` (`managedhooks.AgentTools()`). A Legato before LEG-979 refuses `antigravity`, and one before LEG-1133 refuses `pi`, which makes the whole manifest an error and turns the hook off for every tool: add it only once every Legato that reads the folder knows it. An unknown name is an error; a known one Legato cannot deliver to is not (it is an off reason at spawn).
- **`requires`** (`Requires`, `internal/engine/managedhooks/requires.go`): `paths`, each `{name, path}`, and `commands`. A path's `name` is letters, digits, `_` and `-`, and upper-cased with `_` for `-` it is the suffix of `LEGATO_HOOK_PATH_<NAME>` (`RequiredPath.As`; two names with the same suffix are an error). `path` is absolute or `~`/`~/…` (`~user` is an error), without control characters; `Written` keeps it as written, `Path` has `~` expanded. A path at or inside the managed-hooks folder, as written or where links lead, is an error. A command is a bare name (no `/`, no arguments), each once. Whether any of it exists is not a manifest error: each spawn asks.
- **`resources`** (deprecated since LEG-730; Settings says so): each entry a name or `{name, as}`. `as` is the suffix of `LEGATO_HOOK_RESOURCE_<as>` and must be capital letters, digits and `_`; without it the name upper-cased must be one (else "give it an as"). Two entries with the same suffix are an error. `Resource{Name, As}`, `As` filled either way.
- **`yields_to`**: `claude_code_command` is compiled as RE2 (`YieldsTo.ClaudeCodeCommand`, a `*regexp.Regexp`), `chimera_hook` checked as a `filepath.Match` glob (`YieldsTo.ChimeraHook`, `MatchesChimeraHook(name)`). A bad pattern drops the whole hook. Acting on them is Phase 3.
- **`read_only`** (bool): opts the hook into read-only slots and reviewers, never the Reeve or a find-out.

## On and off

`managed_hook_states` (migration 163; `name` the folder name, `enabled`, `updated_at`), `store.ManagedHookStates` and `SetManagedHookEnabled`. A hook with no row is **on**: putting its folder in place is how the operator adds one. A row outlives its folder. `ManagedHookService.SetEnabled` (`internal/service/managed_hooks.go`) refuses a name with no usable folder (`ErrManagedHookNotFound`): absent, or listed with an error, which no state could give to an agent. This is the global layer (`off:global`) of the policy the spec describes; the other layers come with their tickets.

`ManagedHookListing` is the Settings view (name, description, events, agent tools, read-only, path, error, enabled, requirements) and carries the scanned `managedhooks.Hook` (`json:"-"`) for the policy.

## API and Settings

- `GET /api/settings/managed-hooks` (read) → `{dir, hooks: [{name, description, events, agent_tools, read_only, path, error?, enabled, requirements: [{kind, name, path?, met}]}], supported_tools: [...], repositories: []}`, hooks sorted by name. `supported_tools` names the agent tools that can run managed hooks: those whose adapter is a `HooksAdapter` (`service.ManagedHookTools` over the agent service's `RegisteredAdapters`/`AdapterFor`; Claude Code once LEG-696 lands, none before; always a list). The spawn dialog reads it, so the client never names a supported tool itself. `repositories` stays empty until repository offs (Phase 3).
- `PUT /api/settings/managed-hooks/{name}` (change) `{enabled: bool}` → the hook. `400` for a body without `enabled` or not JSON, `404` for no usable hook of that name (absent or errored), `503` without the service (`internal/server/managed_hooks.go`). Being a `change` route, the Reeve turns a hook on or off through a change set.
- **Settings › Agents › Managed hooks** (`web/src/components/settings/ManagedHooksSettings.tsx`, `#managed-hooks`, `web/src/lib/managedHooks.ts`): the folder, then a row per hook with its name, description, events, agent tools ("every agent tool" when empty, "read-only agents too" when `read_only`) and path, what it requires, each **found** or **missing** (`HostRequirements`, which the plugins list shares; a hook that names `resources` says they are deprecated), or its error marked **error**; a toggle **Give agents <name>** on valid hooks only. With none: "No managed hooks yet. Add a folder with a HOOK.yaml to <dir>." The registry row `managed_hooks.dir` sits in the same group. The list, its refresh and its calls are shared with Skills (`useFolderToggles`, `FolderItemRow`, `web/src/lib/folderItems.ts`).
- `cmd/legato/managed_hooks_runtime.go` builds `managedHookService(cfg, db)` for both web servers (`SetManagedHookService`).

## The bundle

At each spawn whose effective set is not empty, `giveCapabilities` gives the hooks as a capability kind of their own (`capabilityKinds.giveHooks`): the adapter's `HooksBundle` writes the tool's part and returns the bundle's folder, then `writeHooksContract` (`internal/service/managed_hook_bundle.go`) lays out the runner's part in it. The environment change (`CLAUDE_CODE_PLUGIN_DIRS`) is committed only once both are written; a failure of either is logged, removes only the bundle's folder, and the agent starts with its skills and without managed hooks. With no folder, an empty one, or every hook off, nothing is written and the environment is as before managed hooks.

This layout is **the contract** `legato agent managed-hooks run` (LEG-698) reads. Every file is version 1 and read-only (`0444`), every path in them absolute (the sandbox shows the capability folder at its own path, read-only):

```text
<data_dir>/capabilities/<execution>/claude-code/legato-hooks/
  .claude-plugin/plugin.json   Claude Code's: the plugin legato-hooks
  hooks/hooks.json             Claude Code's: the entries (below)
  index.json                   the hooks the agent runs; written last
  context.json                 the runner's legato object, fixed fields
  seed.json                    the checkout at this launch
  copies/<name>/               each hook's files (LEGATO_HOOK_DIR)
  env/<name>.env               each hook's hook.env
```

- **`index.json`** (`hookIndex`): `{"version": 1, "hooks": [{"name", "dir", "env", "state_dir", "events": {"<event>": {"command", "timeout"}}}]}`, sorted by name. `events` holds only the delivered events (Phase 1: `session_start`, `stop`; `deliveredHookEvents`), `timeout` in seconds (the manifest's, else the event's default). A hook with only undelivered events is listed with `events: {}`. A hook whose copy failed is left out, logged. `command` runs from `dir`.
- **`context.json`** (`hookContext`): `{"version": 1, "tool": "claude-code", "task_id", "execution_id", "slot", "role", "repo", "work_dir", "workflow": {"run_id", "attempt_id", "step_id"}, "seed": "<path of seed.json>"}`. `slot` is `main` for the main slot; `repo` the `host/owner/name` key, "" outside a repository Legato can name; `workflow` empty for an agent no workflow started. The runner adds `event`, `stop_id`, `turn`, `stop_blocks_this_turn` and each hook's `state_dir` to make the spec's `legato` object.
- **`seed.json`** (`hookSeed`, pinned for CodeEval, CE-2): `{"version": 1, "head", "branch", "repo", "task_id", "execution_id", "work_dir", "time"}`. `head` is the commit checked out at *this* launch, `branch` its branch ("" when detached), both "" outside a git checkout; read as git's files by `gitrepo.HeadOf` (the work dir or the nearest folder above with a `.git`, a linked worktree's `.git` file followed to its git folder and `commondir`), so no git runs in the work tree. `time` is RFC 3339 UTC. A relaunch (restart, resume, Reload) is a new execution, so its seed is HEAD at the relaunch. The seed is read when the bundle is written, before a fresh job clone's setup commands run in the pane (`.legato.toml` `[setup]`), so a setup command that commits or checks out another commit is not in it: CodeEval then counts that change as the agent's. Taking the seed after setup is a follow-up.
- **`env/<name>.env`** (hook.env): one `KEY=VALUE` line each, unquoted, the value everything after the first `=` (a value with a newline fails the bundle): `LEGATO_HOOK_NAME`, `LEGATO_HOOK_DIR` (the copy), `LEGATO_HOOK_STATE_DIR` (`/tmp/legato-hooks/<execution>/<name>`, G8; the runner makes it), `LEGATO_HOOK_SEED` (the seed's path), then `LEGATO_HOOK_PATH_<NAME>` for each required path and `LEGATO_HOOK_RESOURCE_<AS>` for each resource the manifest names, in its order: the resource's path, or its paths joined with `:` when it has several (§ Requirements and the sandbox).
- **`copies/<name>/`**: the hook's folder copied as a skill is (`skills.Copy`: from inside the folder only, links out left out, executable bits kept, 32 MiB at most).

**Claude Code's part** (`ClaudeCodeAdapter.HooksBundle`, `internal/engine/hooks/hooks_bundle.go`): the plugin `legato-hooks` (`hooks.HooksBundleName`) appended to `CLAUDE_CODE_PLUGIN_DIRS`, with `LEGATO_BIN` set if the session lacks it. `hooks/hooks.json` holds, each as one `matcher: ""` group:

| Claude Code event | Runner `--event` | Time limit |
| --- | --- | --- |
| `SessionStart` | `canary` (always; `hooks.HooksEventCanary`) | 10 s |
| `SessionStart` | `session_start` (when a hook has it) | longest `session_start` timeout + 15 s (`HooksEntryGrace`) |
| `UserPromptSubmit` | `turn_reset` (always; `hooks.HooksEventTurnReset`) | 10 s |
| `Stop` | `stop` (when a hook has it) | longest `stop` timeout + 15 s |

`canary` and `turn_reset` are internal events, never a manifest's. Any other event passed to `HooksBundle` is an error (the bundle fails); the service passes only delivered ones. **Launch note**: when an on hook has `pre_tool` or `post_tool`, one task note per execution (`noteUndeliveredHookEvents`): "Managed hooks' pre_tool and post_tool events are not delivered yet, so these run only at session_start and stop, if at all: <name> (<events>); …".

### Entries fail open

Each entry is:

```sh
[ -n "$LEGATO_BIN" ] || { cat >/dev/null; exit 0; }; out=$("$LEGATO_BIN" agent managed-hooks run --tool claude-code --event <event> --bundle '<bundle>' 2>/dev/null) || exit 0; printf '%s' "$out"; exit 0
```

It always exits 0, and passes the runner's stdout on only when the runner exited 0. Claude Code takes exit 2 as a block, and exit 2 is what today's `legato` answers for an unknown command (`unknown_command`, `exitUsage`: "unknown command \"agent managed-hooks\"" on stderr) and what a Go panic exits with; a missing `LEGATO_BIN`, a missing binary (127) or any other failure is a pass too (`TestAnEntryPassesUnlessTheRunnerAnswers` runs the entry against each). So the runner:

- takes `--tool`, `--event` and `--bundle <folder>`, and reads the tool's payload on stdin;
- blocks, or adds context, only with Claude Code's JSON on stdout and exit 0 (`{"decision": "block", "reason": "…"}` for Stop; `hookSpecificOutput.additionalContext` for SessionStart), never with exit 2, which the entry turns into a pass;
- prints nothing on stdout for a pass, and keeps its diagnostics to stderr (dropped) and its reports;
- ends within the entry's time limit (the event's longest hook timeout + 15 s).

## The runner

`legato agent managed-hooks run --tool claude-code --event <event> --bundle <folder>` (`cmd/legato/agent_managed_hooks.go`; the work in `cli.RunManagedHooks`, `internal/cli/managed_hooks_run.go`). Its core is `cli.RunManagedHookEvent(ctx, options, payload)`, which an ACP bridge calls in its own process for any tool (§ ACP agents): the same bundle, caps, state and reports, answering with a `ManagedHookOutcome` (`Block`, `Reason`, `Context`, `StopID`) instead of Claude Code's JSON; cancelling its context kills the hooks still running and records them `failed` with the feedback `interrupted`. The command itself still refuses any `--tool` but `claude-code`. It runs inside the sandbox, reads no configuration and no database, and **always exits 0**: every failure of its own (an unknown tool or event, a bundle missing, unreadable, of another version or naming no usable execution, a payload that is not a JSON object, a state folder it cannot make) prints nothing on stdout, a line on stderr, and passes. It reads `context.json` and `index.json` of the bundle (`service.ManagedHookContext`, `service.ManagedHookIndex`: the writer's own types).

**Events.**

| `--event` | What it does | Reports |
| --- | --- | --- |
| `canary` | nothing but report, so the host knows the hooks are live; even with no `session_start` hook | one run, `hook: ""`, outcome `canary` |
| `turn_reset` | `turn` + 1, `stop_blocks_this_turn` to 0 | nothing |
| `session_start` | runs the hooks with `session_start`; context and any block reasons go back as `hookSpecificOutput.additionalContext` (SessionStart cannot block) | a run per hook |
| `stop` | the caps, then the hooks with `stop`; a block goes back as `{"decision":"block","reason":…}` | a run per hook |

**What a hook gets.** Its command runs as `/bin/sh -c <command>` from its copy (`dir`), in a process group of its own, with the runner's environment plus its `hook.env` lines, its state folder made first. On stdin, Claude Code's payload as Claude Code sent it (every field kept; `stop_hook_active` added as `false` on a Stop that lacks it), plus `legato` (`cli.LegatoHookCtx`):

```json
"legato": {"version": 1, "tool": "claude-code", "event": "stop",
  "task_id": "…", "execution_id": "…", "slot": "main", "role": "",
  "repo": "github.com/owner/name", "work_dir": "…",
  "workflow": {"run_id": "", "attempt_id": "", "step_id": ""},
  "seed": "…/seed.json", "state_dir": "/tmp/legato-hooks/<execution>/<name>",
  "stop_id": "", "turn": 3, "stop_blocks_this_turn": 1}
```

`stop_id` names a main-loop Stop as Legato's state hook does (§ The stop hold); empty at other events. `turn` counts the prompt entries of the execution (0 before the first); `stop_blocks_this_turn` the Stop blocks of this turn before this Stop.

**The hook contract.**

- Exit 0 passes. Stdout that is a JSON object is read as Claude Code's: `decision: "block"` blocks with `reason` (empty: "(the hook gave no reason)"); `hookSpecificOutput.additionalContext`, else a top-level `additionalContext`, is context. Other stdout is ignored.
- Exit 2 blocks, with stderr (trimmed) as the reason.
- Any other exit, a signal, a command that will not start (a missing script exits 127 from `sh`), a timeout, or a broken `hook.env` or state folder: `failed` or `timeout`, and a pass.
- At most 64 KiB of each of stdout and stderr is kept. Once a hook exits, a child it left in the background has 500 ms to let go of its output (`WaitDelay`); it is not killed.

**Time.** Each hook gets its index `timeout`. When it runs out, the outcome `timeout` is decided first, then the hook's process group gets SIGKILL. The runner's whole run is bounded by its slowest hook, inside the entry's limit (that timeout + 15 s).

**Combining.** Hooks run in parallel and are combined in name order. Any block wins. Each blocking reason (or context) is prefixed `[legato hook <name>] `, joined with a blank line, and cut so the whole is at most 10,000 characters (`ManagedHookFeedbackLimit`): a short one keeps all its text and leaves its share to the longer ones, a cut one ends with `…`.

**Caps.** At most 3 Stop blocks per turn and 20 per execution (`ManagedHookStopBlocksPerTurn`, `…PerSession`; under Claude Code's own 8). A Stop past either runs no hooks, prints nothing, so the stop goes through, and reports `capped` for each `stop` hook. The counts live in `/tmp/legato-hooks/<execution>/.runner/state.json` (`.runner` cannot be a hook's name), changed under a `flock` on `.runner/lock`; the lock is not held while hooks run. `turn_reset` resets the turn's count; the execution's count never resets, and a relaunch is a new execution.

**Reporting.** After each run (not after `turn_reset`), the runner calls the broker op `agent.managed_hooks` (`cli.ManagedHooksOp`) once, when the session has `LEGATO_BROKER_SOCKET` and `LEGATO_BROKER_TOKEN`, with `broker.WithoutWaiting` and a 1 s deadline; a failure is a line on stderr and changes nothing. The wire contract (`cli.ManagedHooksReport`):

```json
{"task_id": "…", "execution_id": "…", "tool": "claude-code", "event": "stop", "turn": 3, "stop_id": "",
 "runs": [{"hook": "codeeval", "event": "stop", "outcome": "block", "duration_ms": 1840, "turn": 3, "stop_id": "",
           "feedback": "net debt rose by 14 points …"}]}
```

`outcome` is one of `pass`, `block`, `failed`, `timeout`, `capped`, `canary` (the host adds `skipped:step-complete` and `unreported`). `feedback` is at most 500 characters (`ManagedHookFeedbackExcerpt`): the start of a block's reason, or `exit <n>: ` and the end of a failure's stderr, or `timed out after <d>`; empty for a pass.

**The outbox.** A report the host could not be reached for (no broker listening, the 1 s passed) is appended to `/tmp/legato-hooks/<execution>/.runner/outbox.jsonl`, one report a line, the newest 200 kept; the next call that reaches the host sends them as its report's `earlier` (oldest first) and removes the file. A report the host refuses (`*broker.Error`: forbidden, bad request) is dropped with the outbox, since sending it again would be refused again. Sending holds `.runner/outbox.lock` (never the state's lock), so calls of one execution send one at a time. The decision never waits on any of this. A session with no broker variables reports nothing and keeps no outbox; the runner never opens the store itself.

## Runs

The host side of the reports (LEG-699): the broker op `agent.managed_hooks` (`brokerManagedHooks`, `internal/cli/managed_hooks_report.go`).

- **Checked as `agent.hook` is**: the token names the execution, and a report (or any of its `earlier`) naming another task or execution is `forbidden`. An outcome the runner may not report (`unreported`, `skipped:step-complete`, or anything unknown) is `bad_request`, and nothing of the call is recorded. More than 200 `earlier` reports is `bad_request`.
- **Recorded** in `managed_hook_runs` (migration 173; [Database](database.md) § Managed hook runs), the `earlier` ones first, so ids follow the order the runs happened. Each report carries a random `report_id` (the runner's `newReportID`), and each run is kept with it and its place in the report (`seq`). The delivered report IDs are kept apart from the runs, in `managed_hook_reports`, the newest 1000 per execution (`store.ManagedHookReportsPerExecution`, far more than an outbox of 200 reports can replay): every run of a report already delivered is left out, even once retention has dropped its runs, so a report the host recorded but whose answer the runner missed, sent again from the outbox, is recorded once. A run's `event` defaults to its report's. Hook names are cut at 64 characters, `stop_id` at 128, `feedback` at 500. Each execution keeps its newest 200 runs (`store.ManagedHookRunsPerExecution`); older ones are dropped as new ones come.
- **Told**: once recorded, the op broadcasts the IPC message `managed_hook_runs` (`cli.IPCManagedHookRuns`; task, execution in `content`), which the TUI and `legato serve` publish as `events.EventManagedHookRunsRecorded` (`ManagedHookRunsRecordedPayload{TaskID, ExecutionID}`), for the warnings (LEG-701) and the web UI (LEG-703).
- **Read**: `GET /api/agents/{task_id}/managed-hooks` lists the execution's newest 50 runs (`service.AgentManagedHookRunsShown`) as `runs`, newest first: `{hook, event, outcome, duration_ms, turn, stop_id?, feedback?, at}` (`service.AgentManagedHookRun`). The canary is one with `hook: ""`.

**Tests.** The state seam `internal/cli/managed_hooks_report_test.go` (the real broker handler and SQLite), the store's `managed_hook_runs_test.go`, and the runner seam's `TestManagedHooksRunnerKeepsAnUnsentReportForTheNextOne`.

**Tests.** The runner seam, `cmd/legato/managed_hooks_run_test.go`: the test binary started as `legato` (`LEGATO_TEST_RUN_CLI=1`, `TestMain`), against a fixture bundle and a fake broker socket, fed Claude Code's recorded payloads.

## The stop hold

While a Claude Code agent's managed stop hooks run, its Stop does not settle it (LEG-700; `internal/cli/managed_hooks_hold.go`). Without the hold, Legato's state hook would mark the agent idle and send "finished" at every Stop, even one the gate then blocks.

- **When.** Only a main-loop Stop of an execution whose spawn recorded an on hook with a `stop` event (`store.ExecutionStopHooks`, from `execution_managed_hooks`, which now keeps each hook's `stop_timeout`). Every other Stop settles at once, as before; so does every agent with no managed-hooks folder.
- **Pairing.** Both sides name the Stop by `stop_id` (`cli.ManagedHookStopID`): the first 32 hex characters of the SHA-256 of `session_id`, `transcript_path` and the SHA-256 of the payload re-encoded as canonical JSON (keys sorted, numbers kept as written). A trailing newline, whitespace or key order cannot tell them apart (G1). `ParseClaudeHook` puts it on `ClaudeHook.StopID` for a main-loop Stop; the runner computes it from its stdin before it changes anything, puts it in each hook's `legato.stop_id`, and sends it on the report and each run.
- **`pending_stops`** (migration 174; [Database](database.md) § Pending stops) keeps whichever side reported first (`store.PairPendingStop`: an `INSERT … ON CONFLICT DO NOTHING`, then an `UPDATE … RETURNING` that resolves the row only for the other side). So the two pair exactly once, even from two processes, and the state hook can go through the store when no broker answers. The row's `deadline` is now + the longest stop timeout + 5 s (120 s when none is recorded), for the backstop (LEG-701).
- **The state hook first** (`holdStop`): the agent stays `working`, its jobs are updated from the Stop's list, and `agent_sessions.hook_gate` (migration 175) is set to `checking <names>`, the execution's stop hooks joined with `, `. No notification, no execution activity change.
- **The runner first**: its outcome is kept on the row. When the state hook's Stop comes, a `block` keeps the agent working (no gate, no notification); anything else settles it as a plain Stop would.
- **The runner second** (`pairRunnerStop`, in the broker op): the gate is cleared. `block` keeps the agent working with no notification. `pass`, `failed`, `timeout` or `capped` settles it: idle, or `background` with jobs running, through `settleActivity`, so the one "finished" notification goes out and the execution's working span ends there. The report's outcome is `block` when any run blocked, else its first run's.
- **A new prompt supersedes** every stop of the execution still held (`store.SupersedePendingStops`, outcome `superseded`, from the state hook's main-loop `UserPromptSubmit`): a late answer for one, or its deadline, then pairs with nothing, so it never settles the newer turn. A block's continuation is not a prompt, so it supersedes nothing.
- **Repeats** of a stop already paired change nothing, so a report sent again (from the outbox) never notifies twice.
- **Report time**: nothing records idle while a stop is held or after a block, so the time from a blocked Stop to the next counts as working (story 36).
- **`hook_gate`** is a display field, never an activity: `GET /api/agents` (`hook_gate`, full and compact) and so the web UI's agent state after each `agents_changed`. It is cleared when the stop is released, and by any hook that settles or starts a turn.
- **The bridge's `TurnEnded`** does not settle an agent whose gate is set: the gate's answer does.
- **An ACP agent's bridge** is the state hook's side too: before its runner runs a stop, it holds the stop with the broker op `agent.stop_hold` (`cli.StopHoldOp`, `applyStopHold`; `BridgeHost.HoldStop` through the store for a bridge outside the sandbox), which first supersedes the execution's stops still held (a bridge runs one at a time) and then does what `holdStop` does, setting the gate. The agent's activity is the bridge's own report: it stays `working` while the gate runs and after a block. See § ACP agents.
- **Checked on a scratch instance** (LEG-704, Claude Code 2.1.322, a stand-in `gate` hook that blocks the first stop, since CodeEval's own hook, CE-2, is not shipped yet): the state hook reported each Stop first and the runner paired it about 3 s later; the agent read working → working "checking gate" → working (blocked) → working "checking gate" → idle, with one execution activity span; runs canary, block, pass. Claude Code does not fire the bridge mod's `turn.complete` before a Stop block continues the turn: the native chat's one `run_finished` came after the pass, so the chat's finish already matches the hold and no `TurnEnded` comes after a block. The block's reason reaches the model (the terminal shows "Stop hook error: [legato hook gate] …", Claude Code's label for a block's reason) but the bridge's conversation holds no user turn for it. The same held in the sandbox, where the managed-hooks folder is not visible and the bundle is read-only, the runner reporting through the broker.

## ACP agents

An ACP agent (Antigravity, LEG-979) has no hooks of its own that Legato gives it, but its bridge, `legato agent acp`, is the ACP client and sees every turn start and end. So the bridge runs the agent's managed hooks itself, and the same policy, bundle contract, runner core, caps, reports, stop hold and held steps apply. It is generic: any ACP adapter that is a `service.HooksAdapter` gets it.

**Pi runs the same** (LEG-1133): `PiAdapter.HooksBundle` uses the same `acpHooksBundle` with `tool` `pi` (`<data_dir>/capabilities/<execution>/pi/legato-hooks/`), `cmd/legato/agent_pi.go` passes `LEGATO_HOOKS_BUNDLE` to `cli.RunPiBridge` (`PiBridgeOptions.HooksBundle`), and `internal/engine/pibridge` offers the same seam — `OnSessionOpen` before the first prompt, `OnTurnStart` when a turn starts, and `StopGate`, asked at each turn that ended with `stop`, never an unclean one — wired by `loadManagedHooks` in `internal/cli/pi_bridge.go`. `pre_tool` and `post_tool` are not run for Pi either: its RPC gives the client no veto before a tool call runs.

- **The bundle.** `AntigravityAdapter.HooksBundle` (`hooks.acpHooksBundle`, `internal/engine/hooks/hooks_bundle.go`) makes `<data_dir>/capabilities/<execution>/antigravity/legato-hooks/` with no tool files, sets `LEGATO_HOOKS_BUNDLE` (`hooks.ACPHooksBundleEnv`) to it, and refuses any event but `session_start` and `stop`. `writeHooksContract` lays out the runner's part as for Claude Code, `context.json`'s `tool` being `antigravity`. `cmd/legato/agent_acp.go` passes the variable to `cli.RunACPBridge` (`ACPBridgeOptions.HooksBundle`).
- **The engine's seam** (`internal/engine/acpbridge`, knowing nothing of hooks): `Options.OnSessionOpen` once the session is open, new or loaded, before the first prompt (what it returns goes ahead of the next message as context); `OnTurnStart` when a turn starts, not when a steering prompt or a continuation joins it; and `StopGate`, asked at each turn that ended with `end_turn`, never a compaction's or an unclean one (`cancelled`, `max_tokens`, `refusal`, an error). While the gate runs the turn stays open: busy, `working`, and a message sent meanwhile waits even when the profile steers. A block's `Reason` is shown as a user message and sent as the next `session/prompt` of the same turn (no second `session_started`), any held message after it; then the gate is asked again with `ContinuationActive`. A pass ends the turn, and held messages start the next. An interrupt (or `Shutdown`, `Close`) cancels the gate's context and ends the turn `interrupted` with no `session/cancel`, since no prompt runs.
- **What the bridge runs** (`internal/cli/acp_hooks.go`, `acpHooks`): at the session's open the canary, then `session_start` with `{"hook_event_name":"SessionStart","source":"startup"|"resume","session_id","cwd"}`; at each turn start `turn_reset`; at each gated stop `stop` with `{"hook_event_name":"Stop","session_id","cwd","stop_hook_active","last_assistant_message","stop_seq","bridge_run"}`. There is no `transcript_path` (agy's store is undocumented); `stop_seq` (the bridge's gated stops, from 1) and `bridge_run` (random per bridge run) make each `stop_id` unique. A block's reason is the runner's combined `[legato hook <name>] …`, which the tagged-message rule asks for.
- **The hold.** When the bundle has a stop hook, the bridge first calls `BridgeHost.HoldStop` (§ The stop hold), then the runner, whose report (`BridgeHost.ManagedHooks`: the broker op `agent.managed_hooks` without waiting, 2 s, else the runner's outbox) pairs with it. A pass settles the agent with the one "finished" and `turn_ended_at`; the bridge's own idle report that follows changes nothing. A failed hold is logged; the hooks still decide, and the bridge's idle report settles the agent.
- **Not run.** `pre_tool` and `post_tool`. ACP gives the client no veto before a call runs, and unattended agents run with `--dangerously-skip-permissions`, so `session/request_permission` cannot carry `pre_tool`; a completed `tool_call_update` could carry an advisory `post_tool` later, its block only a steering prompt.
- **agy's own hooks** (`hooks.json`: `Stop`, `PreToolUse`, …) are not used: the bridge path is Legato's and works for every ACP agent. An operator who also wires CodeEval into agy's own hooks runs it twice, the same `yields_to` gap as Claude Code's.

**Tests.** The engine seam `internal/engine/acpbridge/stopgate_test.go` (a fake ACP agent and a scripted gate); the runner core `internal/cli/managed_hooks_event_test.go` (pass, block, failure, timeout, caps, cancel); the bridge seam `internal/cli/acp_bridge_hooks_test.go` (a scripted agent, a real bundle and a fake host); the host side `internal/cli/acp_stop_hold_test.go` (the broker handler and SQLite, with a held workflow step); `TestAnACPAgentIsGivenItsManagedHooks` (the policy).

## Requirements and the sandbox

A hook's tools (the CodeEval binary) reach its scripts without the agent being told about them, and no agent can change the hooks later agents get (spec LEG-687 "Resources are mount-only"; AC 18, 19). A hook declares them itself with `requires` (LEG-730); a Legato resource is context for agents, and naming one as a hook's dependency is deprecated but still works. A hook may use both.

- **One check** (`internal/service/managed_hook_requires.go`, `checkRequirements`): every list, and so every spawn, looks up a hook's paths, commands and resources, in that order (`ManagedHookRequirement{Kind, Name, Path, Met}`). Settings shows the result; layer 8 acts on it (`takeRequirements`).
- **A required path** must exist (a dangling link does not) and is given where it really is (`HostFS.Real`): `~/.local/share/codeeval/current` is mounted and named as the release it links to now, so a later release reaches the agents started after it. `ManagedHook.RequiredPaths`.
- **A required command** must be found by `exec.LookPath` on Legato's own `PATH`. It is only checked: nothing is mounted or passed for it, so a command outside what the sandbox shows (system folders, the toolchains) must be a required path instead.
- **Something missing** records `off:missing-dependency`, with one task note per execution naming each hook off for that (and at most a missing resource) and what is missing: "Managed hooks off (off:missing-dependency), as something their HOOK.yaml requires is missing: gate (path codeeval: ~/…, command git); …". A hook missing a resource too is in both notes.
- **Read-only, everywhere.** The mount is read-only also when the agent could otherwise write there (a path inside a writable resource or its checkout), so an agent cannot change the check it is held to. The agent is not told of the path, but the sandbox is one file system: a process of the agent's that knows the path can read it.

- **A resource is found at each spawn.** `ManagedHookService.SetResources` gives the service a `ResourceResolver`: `cmd/legato`'s `managedHookService` passes `configuredResourceService(cfg, db)`, the configuration's resources then the saved ones, the same agents are offered. Repository resources (`agents.repository_resources`) are not looked in. For each entry of the manifest's `resources`, `checkRequirements` resolves the name (ignoring case) and keeps the paths that exist (`usableResources`), each resolved to where it really is (`HostFS.Real`): the sandbox mounts a link's target, not the link, so `hook.env` names the path that is there inside. The found ones are `ManagedHook.Resources` (`HookResource{Name, As, Paths}`).
- **A missing resource**, one not found or with no path that exists, records `off:missing-resource` (`ManagedHookDecision.MissingResources`). Every valid hook is checked, so a hook off for another reason records it too. One task note per execution (source `legato`) names each hook off for that (and at most a missing dependency: `onlyMissing`), so would have run: "Managed hooks off (off:missing-resource), as a resource they name is missing or has no path that exists: gate (codeeval); …. The agent started without them; add the resource, or take it out of the hook's HOOK.yaml." Without a resolver every named resource is missing. The Attention item is the warnings ticket's (LEG-701).
- **Mount-only.** The resources and required paths of the hooks the bundle lists (`writeHooksContract` returns them; none when the bundle failed) come back from `giveCapabilities` as `hookMounts` and are added to the sandbox's mounts only (`sandboxPrefix`'s resources), each path **read-only** whatever access the resource gives. They are not in the execution's resources (`execution_resources`), not in the launch prompt's Resources section, not offered to attach, and not in the session's environment: only `hook.env` names them. Unsandboxed, nothing is mounted and `hook.env` still names the host paths.
- **The folder stays hidden.** `SandboxPlanInput.ManagedHooksDir` (`managedHooksDir(cfg)`, in `sandboxSettings`) is a forbidden path, as `SkillsDir` is: a mount or working directory at or inside it is refused, and a wider mount that holds it has it covered. A cover is made only for a path that exists, so `sandboxPrefix` makes the folder (empty, `0700`) before the plan: without it, an agent with a writable mount of `~/.legato` could make the folder and plant a hook that later spawns would find, on by default. The agent's hooks run from their copies in the bundle, inside the execution's capability folder, mounted read-only.
- **A resource or required path the sandbox refuses** (inside a forbidden path, such as `~/.ssh` or Legato's data folder) fails the spawn, as an agent's own resource would; a required path inside the managed-hooks folder is already a manifest error. Keep a hook's tools outside them.

## Warnings and the backstop

**Warnings** (LEG-701): the `managed_hooks` Attention producer (`ManagedHookAttentionAdapter`, `internal/service/managed_hook_attention.go`; signal `managed_hook_warning`, see [Attention](attention.md)) reads `managed_hook_runs` and `execution_managed_hooks` of the last 7 days:

| Kind | When | Source key | Revision |
| --- | --- | --- | --- |
| gave up | a `capped` run | `managed-hook:<execution>:gave-up` | `turn:<n>` of the newest |
| failing | 3 `failed` or `timeout` runs of one hook in one execution | `managed-hook:<execution>:failing:<hook>` | `turn:<n>` of the newest |
| unreported | the backstop's `unreported` run | `managed-hook:<execution>:unreported` | `stop:<stop_id>` of the newest, since a missing runner moves no turn |
| missing resource | a hook off at launch for `off:missing-resource` alone | `managed-hook:<execution>:missing-resource:<hook>` | `launch` |
| missing dependency | a hook off at launch for `off:missing-dependency`, with or without `off:missing-resource`, and nothing else | `managed-hook:<execution>:missing-dependency:<hook>` | `launch` |

Each is on the agent's task (navigation `task`, **Open agent**), names the hook and the task, and never says the work passed. Registered in both runtimes (`wireAttention`, the TUI's), reconciled on `EventManagedHookRunsRecorded` and agent lifecycle events. A kind is a `ManagedHookWarningKind` in `managedHookWarningKinds`: Phase 3 adds never-ran and `disableAllHooks` there.

**The backstop** (`cli.SweepPendingStops`, `internal/cli/managed_hooks_hold.go`): a stop the state hook holds whose runner has not answered by its deadline (the longest stop timeout + 5 s; `store.OverduePendingStops`) is resolved `unreported` in one statement (`store.ResolvePendingStop`, only while unresolved), a run `unreported` is recorded for each of the execution's stop hooks (the host only: the broker op refuses it from a runner) with the execution's newest turn, the IPC `managed_hook_runs` goes out, and the agent settles (idle or `background`) with its one notification. A runner's report that comes later pairs with nothing and settles nothing. An agent that ended meanwhile is only recorded. It runs every 5 s in the one process of the data folder holding `<data_dir>/managed-hooks.lock` (`startManagedHooksBackstop`, `cmd/legato/managed_hooks_runtime.go`, in both the TUI and `legato serve`); another process tries to take the lock every minute, as the usage poller does with `usage.lock`.

## Held steps

An agent completes its workflow step (`legato workflow step complete`) during a turn whose Stop its managed stop hooks may still block. The step is held until that turn ends (LEG-727; `internal/service/workflow_hold.go`, `internal/engine/store/workflow_hold.go`), so its outputs and the next step see what the agent did after a block. This replaces LEG-680's decision to skip the stop hooks of an agent that had completed its step: skipping would let the last turn, the one that opens the pull request, go unchecked.

- **When.** `Complete` holds an `agent.run`, `handoff.agent` or `agent.message` attempt (`holdable`; never an interview's borrowed agent) when `beginsHold`: the agent runs, its execution has an on stop hook (`store.ExecutionStopHooks`), its turn has not ended since (`awaitsStop`), and some managed hook run of it is recorded (its canary at least: with `disableAllHooks` none is, and nothing is held). A hold that stands asks only `awaitsStop`, since a resumed agent's canary comes only once it has started. Any other completion is recorded at once, as before.
- **What is kept.** A row of `workflow_step_holds` (migration 179): the signal (`complete` or `finished`), the collected outputs, and the arguments they came from. The attempt, its step and its run stay `waiting_agent`/`running`, so Fail, Cancel, suspend and Retry work as ever. Held steps are left out of `ListWorkflowAgentWaits` and of the timeout sweep (`stepNotHeld`).
- **The end of a turn** is `agent_sessions.turn_ended_at` (migration 178), set by `SetAgentHookState`, and for a bridge that reports legacy activity (an ACP agent; LEG-979) by `UpdateAgentActivityForSession`, when the activity goes from `working` or `waiting` to anything else. The stop hold keeps a checked or blocked Stop `working`, so a turn ends only when a Stop goes through (passed, failed, timed out, capped, `unreported`), in an API error, or when it is interrupted.
- **Released** by `ReleaseHeldSteps`, in every host: on `EventAgentActivityChanged` (`startHeldReleases`), at start and at each reconcile. It records the completion (`recordHeldCompletion`) and advances the run; of several hosts, the record's CAS on the attempt lets one through. It fails open: an agent that ended for good (exited, stopped, dismissed after a crash; `settleHeld` leaves such a step to the host instead of failing it) and a step whose timeout has run out are released too. An interrupted agent's step is suspended and stays held; its resumed agent's next turn end releases it.
- **Outputs.** Completing a held step again replaces them (`CollectAgain`), the old files going only once the new ones are recorded (`store.ReplaceWorkflowArtifacts`), so a refused completion leaves the accepted one. At the release, file outputs whose content changed are collected again (`WorkflowOutputCollector.Changed`); one that is gone keeps its first copy.
- **Finished.** A `finished` signal is held the same way (`resolveFinished`), from the stage event's time, so a host that looks only after the Stop went through does not hold it. `ended` and `none` are never held.
- **Shown.** `Show` fills `held` on the attempt (`store.WorkflowHeld`: `signal`, `since`, `checking` from the session's `hook_gate`), and a held attempt needs the operator only when its agent waits for an answer. The run page's **Now** says "Build is done · checking codeeval". The CLI tells the agent on stderr to end its turn (`cli.WorkflowStepHeldNotice`) and broadcasts `held_step`.
- **Review loops and the steward** need no rule of their own: `authorBusy`/`authorState` read the author's activity, which stays `working` through a checked and a blocked Stop (`TestAnAuthorWhoseStopIsBlockedIsNotReviewedYet`).

**Tests.** `internal/cli/managed_hooks_step_test.go` (the real broker handler, state hooks, record-only pane and host over SQLite), `internal/service/workflow_managed_hooks_test.go` (resume, dismissal, exit), `internal/handofftest/managed_hooks_test.go`.

**Checked on a scratch instance** (Claude Code 2.1.332, a stand-in `gate` hook that blocks the first stop): complete → held → checking gate → block → held → the agent fixes its file → checking gate → pass → the step succeeded with the fixed file, and only then did the next step's agent start, with `hooks_off: all` recorded as `off:workflow-step`.

## Workflow and handoff offs

- **The file.** `with.hooks_off` on `agent.run`, `agent.dispatch` and `handoff.agent` (catalog kind `managed_hooks`, checked at load, `internal/engine/workflow/managed_hooks.go`) and the top-level `managed_hooks: {off}` (`Definition.ManagedHooks`, `HooksOff`), both schema versions: `all`, or a list of different names; `hooks_off` also a `${{ }}`, read by `HooksOffNames` when the step runs (a value that is no list fails the step). `ManagedHookDiagnostics` warns, in the editor and the workflow list, of a name that is none of this Legato's hooks; at run time it does nothing, with no note.
- **The spawn.** `ResolvedWorkflowStep.hookOffs` gives `AgentSpawnOptions.ChosenHooksOff`. A child run follows its own file's `managed_hooks`. A step that messages a running agent changes none of its hooks.
- **The shipped workflows.** `discuss-pr`, `review-pr`, `triage`, `learn` and the built-in learning consolidation set `off: all`; `legato-job` has a `hooks_off` input.
- **Handoffs.** A worker applies its own folder and layers. A main's choice travels as names in the Handoff call (`hooks_off`, feature `managed_hooks`, refused by an older worker), is kept on the handoff (`handoffs.hooks_off`, migration 180) and is an off of both the built-in process and `handoff.agent` (`launchOptions`). The advert lists `managed_hooks` (`HandoffAdvertHook`: each on, usable hook with the tools it runs in), which the Hand off form shows ticked for a make-a-change.

## Off reasons

One vocabulary everywhere (records, API, panel, notes): `off:global`, `off:repository`, `off:workflow-step`, `off:workflow`, `off:spawn`, `off:handoff`, `off:read-only`, `off:reviewer`, `off:reeve`, `off:find-out`, `off:unsupported-tool`, `off:yields-to`, `off:missing-resource`, `off:invalid` (`service.ManagedHookOff`, `Off*` constants in `internal/service/managed_hook_policy.go`).

## The policy

`HookSource` (`ManagedHooks(ctx, CapabilityRequest) (ManagedHookSet, error)`) decides an agent's managed hooks. It is separate from the skills' `CapabilitySource` but takes the same request; `ManagedHookService` implements it, scanning the folder at each ask, and `AgentServiceOptions.ManagedHooks` wires it (`cmd/legato`: `managedHookService(cfg, db)` beside `skillService` in every agent service). Every layer is evaluated on every hook and every reason recorded in layer order, so a hook can be off for several; any off wins (`decideManagedHook`).

| Layer | Phase 1 | Reason |
| --- | --- | --- |
| 1. Global | the hook's `managed_hook_states` row | `off:global` |
| 2. Manifest | an errored hook | `off:invalid` |
| | `agent_tools` without the agent's tool | `off:unsupported-tool` |
| 3. Repository | Phase 3 | `off:repository` |
| 4. Step, workflow | a name (or `all`) in the step's `with.hooks_off`, then in the workflow's `managed_hooks.off` (`AgentSpawnOptions.ChosenHooksOff`, `CapabilityRequest.ChosenHooksOff`) | `off:workflow-step`, `off:workflow`, chosen rows `workflow-step`, `workflow` |
| 5. Spawn | a name in `hooks_off` (`AgentSpawnOptions.HooksOff`, `CapabilityRequest.HooksOff`) | `off:spawn`, chosen row `spawn` |
| 6. Handoff | a name the main turned off (`handoffs.hooks_off`) | `off:handoff`, chosen row `handoff` |
| 7. Auto-off | a read-only checkout (`ReadOnly`), unless `read_only: true` | `off:read-only` |
| | the reviewer slot (`SlotReviewer`), unless `read_only: true` | `off:reviewer` |
| | the Reeve, always | `off:reeve` |
| | a find-out handoff (`HandoffPurpose`), always | `off:find-out` |
| | a tool whose adapter is not a `HooksAdapter` (`ToolTakesHooks`) | `off:unsupported-tool` |
| 8. Launch checks | `yields_to` (Phase 3); a resource the manifest names that is not found, or has no path that exists; a path or command it requires that is not there | `off:yields-to`, `off:missing-resource`, `off:missing-dependency` |

- The comments in `decideManagedHook` mark where the Phase 3 layers and the launch checks go.
- `off:unsupported-tool` is recorded once, whether the manifest or the adapter (or both) gave it.
- A delegation find-out is already off, being a read-only checkout. A handoff's purpose is the spawn's, else (main slot only) its card's open handoff's (`agentService.handoffPurpose`, `store.OpenHandoffForTask`), so a find-out agent restarted or resumed stays off.
- `ManagedHookSet.On()` is what `AgentCapabilities.Hooks` gets (`ManagedHook`: `Name`, `Path`, `Events`, and `Manifest`, the scanned `managedhooks.Hook` with handlers, resources and `yields_to`, for the bundle); `giveCapabilities` gives them through the `HooksAdapter`, a kind of their own beside skills (§ The bundle). Claude Code's adapter is one, so Claude Code agents record their hooks on; Chimera and Codex record `off:unsupported-tool` with the skip note.

**Records.** `agentService.decideManagedHooks`, run by `giveCapabilities` at each spawn once the execution exists, writes every hook's decision to `execution_managed_hooks` and each chosen off to `execution_managed_hooks_off` (see [Database](database.md) § Execution managed hooks). Only the chosen offs are a relaunch's to carry (LEG-702); the other layers are worked out again at each spawn. A hook turned off later leaves a running agent's record alone. `GET /api/agents/{task_id}/managed-hooks` reads the slot's newest session's execution, running or not, and once a stop has deleted that session, the slot's newest execution whose hooks a spawn decided, hooks or none (`execution_managed_hook_owners`), so a stopped agent's records stay readable and an older execution is never shown in place of a newer one with no hooks. Without a `HookSource`, or when it fails (logged), nothing is recorded and the agent gets no hooks.

## Spawning and relaunches

- **Spawn routes.** `POST /api/agents/spawn` and `POST /api/tasks/{id}/agent` take `hooks_off: [names]` (`AgentSpawnOptions.HooksOff`), recorded as `off:spawn` with chosen source `spawn`. An unknown name is ignored, with a note.
- **The web spawn dialog** (`SpawnAgentDialog`, `web/src/components/spawn/useManagedHooks.ts`, `ManagedHooksField.tsx`) lists `GET /api/settings/managed-hooks` each time it opens and shows a ticked checkbox (fieldset **Managed hooks**) for each hook that would apply to the chosen tool (`managedHooksFor` in `web/src/lib/managedHooks.ts`): no error, on globally, `agent_tools` empty or naming the tool, the tool in `supported_tools`, and `read_only: true` for a read-only agent (the dialog starts none today). It follows the tool picked (**Default** is the default adapter). No hook that applies, a `503` or an older server without `supported_tools`: no section. An unticked hook is sent as `hooks_off` (`SpawnAgentRequest.hooksOff`) by both callers, but only those unticked among the boxes shown for the tool sent, so one unticked under another tool is dropped. The server decides again at the spawn with the layers the dialog cannot see. There is no repository filter in Phase 1; the TUI's spawn overlay has no checkboxes.
- **Relaunches keep the chosen offs.** The chosen offs of the old execution's `execution_managed_hooks_off`, whatever their source (`keepHookOffs`: `spawn` to `HooksOff`, the others to `ChosenHooksOff`), are the new spawn's on: Reload and restart (`restartAgentWith`, the sandbox switch and host-network restart included), interrupted resume and its Start fresh (`ResumeInterruptedAgent`), and Restore and Start fresh from the session history (`RestoreConversation`, `StartFresh`); the last three through `runSpawnOptions`. So they are recorded again with the same source, `all` as the name `all`, so a hook added since is off too. The global, manifest and auto-off layers are worked out again (story 48): a hook turned off globally meanwhile is off at the relaunch, one turned back on is on. A workflow agent's reload and interrupted resume go the same way, and a handed-off agent's restart or resume (`HandoffWorkerService.resumeAuthor`) takes them from the slot's newest execution (`keepSlotHookOffs`). A Retry of a step starts a new agent, so it reads the run's definition again.

**Notes** (task notes, source `legato`, one each per execution at most):

- a `hooks_off` name that is no hook in the folder: "hooks_off named no managed hook, so it was ignored: <names>." Nothing is recorded for it.
- the skip note, when the tool cannot run managed hooks and at least one hook would otherwise apply (`ManagedHookDecision.ToolSkipped`: off for no reason but the tool): "Managed hooks skipped for <tool>, which cannot run them yet: <names>. The agent started without them." No folder, or only hooks off for other reasons, writes none. There is no skills skip note, so Phase 1 never writes "skills and managed hooks skipped".

**Route.** `GET /api/agents/{task_id}/managed-hooks` (read; `internal/server/agent_managed_hooks.go`, through `service.ManagedHooksReader`; the slot as other agent routes take it) → `{task_id, execution_id, recorded, hooks: [{name, events, on, off: [reasons], chosen_off: [sources]}], runs: [...]}` for the slot's latest execution; `runs` are its newest runs (§ Runs), `[]` when there are none. `recorded` is false for an execution with no rows: one from before the feature, or started while the folder held none. `404` with no agent, `501` without the reader.
