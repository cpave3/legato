# Evals

Evals measure workflows by scoring their runs (spec LEG-905). This doc is the reference for agents working on them; the user's page is [`site/src/content/docs/using/evals.md`](../../site/src/content/docs/using/evals.md). Each ticket of the spec adds its section here. Built so far: the definition (LEG-911), the eval mark (LEG-916), the trace (LEG-909), live scoring with check, trace and threshold scorers (LEG-912), references, `overlap` and re-scoring (LEG-913), and the scorecard and the eval page (LEG-914).

Evals measure workflows by scoring their runs (spec LEG-905). This doc is the reference for agents working on them; the user's page is [`site/src/content/docs/using/evals.md`](../../site/src/content/docs/using/evals.md). Each ticket of the spec adds its section here. Built so far: the definition (LEG-911), the eval mark (LEG-916), the trace (LEG-909) and live scoring with check, trace and threshold scorers (LEG-912), shadow start (LEG-919, behind its gate).

Rule for the whole eval engine: it never names an agent tool. What an agent tool can do (trace a stream, judge, run blind) is read from adapter capabilities. Unknown is never scored as zero or a pass.

## Definition

An eval is a `<name>.eval.yaml` (`.eval.yml` also reads) in an `evals/` folder beside a workflows folder. The model, its checks and its digests are in the workflow engine package (`internal/engine/workflow/eval.go`, `eval_check.go`, `eval_load.go`), which owns `Condition`, `${{ }}` paths, the schedule grammar and output types.

### Folders

`EvalFolders(workflowFolders)` puts an `evals` folder beside each workflows folder that `Folders` lists, in the same precedence and with the same IDs: `~/.legato/evals` (legacy), `<config>/evals` (ID `global`, the XDG folder, `XDGEvalFolder`), `<primary_dir>/.legato/evals` for each repository preset, then `.legato/evals` of the project. A later folder's eval replaces an earlier one's of the same name, and `LoadedEval.Shadows` names the files it replaced. Two files of one name in one folder make the eval invalid.

### Fields

| Field | Type | Notes |
| --- | --- | --- |
| `name` | string | `[a-z0-9][a-z0-9._-]*`. |
| `kind` | `live` or `pure` | `EvalLive`, `EvalPure`. |
| `subject` | `{workflow, step}` or, pure only, `{steps, inputs, outputs, step}` | A pure eval's own steps are a hidden workflow, `SubjectDefinition`: name `eval.<name>`, source `eval:<path>`, checked as a version 2 workflow (problems at `subject.…`). |
| `tags` | list | As a workflow's tags (`ValidateTags`). `legato eval list --tag` keeps those with a tag. |
| `variants` | list of `{name, agent, tier, account}` or `{name, profile}` | One naming nothing is the baseline (`Variant.IsBaseline`). A tier without its agent, an agent without a tier, an account without an agent, or a profile with an agent is refused. A `model` key is refused (unknown field). |
| `steps` | list of step IDs | The steps a variant applies to besides `subject.step`. |
| `mode` | `rotate` or `shadow` | Live only. Rotate needs a baseline; both need a variant besides it. |
| `cases` | list of `{name, inputs, fixture}` | Pure only, at least one. Inputs are checked against the subject's (declared, required given). |
| `repeats` | 1 to 20 | Pure only. |
| `scorers` | list | At least one; names unique. See below. |
| `references` | map of name to `{file}`, `{engram, tags}` or `{command}` | `command` only from the XDG folder. A `file` must be beside the eval. |
| `budget` | `{trials_per_day, tokens_per_day, tokens_per_week, meter_ceiling, scorer_tokens_per_day}` | None negative; `meter_ceiling` 1 to 100, 80 when not given (`EvalBudget.Ceiling`). |
| `schedule` | the workflow schedule grammar | Pure only. `catch_up` is `skip` unless given (`Eval.ScheduleCatchUp`). |

A fixture is `{repo, ref}` or `{files}` (a folder beside the eval), plus `task: {title, description, notes}`, `knowledge: [{path, text | file}]` (paths ending `.md`) and `reeve: [{match, text} | {default: true, text}]` (one default at most).

