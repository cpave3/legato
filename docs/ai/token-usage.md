# Token usage

What every model request of Legato's agents used, and what it was for (LEG-734, phase 1: Claude Code and Chimera). It is not subscription usage ([usage.md](usage.md): how much of a plan's limits is used) nor Manticore's counts (`service.UsageService`, the TUI's tokens today); Manticore's reporting is unchanged. Site page: `using/token-usage`.

## Store

Migration `20261130T050228_token_usage.sql`, `internal/engine/store/token_usage.go`:

- `usage_events`: one model request (`tool`, `model`, input, output, cache-read and cache-write tokens, `subscription`, `cost_microusd`, `subagent`, `compaction`, `estimated`), unique on `(tool, request_id)`. Recording one again keeps the larger: a transcript names a request while it is being written. `cost_microusd` is NULL while no price is known; `estimated` says the tokens are Legato's estimate. An event holds no attribution, only its span.
- `usage_spans`: what an execution's requests are for, from `started_ms` until its next span (see Attribution).
- `usage_rollups`: events past their retention, summed by local day, span, tool, model, subscription and flags. `usage_pruned` is the floor: an older request read again is not counted again.
- `usage_transcripts` (how far each session file was read) and `usage_transcript_runs` (the executions it was live in).

`RecordTranscriptUsage` writes events and the offset in one transaction. `PruneUsage` runs daily (`usage.retention.event_days`, 90; `usage.retention.rollup_days`, 365), rounded down to a local day, so a day is events or rollups, never both; it also drops spans nothing counts on and transcripts of long-ended executions.

## Capture

`service.TokenUsageCapture` (`token_usage_capture.go`) runs in the one process of a data folder that holds `<data_dir>/token-usage.lock` (`cmd/legato/token_usage_runtime.go`), every 15 seconds.

### Claude Code

