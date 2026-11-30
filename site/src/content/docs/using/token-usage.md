---
title: Time and usage
description: See which agents, tasks, workflows and steps used the most tokens, and about what they cost.
sidebar:
  order: 91
---

Legato counts every model request its Claude Code and Chimera agents make, and what each was for. Open **Reports** in the web UI and choose **Usage** to see where tokens go. The **Time** tab is [where agents' time goes](/legato/using/reports/).

## What is counted

- **Claude Code**: every request of a session and its subagents, read from the session's own files.
- **Chimera**: every request of a session and its subagents, reported by Legato's Chimera mod. Agents started before Legato was updated report nothing until they start again.
- **Codex** is not counted yet.

A compaction's request is estimated from the size of the conversation before and after it, because neither tool records it.

## Cost

The cost is an estimate at each model's list price. Legato knows the prices of the current Claude models; add others, or your own, with [`usage.prices`](/legato/reference/configuration/#subscription-usage). Requests of a model with no price count their tokens, and a cost that leaves some out is marked **+**. A subscription is not billed by token, so its agents' cost says how much they would have cost on the API.

## The Usage page

The figures at the top are for the range you choose:

| Figure | What it is |
| --- | --- |
| Estimated cost, Tokens | Everything in the range. |
| Cache hits | How much of the input was read from the prompt cache. |
| Per merged PR | What the tasks with pull requests that merged in the range cost, for each of those pull requests. Pull requests that merged before Legato was updated to count usage are left out. |
| Per workflow run | The middle run, and the run that nine in ten cost no more than (p90). |
| Build, Review, Other | What authors used outside review loops; what [review loops](/legato/using/review-passes/) used, including the author's fixes and the steward's work; and the rest, such as the [Reeve](/legato/using/reeve/). |

Below them, group the usage by workflow, run, step, task, agent, role, model, repository, account, day or execution. Choose a row to break it down: a workflow into its runs, a run into its steps, a step into the agents that worked on it. Each choice becomes a filter you can remove.

A step keeps its name when its workflow changes, and the passes of a loop count as one step (`review/*/pass`). When a workflow changed in the range, the row lists each version by the day it was first used. A workflow that another one calls counts as the step that called it; turn on **Show called workflows on their own** to see its own steps.

Usage also shows on each workflow run's page, in **Agent info**, and on each review loop in **Shipping**.

## From the command line

```bash
legato usage report
legato usage report --group-by step --workflow ticket-to-merged-pr
legato usage report --group-by role --task LEG-731 --from 2026-11-01 --json
```

`--group-by` takes the same groups, each group is also a filter, and `--nested own` shows called workflows on their own. The [Reeve](/legato/using/reeve/) can read the same report.

## How long it is kept

Each request is kept for 90 days, then only each day's sums, for a year. There, a range must be whole days. Change both in Settings › Usage.