A scorer has `name`, `kind`, `at` (`run`, or `{step: <id>}`; `ScorerAt`), `type` (`pass`, `ratio`, `label`, `amount`), and by type `labels`/`pass_labels` (label) or `unit` (`s`, `tokens`, `count`, `usd`; amount), and `threshold` (`{gt, gte, lt, lte}`; a ratio's or an amount's, or a threshold scorer's). Each kind takes only its own fields:

| Kind | Fields |
| --- | --- |
| `check` | `check`: one catalog check (§ Scorers). Never reads `trace.`. |
| `trace` | The same over `trace.` only, plus `count: {tool}` and `order: {tools}`. |
| `threshold` | `metric` (a cost metric, § Scorers) and `threshold`; type pass, or amount in the metric's unit. |
| `skill_check` | `skill` and `script` (a path in the skill); type pass. |
| `model` | `rubric` (a file beside the eval), `sees` (`outputs`, `inputs`, `artifacts`, `trace.summary`, `reference.<name>`, `steps.<id>.outputs` or `.effects`), `judge: {agent, tier, blind}` (`blind` may only be `full`), `samples` (1 to 5), `calibrates` (a human scorer of the eval). |
| `human` | Nothing more; its `type` is `label` or `pass` (the operator chooses one of its labels, or pass or fail). |

Each catalog check's exact shape is in § Scorers. `KnownFields` refuses any key not in the model.

### Load checks

`CheckEval(source, data)` decodes with unknown keys refused and checks the file on its own; the eval comes back whenever it decodes, so a list can show an invalid one. `LoadEvals(EvalLoad)` reads every folder and adds, per file (`envProblems`): the subject workflow exists; `subject.step`, `steps` and each `at.step` exist (an ID anywhere in the subject, a loop's body included; an ID found twice must be written `loop/id`); each scorer path resolves against what the subject declares (`inputs.<name>`, `outputs.<name>` of the run or, at a step, that step's, `steps.<id>.outputs.<name>`, `steps.<id>.effects` of a step that exists, `reference.<name>`) or the trace offers (`trace.<field>`, one of `TraceFields` or `trace.tool_calls.by_name.<tool>`; a threshold's `metric` must be a cost metric, an amount in its unit); files named (schemas, rubrics, fixture folders and pages, file references) are beside the eval; command references only in the XDG folder. Then over the set (`checkRotateSubjects`): at most one rotate eval per subject workflow, every one of them refused when two claim it. Warning: a variant with an agent or profile overriding a step that pins `with.account`.

Every problem is a `Diagnostic` anchored in the file (path, line, column) as a workflow file's are. `LoadedEval.Valid` is no error among them.

Checks that need what the engine does not know come from the caller as `EvalCheck` functions (`EvalLoad.Checks`, `EvalServiceOptions.Checks`), anchored with `Eval.Diagnostic(severity, path, message)`: tiers and profiles exist (`VariantCheck`, see § Variants), the judge tool reports the `Judge` capability and its blindness (`JudgeCheck`, see § The judge's tool), `meter_ceiling` below the usage rules' thresholds (`MeterCeilingCheck`, a warning naming each rule whose `at_least` the ceiling is not below; see § Budgets).

### Digests

- **Scorer digest** (`ScorerDigest`): the scorer's JSON, its kind's version (`ScorerKindVersions`, all 1), the content hash of each file it names (schema, rubric), and for `skill_check` the script's content hash from `EvalLoad.SkillScriptHash` (LEG-929 wires it; without it the digest names the script only). Editing one scorer changes its digest and no other's.
- **Eval digest** (`EvalDigest`): the eval's normalized JSON (without its source) with its scorers' digests, so comments and formatting change nothing, and a rubric's edit changes it too. A trial snapshots the eval's JSON and this digest.
- **Subject digest**: the run's `definition_digest`. An eval lives in its own file, so editing it never changes the workflow's version.

### The service, the API and the CLI

`service.EvalService` (`internal/service/evals.go`) reads the folders and the workflows (built-ins included) on every call: `List`, `Get` (`ErrEvalNotFound`), `CheckFile` (a file anywhere, as in its folder, without the evals beside it), `Folders`. `SummarizeEval` is an eval as a list shows it (`EvalSummary`). `evalServiceFor` in `cmd/legato/eval_cmd.go` builds it for both web servers and the CLI.

- `GET /api/evals` lists `EvalSummary`s; `GET /api/evals/{name}` adds the definition, every diagnostic and the scorer digests (`internal/server/evals.go`). Both are `ClassRead`.
- `legato eval list [--tag t]`, `legato eval show <name>` and `legato eval validate [name-or-file]`, each with `--json` (the `{ok, command, data}` envelope). `validate` prints `file:line:col: severity: message` for each diagnostic and exits 2 when any eval does not load, with the summaries in `error.details.evals`.
- The Evals tab on the Workflows page (`web/src/components/evals/EvalList.tsx`): the evals that do not load first, then live, then pure, each with its kind, mode, state, tags, subject, variants and problems. It refreshes on Refresh and when the workflows' definitions change (an eval is checked against them); nothing pushes a change of an eval file. Each row links to the eval's page (§ The scorecard and the eval page). The tab's last trial, budget used and next start are LEG-920's and LEG-930's.

## Variants

Spec LEG-905 § Variants (LEG-918). A variant is a `name` plus `agent` and `tier` (and `account`), or a usage `profile`; one naming nothing is the baseline.

**Validation.** The engine refuses the shapes (§ Load checks): a bare tier, an agent without a tier, an account without an agent, a profile beside an agent, and a `model` key. `service.VariantCheck(VariantCheckOptions{Config, Tools})` (`internal/service/eval_variants.go`) is the `EvalCheck` that needs the configuration, read on every load: the tier must be in `adapters.<agent>.tiers` (a tool with no tiers there has none, so an unknown tool fails here too), the profile one of `usage.profiles` (ignoring case, `UsageProfileNamed`), the account one the tool can use (`Config.ValidateClaudeSelection`); with `Tools`, a tool not in the list is refused by name. An eval with only a baseline is not checked; a configuration that cannot be read refuses the variants with its error. `evalServiceFor` passes the effective configuration (settings in the database over `config.yaml`) when the database is open, else `config.yaml`'s, and no `Tools` (listing the adapters would install their mods). Warning (engine): a variant with an agent or profile over a step that pins `with.account`.

**Bound to a run.** `workflow_runs.variant_json` (migration `20261207T151809_run_variant`) holds a `RunVariant`: `{eval, variant, steps}`, the steps being the eval's `subject.step` then its `steps` (`RunVariantFor(eval, variant)`). `WorkflowService.StartEvalRun(ctx, definition, inputs, EvalRunOptions{TrialMode, Variant})` starts a run with it: a trial (`shadow`, `pure`) or a real run (`TrialMode` empty, as rotate will start one, LEG-925). `StartTrial` is `StartEvalRun` without a variant. `RunVariantOf(ctx, db, run)` reads it back (nil for none). A `workflow.run` child does not inherit it. The definition, its JSON and `definition_digest` are the plain run's.

**At spawn.** When a step starts, `runStep` sets `ResolvedWorkflowStep.Variant` if the run's variant lists it (`RunVariant.AppliesTo`: its ID, or its `loop/id` path with the run path's pass numbers dropped; never for the baseline). `agent.run` (fresh, `task`, and `on: <task>` when it starts the card's agent) applies it after `stepAgent`: variant > step > macro > profile > default. An `agent`/`tier` variant replaces the step's (and macro's) agent, tier and account; a `profile` variant clears them and sets `AgentSpawnOptions.UsageProfile`, which `agentSpawn.takeProfile` resolves through `AgentServiceOptions.UsageProfile` (`usageProfileNamed` in `cmd/legato/usage_defaults_runtime.go`: the named profile under the live settings, whether or not it is active) and records as the execution's usage span profile. An unknown profile refuses the spawn. Not yet (LEG-924): a reuse step's agent (`on:` with `reuse`) and the respawn of a dead kept agent, and marking a run `mixed` when an unlisted step spawned.

**Observed.** `ObserveRunVariant(ctx, db, run)` reads what the run's agents ran (`store.RunAgentFacts`: executions with `workflow_run_id` the run or a usage span in it; the step paths each worked, from its attempt and spans; its models from `usage_events` and `usage_rollups`; the first account and profile of its spans): an `ObservedVariant` of sorted `Agents`, `Tiers` (`""` for the base launch arguments, `UnknownTier` `?` for an execution from before LEG-908), `Models`, `Accounts`, `Profiles`, and `Executions`. With a bound variant only the agents of its steps count; with none, every agent. A list with more than one value says its agents differed; no executions is unknown. A score snapshots it (LEG-912); scorecards group by it (LEG-924).

## The judge's tool

Spec LEG-905 § Model scorer (LEG-931). A model scorer's judge runs on any agent tool whose adapter reports the **`Judge` capability** (`service.JudgeAdapter`, `internal/service/judge.go`, beside `ToolCallStreamAdapter` and `TranscriptToolCallsAdapter`): the adapter can run a blind session (a scratch working folder; no mods, skills, memory, project context or other conversations; only the scoring MCP tool) and offers the slot-gated `submit_score`. `Judge() (blind, reason string)` reports one of two levels: `full` (`JudgeBlindFull`), or `partial` (`JudgeBlindPartial`) with the reason it cannot hide everything; `""`, or `partial` without a reason, is not the capability. `JudgeOf(adapter)` reads it as a `JudgeBlindness{Level, Reason}` (`String()` is `full` or `partial(<reason>)`); `JudgeTools(adapters)` lists the tools that can judge, by name, as `JudgeTool{agent, blind, reason}`. Today Claude Code reports `full` and Chimera `partial(state_folders_visible)` (Legato cannot yet hide Chimera's own state folders; LEG-872), with their mods or without them; Codex does not report it.

- **Validation.** `service.JudgeCheck(JudgeCheckOptions{Adapters})` (`internal/service/eval_judge.go`) is the `EvalCheck`: for each `model` scorer, a `judge.agent` that is no tool Legato can start, or whose adapter does not report the capability, is an error at `scorers[i].judge.agent` naming the tools that can judge; a scorer with `judge: {blind: full}` on a tool that reports only `partial` is an error at `scorers[i].judge.blind` with the reason. A partly blind judge is otherwise valid; its scores are marked `not_fully_blind` when it judges (LEG-932). `evalServiceFor` passes `bareAdapters` (`cmd/legato/configured_adapters.go`): only declarations are read, so no mod is installed.
- **The picker.** `GET /api/eval-judges` (`ClassRead`, `internal/server/evals.go`, `Server.SetEvalJudges`; `evalJudges` in `cmd/legato/eval_cmd.go`) gives `{judges: [{agent, blind, reason?}]}`. `web/src/components/evals/JudgePicker.tsx` (`JudgePicker`, with `useEvalJudges` in `hooks/useWorkflow.ts` and `fetchEvalJudges`/`EvalJudge` in `lib/evals.ts`) lists only those tools, each fully or partly blind with its reason, disables a partly blind one under `requireFull`, and says what a partial judge's scores are marked. The eval page (LEG-914) and the model scorer (LEG-932) place it.

## Importing tool calls from transcripts

The trace reads `agent_tool_calls` (LEG-906), which holds only what native streams reported since that capture began. `legato eval import-tool-calls` fills past executions from their transcripts (LEG-907, `internal/service/tool_call_import.go`), once and by hand:

- **Which executions.** Those whose adapter declares the `TranscriptToolCalls` capability (`service.TranscriptToolCallsAdapter`: its transcripts can be read back for tool calls). Today that is Claude Code (`ClaudeCodeAdapter.TranscriptToolCalls`, with the mod or without it); Claude Code keeps its transcripts about 30 days. Past executions of other adapters stay `not_captured`. Only ended executions: a running one is left to its own capture (`running`).
- **Which transcripts.** Those the token usage capture notes (`usage_transcripts` and their runs, `Store.LiveUsageTranscripts` from the zero time), with their sub-agents' files (`transcript.SubagentFiles`), each only inside a Claude Code folder's projects (`inProjects`). Each call goes to the execution live in its transcript when it started, as that capture gives requests (`executionRunAt`, with its 2-second skew); a call before the first such execution (`before_execution`) or in a managed hook's own session (`hook_session`) is no agent's.
- **The parser.** `transcript.ReadToolCalls` (`internal/engine/transcript/tool_calls.go`) reads a whole file read only: each `tool_use` block once (its `id` is the call ID the bridge reports), answered by the first `tool_result` naming it (`is_error`), a sub-agent's file's calls with its `agentId`. Lines that are not JSON, or longer than 16 MiB, are counted as `Unreadable`; a last line still being written is not one.
- **The same rows as native ones.** Each call is named and its arguments shaped as the Claude Code bridge reports them (`claudebridge.NativeToolCall`: `Bash` → `bash`, `Read` with `path`, `Agent` → `spawn_agent`, …), then normalized, hashed and given a path with the capture's own `NormalizeToolName`, `ToolCallArgsDigest` and `ToolCallPath`. A call with no result is `unknown`, with no end.
- **Never replacing a native row.** An execution whose capture began from its native stream, or that has any native row, is passed over (`native_capture`); `Store.ImportTranscriptToolCalls` checks again in the transaction that writes, and returns `ErrNativeToolCapture`. Rows are written with source `transcript` through the same upsert, which only fills what a row lacks.
- **The capture record.** An execution filled gets `source` `transcript` and `began_ms` its start: `captured`, or `partial` with reason `unreadable_lines` when one of its transcripts had a line that could not be read. An execution of a transcript read that made no call is filled with none: its calls are known to be none.
- **Twice changes nothing.** A row written again only fills what it lacks, and a record that says the same is not written again, so a second run adds no call and changes no record (`calls_added` 0).
- **The report** (`ToolCallImportReport`): transcripts and calls read, unreadable lines, executions filled, calls imported and added, and what was skipped by reason: transcripts (`missing`, `outside_projects`, `unreadable`), executions (`no_capability`, `native_capture`, `running`, `no_execution`) and calls (the executions' reasons, `before_execution`, `hook_session`).
## Trace

A run's trace (LEG-909) is built when it is read, from the tables that own each fact; no copy is kept. `service.TraceReader` (`internal/service/eval_trace.go`; its store reads in `internal/engine/store/eval_trace.go`) gives `Trace(ctx, runID) (*RunTrace, error)` (`ErrTraceRunNotFound`). Scorers (§ Scorers) and the run page (LEG-910) read it.

**Shape.** `RunTrace{run_id, workflow, digest, status, trial_mode, card_id, steps}`; each `StepTrace{path, step_id, title, executor_type, status, retries, total, attempts}`; each `AttemptTrace{id, number, status, started_at, ended_at, execution_id, child_runs}` with the `TraceSums` and `agent_tool`, `tool_version`, `tier`, `models`. `TraceSums` are the signals that add up: `wall_ms`, `working_ms`, `waiting_ms`, `error_ms`, `tokens` (`TraceTokens`: input, output, cache read and write, total, requests, and `models`, each `TraceModelUsage` with its `cost_usd`, null when some of its requests have no price), `cost_usd`, `tool_calls` (`TraceToolCalls`: total, errors, `by_name` by normalized name such as `legato/report_stage`), `heals`, `nudges`, `stalls`, `hook_blocks`, `permission_prompts`, `broker_refusals`, `plans`. A step's `total` sums its attempts (`sumSignals`: all captured is captured; known and unknown mixed is `partial (some_attempts)`; not applicable attempts are left out), and `retries` is its attempts less one.

**Signals.** Each is `Signal[T]{value, coverage}`, `coverage` `{state, reason}`, the state one of `captured`, `partial`, `not_captured`, `pruned`, `not_applicable` (`Coverage*`). The value is null unless the state is captured or partial; a partial value is what is known (a lower bound, or a sum of what is left). Coverage is read from capture records and each source's presence, never from a date.

**Window.** An attempt's time is `[started_at, ended_at + 1 s)` (the store keeps attempts to the second; a running one runs to now). Its execution is the one it started (`executions.workflow_attempt_id`), else its agent session's (a reused or kept agent: `store.AttemptExecution`). Every agent signal reads only what fell in the window, so a kept agent's work before or after the step is not the step's.

| Signal | Owner | Coverage |
| --- | --- | --- |
| `wall_ms` | the attempt | captured |
| `working_ms`, `waiting_ms`, `error_ms` | `execution_activity`, clipped to the window and the execution's end | `not_captured (no_activity)` when the execution never reported an activity, `(before_activity_epoch)` when it started before the epoch |
| `tokens`, `cost_usd`, `models` | `usage_events` of the execution in the window; past the event retention, `usage_rollups` of the attempt's spans | `not_captured (no_usage_source)` when nothing ever reported the execution's usage (no event, rollup or transcript); `partial (rollup)` once the window reaches before `usage_pruned`; `pruned` when nothing is left; cost `partial (unpriced)` when a request has no price |
| `tool_calls` | `agent_tool_calls` that started in the window | from the capture record: `not_captured (no_capture_record)` without one, `not_captured (<reason>)` as it says (`no_capability`, `not_attached`), `partial (<reason>)` (`ring_overflow`), `pruned` when the window starts before its `pruned_ms` |
| `permission_prompts` | `approval_requests` of source `agent_permission` | captured while a native stream of the execution was followed (capture source `native`), else `not_captured (stream_not_followed)` |
| `broker_refusals` | `credential_audit` rows `refuse` | captured |
| `hook_blocks` | `managed_hook_runs` with outcome `block` | `not_applicable (no_managed_hooks)` when the spawn gave none and none ran; `not_captured (no_report)` when hooks were given and no run was reported |
| `plans` | `plan_revisions.execution_id` | `not_captured (not_recorded)` for an execution with no `launch_tier` (one from before LEG-908, when plans did not name their execution) |
| `stalls`, `heals`, `nudges` | the run's card (`related_task_id`, else its own task): `work_state_log` entries into `stalled_nudge`/`stalled_healing`, `work_stall_acts` `try` and `nudge` | `partial (card_level)`; `not_captured (no_work_item)` when the state engine never followed the card; `pruned` past the log's 90 days |
| `agent_tool`, `tool_version`, `tier` | the execution (`agent_kind`, `tool_version`), the attempt's `tier` else the execution's `launch_tier` | `not_captured (not_recorded)` when not kept |

A step with no agent has `wall_ms` and every other signal `not_applicable (no_agent)`; one whose agent's execution is not kept, `not_captured (no_execution)`. Questions about Legato's own tools (`report_stage`) read `tool_calls.by_name`, never stage events (the CLI writes those too).

Not yet in the trace: sub-agents' time, inputs and outputs (the run view has them), effects, brokered MCP calls, knowledge writes, UI items and artifacts. A workflow.run attempt lists its `child_runs`, each with a trace of its own.

**Surfaces.** `GET /api/workflow-runs/{run_id}/trace` (`ClassRead`, `internal/server/eval_trace.go`; `Server.SetTraceReader`, wired for both web servers in `cmd/legato/main.go`) and `legato eval trace <run> [--json]` (text in `internal/cli/eval_trace.go`: a signal that is not known prints its coverage, never 0). The run page shows each step's trace in its row and its panel, the latest attempt first (LEG-910; see [Web UI](web-ui.md), **A step's trace**).

**The guard** (AC 48): `TestTheEvalEngineNamesNoAgentTool` (`internal/service/eval_tool_names_test.go`) scans the code of every eval file (`evalEngineFiles`: `eval*.go` in the workflow engine, the store, the service, the server, the CLI and `cmd/legato`; comments and tests left out) and fails on an agent tool's name in an identifier or a string. A pattern that matches nothing fails, so name new eval files `eval*.go` or add a pattern.

## Scorers

Spec LEG-905 § Scorers (LEG-912). The model and its load checks are in `internal/engine/workflow/eval_check.go` (one small check per kind, `scorerKindChecks`, and per check form, `checkFormProblems`); scoring a check, trace or threshold scorer is `workflowengine.ScoreScorer(scorer, ScoreInput)` (`eval_score.go`), a pure function of what the run gave.

**Scope.** A path starts at `inputs` (the run's), `outputs` (the run's for `at: run`; at a step, the step's final attempt's own outputs, else the step's), `steps.<id>.outputs` and `steps.<id>.effects` (for a step that ran more than once, the instance in the scored instance's loop pass, else the last; `<id>` may be `loop/id`), `trace.<field>` and `reference.<name>`. Paths are the workflow's (`.field`, `[n]`, `[-1]`).

**Effects.** `steps.<id>.effects` is a list, each `{effect, state, provider, target, summary, key, remote_id, url, payload}`: the step's `workflow_step_effects` rows (`captured` in a shadow or pure trial, with the payload it would have sent; `done` for a ticket a real run made, its payload the step's resolved `with`), and for a step of a type a trial captures (`ShadowCapture`, or `Foreign: ShadowCapture`) that succeeded in a real run with no row, one `done` effect whose payload is the step's resolved `with` (what it sent, such as a Slack post's `text`). So one check reads a real post on a live run and a captured one on a shadow.

**Trace fields** (`workflowengine.TraceFields`, filled from the trace by `internal/service/eval_score_facts.go`). At a step, the step instance's final attempt; at run, the run's steps added up (`sumAttempts`).

| Path | Unit | Cost metric |
| --- | --- | --- |
| `trace.wall_s`, `trace.working_s`, `trace.waiting_s`, `trace.error_s` | s | yes |
| `trace.tokens.total`, `.input`, `.output`, `.cache_read`, `.cache_write` | tokens | yes |
| `trace.tokens.requests`, `trace.tool_calls.total`, `trace.tool_calls.errors`, `trace.retries` | count | yes |
| `trace.cost_usd` | usd | yes |
| `trace.heals`, `.nudges`, `.stalls`, `.hook_blocks`, `.permission_prompts`, `.broker_refusals`, `.plans` | count | no |
| `trace.tool_calls.by_name.<tool>` (a normalized name: `legato/report_stage`) | count | no |
| `trace.agent_tool`, `trace.tool_version`, `trace.tier`, `trace.models` | — | no (step only: `not_applicable (run_level)` at run, except `models`) |

A field whose signal is not known (not captured, pruned, not applicable) is given to the scorer as unknown with its coverage (`ScoreInput.Unknown`), so any check that reads it scores `unknown` with that reason. A partial signal is read with its known value, and its coverage is kept on the score. `reference.<name>` is the run's snapshot of that reference (§ References); a run with none, or whose take failed, reads it unknown (`no_reference_snapshot`), and a snapshot whose copy is gone or does not match its digest is an error (`reference_unreadable`, `ScoreInput.Unreadable`).

**The catalog.** One check per scorer, by its key:

| Check | Shape | Types | Scores |
| --- | --- | --- | --- |
| schema | `{schema: <file beside the eval>, of: <path>}` | pass | the value at `of`, as JSON, against the JSON Schema (`google/jsonschema-go`; no remote references) |
| count of a list | `{count: {of: <path>, at_least, at_most, equals}}` (one bound or more) | pass, or amount (unit count) | the length of the list at `of`; the bounds give the pass (and a `threshold`, if given, too) |
| count of calls | `{count: {tool: <name>, at_least, at_most, equals}}` | pass, or amount (unit count) | trace only: `trace.tool_calls.by_name.<name>` (0 when the calls are known and it made none) |
| order of a list | `{order: {of: <path>, by: <path in each item>, descending: true}}` | pass | each item's `by` (or the item) in ascending, or descending, order; numbers by value, text as text |
| order of calls | `{order: {tools: [a, b, ...]}}` (two or more) | pass | trace only: the first call of each in the order listed; one never called fails |
| overlap | `{overlap: {reference, reference_key, of, key, where}}` | ratio | the share of the reference's keys found among the keys at `of` (`eval_overlap.go`): the reference snapshot must be a list; `where` is a `Condition` over each reference item (its fields are paths in the item), keeping the items that count; `reference_key` and `key` are paths in each item (the item itself when it is text or a number). A reference item with no key is `bad_path`; an output item with none matches nothing. No keys left to find is `unknown`. A ratio's pass comes only from a `threshold`; without one it has none. Its reason says how many of how many were found, never recall |
| condition | the workflow `Condition`: `{field, equals | not_equals | in | gt | lt | exists | empty}`, `all`, `any`, `not` | pass | whether it holds (a missing field as a condition treats it) |

A threshold scorer is `{metric: <cost metric>, threshold: {gt, gte, lt, lte}}`: type pass (the threshold holds) or amount (the metric's value, its unit the metric's; the threshold gives the pass).

```yaml
scorers:
  - { name: issues-valid, kind: check, at: { step: check-errors }, type: pass,
      check: { schema: schemas/issues.json, of: outputs.issues } }
  - { name: found, kind: check, at: run, type: amount, unit: count,
      check: { count: { of: steps.check-errors.outputs.issues, at_least: 1 } } }
  - { name: worst-first, kind: check, at: { step: check-errors }, type: pass,
      check: { order: { of: outputs.issues, by: severity, descending: true } } }
  - { name: post-format, kind: check, at: run, type: pass,
      check: { field: "steps.post.effects[0].payload.text", empty: false } }
  - { name: noted, kind: check, at: { step: record }, type: pass,
      check: { field: outputs.note, empty: false } }
  - { name: used-stages, kind: trace, at: { step: check-errors }, type: pass,
      check: { count: { tool: legato/report_stage, at_least: 1 } } }
  - { name: searched-first, kind: trace, at: { step: check-errors }, type: pass,
      check: { order: { tools: [knowledge/knowledge_search, legato/show_artifact] } } }
  - { name: asked-reeve, kind: trace, at: run, type: pass,
      check: { field: trace.tool_calls.by_name.legato/message_reeve, gt: 0 } }
  - { name: no-stalls, kind: trace, at: run, type: pass, check: { field: trace.stalls, equals: 0 } }
  - { name: tokens, kind: threshold, at: { step: check-errors }, type: pass,
      metric: trace.tokens.total, threshold: { lt: 2000000 } }
  - { name: wall, kind: threshold, at: run, type: amount, unit: s,
      metric: trace.wall_s, threshold: { lt: 900 } }
```

**The score** (`ScoreOutcome`, kept as `store.EvalScore`): `status` `pending`, `scored`, `unknown`, `error` or `skipped` (`workflowengine.Score*`); for `scored`, `value` (a pass is 1 or 0) and `pass`, always derived; `reason` (at most 4 KiB); `error_code` `bad_path` (a path read nothing, a count or order of no list, a schema file that cannot be read), `bad_score`, `reference_unreadable`, `judge_failed` or `timeout` (`ScoreError*`); `evidence` (`{run, attempt, execution}`); `coverage` (each `trace.` path read, with its signal's coverage); the observed variant (`ObserveRunVariant`, snapshotted when scored). Only `scored` counts; nothing unknown is a fail.

## Scoring

`service.EvalScoring` (`internal/service/eval_scoring.go`, facts in `eval_score_facts.go`), built by `approvalRuntime.scoreEvals` (`cmd/legato/eval_scoring_runtime.go`) in both runtimes, scores in the process that serves the broker (`Owner: brokerOwner`):

- **Loads.** Each sweep records, for each valid live eval of a subject workflow, each scorer digest's first load (`eval_scorer_loads`, `Store.RecordEvalScorerLoad`). A scorer scores the subject's runs that ended at or after its digest's first load (a run's end is its `completed_at`, or for a failed run, which keeps none, its last step's; to the second, so a run ending in the second of the load counts as after it), and every run an eval bound a variant to (`variant_json.eval`). Earlier runs get none until a re-score (LEG-913). An edited scorer is a new digest, so a new load: its scores start with the runs after the edit, and the older digest's stay.
- **When.** `RunEnded` (a `WorkflowRunEndedListener`, registered on the workflow service, run in the background so it never holds up the advance loop) sweeps the evals of the ended run's workflow; `Sweep` runs every `EvalScoreSweepEvery` (30 s) and at once on becoming the broker's owner, and finds what ended while none scored (`Store.RunsToScore`: ended runs with no live row of that scorer digest, 50 a sweep per scorer).
- **Targets.** `at: run` is one score (step path `''`, attempt 0). `at: {step}` is one per instance of the step that ran (a loop gives one per pass, `each/1/record`, `each/2/record`), of its final attempt. A step that never ran gives one `skipped (step_not_run)` row.
- **Kinds.** A dispatch by kind (`EvalScorerKind`, `SetKind`): `check` and `trace` score at once; `threshold` is `pending (awaiting_token_capture)` until a token-usage pass began after the run ended (`token_usage_passes`, which `TokenUsageCapture.Read` marks; `Store.TokenUsagePassBegan`), then scored by the next sweep. Any kind without a scorer here (`human`, which only the operator scores (§ Human scores); `model`, LEG-932; `skill_check`, LEG-929) is written `pending (awaiting_<kind>)` and left alone: those tickets plug in with `SetKind`. A pending row is never written again with the same pending.
- **Unknown, error, skipped.** A failed run whose failed step carries an infra code (`EvalInfraCodes`: `clone_failed`, `spawn_refused`, `no_broker`, `interrupted`, `sandbox_off`) scores `unknown (infra: <code>)`. A score is bounded by `EvalScoreTimeout` (30 s); a `timeout` is retried once by the sweep (`tries` below 2), and no other error is.
- **Idempotent.** A live row is never written again unless pending or a timeout to retry; a second sweep changes nothing.
- **Not yet.** A failed run that is retried after it was scored keeps the run-level scores it had when it failed, even through a re-score (a scored row is never replaced); its step scores follow the new final attempt, which is a new key. Scores reach other processes through LEG-934 (the event, IPC, WebSocket and the run's scores route); `EvalScoring.ScoresOf` reads a run's live scores in the meantime.

### Scores reach every process

LEG-934. Every score is written through `EvalScoring` (`put` inside a sweep, `Write` for any other writer), so every write is told: `Changed` publishes `EventEvalScoresChanged` (`events.EvalScoresChangedPayload`: the runs and evals, sorted once each; past `EvalScoreRunsNamed`, 100 runs, a `Resync` naming none, `LimitEvalScores`) on the process's bus and hands it to `EvalScoringOptions.Tell`. A sweep tells once per eval, after its writes, and a sweep that wrote nothing tells nothing.

- **Writers elsewhere.** A human score (LEG-915), a judge's model score (LEG-932) or a re-score (LEG-913) writes with `EvalScoring.Write(ctx, scores...)`, which tells once for all of them. A writer that changes scores another way (a re-score that supersedes rows in the store) calls `Changed` after, naming the runs and evals. Build the `EvalScoring` with `evalScoringFor(ctx, cfg, db, bus, owner)` (`cmd/legato/eval_scoring_runtime.go`), which sets `Bus` and `Tell`; a process that only writes passes a nil owner, which never stops `Write` (only the sweep and `RunEnded` check the owner).
- **IPC.** `evalScoresTeller` (`cmd/legato/eval_scores_ipc.go`) sends `eval_scores_changed` (`evalScoresTold`: the instance, runs, evals, resync), one message at a time, what is told meanwhile merged into one, so the writer never waits; `evalScoresHearer`, beside `workHearer` in both runtimes' IPC handlers, puts it on the bus unless it is this process's own, another Legato's (another data folder) or unreadable, as work items are ([State wiring](state-wiring.md)).
- **Web.** `Server.StartEvalScoreEvents` sends each event to web clients as `eval_scores_changed` (`run_ids`, `evals`, `resync`); the query sync reads `workflowRunScores` of each named run again, or every run's on a resync (`web/src/lib/querySync.ts`).
- **The route.** `GET /api/workflow-runs/{run_id}/scores` (`internal/server/eval_scores.go`, `ClassRead`) serves `service.EvalScoreReader.RunScores` (`eval_scores_read.go`): `{run_id, scores}`, every live score by step path, attempt and scorer, each the row's fields (`status`, `type`, `value`, `label`, `pass`, `reason`, `error_code`, `by`, the digests, `tries`, times) with `evidence`, `coverage` (path to `{state, reason}`) and `observed_variant` as JSON. `value` and `pass` are null unless scored. An unknown run is `404`, a run with no scores an empty list. The web UI reads it with `useRunScores(runId)` (`web/src/hooks/useRunScores.ts`, types in `web/src/lib/evalScores.ts`), keyed `workflowRunScores(baseUrl, runId)`, outside the `workflow-run` prefix so a run's step changes never read it again; the Scores card (LEG-915) draws it.

### Human scores

LEG-915 (spec LEG-905 § Scorers). A `human` scorer's row waits `pending (awaiting_human)` until the operator scores it from the run page's Scores card. One current score per run, step path, eval and scorer **name** (not digest); each earlier one is kept, superseded.

- **Setting.** `EvalScoring.SetHumanScore(ctx, HumanScore{RunID, Eval, Scorer, StepPath, Label})` (`internal/service/eval_human_score.go`) checks the run has ended, that a valid eval of that name scores it (its subject is the run's workflow, or it bound the run's variant), that the scorer is that eval's human scorer, that `StepPath` is one of its targets (`""` for `at: run`, else a step instance that ran, at its final attempt) and that `Label` is one of `HumanChoices(scorer)` (a label scorer's `labels`; `pass` and `fail` for a pass scorer). Else `ErrHumanScoreRefused` (`400`); an unknown run is `ErrTraceRunNotFound` (`404`). It writes `status scored`, `scored_by human`, at the scorer's current digest, with the run's observed variant and `{run, attempt}` evidence; a label's `pass` comes from `pass_labels` (none without them), a pass scorer's value is 1 or 0. `Store.SetHumanEvalScore` supersedes every live human-kind row of that run, step path, eval and scorer name (the operator's earlier score, any digest's waiting row) and inserts the new one in one transaction; the partial unique index `eval_scores_human_current` holds one current. It then tells (`Changed`): only `EventEvalScoresChanged`, never Attention or a notification.
- **Never overwritten.** `Store.PutEvalScore` never writes over a row `scored_by human` with one that is not, so a sweep that raced the operator leaves their score; the sweep finds a live row at the scorer's digest and scores nothing more for it.
- **Surviving edits.** An edited scorer has a new digest; the operator's score stays the current one. A run an eval always scores (a trial) may get a waiting row at the new digest beside it: `EvalScoreReader.RunScores` drops a human scorer's waiting rows where the operator's score exists (`currentHumanScores`).
- **Read.** `NewEvalScoreReader(db).WithEvals(evals)` adds, to each human-kind score, `choices` (what the scorer declares now; none when its eval no longer declares it), `choice` (the label, or `pass`/`fail`), `stale` (the choice is no longer declared, or the scorer is gone) and `history` (the operator's superseded scores of that key, newest first: `choice`, `label`, `pass`, `scored_ms`, `superseded_at_ms`; `Store.SupersededHumanScores`).
- **The route.** `PUT /api/workflow-runs/{run_id}/scores/human` (`internal/server/eval_human_score.go`, `{eval, scorer, step_path?, label}`, answers the row written). Its class is `never`, so a Reeve token is refused by `serveReeveToken` (`403 never`) and an integration token by `serveScopedToken` (it reaches only `/api/integrations/`); the handler refuses a Reeve or integration caller again. Only the operator's web token sets one; agents and the Reeve read the scores route. `wireEvalScores` (`cmd/legato/eval_scoring_runtime.go`) gives both web servers the reader and an `EvalScoring` built by `evalScoringFor` with a nil owner.
- **Load check.** A `human` scorer whose `type` is not `label` or `pass` is refused (`humanScorerProblems`).

## The eval mark

What an eval does is never shown to the operator as their work (LEG-916, spec LEG-905). Two task metadata marks say a task is an eval's, under `legato` (`internal/service/eval_mark.go`):

- `legato.eval` (`EvalMarkKey`), `{eval, trial}`: fixture tasks, the own task of every run an eval starts and each eval's hidden judge task (no `trial`). `MarkEval`.
- `legato.eval_shadow` (`EvalShadowMarkKey`), `{eval, trial}`: a shadow run's own task. `MarkEvalShadow`.

A mark that is there and neither null nor false marks its task; `EvalMarkOf` reads one from metadata. Task metadata under `legato.` cannot be set through the generic metadata path (`ValidateTaskMetadataPath`), so only Legato marks.

**Runs.** `WithEvalRun(ctx, key, mark)` makes each run `WorkflowService` starts under `ctx` an eval run: `createRun` marks its own task as it makes it, before any step starts. A child run (`workflow.run`) is marked as its parent's task is (`markRunTask` copies the marks), and the predicates follow `parent_run_id` too, so a run an eval run called is an eval run even if its task was made unmarked.

**One predicate, `IsEval`**, in its forms:

| Form | Says |
| --- | --- |
| `IsEval(ctx, db, taskID)` | the task is marked, or is the own task of a run an eval run called (`store.TaskEvalMarked`) |
| `IsEvalRun(ctx, db, runID)` | the run's own task is marked, or an eval run called it (`store.RunEvalMarked`) |
| `ReadEvalMarks(ctx, db)` → `EvalMarks` | every eval task, run and execution at once (`store.ListEvalMarked`), for a producer that asks of many: `IsEval`, `IsEvalRun`, `IsEvalExecution` (an execution that runs on or concerns an eval task, or that an eval run started), `IsEvalUntied` (an untied thread by kind, ID and page) |
| `EvalReader` | `EvalMarks(ctx)`, for a producer with no store: `WorkflowService` and `StoreEvals{DB}` are ones |

A shadow's agent is attributed to the primary's card (its `task_id`), which is no eval task: ask of its execution (`IsEvalExecution`) or its run, not of the task an item names.

**Who checks.** Every producer of what the operator is shown: the Attention registry (`Reconcile`, `List`, `Upsert`) and each producer, `workflow_failed`, `work_untied` and `engram_boot_failed` among them; work links (`dropEvalLinks`) and work items (`workCompute.run`); approvals (Attention, MQTT, and `Submit`'s ntfy); agent notifications (`MaybeNotifyAgent`); untied threads; column, Learn and event triggers (`CaptureTransition`, `Fire`; a chat event names no task, and a shadow's chat messages are captured, never sent); Learn evidence (`CollectTaskEvidence`, `Record`, `CreateReflectionRequest`: `ErrEvalLearning`); the Plans page and its counts (`listedPlans`); the Reeve's snapshot of Attention; MQTT (`MQTTPublisher.UseEvals`).

**The guards** (`internal/service`):

- `eval_producers_test.go` (`TestEveryProducerChecksIsEvalOrIsExempt`) walks `cmd/` and `internal/` (not the store) for the producers its patterns name explicitly (`evalProducerPatterns`: an Attention producer's `Snapshot`, a call that writes or lists Attention items, work links, work items, approvals, a notification, untied threads, trigger requests, Learn evidence, plans, and MQTT's reads), and fails unless each calls an `IsEval*` form (or a `dropEval*` helper, itself held to calling one) or is exempt in `evalExempt` with a reason. It fails when a pattern finds nothing, when an exempt function is no producer any more, and when an exempt one checks anyway. A new kind of producer is a new pattern there.
- `eval_invisible_test.go` (`TestAnEvalTasksItemsAreShownNowhere`) seeds one item of each kind (a failed run, an approval, an approval of an eval's agent on the primary's card, a plan, `engram_boot_failed`, a column move, a Learn candidate, a work item, an agent ready) on a task with each mark and on an unmarked twin, and checks each surface (Attention, untied, ntfy, MQTT, the Plans page and its counts, triggers, Learn, work items) shows the twin's and never the marked one's.

## Shadow start

Spec LEG-905 § Shadow (LEG-919). A primary run of a workflow that a loaded shadow eval covers gets one shadow trial, which starts a shadow run beside it.

**The gate.** `service.ShadowStartEnabled` is the one switch, and it is `false`: no trial is made and no shadow starts, whatever evals are loaded, until LEG-922's engram copy turns it on (after budgets, LEG-920, and the read-only shadow agent, LEG-921). `EvalShadowOptions.Enabled` reads it (nil is off), and `startShadows` in `cmd/legato/shadow_start_runtime.go` wires nothing while it is off. `legato eval show` of a shadow eval says `shadows: shadow start not enabled yet` (`EvalShadowStartNote`, `ShadowStartDisabledNote`; `shadow_start` in `--json`). Everything below is built and tested through the service with fake triggers.

**Trials.** `eval_trials` (migration `20261207T163815_eval_trials`, `store.EvalTrial`): one row per trial an eval started or changed, with the eval's JSON and digest as they were when it was made (so editing the eval never changes it), its mode (`shadow`; `rotate`, `pure` later), the variant assigned (`variant_name`, and `variant_json`, the `RunVariant` the run binds), the primary run, the trigger values its run is normalized from (`inputs_json`), the primary's schedule time (`due_at`), the run (null while pending or skipped), its status (`pending`, `applied`, `mixed`, `skipped`, `unscored`) and reason. A partial unique index keeps one shadow per eval and primary. Store: `InsertEvalTrial` (`ErrEvalTrialExists`), `GetEvalTrial`, `ListEvalTrials`, `PendingEvalTrials`, `SetEvalTrialRun` (only a pending trial without a run), `SetEvalTrialStatus`, `EvalTrialOfRun`, `ActiveEvalTrials`, `CompletedEvalTrials`, `RunMarkedForTrial`.

**When a trial is made.** `WorkflowService.OnRunCreated` (`workflow_run_created.go`) tells a listener of each top-level run that is no trial, after it is recorded and before its first step, with the raw inputs it was started with (a trigger's values). `EvalShadows.RunCreated` (`internal/service/eval_shadow.go`) makes a trial for each valid live eval in `mode: shadow` whose subject is the run's workflow; an eval run is never a primary, and a catch-up run may be. It picks the non-baseline variant with the fewest completed shadow trials (applied or mixed, run ended), ties in list order; the primary is the baseline. Then the pre-start checks, in order: Legato's sandbox on (else `skipped (sandbox_off)`), fewer than `evals.max_concurrent` trials holding a place (queued, pending with no reason, or with a run not ended; else `skipped (max_concurrent)`), then `EvalShadowOptions.PreStart` (`EvalTrialCheck`: the budget and meter ceiling, `EvalBudgets.ShadowCheck` (§ Budgets), and the engram copy, LEG-922, join here; an error skips the trial as `check_failed: …`). Reference snapshots (LEG-913) are taken where the trial is made. A primary told twice gets one trial.

**Start.** `EvalShadows.StartPending` starts each pending shadow trial, the oldest first, off the schedule tick (the runtime wakes it when one is queued and every `EvalShadowStartEvery`, in the process that serves the broker). It runs the primary's `definition_json`, the trigger values normalized again (so `task` inputs resolve), and the assigned variant, under `WithEvalRun` with `legato.eval_shadow` `{eval, trial}`, through `StartEvalRun` with `EvalRunOptions.Recorded`, which records the run on the trial before its first step. A run already marked for the trial (`RunMarkedForTrial`: the process stopped between the two) is adopted, so a restart never starts a second. With the sandbox off by then the trial is `skipped (sandbox_off)`; a run that cannot be started is `unscored (start_failed: …)`.

**Infra.** A trial's agent that the spawn refuses fails its step with a code (`trialSpawnError` in `workflow_trial_agent.go`): `sandbox_off` (`ErrTrialNeedsSandbox`), `no_broker` (`ErrSandboxNoBroker`), else `spawn_refused`. A run that is no trial's keeps the plain error. `EvalShadows.RunEnded` ends a trial whose run failed with one of `EvalInfraCodes` `unscored (infra: <code>)`; its scores are `unknown (infra)` (§ Scoring). A trial's run binds its eval's variant, so it is always scored.

## The shadow agent

A shadow run's agent may only read, and is refused everything else without asking (LEG-921, spec LEG-905 § Shadow). A pure trial's agent shares the credential half of this; what else it may do is the eval MCP policy layer's (LEG-928).

- **The mark.** `executions.eval_mark` (migration `20261207T155734_execution_eval_mark`): `shadow` (`store.ExecutionEvalShadow`) or `eval` (`store.ExecutionEvalTrial`), `''` for any other execution, set once at spawn beside `read_only` (`SetExecutionEvalMark` refuses another value; `ExecutionEvalMark` reads it). A marked execution is an eval execution (`store.ListEvalMarked`, so `EvalMarks.IsEvalExecution`), whatever card it concerns.
- **The spawn.** In a trial run, `agent.run` and `agent.dispatch` start their agent through `trialSpawnOptions` (`internal/service/workflow_trial_agent.go`, from `ResolvedWorkflowStep.TrialMode`): a shadow's `AgentSpawnOptions{EvalMark: shadow, Unattended, ReadOnlyCheckout, ThrowawayCheckout}`, a pure trial's `{EvalMark: eval, Unattended}`. No branch is granted to either (`grantBranch`). `agentSpawn.checkTrial` refuses a trial's agent with the sandbox off, and a shadow's that is not unattended on a read-only throwaway checkout, starts as an engram (its boot would change the real ledger, until LEG-922's copy), resumes a conversation, or is a swarm's or the Reeve. `markExecution` writes the mark and, for a shadow, `read_only`. `agent.run` on a card the trial does not own is refused before this (`shadowDeclarations`).
- **The credential broker** (`internal/service/credential_trial.go`). A trial's agent uses a credential only for an operation that reads (`credentialRead`: the operation's last part is `read` or `search`, as `git.read`, `api.read`, `http.read`, Jira's `read` and `search`) whose rule is `auto`. A non-read is refused before any rule is read (`trialOperationRefusal`, in `useRefusal` and `Request`), `ssh.login` among them, since a login could carry a push past the proxy; a read whose rule would ask (`session`, `window`, `request`) is refused instead of asked (`trialRuleRefusal`, in `screenUse`, `Request` and `permits`). Neither raises an approval or an Attention item. Each is an audit row `refuse` of the execution, as every refusal is, so the trace counts it (`broker_refusals`). An execution whose mark cannot be read is taken as a shadow's.
- **The host broker** (`refuseShadow` in `internal/cli/broker.go`). A shadow's agent may ask what a blind session may (its tool's hooks and state, its bridge, `mcp.*`, `cli.run` of `workflow step complete|fail`) and `credential.value`; anything else is refused with code `shadow_session`, and audited as a `refuse` row with credential `legato` and the operation (`legato task update`, `work.declare`), so the trace counts it too. Unlike a blind session, it reads what its step command prints.
- **Its MCP tools** (`MCPSessionShadow`): the blind set (`show_*`, `report_stage`) plus `session_info`, `task_context`, and `knowledge_read` and `knowledge_search` while a knowledge base is configured; none of the operator's MCP connections. It completes its step with `legato workflow step complete`.
- **On the run.** `WorkflowService.Show` of a trial run fills each step's `trial_refusals` (one line each, `<credential> <operation> on <resource> was refused without asking: <why>`, from the audit rows of its attempts' executions, oldest first) and the run's `trial_refusals` count (`addTrialRefusals`), so a refused read shows on the run, never as a silent gap.

**Jira from a shadow.** A shadow reads Jira through the proxy only when the rule that matches the read (`read` or `search` on the issue or the site) is `approve: auto`, as the shipped `jira` profile's policy is. Under a rule that asks, the read is refused at once and the step says so; whether to change that rule is the operator's call, and Legato never changes or proposes it.

## References

Spec LEG-905 § Scorers, References (LEG-913). `service.EvalReferences` (`internal/service/eval_references.go`) takes and reads them; the table is `eval_reference_snapshots` ([Database](database.md)).

- **When.** `WorkflowService.OnRunStarted` (`workflow_run_started.go`) tells a `WorkflowRunStartedListener` of each run its `createRun` writes, child runs included, after the run is written and before its first step: `EvalReferences.RunStarted` snapshots the references of every valid live eval whose subject is the run's workflow. It runs in the process that starts the run (`buildWorkflowService` wires `evalReferencesFor` in every runtime) and holds the start up, so each take is bounded. A shadow or pure trial calls `EvalReferences.Snapshot(ctx, loaded, run)` when it is made (LEG-919, LEG-927). Each reference is taken once per eval and run (`PutEvalReferenceSnapshot` keeps the first); a re-score reuses it. Runs from before LEG-913 have none, so their `reference.*` is unknown.
- **What.** A `file` beside the eval, read through `os.Root` (never outside the folder), at most `EvalReferenceMaxBytes` (4 MiB): YAML for `.yaml`/`.yml`, JSON when it parses, else its text. An `engram` identity's memories (`EvalMemories`, engram's `memories --as <name> --all-scopes`, through `EngramService.In`; the newest 200), those carrying every listed tag, each `{id, kind, scope, source, created, tags, body, data}`, `data` being the body when it is a JSON object or list (so `where: {field: data.status, not_equals: resolved}`). A `command`, only from an eval in the XDG folder (refused at load, and again at the take): `sh -c` in the eval's folder (`RunEvalCommand`), the host's environment plus `LEGATO_EVAL`, `LEGATO_EVAL_REFERENCE`, `LEGATO_RUN_ID`, `LEGATO_WORKFLOW` and `LEGATO_RUN_STARTED_AT` (RFC 3339, UTC), within `EvalCommandTimeout` (30 s; a child left holding the pipes is cut off a second later) and 4 MiB of output (more is an error, never a cut copy); its stdout is JSON when it parses, else text. A failed command's error keeps 1 KiB of its stderr.
- **The copy.** What was read, as JSON, written to `<data_dir>/eval-references/<sha256>.json` (one file per content; `copy_path` relative to the data folder) and recorded with its digest (`sha256:<hex>`). A take that fails is recorded with its `error`, so its scores say why they are unknown. Reading checks the copy against its digest. Copies are not pruned yet.
- **In a score.** `EvalScoringOptions.References`: `reference.<name>` reads the snapshot; the evidence names the digest of each reference a score read (`evidence.references`).

"Consistency with baseline" for the health check is an `overlap` over the ledger snapshot: the share of its open issues (`where`) the run reported. It is a ratio per run with a snapshot and is never called recall: the reference is what the ledger knew before the run.

```yaml
references:
  ledger: { engram: autopilot-health, tags: [issue] }
scorers:
  - { name: consistency, kind: check, at: { step: check-errors }, type: ratio, threshold: { gte: 0.8 },
      check: { overlap: { reference: ledger, reference_key: data.key, of: outputs.issues, key: key,
                          where: { field: data.status, not_equals: resolved } } } }
```

## Re-scoring

`legato eval score <eval> [--since] [--until] [--scorer] [--retry-errors] [--over-budget] [--json]` (`runEvalScoreContract`, text in `internal/cli/eval_rescore.go`; host only) and `POST /api/evals/{name}/rescore/preview` and `POST /api/evals/{name}/rescore` (`internal/server/evals.go`, body `{since, until, scorer, retry_errors, over_budget}`; `404` for an unknown eval, `400` for `ErrEvalRescoreRequest`) are `EvalScoring.PreviewRescore` and `Rescore` (`internal/service/eval_rescore.go`), built by `evalRescorerFor` (`cmd/legato/eval_scoring_runtime.go`), which scores in the calling process.

- **The window.** `since` and `until` are the operator's local times (`EvalScoringOptions.Location`, `time.Local` by default; `ParseEvalTime`): a date (`2026-11-01`; as `until`, the whole day is in), a local date and time (`2026-11-01 09:00`), or RFC 3339 with its own zone. The runs are the subject workflow's that ended in `[since, until)` (`Store.RunsEndedBetween`, by `completed_at` or a failed run's last step), whether or not the eval was loaded then: old runs are scored only this way.
- **The plan.** `EvalRescorePlan`: the runs, the scores it will write, the judgements among them (model scorers' targets), and the live rows it keeps. The CLI prints it before it scores; the preview route returns it, the same counts.
- **What it writes.** Each scorer at its current digest (or the one `--scorer` names), `by: rescore`. A `scored` row of the same digest is never replaced; `unknown` and `error` rows, and `skipped` ones whose reason starts `sandbox_off`, only with `--retry-errors`; a `pending` row is the sweep's and is kept; other `skipped` rows stay. A second call writes nothing. Data past retention scores `unknown (pruned)`, a run with no reference snapshot `unknown (no_reference_snapshot)`, never a fail. A model judgement it makes is written `pending (awaiting_model)` here; the broker's sweep, where LEG-932 plugs the judge in, takes it from there.
- **Budgets.** `EvalScoringOptions.Budget(ctx, req, overBudget)` is asked before each score, by the sweep (`overBudget` false) and a re-score (`--over-budget`); a refusal writes the score `pending` with its reason, and the sweep asks again. The runtime sets it to `EvalBudgets.ScoreBudget` (§ Budgets); `--over-budget` lifts only the eval's own token and trial caps, never `meter_ceiling` or a latched usage rule.

## Budgets

Spec LEG-905 § Budgets (LEG-920). `service.EvalBudgets` (`internal/service/eval_budget.go`), built by `evalBudgetsFor` (`cmd/legato/eval_budget_runtime.go`).

- **The caps.** Per eval (`budget`): `trials_per_day`, `tokens_per_day`, `tokens_per_week` (the last 7 local days, today included) and `scorer_tokens_per_day`; tokens and trials only, never dollars; a zero is no cap. Days are the operator's (`EvalBudgetOptions.Location`, `time.Local` by default). `EvalBudgets.Use(ctx, eval)` (`EvalBudgetUse`) is what was spent: trials started today (`Store.EvalTrialsStartedBetween`: a trial whose run was made today, or one queued today with no reason; skipped trials and trials waiting on a budget spent nothing), the tokens of the eval's trial runs (`Store.EvalTrialTokensBetween`: input, output and cache tokens of requests whose span's outermost run is one of its trials' runs, a judge's spans, role `scorer` (`store.UsageRoleScorer`), left out; rollups count by their day) and judge tokens (`EvalBudgetOptions.ScorerTokens`, nil counting none until LEG-932 sets it from `scorer` spans). `legato eval show` prints it (`cli.EvalBudgetText`; `budget_use` in `--json`).
- **The check.** `EvalBudgets.Check(ctx, EvalBudgetAsk{Eval, Spend, Draws, OverBudget})` returns `""` or the reason, a code then `: ` and the details: `budget: trials_per_day 2 of 2 trials today` (`EvalBudgetSpent`; also `tokens_per_day`, `tokens_per_week`, and for a judgement (`EvalSpendJudgement`) `scorer_tokens_per_day`), `meter_ceiling: <meter> at 85% (ceiling 70%)` (`EvalSkipMeterCeiling`) or `usage_rule_latched: rule "<name>" on <meter>` (`EvalSkipRuleLatched`). The meters come first and `OverBudget` never lifts them; it lifts the eval's caps only. An error (the quota or the store unreadable) holds the work: a shadow is skipped `check_failed: …`, a judgement waits `pending (check_failed: …)`.
- **The meters.** `EvalDraw{Agent, Account, Profile}` is what work draws on: a shadow its variant's selection (`VariantDraw`; the baseline draws none), a judgement its judge's tool. `EvalQuota.Meters(ctx, draw)` gives each meter of the draw's subscription (`EvalMeter{Meter, Percent, Read, Latched}`). `service.UsageQuota` (`usage_quota.go`, wired by `usageQuotaFor` in `cmd/legato/usage_quota_runtime.go`) is the real one: a profile's tool and account, else the draw's, else the new-work default (the global scope's profile, then `agents.default_tool`); the subscription by `store.UsageSubscriptionOf` (a tool whose subscription only its model tells draws on none); the kept readings (`ReadingsSnapshot`, a stale one too, never a provider); and the rules latched in the committed policy, the global scope's or any repository scope's (`UsagePolicyService.Snapshot`). A meter at or above `meter_ceiling` (`EvalBudget.Ceiling`, 80 by default), or with a latched rule on it, holds the work; a meter with no reading does not.
- **Shadows.** `EvalBudgets.ShadowCheck()` is the runtime's `EvalShadowOptions.PreStart`: a shadow over budget or over a meter is skipped at once with the reason (it cannot wait). It is never lifted.
- **Scores.** `EvalBudgets.ScoreBudget` is `EvalScoringOptions.Budget`: a check, trace or threshold score spends nothing and is never held; a model judgement is held by `scorer_tokens_per_day` (lifted by `--over-budget`) and the judge tool's meter (never lifted).
- **Waiting.** Work that can wait (pure cells, LEG-927; model scores) stays `pending` with the reason and is asked again by its sweep; the caps count local days, so it goes on the next local day at the latest (or later, while a week's tokens or a meter hold it). `IsEvalBudgetWait(reason)` says a reason is a budget's.
- **Expiry.** `EvalBudgets.ExpireWaits` skips work pending on a budget (any of the three codes) for `EvalBudgetExpiry` (7 days), as `skipped (budget_expired)` (`EvalBudgetExpired`), over each `EvalBudgetWork` in `EvalBudgetOptions.Work`: `EvalTrialWaits(db)` (trials, by `created_ms`: `Store.ExpirePendingEvalTrials`) and `EvalScoring` (scores, by `pending_since_ms`: `Store.ExpirePendingEvalScores`, told as every score change is). Pure cells (LEG-927) and judgements (LEG-932) need only write their row `pending` with a budget reason. `scoreEvals` runs it every `EvalBudgetSweepEvery` (an hour) in the process that serves the broker.
- **Load warning.** `MeterCeilingCheck` warns when `meter_ceiling` is not below a usage rule's `at_least`: the rule would switch new work before the eval stops.

## The scorecard and the eval page

`EvalScorecards` (`internal/service/eval_scorecard.go`, built by `evalScorecardsFor` in `cmd/legato/eval_cmd.go` for both web servers) reads an eval's scorecard; it writes nothing. `Scorecard(ctx, name, EvalScorecardFilter)` gives `EvalScorecard`; `Trials(ctx, name, limit)` the eval's trials, the newest first.

- **Columns.** The loaded eval's scorers, each at its current digest (`ScorecardScorer.Digest`). Only scores of that digest are read, so after a scorer's edit the scorecard shows the new digest's scores; the older ones stay in the table. An eval no folder has any more (`DefinitionMissing`), or one that does not decode, takes each scorer its live scores name at its newest digest. `ErrEvalNotFound` only for an eval with no file and no scores.
- **Runs.** `Store.EvalScoredRuns`: the runs the eval has live scores of, by when they ended (`completed_at`, a failed run's last step, else made), the newest first, at most `EvalScorecardMaxRuns` (300; `Truncated` says more matched). Each run's mode is its `trial_mode` (`shadow`, `pure`), else `rotate` for a rotate trial's run, else `live`.
- **Rows** are observed variants (`ScorecardVariant`): the run's observed variant as its newest score snapshotted it (`ObservedVariant`), shown as `agent · tier · model`, then `account <a>` and `profile <p>` when there are any; several of one joined with `+`, the base tier `base`, a pre-LEG-908 tier `?`, and an execution count of 0 is `Not observed`. A row lists the variant names its runs were assigned (`Assigned`). `Totals` is every counted run together.
- **Not counted.** A run is listed in `NotCounted` with its reason, and in no cell, when its trial is `mixed`, or when its bound variant (`RunVariant`) is not what was observed: the variant's tool, tier and profile must each be the one observed, and its account among those observed. LEG-924 widens this to listed and reuse steps.
- **Cells** (`ScorecardCell`): `n` scored rows; of them `passed` and `failed` (a pass derived) and `pass_rate`; a ratio's or amount's `mean`, `min` and `max`; a label's counts. `pending`, `unknown`, `errors` and `skipped` are counted apart and never as fails. `thin` is `n` below `MinScorecardN` (3).
- **Cost medians** (`ScorecardCost`) per row, from each run's trace (`TraceReader`; the steps' totals added as the run-level scorers add them): wall and working seconds, tokens, cost in USD, tool calls and retries. Only a captured value is in a median (`n` of `of` runs); a partial one is counted in `partial` and left out; an unknown one (a run whose trace cannot be read included) is in neither, so a median with nothing captured is null, never 0. Judge tokens are not in it (their own column is LEG-933's). Tool versions are read from the same traces.
- **Filters** (`EvalScorecardFilter`): `Variant` (an observed label or an assigned name), `AgentTool` (among the observed tools), `ToolVersion` (among the run's attempts' versions), `Mode`, `Since`, and `SubjectDigest`, a digest or `EvalSubjectNewest` (`newest`): the newest version with counted runs, which `SubjectDigest` on the answer names. `Options` lists what the runs offer each filter. Cases are not a filter yet: trials keep no case until pure evals (LEG-927).
- **Versions** (`ScorecardVersion`): the counted runs by subject digest, every variant together, under every filter but the version, the newest last run first.

Routes (`internal/server/eval_scorecard.go`, both `ClassRead`): `GET /api/evals/{name}/scorecard?variant=&agent_tool=&tool_version=&subject_digest=&mode=&since=` (`since` as `ParseEvalTime` reads it, in the server's local zone; `400` when it does not read, `404` for `ErrEvalNotFound`) and `GET /api/evals/{name}/trials?limit=` (50 unless asked).

**The eval page** (`/workflows/evals/:evalName`, `web/src/pages/EvalPage.tsx`, a Detail page on the list column): `ItemHeading` with All evals, the eval's kind, mode, state (a Definition missing chip and notice for a deleted eval, which keeps its page and scorecard and offers no Re-score) and its subject workflow's link; a `FilterBar` (Subject version, default Newest with runs; Tool version; Mode; Period, default the last 30 days as a local date); the Scorecard (`components/evals/Scorecard.tsx`: `ScorecardTable` with each scorer's kind, place and short digest in its column head, a thin cell dimmed and saying "n 2, fewer than 3 scores", the rows not scored under each value; `CostTable`, where an unknown median reads "Not captured"; `NotCounted`); By subject version (`VersionTable`, a digest picks that version); Recent trials (`components/evals/EvalTrials.tsx`, each with its mode, state, reason and run). **Re-score** (`components/evals/EvalRescore.tsx`, a live valid eval only) posts the preview with the period's `since` first and shows the counts in a dialog; only its confirm (`Re-score N runs`) posts the re-score, and the page says what it wrote. Data: `web/src/lib/evalScorecard.ts`, `web/src/hooks/useEvalPage.ts` (`useEval`, `useEvalScorecard`, `useEvalTrials`), query keys `eval`, `evalScorecard` (under `evalScorecards(name)`) and `evalTrials`. `eval_scores_changed` reads the named evals' scorecards (every filter) and trials again, every eval's on a resync; a `workflow_changed` of kind `definitions` or `trigger` reads the evals and scorecards again.

**The folded Evals card** on a workflow's page (`components/evals/WorkflowEvals.tsx` in `WorkflowCards`, folded by default, shown while an eval's subject is the workflow): each eval a link to its page, with its scorers' pass rates over the newest version's last 30 days (`Totals`), read only while the card is open and again on `eval_scores_changed`.

The JudgePicker (LEG-931) is not placed here: the page has nothing to edit a judge in; LEG-932 places it.