- **Which files.** The state hooks' `transcript_path` (`ClaudeHook.Transcript`, on `SessionStart`, `UserPromptSubmit`, `Stop`, `PreCompact` and `SessionEnd`) is noted for the hook's execution by `NoteUsageTranscript`. An agent names the path, so it is opened only as a regular file that resolves inside a Claude Code folder's `projects` (`claudeUsageRoots`: `~/.claude`, `$CLAUDE_CONFIG_DIR`, each `claude_accounts` folder). Subagents' files are `<session>/subagents/**/agent-*.jsonl`.
- **Reading** (`internal/engine/transcript/usage.go`, `ReadUsage`). Incremental from an offset, in 8 MiB batches; half a line waits for the next read; a file shorter than its offset is read from its start. The first pass of a process covers every known file, so what was written while no Legato ran is read; later passes cover running executions and those that ended in the last 10 minutes.
- **One request is several lines** (one per content block) with one `message.id`, some with part of the output. The ID is unique across files, so a fork's copied history counts once. Claude Code's own `<synthetic>` answers are not requests.
- **Resumes.** One file is live in several executions; a request is the one's that started last before it. One from before the first is not Legato's and is left out.
- **Compaction.** Claude Code writes no usage for the request that compacts. It is estimated from `compactMetadata`: the context before it as its prompt (cached while the last request is within the cache's life) and the context after as output, an upper bound. Flags `compaction`, `estimated`.
- **Managed hooks.** A Claude Code session a managed hook starts inherits the state plugin and reports with `LEGATO_HOOK_NAME` set: its transcript is noted with the hook, and its requests go to the `hook` role at the agent's step.
- Claude Code's background helper requests that write no transcript line are not seen.

### Chimera

Reported directly by Legato's Chimera mod, not read from Manticore (which keys Chimera by task slot, names its model `gpt` and has no cache tokens for it). Chimera's snapshot and `usage_updated` carry running totals only, but `turn.step` has each request's `usage` after `next()`. The mod (`usageReporter` in `chimeramod/legato/index.mjs`) sends each to a `legato agent link chimera --usage` of its own, so usage never holds up a hook or fails the session's link, and does so inside subagents, where the mod does nothing else. The link calls broker op `agent.usage`; `service.RecordChimeraUsage` takes it only from a Chimera or Pi execution (§ Pi), for itself, bounds the counts and moves the time into the execution. The request ID is `<execution>:<process uuid>:<n>`, so a repeated write counts once. `inputTokens` includes the cached ones, which are taken out. `compaction.end` is estimated as for Claude Code.

What Chimera would have to add (a CHIM follow-up, not filed): cache-write tokens (counted as input now), the compaction request's usage, and a request ID.

### Pi

Reported by the Pi bridge (`legato agent pi`): each assistant `message_end` that carries `usage` becomes one report (`pibridge.Options.OnUsage`), sent through the broker op `agent.usage` as the Chimera link's are (`chimeraUsageHost.recordUsage`, `internal/cli/pi_bridge.go`). The request ID is Pi's `responseId`, else `pi-<n>`, so a repeated write counts once; the model is provider-qualified (`provider/model`, Pi's session model when the message names none); `inputTokens` includes the cached reads, which are taken out. `service.RecordChimeraUsage` takes it from a Chimera or a Pi execution and records `tool` as the execution's kind, so Pi's requests are attributed to Pi. No meter is read for Pi: `usage_events.subscription` stays empty unless the model's provider prefix names a reader (`codex/`, `opencode/`).

### Subscription

`usage_events.subscription` (LEG-751) is the ID of the usage reader whose meters a request moves (`claude`, `claude:<account>`, `codex`, `opencode`), `manticore:<upstream>` for one no meter is read of, or empty while it is not known. `usageSubscription` (`internal/engine/store/usage_subscription.go`) gives it at record time from the tool, the span's account and Chimera's provider prefix (`codex/`, `opencode/`, `opencode-go/`).

A `manticore/<alias>` model says nothing of it, so `TokenUsageCapture.attribute` (`token_usage_upstream.go`) asks Manticore, at most once a minute and only while some are unknown: `manticore.Client.Requests` reads `GET /api/dashboard/events` (no key; model, tokens, time, `upstreamName`; failed requests left out), and each request takes the upstream of the one of its model within 10 minutes that is nearest in tokens, then in time. It is asked about what came since 15 minutes before it last answered (at most 24 hours back, as when a process starts), so an outage hides none; one Manticore does not know stays unknown. Manticore reports no account: its upstreams named `codex` and `opencode`/`opencode-go` are taken to use the accounts whose meters Legato reads.

### API-equivalent cost

`config.UsageConfig.Price` (`config/usage_prices.go`): `usage.prices` then the Claude API's list prices. A model is matched by its own ID only (provider, date and context suffixes dropped), never by a prefix: an unknown model has no price, not another's. Claude Code's cost is worked out at capture (hour-long cache writes, fast mode at twice, Haiku 5.5's long prompts). The capture also prices events that have none once a price is known; an event that has a price keeps it.

It is an estimate at list prices, kept but never in a report by default: a subscription is not billed by token. `api_equivalent=true` (`--api-equivalent`, the Usage page's checkbox) adds `api_equivalent_usd`, only on totals whose every request has a price, so it is never a sum that leaves some out.

## Subscription share

Method (LEG-751): the provider's own usage delta, divided by token weight. No provider says what one request used, and `subscription_usage` keeps only the newest reading, so:

- `RecordUsageMeters` (each successful reading) keeps what a meter last read in `usage_meters` and each rise in `usage_meter_moves`: its points, from when the meter last changed (not last was read: a whole-percent meter hides what accrued below a point) to this reading. A window that ended since (its reset passed and the reset time moved on) counts from its end; a fall (a rolling window, an early reset) only starts again; the first reading is only where it starts.
- `UsageShares` divides each move among its subscription's events in that time by weight: input 1, cache write 1.25, cache read 0.1, output 5 (what they cost beside one another at list prices), the same for every model. `weekly_opus` and `weekly_sonnet` count only models of that name. It is worked out at each report, so a transcript read late is still counted, and a filtered report keeps the whole move's divisor. A report of few spans reads only the moves around their requests (`UsageTimesOfSpans`).
- Shares are points of a window and add up past 100 over several. They are an upper bound while the subscription is used outside Legato too, lag until the meter next rises, and exist for events only: a move that reaches into what was pruned is dropped, since its divisor is gone, and rollups have none.

## Attribution

`usage_spans` hold it once per stretch of work. `AddUsageSpan` fills what the caller leaves empty from the execution, its task (and provider key), account, job clone, workflow attempt and run, and writes nothing when it changes nothing. `chain` is every run from the outermost to the span's own, each with the step of it the work was under (`UsageSpan.Calls`); `root_*` are its first. It is written once, so a report needs no run to still exist.

One execution does several kinds of work, so a span begins:

| When | By | Attribution |
| --- | --- | --- |
| An agent is spawned | `agentService.spawnUsage` | the execution's own task, slot, role, repository, account, profile and workflow attempt, or `AgentSpawnOptions.Usage` (a review pass, a briefer, `agent.run` with `on:`). A resumed conversation whose run or loop is still open keeps what it was on (`ResumedUsageSpan`). |
| A step starts or messages an agent | `noteStepUsage` in `WorkflowService` | that attempt |
| A review pass starts its reviewer | `passUsage` | role `reviewer`, the loop, the pass, the pass step. A pass after an author's round starts in the tick that ends the wait, before its step waits, so the step is filled in when it does (`PlaceUsageSpan`), for the reviewer slot's and each review part's reviewer. |
| A loop waits for its author, or tells it something | `noteAuthorUsage` | the wait step, the loop and pass; role `author`, or `steward` once the steward watches |
| A loop closes | `noteAuthorDone` | what the author was on before |
| A step attempt ends (completes or fails) | `endAttemptUsage`, in the store's transaction | each execution whose newest span is the attempt's (a kept or reused agent) goes on in a span with the same task, place, role and loop but no run, attempt or step, written as it is (never filled). Its later requests are not the step's (LEG-908). |

The profile is recorded for an agent whose tool or account it chose; a review pass's agent has none.

Roles: `author`, `reviewer`, `briefer`, `steward`, `reeve`, `hook`, a named slot's name (`triage`, `critic`), or a swarm role. A review loop's task is its author's, else its linked task, never the run's host task.

An execution from before this (or whose spawn could not record one) gets a span from what the store knows when its first event is recorded. `fillUsageSpan` fills a span's run and attempt from its execution only while the attempt that started it has not ended (`attempt_ended`), so a span begun later for a kept agent never names its first step again.

## Reports

`service.TokenUsageReports.Report` over `UsageQuery` (`token_usage_report.go`); `UsageQueryFrom` reads the parameters the API and the CLI share. Groups: `agent`, `task`, `workflow`, `step`, `role`, `model`, `repo`, `subscription`, `account`, `day`, and `run`, `loop`, `execution`, `tool`, `profile`. Every group is also a filter (values with commas; `none` for usage without one).

- **Steps across versions.** A step is its workflow's name and its path with loop indices folded (`review/*/pass`), whatever the definition. With more than one `definition_digest` a workflow or step row lists them, labelled by the local day each was first used (`v2026-11-30`, with a letter when the workflow had several that day). The digest, not the file, is the version, so an edit that is put back is the same version.
- **Nested runs.** `nested=rollup` (default) counts a called run as the calling step; `own` shows its steps. A `run` filter reads the report from that run, at any depth: its own steps, with what it called under the step that called it.
- **Headline.** Tokens per merged PR are those of the tasks in the report with pull requests that merged in its range (`PRMeta.MergedAt`, GitHub's merge time), over those pull requests. One that merged before Legato kept that time is not counted: a merged PR is never read again. Run figures are outermost runs, nearest-rank median and p90, of their usage in the range. Review is everything in a review loop (reviewers, briefers, the author's rounds, the steward) and any reviewer; build is an author outside one.
- A query that comes to at most 400 spans (a run, a loop, an agent) reads their events by span, any other by time. Without `from`, the last 7 days, or all that is kept when named runs, loops, executions, agents or tasks are asked for. A day in `to` is included. Where only daily sums are left, a range must begin and end at midnight: part of such a day is refused (`400`), since the sum cannot say what is in it.

Surfaces: `GET /api/report/usage` (class read, so the Reeve may call it); `legato usage report` (Reeve class read, forwarded from the sandbox); the web Usage page at `/reports/usage` (`UsagePage`, its whole view in the address); `UsageLine` on the workflow run page; Agent info (`AgentUsage`); Shipping (`useLoopUsage`, one request for every row).

## Reeve queries

`TokenUsageReports.Supervision` reads the same sums, shares and call chains as Report. A PR filter prefers a loop link over the task link. It excludes ambiguous associations and counts them separately. A page contains 30 span/model rows and reads whole-attempt timing from up to four run traces. Never add timing across models. A repeat pass or retry indicates possible rework. The sums include child runs once. Only explicit local model prefixes count towards known local tokens. Actual spend has no source and stays null.
