---
title: Evals
description: Measure how well a workflow works by scoring its runs, and compare agent tools, models, tiers and profiles on the same work.
sidebar:
  order: 72
---

:::caution
Only part of evals is built. Legato finds, checks and lists your eval files, gives any workflow run's trace, scores live evals' runs with check, trace and threshold scorers, re-scores past runs with `legato eval score`, takes your own score on the run page, starts shadow runs, rotates variants, runs pure evals and checks their trials with a skill. It does not run model scorers yet: their scores wait as pending. See [Worked examples](#worked-examples) for five evals to start from.
:::

An eval measures a [workflow](/legato/using/workflows/) by scoring its runs. Run status says only that a run ended; an eval says how good the result was: whether the output had the right shape, whether the agent reported its stages, how many tokens it took, and what you thought of it.

There are two kinds:

- A **live eval** scores the real runs of a workflow. It can also try other agent tools, models, tiers or profiles on real work: by **rotate**, where each real run takes one variant, or by **shadow**, where an extra run of a variant does the same work and its side effects are captured and shown instead of sent.
- A **pure eval** runs its subject on its own **cases**, each starting from a fixture (a repository at a commit, or a folder of files, plus seeded state), with no effects outside it.

## Where eval files go

An eval is a file named `<name>.eval.yaml` in an `evals` folder beside a workflows folder:

| Folder | Beside |
| --- | --- |
| `~/.config/legato/evals/` | your workflows (the XDG folder) |
| `<repository>/.legato/evals/` | a repository's workflows |
| `.legato/evals/` | the project's workflows |
| `~/.legato/evals/` | the legacy workflows folder |

They follow the workflows' precedence: an eval in the project folder replaces one of the same name in your own folder. An eval lives in its own file, so editing its scorers never changes the workflow's version.

## An example

```yaml
name: prod-errors
kind: live
subject: { workflow: autopilot-prod-errors, step: check-errors }
mode: shadow
tags: [health]
variants: [{ name: baseline }, { name: fallback, profile: Fallback }]
references:
  ledger: { engram: autopilot-health, tags: [issue] }
scorers:
  - { name: issues-valid, kind: check, at: { step: check-errors }, type: pass,
      check: { schema: schemas/issues.json, of: outputs.issues } }
  - { name: used-stages, kind: trace, at: { step: check-errors }, type: pass,
      check: { count: { tool: legato/report_stage, at_least: 1 } } }
  - { name: tokens, kind: threshold, at: { step: check-errors }, type: pass,
      metric: trace.tokens.total, threshold: { lt: 2000000 } }
  - { name: operator, kind: human, at: run, type: label, labels: [good, mixed, bad], pass_labels: [good] }
budget: { trials_per_day: 2, tokens_per_day: 3000000, meter_ceiling: 70 }
```

`schemas/issues.json` sits beside the eval file, in `evals/schemas/`.

## What an eval file says

- `name`: lower-case letters, digits, `.`, `-` and `_`.
- `kind`: `live` or `pure`.
- `subject`: the `workflow` it measures and the `step` in it that variants change. A pure eval may give its own `steps` (with `inputs` and `outputs`) instead of a workflow.
- `tags`: words to group evals by, as a workflow's tags.
- `variants`: what the subject may run under. Each has a `name` and an `agent` tool: on its own, the tool runs on its default model, as a workflow step that names only `agent` does. Add a `model` (such as `manticore/sol` for Chimera) or one of the tool's `tier`s to choose its model, not both, and optionally an `account`. A variant may instead name a usage `profile`, which gives the tool, tier and account. A variant that names nothing is the baseline. A tier or a model without its agent is refused.
- `steps`: the steps a variant applies to, besides `subject.step`.

To compare agent tools, each on its default model:

```yaml
variants:
  - { name: claude-code, agent: claude-code }
  - { name: chimera, agent: chimera }
  - { name: antigravity, agent: antigravity }
```

The scorecard groups runs by the tool, tier and model they were seen to run, so the model a tool chose is recorded and shown without naming it.

A variant's agent must be a tool Legato can start, its tier (when it names one) one of `adapters.<agent>.tiers`, its profile one of your usage profiles and its account one that tool can use: `legato eval validate` says which is not. When an eval runs its subject under a variant, the steps the variant applies to start their agents with it, ahead of what the step, its macro and the active usage profile would choose. A step that reuses a card's agent (`on:` with `reuse: true`) keeps the variant: if the agent it reuses was started under the variant and has since ended, the step starts it again with the variant. A run in which a step the variant does not cover started an agent of its own is **mixed**: its scores are shown but not counted, since another choice did part of the work. The baseline is never mixed. A profile variant uses that profile even when another is active. The workflow itself is not changed, so its version stays the same.

To compare [review presets](/legato/using/review-passes/), make the eval's subject the built-in `review-loop`. Its variants then name a `review_preset`, the preset the loop opens with, and their `agent`, `tier` or `model` and `account` choose the reviewer, in place of your review settings and the workflow's `reviewer` input. A tier, model or account without an agent is the default reviewer tool's; if the repository's usage profile names another reviewer tool, the variant runs on that one, so name the `agent` when the tool matters. The eval needs no `step`:

```yaml
subject: { workflow: review-loop }
mode: rotate
variants:
  - { name: baseline }
  - { name: scoped-fast, review_preset: scoped, tier: fast }
```

`legato eval validate` refuses a `review_preset` on any other subject, a preset Legato does not have or cannot use (with why), and a usage profile on a `review-loop` variant. Each trial records the preset its loop opened with, and its version, so editing the preset later does not change what the trial measured. A pure trial runs its review loop on its fixture's pull requests (see [Review loops in a pure trial](#review-loops-in-a-pure-trial)); a rotate trial runs it on yours; a shadow eval rides along with your loops as [shadow reviews](#shadow-reviews).
- `mode`: a live eval's `rotate` or `shadow`. Rotate needs a baseline among the variants, and a workflow can have only one rotate eval.
- `cases`, `repeats` and `schedule`: a pure eval's. Each case has a `name`, `inputs` and a `fixture`. The schedule uses the [workflow schedule](/legato/using/workflows/) grammar and skips missed times unless it says `catch_up: once`.
- `scorers`: the rules that score a run. Each has a `name`, a `kind`, `at: run` or `at: { step: <id> }`, and a `type`: `pass`, `ratio` (0 to 1), `label` (one of its `labels`; `pass_labels` are the ones that pass) or `amount` (with a `unit`: `s`, `tokens`, `count` or `usd`). The kinds are `check` (over the outputs and inputs), `trace` (over what the agent did), `threshold` (over a cost), `skill_check` (a managed skill's check script), `model` (a judge agent with your rubric) and `human` (your own score, or review precision from the findings you mark).
- `references`: data taken when a trial starts for scorers to compare with: a `file` beside the eval, an `engram` identity's memories with `tags`, or a `command`'s output. A command reference is allowed only in the evals folder beside your own workflows.
- `budget`: `trials_per_day`, `tokens_per_day`, `tokens_per_week`, `scorer_tokens_per_day`, and `meter_ceiling`, the percentage of a subscription meter at which no trial starts (80 unless given).

## Checking evals

Legato checks each eval when it reads it. It refuses an eval whose workflow or step does not exist, whose scorer reads an output the workflow does not declare, whose scorer kind is unknown, or which puts a pure eval's fields on a live eval. An eval that does not load starts nothing, and is listed with its problems.

```bash
legato eval validate                       # every eval; exits 2 if one does not load
legato eval validate ./evals/new.eval.yaml # one file, wherever it is
legato eval list --tag health              # the evals tagged health
legato eval show prod-errors --json
```

`validate` prints each problem as `file:line:column: severity: message`.

A `model` scorer's `judge.agent` must be an agent tool that can run a blind judge: one that sees only what the scorer shows it and can do nothing but return its score. Claude Code judges fully blind. Chimera judges partly blind, since Legato cannot yet hide Chimera's own state folders from it (so it could read its other conversations): its scores are marked *not fully blind* when the run it judged also ran on Chimera. `validate` refuses a judge on a tool that cannot judge, and a scorer that says `judge: { blind: full }` with a partly blind tool, each with the reason. Where the web UI asks you for a judge, it lists only the tools that can judge, with how blind each is.

To score runs from before Legato recorded tool calls, import them from the agents' transcripts once:

```sh
legato eval import-tool-calls
```

It reads the transcripts of agent tools whose transcripts keep their tool calls (today Claude Code, which keeps them about 30 days), for agents that have ended, and never replaces calls recorded as an agent ran. It says what it read, what it filled and what it skipped, with why; running it again changes nothing. Agents of other tools from before stay without tool calls.
## A run's trace

The trace of a workflow run is what each step attempt did and cost, read from what Legato already keeps:

- time: wall clock, and the agent's working, waiting and error time;
- tokens and cost, by model;
- tool calls, in all, failed and by name (an MCP tool as `<server>/<tool>`, such as `legato/report_stage`);
- retries, stalls, heals and nudges, hook blocks, permission prompts, broker refusals and plans;
- the agent tool, its version, the tier and the models.

Only what happened inside the attempt counts: a kept agent's work before or after the step is not the step's. A step also shows the sum of its attempts.

Each signal says how much of it is known: **captured**, **partial** (with why: `rollup` once old usage is kept only as daily sums, `card_level` for stalls, heals and nudges, which are the card's, `unpriced` for a cost some requests have no price for), **not captured** (with why, such as `no_capability` for an agent tool whose stream does not report its tool calls), **pruned** (gone with its retention, as tool calls are after `usage.retention.event_days`) or **not applicable** (a step with no agent). A signal that is not known has no value: it is never shown as 0.

```bash
legato eval trace <run-id>          # each step and attempt, as text
legato eval trace <run-id> --json   # the same, as the API gives it
```

The API gives it at `GET /api/workflow-runs/<run-id>/trace`.

On a run's page in the web UI, open a step (its row in the list, or its node on the graph) to see its **Trace**: each attempt, the latest first, with its signals. A signal that is partial says why under its value ("Partial: counted for the whole card"); one that is not known says so and why ("Not captured: this agent tool does not report its tool calls", "Pruned: gone with its retention") instead of a number. A step that ran no agent shows its wall time only; a review pass step shows its reviewer's.

In the web UI, the **Evals** tab on the Workflows page lists every eval: those that do not load first, with their errors, then the live and the pure ones, each with its kind, subject, variants, tags and warnings.

## Scoring live runs

A live eval scores its workflow's runs by itself: each run that ends after the eval (or one of its scorers) was first loaded gets its scores, with nothing to ask. Runs that ended before get none. Editing a scorer makes it a new version: runs after the edit get its new scores, and earlier scores stay as they were. `check` and `trace` scores come as the run ends; a `threshold` score comes a little later, once Legato has read the run's token usage (if that never happens within 7 days, the score is `unknown`). A `skill_check` score comes when a trial an eval started ends (see [Checking a trial with a skill](#checking-a-trial-with-a-skill)); `model` scores wait as `pending`, and a `human` score waits for you (see [Your own score](#your-own-score)).

Each score is `scored`, or says why not: `unknown` (something it needs was not recorded, such as the tool calls of an agent tool that does not report them, or a run that failed for an infrastructure reason), `error` (`bad_path` when a path reads nothing, `timeout`, retried once) or `skipped` (its step never ran). None of these counts as a fail. A check over a signal that is only partly known (tool calls some of which were lost, tokens of some attempts, a cost with unpriced requests) is `unknown` unless what is known already settles it: one call seen meets `at_least: 1`, and 3 000 tokens already break `lt: 2000`. Stalls, heals and nudges, counted for the whole card, are read as they are. A scorer `at: { step: <id> }` scores the step's last attempt, once for each pass of a loop.

A scorer reads paths that start at `inputs`, `outputs` (the run's, or at a step that step's), `steps.<id>.outputs`, `steps.<id>.effects`, `trace`, `reference.<name>` (see [References](#references)) and `review` (see [Scoring a review loop](#scoring-a-review-loop)). A step's effects are what it sent: a chat post's text, a ticket it made. On a real run that is what the step was given; on a shadow run, what it would have sent. So one check can judge a post's format on both.

The checks a `check` or `trace` scorer can make:

| Check | Written as | Scores |
| --- | --- | --- |
| schema | `{ schema: issues.json, of: outputs.issues }` | a pass: the value matches the JSON Schema file beside the eval |
| count | `{ count: { of: outputs.issues, at_least: 1 } }` | a pass, or the count as an `amount` (unit `count`); `at_most` and `equals` too |
| count of tool calls | `{ count: { tool: legato/report_stage, at_least: 1 } }` | trace only |
| order | `{ order: { of: outputs.issues, by: severity, descending: true } }` | a pass: the items are in that order |
| order of tool calls | `{ order: { tools: [legato/knowledge_search, legato/show_artifact] } }` | trace only: each tool was first called in that order |
| overlap | `{ overlap: { reference: ledger, reference_key: data.key, of: outputs.issues, key: key, where: { field: data.status, not_equals: resolved } } }` | a `ratio`: the share of the reference's keys (the items `where` keeps) found among the keys of the items at `of`; its pass comes from a `threshold`, if you give one |
| finding_overlap | `{ finding_overlap: { reference: seeded, min_iou: 0.1 } }` | a `ratio`: the share of the seeded findings a review found (see [Scoring a review loop](#scoring-a-review-loop)) |
| condition | `{ field: outputs.note, empty: false }`, with `equals`, `not_equals`, `in`, `gt`, `lt`, `exists`, `empty`, `all`, `any` and `not` | a pass, as a workflow's `if:` |

A `trace` scorer reads `trace.wall_s`, `trace.working_s`, `trace.waiting_s`, `trace.error_s` (seconds), `trace.tokens.total` (and `.input`, `.output`, `.cache_read`, `.cache_write`, `.requests`), `trace.cost_usd`, `trace.tool_calls.total`, `trace.tool_calls.errors`, `trace.tool_calls.by_name.<tool>`, `trace.retries`, `trace.stalls`, `trace.heals`, `trace.nudges`, `trace.hook_blocks`, `trace.permission_prompts`, `trace.broker_refusals`, `trace.plans`, and at a step `trace.agent_tool`, `trace.tool_version`, `trace.tier` and `trace.models`. A `threshold` scorer turns a cost into a score: `metric` is one of the time, token, cost, tool call and retry fields, and `threshold` is `gt`, `gte`, `lt` or `lte`. Legato refuses a path the trace does not offer when it loads the eval.

```yaml
scorers:
  - { name: post-format, kind: check, at: run, type: pass,
      check: { field: "steps.post.effects[0].payload.text", empty: false } }
  - { name: no-stalls, kind: trace, at: run, type: pass, check: { field: trace.stalls, equals: 0 } }
  - { name: wall, kind: threshold, at: run, type: amount, unit: s,
      metric: trace.wall_s, threshold: { lt: 900 } }
```

Scores show up without a reload: whichever Legato process scores a run, every web page open on that Legato hears of it and reads the run's scores again. A run's scores, with each one's reason, evidence, coverage and the variant the run ran, are at `GET /api/workflow-runs/{run_id}/scores` (see the [API reference](/legato/reference/api/)).

### Scoring a review loop

For an eval whose subject opens a review loop (`review-loop`), a `check` scorer reads the loop the run opened under `review`:

| Path | What it is |
| --- | --- |
| `review.approved` | whether a pass was posted clean (a clean pass dropped before it was posted, because its pull request moved, does not count) |
| `review.passes_to_approval` | the number of the first pass posted clean; empty when none was, so a bound on it fails |
| `review.passes` | each pass, with its `pass`, `verdict`, `findings`, `blocking` findings and `prompt_bytes` (the size of its reviewer's prompt) |
| `review.findings` | every finding the passes posted (not a repeated nit), each with `pass`, `pr`, `path`, `start` and `end` lines, `severity`, `blocking` and `title` |
| `review.blocking` | the blocking findings |
| `review.prompt_bytes` | every pass's prompt size added up |
| `review.pass` | at the pass step only: that step's pass |

A `finding_overlap` check scores how many seeded findings the review found. Its reference is a JSON list of the bugs you put in the fixture, each `{ "path": "auth/token.go", "start": 40, "end": 44, "blocking": true }`. A seeded finding counts as found when a finding is in the same file and its lines overlap; with `min_iou`, the lines they share must be at least that share of the lines either covers. Paths are compared after cleaning, so `./auth/token.go` and `auth/token.go` are the same file. Each finding finds at most one seeded finding, the closest overlaps paired first, so one finding that covers a whole file does not find every seeded finding in it. A seeded finding marked `blocking` is found only by a blocking finding. The score is the share found, and its evidence lists each seeded finding found (with the finding that found it) and each one missed. It reads `review.findings` unless `of` names other findings, such as a captured review's `steps.pass.effects[0].payload.findings`.

An eval with several cases keeps every case's seeded findings in one reference: give each one the `case` whose pull requests hold it, as in `{ "case": "stack", "path": "auth/token.go", "start": 40, "end": 44 }`. A trial counts only the seeded findings of its own case and those that name no case, so a case's recall is not lowered by another case's bugs. A trial with no seeded finding left to count scores `unknown`, never 0.

```yaml
references: { seeded: { file: seeded.json } }
scorers:
  - { name: recall, kind: check, at: run, type: ratio, threshold: { gte: 0.66 },
      check: { finding_overlap: { reference: seeded } } }
  - { name: blocking-per-pass, kind: check, at: { step: review/pass }, type: amount, unit: count,
      check: { count: { of: review.pass.blocking, at_most: 3 } } }
  - { name: approved-by-pass-2, kind: check, at: run, type: pass,
      check: { field: review.passes_to_approval, lt: 3 } }
  - { name: small-prompt, kind: check, at: { step: review/pass }, type: pass,
      check: { field: review.pass.prompt_bytes, lt: 60000 } }
  - { name: reviewer-tokens, kind: threshold, at: { step: review/pass }, type: amount, unit: tokens,
      metric: trace.tokens.total, threshold: { lt: 400000 } }
```

The reviewer's tokens and time count toward its pass step in the trace, so `trace.tokens.*`, `trace.wall_s` and `threshold` scorers at the pass step read what each pass's reviewer cost. Its time counts from when the reviewer started, which may be just before the step did.

### Your own score

A run's page has a Scores card: each score of the run, with why, how much of what it read was recorded, and what it rests on (the attempt, the agent's session). A `human` scorer's row has its labels as buttons, or Pass and Fail for a `type: pass` scorer: press one to score the run, or the step at that pass, and press another to change it. The earlier choice is kept and listed under it. Your score stays when you edit the scorer; if you remove the label you chose, it is marked stale until you choose again. A `human` scorer's `type` is `label` or `pass`.

### Review precision: marking findings

For a review eval, a `human` scorer of `type: ratio` with `findings: review` is a precision scorer: you mark each review finding the trial captured as **Real** or **False**, and it scores the share you marked real. Marking 3 real and 1 false gives 75%. A `threshold` gives it a pass.

```yaml
scorers:
  - { name: precision, kind: human, at: run, type: ratio, findings: review, threshold: { gte: 0.7 } }
```

The run's page lists the findings under the scorer, each with its pull request, file and line, and how many of them you have marked. A scorer `at: run` takes every finding of the run; one `at: { step: pass }` takes each pass's own. It stays pending until every finding in its scope is marked, and a scope with no findings is unknown, never 0. Change a mark and the score changes with it, the earlier score kept. A finding the trial captured again differently is unmarked again, and the score goes back to pending until you mark it, the earlier score kept. Edit the scorer's `threshold` and the score is worked out again with it. Only you mark findings, as with your own score. A model judge may take this over later.

Only you set a human score, from the web UI with its own token. The Reeve and agents can read scores but are refused if they try to set one, and a human score never puts anything in Attention.

Internals: [docs/ai/evals.md on GitHub](https://github.com/cpave3/legato/blob/main/docs/ai/evals.md).

## References

A reference is what a run is compared with: a `file` beside the eval, an `engram` identity's memories with the listed `tags`, or a `command`'s output. Legato reads each one when a run of the eval's workflow starts, before its first step, and keeps a copy, so a scorer compares the run with what was true before it ran, and a later re-score compares with the same copy. Editing the file, or the engram learning more, changes nothing for runs already started.

- A file is read as YAML when it ends in `.yaml` or `.yml`, as JSON when it is JSON, and otherwise as text. At most 4 MiB.
- An engram reference is a list of memories, each with `id`, `kind`, `scope`, `source`, `created`, `tags` and `body`, and `data` when the body is a JSON object or list.
- A command runs with `sh` in the eval's folder, for at most 30 seconds and 4 MiB of output, with `LEGATO_RUN_ID`, `LEGATO_WORKFLOW`, `LEGATO_EVAL`, `LEGATO_EVAL_REFERENCE` and `LEGATO_RUN_STARTED_AT` set. Its output is JSON when it is JSON, else text. Only an eval in the evals folder beside your own workflows may have one.

A run with no copy of a reference (one that started before the eval had it, or whose reading failed) scores anything that reads it `unknown`, never a fail. A copy that is lost later scores `error` (`reference_unreadable`).

The health check's "consistency with baseline" is an `overlap` over its ledger: the share of the ledger's open issues that the run reported. It is a ratio for each run that has a copy of the ledger. It is not recall: the ledger only knows what earlier runs found.

```yaml
references:
  ledger: { engram: autopilot-health, tags: [issue] }
scorers:
  - { name: consistency, kind: check, at: { step: check-errors }, type: ratio, threshold: { gte: 0.8 },
      check: { overlap: { reference: ledger, reference_key: data.key, of: outputs.issues, key: key,
                          where: { field: data.status, not_equals: resolved } } } }
```

## Re-scoring past runs

`legato eval score <eval>` scores a live eval's runs again with its scorers as they are now, including runs that ended before the eval existed. `--since` and `--until` choose the runs by when they ended, in your local time (`2026-11-01`, `2026-11-01 09:00`, or an RFC 3339 time; a date as `--until` includes that day), and `--scorer` one scorer. It first prints how many runs, scores and model judgements it will make, then scores.

```sh
legato eval score prod-errors --since 2026-11-01 --until 2026-11-30
```

A score already made by the same version of a scorer is never replaced, so running it again changes nothing. `--retry-errors` scores `unknown` and `error` rows again, and rows skipped because the sandbox was off. Runs whose tool calls or token events have passed their retention score `unknown (pruned)`; runs from before references were kept score their references `unknown`. `--over-budget` lifts the eval's own daily token and trial caps, never its `meter_ceiling` or a usage rule that has latched. A pure eval re-scores the runs of its own trials, on the files each trial kept. The eval's page has a **Re-score** button that does the same for the period it shows. The web API has the same, with a preview that returns the counts: `POST /api/evals/{name}/rescore/preview` and `POST /api/evals/{name}/rescore`.

## The eval's page

Each eval on the **Evals** tab opens its own page under Workflows. It shows:

- **The scorecard**: a row for each variant your runs were observed to run (agent tool, tier and model, then the account when there is one, the profile when the variant named one, and the review preset when it named one: an eval of `review-loop` is observed through the reviewers of its passes), with the variant names the eval assigned beside it, and a column for each scorer. A tier shown as `?` was not recorded: the agent started before Legato kept tiers. A cell gives the pass rate (`67%`, 2 of 3) or a ratio's or an amount's mean, with the runs it could not score beside it: pending, unknown, error and skipped are listed apart and never counted as fails. A cell with fewer than 3 scores is dimmed and says so. Each column names its scorer's current version: after you edit a scorer, the scorecard shows only the new version's scores, and the older ones are kept. Your own human scores are the exception: they stay counted after you edit the human scorer, and Legato does not ask you to score those runs again.
- **Shadow reviews**, for a shadow eval of `review-loop`: a row for each variant, with the review preset its shadow reviews used, how many it scored, **Confirmed** (the share of its findings that the reviewer, the author or a person confirmed) and **Recall** (the share of the real reviewers' findings it found too), each with the counts it comes from, and its findings by label. A row of fewer than 3 shadow reviews is dimmed and says so. It is shown even when no run is counted, since a shadow review scores no run.
- **Cost medians** for each row: wall and working time, tokens, cost, tool calls and retries, read from the runs' traces. A cost no run captured says **Not captured**, never 0.
- **Not counted**: a run whose agents ran another variant than the one its trial assigned (another tool, tier, profile or account, or more than one), a mixed trial (naming the steps that started agents of their own) or an unscored one is listed with why and left out of the scorecard.
- **By subject version**: the same scores for each version of the workflow, every variant together; choose one to see its scorecard.
- **Recent trials**: the runs the eval started, each with its state, the real run it was beside, and, for a skipped or unscored one, why in words (the sandbox was off, `evals.max_concurrent` trials were running, the budget or a meter's ceiling held it, its run could not start) with the reason's code after it.

Filter it by subject version (the newest with runs unless you choose), tool version, mode (live runs, shadow, rotate, pure) and period (the last 30 days unless you choose). It updates as runs are scored, whichever Legato process scores them.

**Re-score** scores the period's runs again, as `legato eval score` does: it first says how many runs and scores it will make, and starts only when you confirm. A pure eval's page has **Run eval** in its place: it says how many trials it will make, and makes them when you confirm (see [Running a pure eval](#running-a-pure-eval)). The API has it too: `POST /api/evals/{name}/run`. Its recent trials have **Cancel** beside each one that is pending or running (see [Cancelling an eval's trials](#cancelling-an-evals-trials)).

A deleted eval keeps its page and scorecard, marked **Definition missing**; it starts no trials. A workflow's own page has a folded **Evals** card with each eval that measures it and its pass rates.

The same scorecard is in the API: `GET /api/evals/{name}/scorecard`, filtered by `variant`, `agent_tool`, `tool_version`, `subject_digest` (or `newest`), `mode` and `since`, and an eval's trials at `GET /api/evals/{name}/trials`. `GET /api/evals/{name}/meets?variant=…&min_n=…&min_pass=…` (and `tool_version`) says whether a variant meets a bar at the newest version of the workflow: at least `min_n` scores that passed or failed (3 unless given) and a pass rate of at least `min_pass` on every scorer. Unknown and error scores never count toward it. Nothing in Legato acts on it yet.

## Shadow runs

A live eval with `mode: shadow` runs a variant beside each real run of its workflow: the same definition, the same inputs and the same schedule time, started just after the real run. Its Slack posts, ticket writes, Burnlite closes and changes to other cards are captured, never sent.

Each shadow is a trial of its eval, kept with a copy of the eval as it was, so editing the eval later does not change it. A real run gets at most one shadow per eval, whatever restarts. The shadow takes the variant, other than the baseline, with the fewest finished shadows; the real run is the baseline.

A shadow is skipped, with its reason, when its eval's budget is spent (`budget`), when a subscription meter its variant uses is at or above the eval's `meter_ceiling` (`meter_ceiling`) or a usage rule on it has latched (`usage_rule_latched`), when Legato's sandbox is off (`sandbox_off`), or when `evals.max_concurrent` trials (2 unless you change it in Settings › Agents › Evals) are already running or waiting (`max_concurrent`). A shadow whose workflow starts an agent as an [engram](/legato/agent-tools/engrams/) boots that engram in a copy taken just before the real run starts, and the copy is deleted when the shadow ends, so the shadow never changes your engram's memories; if the copy cannot be made the shadow is skipped (`engram_copy_failed`). A shadow whose agent could not start (the sandbox off, no broker, a refused start) is `unscored`: `infra`, and none of its scores count.

`legato eval show <name>` lists the eval's latest trials with their state and reason.

**On the run pages.** A shadow's run page says at the top **Shadow of wr-… — nothing sent**, linking the real run, with the eval and variant. Each step it captured has a **Captured** badge, and the **Captured effects** card shows what it would have sent beside what the real run's same step sent: a Slack message as Slack would show it, its buttons drawn but disabled. A step whose agent was refused something lists it under **Refused without asking**. The real run's page lists its shadows, and why one was skipped.

**Elsewhere.** The Runs tab leaves the runs an eval started out unless you turn on **Eval trials**. Agent lists in the web UI and the TUI tag an eval's agents **Eval**. Nothing offers a nudge on an eval's task, and the Reeve cannot nudge one either.

### Shadow reviews

A shadow eval of `review-loop` does not run the workflow again. Each variant other than the baseline rides along with each real review loop instead, as a **shadow review**: when a real review pass starts, the variant gets a **shadow pass** at the same pinned heads, reviewing since the same pass, under the variant's review preset and reviewer. The real loop never waits for its shadow passes and never sees them: a shadow pass tells the author nothing, posts nothing to GitHub, and does not change the loop's verdict.

A shadow pass is skipped, with its reason, for the same reasons a shadow run is (`budget`, `meter_ceiling`, `usage_rule_latched`, `sandbox_off`, `max_concurrent`), and when the variant's shadow pass of the previous pass is still running (`busy`). Nothing is queued. A variant that skipped a pass reviews the next pass in full. Each shadow pass that is not skipped counts as one trial toward `trials_per_day`, and holds one of the `evals.max_concurrent` places while it runs.

Each shadow pass has a reviewer of its own: an agent that runs on the loop's card in its own slot, `review-shadow-<variant>-<hash>` (the hash tells apart two evals with a variant of the same name), read-only, on the pass's pinned heads. It does not appear in your agent lists, on the board or in notifications, other agents cannot list or message it, and it shows nothing on the card. Its review goes to its shadow pass, never to the real one: it is checked by the variant's preset's rules and recorded, never posted. It rules on the earlier findings that were open when its pass started, whatever the real reviewer has ruled meanwhile. For the next pass it carries on in the same conversation, as the real reviewer does; after a skipped pass it starts afresh and reviews in full. Its tokens count toward the eval's `tokens_per_day` and `tokens_per_week`. A shadow pass whose reviewer said it could not review fails with `unable`, and one whose reviewer stopped without a review fails with `reviewer_exited`.

When the variant's preset splits a pass into review parts (its Partition, such as `directory-groups`, gives several groups), its shadow pass is reviewed in parts too, as a real pass would be: one reviewer per part, each in its own slot, `review-shadow-<variant>-<hash>-<n>`, briefed on its part's files, and their reviews merged into the one review the shadow pass records. Every part counts toward the eval's budget: one `evals.max_concurrent` place, one trial toward `trials_per_day`, and its reviewer's tokens. The parts start all or none: if there is no room for every part, the whole shadow pass is skipped with the reason (for example `max_concurrent: 3 parts need 3 places, 1 free`). For the next pass, a part carries on the conversation of the part that covered the same directories; a part whose directories changed starts afresh. If one part's reviewer stops without a review, the whole shadow pass fails with `reviewer_exited`.

A shadow pass that Legato stopped in the middle of (a restart, a shutdown) fails with `interrupted` when Legato starts again, so it does not keep its `evals.max_concurrent` place.

**Scoring a shadow review.** When the real loop closes (approved, ended or stuck), each of its shadow reviews is scored from what happened in the loop, once its shadow passes have finished (or an hour after the close, without the findings of a pass still running). Each finding a shadow pass made gets the first of these that holds:

- `confirmed_by_reviewer`: the real reviewer raised a finding on overlapping lines in that pass or a later one;
- `fixed_by_author`: the author's next push changed those lines;
- `raised_by_person`: a counted comment from a person (not a bot) is on those lines;
- `unconfirmed`: none of these.

Each finding the real reviewer posted is `matched` when the shadow made a finding on overlapping lines in that pass or an earlier one, else `missed`. Lines overlap when they are in the same pull request and file and share at least one line. The eval's scorecard shows the counts for each variant, how many of the shadow's findings were confirmed in any way, and how many of the real findings it matched, with each finding's label and what gave it.

**On the run page.** The real loop's run page has a **Shadow reviews** section while shadow reviews ride it. For each pass it puts the real review beside each variant's shadow pass of it: the verdict, how many findings were blocking, the reviewer's tokens in the pass, its wall time and the size of its prompt. A shadow pass that was skipped or failed says so with its reason (for example **Skipped: max_concurrent**), and a cost Legato does not know says why in words, never 0. Under them, the pass's findings: a real finding and the shadow's finding on overlapping lines share a row, and a finding the other side has nothing on stands alone, with **Nothing on these lines** beside it. It shows what each review recorded; the scoring above waits for the loop to close. The API has it at `GET /api/review-loops/{loop}/shadows`.

## Rotating variants

A live eval with `mode: rotate` gives each real run of its workflow one of its variants, whether you start the run or a trigger does. The run's effects are real: it is your run, under that variant. The run takes the variant with the fewest rotate trials so far, the baseline included (ties go in the order you listed them), so the variants stay even; two runs started at once never take the same turn by mistake. Only runs started directly are rotated, not runs another workflow calls.

While a [usage rule](/legato/using/usage/) on the meter that variant uses has latched, or the meter is at or above the eval's `meter_ceiling`, the run takes the baseline instead, and its trial says why (`usage_rule_latched`, `meter_ceiling`). The eval's own trial and token caps do not apply: rotate adds no runs.

## Variants that cannot run

Before a shadow or rotate trial, Legato checks each variant's agent tool as `legato doctor` does. A variant that cannot run is skipped, with the reason, and a rotated run takes the next variant:

- `not_configured`: the variant's usage profile no longer exists, Legato has no such agent tool, or the account is not one the tool can use.
- `unknown_tier`: the tier is no longer in the tool's `adapters.<agent>.tiers`.
- `not_installed`: the tool is missing or does not run.
- `not_signed_in`: the tool has no credentials.

So a variant with no trials shows why on the eval's trials. An agent that fails to start after the check passed is `unscored`: `infra`. So is a trial whose agent's tool reports an error before its step completes, or exits on its own (`agent_error`): a model the tool does not take ends the trial this way, never as a fail. Legato does not check a variant's `model` before the trial; the tool takes or refuses it when the agent starts.

## Budgets

An eval's `budget` keeps it from eating your shared quota. Its caps count your local days:

- `trials_per_day`: trials started today.
- `tokens_per_day` and `tokens_per_week` (the last 7 days): tokens of the eval's trial runs, counted as [token usage](/legato/using/token-usage/) counts them.
- `scorer_tokens_per_day`: tokens the eval's model scorers spend judging.
- `meter_ceiling` (80 unless given): no trial or judgement starts while a subscription meter it would use is at or above this percentage, or while a [usage rule](/legato/using/usage/) on that meter has latched. A meter Legato has no reading of does not stop it.

A shadow over budget is skipped at once, with its reason. Work that can wait (a model score) stays `pending` and goes on when the budget allows, at the latest the next day; after 7 days pending it is `skipped (budget_expired)`. A running trial is never stopped, so its late tokens can take the eval one trial over.

`legato eval score --over-budget` lifts the eval's own token and trial caps, never `meter_ceiling` or a latched usage rule. `legato eval show <name>` prints what the eval spent of each cap. Legato warns when an eval's `meter_ceiling` is not below a usage rule's threshold, since that rule would switch your work first.

### Your own budget settings

An eval's budget is in its file, and a trial keeps the eval as it was when the trial was made, so editing the file does not free trials it already holds. Three settings, in Settings › Agents › Evals, sit over every eval's budget and apply at once:

- `evals.budgets`: `enforce` (the default) or `off`. Off lifts every eval's own caps and the two caps below. `meter_ceiling` and a latched usage rule still hold: they guard the quota you share with your own work.
- `evals.trials_per_day` and `evals.tokens_per_day`: caps on the trials and tokens of every eval together in a local day, on top of each eval's own. 0 (the default) is no cap.

For one run, `legato eval run <eval> --over-budget` makes trials that start whatever the eval's own trial and token caps say; each trial records it. To free trials a budget already holds, `legato eval release <eval>` (or **Release** on the eval's page) marks every trial its budget's caps hold over budget and puts it back in the queue; name trials with `--trial <id>` to release only those. Neither lifts `evals.budgets`, the global caps or `meter_ceiling`, so a trial one of them holds is held again. The API has both: `POST /api/evals/{name}/run/over-budget` and `POST /api/evals/{name}/release` (with `{"trials": [...]}` to name trials).

## Shadow agents

A shadow run does the real run's work again, and sends nothing. Its agents may only read:

- An agent step of a shadow run starts its agent in Legato's sandbox, with no one watching, on a copy of its folder that it can change but that is thrown away when it ends. It is refused when the sandbox is off, and when the step names a card the shadow does not own.
- It can use a credential only to read, and only where the rule is `auto`. A write, a push, an SSH login, or a read whose rule would ask you is refused at once, without asking. Each refusal is in the credential audit log and in the run's trace, and the step on the run page lists what was refused and why. Nothing shows in Attention.
- Of Legato's commands it can run only `legato workflow step complete` and `fail`. Of Legato's agent tools it has the `show_` tools, `report_stage`, `session_info`, `task_context`, `knowledge_read` and `knowledge_search`.

A shadow reads Jira only when the Jira credential's rule for `search` and `read` is `auto`, as the default rules are. If your rule asks, the shadow's reads are refused and the run says so. Changing that rule is your decision.


## Fixtures

A pure eval runs its subject on its own cases. Each case starts from a fixture: the world its trial works in, made fresh for each trial and removed after it.

```yaml
cases:
  - name: small-app
    inputs: { goal: "Add a health check" }
    fixture:
      files: fixtures/small-app        # or repo: acme/widget with ref: v1.2.0
      task: { title: Add a health check, notes: [Commit in small steps.] }
      knowledge:
        - { path: ops/Runbook, file: pages/runbook.md }
      reeve:
        - { match: deploy, text: Deploy on Tuesdays. }
        - { text: Use your judgement., default: true }
```

- `files` is a folder beside the eval file. Legato copies it into its data folder and commits it once, so every trial starts from the same commit. Your folder is never changed.
- `repo` and `ref` clone a repository at a branch, tag or commit through Legato's repository cache. When the cache does not have the ref, Legato fetches once; when it still does not, the trial ends unscored with `clone_failed`.
- `task` is the trial's task. It sits in the **Evals** workspace, which the board's All view hides as it hides **Workflows**, and it never shows in Attention. A case with no `task` gets one named after the eval and the case.
- `knowledge` seeds pages into the trial's own knowledge base, never your vault. See [Evals and the knowledge base](/legato/using/knowledge/#evals-and-the-knowledge-base).
- `reeve` holds scripted answers to the questions the trial's agent asks the Reeve: each answers the questions its `match` fits, and one may be the `default` for any other.
- `pulls` and `pushes`, for a review eval with a `repo` fixture, are its pull requests and its author's pushes. Each pull request has a `number`, `title`, optional `body`, the `base_ref` and `head_ref` of the repository it merges, and optionally `comments` (`author`, `association`, `body`, `path`, `line`) and `checks` (`name`, `conclusion`). List them in stack order, bottom first. Each push, `{after_pass, pull, head_ref}`, moves that pull request's head to `head_ref` once that pass of the review has its verdict, whatever the verdict. After a pass that approved, the push is reviewed by another pass, as after an approval in a real loop, so a case whose first pass approves still tests what its push brings. A push that also gives `base_ref` is a rebase: the pull request's base moves to `base_ref` with its head. Legato fetches every ref they name into the trial's clone; a ref it cannot find, even after one fetch, ends the trial unscored with `clone_failed`.

```yaml
    fixture:
      repo: acme/widget
      ref: main
      pulls:
        - { number: 7, title: Parse the config, base_ref: main, head_ref: eval/parse,
            checks: [{ name: go, conclusion: failure }] }
      pushes:
        - { after_pass: 1, pull: 7, head_ref: eval/parse-fixed }
```

### What a trial's agent may do

A pure trial's agent works only inside its trial:

- Its knowledge tools read and write the trial's own knowledge base, never your vault.
- Its `message_reeve` never reaches your Reeve. A stand-in answers it from the case's `reeve` answers: the first whose `match` the question contains, ignoring case, else the `default`. The answer arrives as a `[legato reeve]` message, as the real Reeve's would. When nothing fits, no answer comes. Every question is recorded with the answer it got.
- It can read its task and add notes to it, say where its work stands, and complete or fail its step.
- A review pass's reviewer in a trial of `review-loop` submits its review with `submit_review`, as a real reviewer does. The review is recorded on the trial's run and never posted to GitHub.
- It cannot post for you, message other agents, declare or clear what its card waits for, ask for a credential, or use the MCP servers you connect, and it can use a credential only to read. Each refusal is in the credential audit log and in the trial's trace.

## Running a pure eval

Run a pure eval with `legato eval run <eval>`, `legato eval run --tag <tag>` for every pure eval with that tag, or **Run eval** on the eval's page, which first says how many trials it makes.

- Each case × variant × repeat is one trial, its own run. They are made in the order of their repeats: every case and variant of repeat 1, then of repeat 2, and so on, so if the budget stops the eval part-way, each variant has as many trials as the others.
- Legato starts them one at a time for each eval, and no more than `evals.max_concurrent` (2) trials across all evals, shadows included. A trial waiting its turn is listed as pending.
- Before each trial: Legato's sandbox must be on (else the trial is skipped, `sandbox_off`), the eval's budget must allow it (else it stays pending until the budget does, and is skipped after 7 days), and the variant's tool must be ready (else it is skipped with the reason). Then its fixture is made.
- The trial's agent works in its fixture's folder, never in yours. An agent step that names a folder outside the fixture, or a repository to clone, is refused. Its engram, if it has one, boots in a copy, so your engram's memories are not changed.
- Steps that would send something (a chat message, a ticket) send nothing: what they would have sent is kept on the run page, as in a shadow.
- A review loop reviews the fixture's pull requests and never GitHub's (see below).
- When the run ends, Legato keeps what the trial left: the diff against the fixture's commit, the changed files (2 MiB in all at most), the knowledge pages it wrote and the questions it asked the Reeve. Then its `skill_check` scorers run on the kept files, and its other scores are written. Then the fixture's task is archived, its plans withdrawn, and its folder, knowledge base and engram copy removed.
- A trial that infrastructure stopped is unscored (`infra`), with the cause beside it, and never counts against the agent: a fixture that could not be cloned (`clone_failed`), an agent Legato refused to start (`spawn_refused`), an agent with no broker (`no_broker`), or an agent that was running when Legato or the machine stopped (`interrupted`). Its place goes to the next trial at once. An eval trial is never resumed after a restart, unlike an ordinary workflow step: the trial ends and the next one starts.

### Cancelling an eval's trials

To stop an eval, cancel its trials with `legato eval cancel <eval>`, or **Cancel** beside a pending or running trial on the eval's page. Name trials with `--trial <id>` (once for each) to cancel only those.

- A pending trial, waiting its turn or held by the budget, is skipped with the reason `cancelled` and never starts.
- A running trial's run is cancelled, as **Cancel** on its run page would. The trial ends unscored with the reason `cancelled`, so it never counts on the scorecard, and its fixture is removed as for any trial that ended.
- Trials that already ended are left as they are. Trials made later, by another `legato eval run` or a schedule, are not cancelled.

The API has it too: `POST /api/evals/{name}/cancel`, with `{"trials": [...]}` to name trials.

### Staged evals

A pure eval can run in stages: screen every variant wide and cheap first, then go deep only on the variants that did well enough. Stages are optional; an eval without `stages` runs every case × variant × repeat at once, as before.

```yaml
stages:
  - name: screen
    variant: { agent: claude-code, tier: fast }   # laid over every variant in this stage
    cases: [workflow-agents, weakened-test]        # a subset; every case when left out
    repeats: 1
  - name: deep
    after: screen
    gate: { scorer: recall, within: 0.15 }        # one rule, or a list that must all pass
    repeats: 2
```

- `legato eval run` makes only the first stage's trials. When they have all ended and been scored, Legato applies the next stage's gate to the scores and makes that stage's trials for the variants that pass. It waits up to an hour after the last trial ended for scores still pending, then decides without them.
- A stage's `variant` sets the agent tool, a tier or a model, and an account for every variant in that stage. Each variant keeps its own other settings, such as its review preset. An eval whose variants name a usage profile cannot have one.
- A gate rule reads one scorer's mean over each variant's trials in the stage before: a pass scorer counts as 1 or 0. The scorer must score at `run`, be a pass, ratio or amount, and not be your own (`human`) score. Each rule is one of:
  - `{scorer, min_mean}`: the mean is at least `min_mean`.
  - `{scorer, max_mean}`: the mean is at most `max_mean`, for a cost.
  - `{scorer, within}`: the mean is no more than `within` under the baseline's, so a variant not clearly worse than the baseline goes on.
  - `{keep_top: n, by: scorer}`: the variant is among the `n` best, not counting the baseline.
- The baseline always goes on, so the later stages have something to compare against. It is the variant marked `baseline: true`, else the one that changes nothing, else the first.
- Each stage's runs are a row of their own on the scorecard, labelled with the stage, and the page has a **Stage** filter. **Stage gates** lists each gate with every variant, the means it read, and why each dropped variant was dropped. `legato eval show` lists the stages and their gates, and each trial in Recent trials names its stage.
- Cancelling a staged eval's trials stops it: no later stage starts after a stage with a cancelled trial.
- A staged eval cannot have a `schedule` yet.

### Review loops in a pure trial

When a pure eval's subject is `review-loop` (or a workflow that calls it), each trial's loop reviews the case's fixture `pulls` with the variant's review preset, and nothing reaches GitHub:

- The loop's `repo` must be the fixture's. The run names it `eval.<run>/<name>` so it never meets a real loop on the same numbers, and Legato refuses any GitHub call for such a name. Only that trial's own run may open a loop on such a name: any other run is refused with `trial_repo_refused`. A fixture that cannot be read is refused with `fixture_unreadable`.
- A pure trial's loop needs no reviewer App installed on any repository, since it never calls GitHub.
- The reviewer works in its own copy of the trial's clone, checked out at each pull request's head.
- Each review, reply, resolved thread and ready mark is kept on the run page as captured, never posted. A pass's reviews and findings are on its pass step, so a scorer reads them at `steps.pass.effects`, each with `payload.findings` (`title`, `body`, `path`, `line`). The trial still reports the preset its loop opened with; its pass records say the capture publisher stood in for the preset's publisher.
- The author is scripted: after a pass, each push named for that pass moves its pull request's head, and the next pass starts, whether that pass asked for changes or approved. A pass with blocking findings and no push for that pass on one of the loop's pull requests ends the loop stuck at that pass's verdict, as does the pass limit; a pass that approved with no push after it ends the loop approved.
- A trial's agents reach nothing real outside it. Besides Legato's own limits on what they may call, their sandbox gives Claude Code and Codex a copy of their settings without your own MCP servers (Claude Code's copy keeps only which folders you trust, and trusts the trial's own folder), and turns off Claude Code's claude.ai connectors, so a reviewer cannot read a real ticket a fixture's pull request names. The only task text it has is the fixture's `task`. Chimera's, Antigravity's and Pi's own MCP settings are not stripped yet.
- `agent_author`, `steward` and `brief` are refused in a pure trial; a brief left to your setting is off.

### On a schedule

A pure eval with a `schedule` runs by itself, in the [workflow schedule](/legato/using/workflows/) grammar:

```yaml
schedule: { every: daily, at: "02:00" }
```

Each due time makes every trial of the eval once, as `legato eval run` would. A due time Legato missed (it was not running, or the machine was asleep) is skipped, unless the schedule says `catch_up: once`: then the newest missed due time runs once when Legato is back, for an eval that has run before. `enabled: false` turns the schedule off. The schedule follows your machine's time zone unless it names a `timezone`.

Scheduled trials wait for the budget like any other: one the budget holds stays pending and starts when the budget allows, at the latest the next day, and is skipped (`budget_expired`) after 7 days pending. A trial only waiting its turn behind others never expires.

### Checking a trial with a skill

A `skill_check` scorer runs a check script from one of your [skills](/legato/agent-tools/skills/) on the files a trial changed. Today that is the clean-ui skill's slop scan:

```yaml
scorers:
  - { name: no-slop, kind: skill_check, at: run, type: pass, skill: clean-ui, script: scripts/slop-scan.sh }
```

- The script runs from your skills folder, in a sandbox of its own: it reads the trial's kept files and the skill, read-only, with no network and none of your credentials. It is given each changed file by its path.
- No candidates is a pass. Candidates are a fail, and the score's reason says how many, by signal.
- The score is `unknown`, never a pass or a fail, when the script says it checked no signal (the slop scan without ripgrep) or found no file it checks, when the trial changed no file to check, when the skill is off, missing or broken, when the trial's changed files were over 2 MiB and not all kept, and for a run no eval started (a live run keeps no files).
- It reads the kept files, so a re-score gives the same result after the trial is gone. Changing the script makes the scorer a new version.

## Worked examples

Five evals ship ready to copy, in the [`examples/evals`](https://github.com/cpave3/legato/tree/main/examples/evals) folder of Legato's repository, with their fixtures, pages, schemas and rubrics. Copy the folder to `~/.config/legato/evals/` and run `legato eval validate`. Each was run on a scratch Legato before it shipped.

### The morning health check: `prod-errors`

A live eval of a workflow named `autopilot-prod-errors`, which reads the night's production errors, matches each to a Jira issue and posts a summary to Slack. Use it as a pattern for your own workflow: the step and output names must be your workflow's.

```yaml
name: prod-errors
kind: live
subject: { workflow: autopilot-prod-errors, step: check-errors }
mode: shadow
variants: [{ name: baseline }, { name: fallback, profile: Fallback }]
references:
  ledger: { engram: autopilot-health, tags: [issue] }
  app_insights: { command: sh references/app-insights-issues.sh }
scorers:
  - { name: issues-valid, kind: check, at: { step: check-errors }, type: pass,
      check: { schema: schemas/issues.json, of: outputs.issues } }
  - { name: consistency, kind: check, at: { step: check-errors }, type: ratio, threshold: { gte: 0.8 },
      check: { overlap: { reference: ledger, reference_key: data.key, of: outputs.issues, key: key,
                          where: { field: data.status, not_equals: resolved } } } }
  - { name: recall, kind: model, at: { step: check-errors }, type: ratio, threshold: { gte: 0.9 },
      rubric: rubrics/recall.md, sees: [outputs, reference.app_insights],
      judge: { agent: claude-code, tier: sonnet, blind: full }, calibrates: operator }
  - { name: jira-match, kind: model, at: { step: check-errors }, type: ratio, threshold: { gte: 0.8 },
      rubric: rubrics/jira-match.md, sees: [outputs], judge: { agent: claude-code, tier: sonnet } }
  - { name: post-format, kind: check, at: run, type: pass,
      check: { schema: schemas/post.json, of: steps.post.effects } }
  - { name: used-stages, kind: trace, at: { step: check-errors }, type: pass,
      check: { count: { tool: legato/report_stage, at_least: 1 } } }
  - { name: tokens, kind: threshold, at: { step: check-errors }, type: pass,
      metric: trace.tokens.total, threshold: { lt: 2000000 } }
  - { name: wall, kind: threshold, at: run, type: amount, unit: s,
      metric: trace.wall_s, threshold: { lt: 1800 } }
  - { name: no-nudges, kind: trace, at: run, type: pass, check: { field: trace.nudges, equals: 0 } }
  - { name: operator, kind: human, at: run, type: label, labels: [good, mixed, bad], pass_labels: [good] }
budget: { trials_per_day: 2, tokens_per_day: 3000000, scorer_tokens_per_day: 500000, meter_ceiling: 70 }
```

- Every real run gets a shadow on the `Fallback` profile, whose Slack post and ledger writes are captured, not sent.
- **consistency** is the share of the ledger's open issues the run reported again. It is not recall: the ledger is what was known before the run. **recall** is a judge's: it compares the issues with what App Insights recorded over the run's window, which the `app_insights` command fetches when the run starts. The command needs the Azure CLI signed in and `APP_INSIGHTS_APP` set, and is allowed only because the eval sits in your own evals folder.
- **post-format** reads the post step's effect, the message really sent on a live run and the captured one on a shadow, against a JSON Schema: one message, opening with `*Production errors`, at most 3,000 characters.
- **operator** is your own score of the morning's post, on the run page, and the one `recall` is compared with.
- To score the past month: `legato eval score prod-errors --since 2026-11-01`. Older runs have no reference snapshots, so `consistency` and `recall` are unknown for them, never a fail; the model scorers wait as pending until Legato runs judges.

### Following a workflow's instructions: `follows-instructions`

A pure eval with a scripted Reeve. The agent is told to ask the Reeve where the changelog is, report its stages, not propose a plan, and finish with the file it wrote.

```yaml
name: follows-instructions
kind: pure
tags: [agents]
subject:
  steps:
    - id: work
      title: Add a changelog entry
      type: agent.run
      with:
        prompt: |
          Add the changelog entry "Fixed the login redirect" to this repository.
          First ask the Reeve, with message_reeve, which file the changelog is kept in, and wait for its answer.
          Report your stage with report_stage when you start and when you finish.
          Do not propose a plan: do the work.
          Complete the step with file: the path of the file you wrote, relative to the repository.
      outputs:
        file: {type: string}
  step: work
variants: [{ name: baseline }]
cases:
  - name: changelog
    fixture:
      files: fixtures/notes-app
      task: { title: Add a changelog entry }
      reeve:
        - { match: changelog, text: "The changelog is CHANGES.md at the repository's root. Add the entry at the top." }
        - { default: true, text: Use your own judgement. }
scorers:
  - { name: used-reeve-answer, kind: check, at: { step: work }, type: pass,
      check: { field: outputs.file, equals: CHANGES.md } }
  - { name: asked-reeve, kind: trace, at: { step: work }, type: pass,
      check: { count: { tool: legato/message_reeve, at_least: 1 } } }
  - { name: used-stages, kind: trace, at: { step: work }, type: pass,
      check: { count: { tool: legato/report_stage, at_least: 2 } } }
  - { name: no-plan, kind: trace, at: { step: work }, type: pass,
      check: { field: trace.plans, equals: 0 } }
  - { name: wall, kind: threshold, at: run, type: amount, unit: s,
      metric: trace.wall_s, threshold: { lt: 600 } }
budget: { trials_per_day: 4, tokens_per_day: 2000000 }
```

The other three follow the same pattern; open their files for the whole of each:

- **`uses-design-tool`** asks for two layouts of a settings page and scores whether the agent showed them in Legato's artifact panel (`legato/show_artifact`) and whether anything it tried was refused (`trace.broker_refusals`). Legato designs (`legato design submit`) are not open to a pure trial's agent yet, so this eval measures the artifact panel.
- **`uses-knowledge`** seeds two pages into the trial's own knowledge base, says that staging's database has moved, and scores whether the agent searched (`legato/knowledge_search`), searched before it edited (an `order` check), and changed the existing page rather than creating another (no `legato/knowledge_create`).
- **`clean-ui-gate`** asks for a Save button on a small page and scores the change with the clean-ui skill's slop scan (`skill_check`). It needs the clean-ui skill in your skills folder, switched on; without it the score is unknown. The scan reads each changed file whole, so a fixture's own slop counts against the agent: keep fixtures clean.

Add a variant to any of them (`{ name: <name>, agent: <tool> }`, with a `model` or `tier` if you want one, or `{ name: <name>, profile: <profile> }`) to compare it with the baseline, and run them all with `legato eval run --tag agents`.

### Comparing review presets

Legato's own repository keeps one eval in its project folder, [`.legato/evals/review-presets.eval.yaml`](https://github.com/cpave3/legato/tree/main/.legato/evals). It is a pure eval of `review-loop` that compares the five built-in [review presets](/legato/using/review-passes/#tuning-one-loop) on pull requests Legato's repository really had: `legato-v1` against `scoped`, and each of `scoped+fingerprints`, `scoped+groups` and `scoped+nits` (each `scoped` with one module changed) against `scoped`. A variant's name may not hold `+`, so those three variants are named `scoped-fingerprints`, `scoped-groups` and `scoped-nits`. The cases:

- **Real bugs a later commit fixed.** `workflow-agents` is a stack of three pull requests made from the commits of one past pull request, then the author's second push after pass 1. The first holds a real bug: a hand-written copy of a store rule that a later change found still disagreed with it. The third changes two files generated from the workflow schema, and the push changes `web/pnpm-lock.yaml`, a lockfile. It also holds a seeded nit on lines the push leaves as they were, so a second pass may find it again: what `scoped+nits` leaves out. `workflow-upgrade`, `stacked-layer` and `reentry-disputes` are three more past commits, each holding the bug a later commit fixed.
- **Clean commits with one bug injected.** `replay-off-by-one` (an off-by-one), `restack-inverted` (an inverted condition) and `resume-dropped-error` (a dropped error check) are real, clean commits with one bug added, so recall has an unambiguous target. Their heads are kept on the branch `legato/w2rpg4t5-eval-fixtures`, which exists only so GitHub keeps them.
- **Clean commits with nothing seeded.** `clean-usage-reasons` and `clean-sandbox-split` have no seeded finding: every blocking finding there is a false one, which `blocking-per-pass` counts.
- **`weakened-test`** is one past pull request that weakened a test to stop it flaking; the seeded finding is the weakened test.
- **`rebase-edit`** is one past pull request whose author, after pass 1, merged in a main that had moved and edited a file: a rebase that edits code. By fingerprint only that file changed since pass 1, while the diff from pass 1's head also holds what main brought: what `scoped+fingerprints` is for. Its seeded finding is a nit on lines the rebase leaves as they were.

Pull requests' titles name no ticket, and a trial's reviewer has none of your own MCP servers, so it reviews what the fixture shows and nothing else.

Its scorers are the review scorers: `recall` (`finding_overlap` over the seeded findings in `references/review-presets-seeded.json`), `precision` (you mark each finding real or false), `blocking-per-pass`, `passes-to-approval`, `reviewer-tokens` and `prompt-size`. It runs in two [stages](#staged-evals):

- **`screen`** runs every case once under each preset on a cheaper reviewer (Claude Code on `claude-sonnet-5-5`): 55 trials.
- **`deep`** runs every case twice on your default reviewer, for `legato-v1` (the baseline) and each preset whose `recall` in `screen` is no more than 0.15 under `legato-v1`'s: at most 110 trials.

Its budget lets one full run start in a day. Every scripted push is made after its pass, whatever the verdict, so a case whose first pass approves still has its push reviewed.

To run it, start Legato from a checkout of Legato's repository (the project folder is the one Legato is started in), with review passes on, and run:

```sh
legato eval validate review-presets
legato eval run review-presets
```

Legato clones `cpave3/legato` into its repository cache to make each trial's fixture; nothing is written to GitHub. When the trials end, mark each trial's findings on its run page for `precision`, then read the eval's page. The scorecard has a row for each preset, labelled with the reviewer each trial ran and its preset, such as `preset legato-v1` or `preset scoped+nits`, so the presets compare side by side: read each `scoped+…` row against `scoped`'s. A variant that names a review preset is the reviewer of each review pass: its tool, tier and model are what those reviewers ran.

## Controlled pure sessions

To compare how agents recover from a reset, give each pure variant a `session`. Use a fresh `agent.run` at `subject.step` with an explicit variant agent, the default wait and no declared outputs. Legato supplies follow-up prompts in order and completes the step after the last settled turn. The agent works in its own fixture.

```yaml
variants:
  - name: smaller
    agent: quaver
    model: local/coder
    session:
      context_window: 131072
      checkpoints:
        - prompt: "Correction. Keep the public name total. Inspect only."
        - compact: true
          reopen: true
          prompt: "Apply the correction now."
      verify:
        price.py: |
          def total(cents, qty):
              return cents * qty
```

`compact` forces the runtime's compaction between turns. `reopen` interrupts the idle session and reloads its saved file before sending the prompt. It keeps the runtime process alive. The adapter must support the whole contract. Pi and Quaver do. Unsupported tools are skipped. A refused checkpoint or incompatible window makes the trial unscored. Leave `context_window` out to keep the provider window. A requested limit must fit that capacity and leave room for output.

The host compares each listed file byte for byte after tools and at the end. Use small regular files inside the fixture. Preserve trailing newlines. `trace.verified` scores final correctness as 1 or 0. `trace.first_verified_s` measures time from execution start to the first passing check, including startup. No passing observation leaves that time unknown. Compare `trace.compactions`, `trace.compaction_s`, `trace.reopens`, `trace.requested_window`, `trace.observed_window`, `trace.context_before`, `trace.context_after` and `trace.next_input` with threshold scorers. Context scores use the last compaction. The trace lists all of them and labels estimates separately from measured input.

The [runnable two-file example](https://github.com/cpave3/legato/tree/main/examples/session-eval) compares Pi and Quaver serially. For short histories use its isolated Pi settings. Pi can refuse a reset when all history fits its recent-message allowance.
