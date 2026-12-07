---
title: Evals
description: Measure how well a workflow works by scoring its runs, and compare agent tools, tiers and profiles on the same work.
sidebar:
  order: 72
---

:::caution
Only part of evals is built. Legato finds, checks and lists your eval files, in the Evals tab and with `legato eval`, and gives any workflow run's trace. It does not score runs, start trials or try variants yet.
:::

An eval measures a [workflow](/legato/using/workflows/) by scoring its runs. Run status says only that a run ended; an eval says how good the result was: whether the output had the right shape, whether the agent reported its stages, how many tokens it took, and what you thought of it.

There are two kinds:

- A **live eval** scores the real runs of a workflow. It can also try other agent tools, tiers or profiles on real work: by **rotate**, where each real run takes one variant, or by **shadow**, where an extra run of a variant does the same work and its side effects are captured and shown instead of sent.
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
- `variants`: what the subject may run under. Each has a `name` and either an `agent` and its `tier` (and optionally an `account`), or a usage `profile`. A variant that names nothing is the baseline. A tier on its own, or a model, is refused: a model is chosen through a tier or a profile.
- `steps`: the steps a variant applies to, besides `subject.step`.

A variant's tier must be one of `adapters.<agent>.tiers`, its profile one of your usage profiles and its account one that tool can use: `legato eval validate` says which is not. When an eval runs its subject under a variant, the steps the variant applies to start their agents with it, ahead of what the step, its macro and the active usage profile would choose. A profile variant uses that profile even when another is active. The workflow itself is not changed, so its version stays the same.
- `mode`: a live eval's `rotate` or `shadow`. Rotate needs a baseline among the variants, and a workflow can have only one rotate eval.
- `cases`, `repeats` and `schedule`: a pure eval's. Each case has a `name`, `inputs` and a `fixture`. The schedule uses the [workflow schedule](/legato/using/workflows/) grammar and skips missed times unless it says `catch_up: once`.
- `scorers`: the rules that score a run. Each has a `name`, a `kind`, `at: run` or `at: { step: <id> }`, and a `type`: `pass`, `ratio` (0 to 1), `label` (one of its `labels`; `pass_labels` are the ones that pass) or `amount` (with a `unit`: `s`, `tokens`, `count` or `usd`). The kinds are `check` (over the outputs and inputs), `trace` (over what the agent did), `threshold` (over a cost), `skill_check` (a managed skill's check script), `model` (a judge agent with your rubric) and `human` (your own score).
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

On a run's page in the web UI, open a step (its row in the list, or its node on the graph) to see its **Trace**: each attempt, the latest first, with its signals. A signal that is partial says why under its value ("Partial: counted for the whole card"); one that is not known says so and why ("Not captured: this agent tool does not report its tool calls", "Pruned: gone with its retention") instead of a number. A step that ran no agent shows its wall time only.

In the web UI, the **Evals** tab on the Workflows page lists every eval: those that do not load first, with their errors, then the live and the pure ones, each with its kind, subject, variants, tags and warnings.

Internals: [docs/ai/evals.md on GitHub](https://github.com/cpave3/legato/blob/main/docs/ai/evals.md).
