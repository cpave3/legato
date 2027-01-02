---
title: Time and usage
description: See which agents, tasks, workflows and steps used the most tokens, and their share of each subscription.
sidebar:
  order: 91
---

Legato counts every model request its Claude Code and Chimera agents make, and what each was for. Open **Reports** in the web UI and choose **Usage** to see where tokens go. The **Time** tab is [where agents' time goes](/legato/using/reports/).

## What is counted

- **Claude Code**: every request of a session and its subagents, read from the session's own files.
- **Chimera**: every request of a session and its subagents, reported by Legato's Chimera mod. Agents started before Legato was updated report nothing until they start again.
- **Codex** is not counted yet.

An [eval's budget](/legato/using/evals/#budgets) counts its trial runs' tokens from these same requests; a judge's requests count only against its `scorer_tokens_per_day`.

A compaction's request is estimated from the size of the conversation before and after it, because neither tool records it.

## Subscription share

Each request counts against the subscription that served it:

| Agent | Subscription |
| --- | --- |
| Claude Code | Claude, or the [Claude account](/legato/using/usage/) the agent runs with. |
| Chimera through Manticore | The upstream Manticore says served the request: Codex, OpenCode Go, or another by its name. |
| Chimera on a Codex or OpenCode Go provider | Codex or OpenCode Go. |
| Anything else | Unknown subscription. |

For a subscription whose [usage](/legato/using/usage/) Legato reads, the report says how much of each window the requests used, such as *3.1% of Claude · Work weekly*. Each time a meter rises, Legato divides the rise among the requests that subscription served since the meter last changed. A request's part follows its tokens: an input token counts 1, a cache write 1.25, a cache read 0.1 and an output token 5. The weekly Opus and Sonnet windows count only their own models.

- A share is an estimate. Providers don't say how they weigh tokens, and some report whole percents only.
- What you use outside Legato at the same time is counted as Legato's, so a share can be too high.
- A request has no share until the meter next rises. Requests from before Legato kept the meters' rises, and requests kept only as daily sums, have none.
- Over several windows shares add up: 240% of a 5-hour window is 2.4 of them.
- A subscription with no meter shows its tokens only.

## API-equivalent cost

Turn on **Show API-equivalent cost** to add what the requests would have cost at API list prices. A subscription is not billed by token, so it isn't what you pay. A row shows it only when every one of its requests has a price: Legato knows those of the current Claude models, and you can add others with [`usage.prices`](/legato/reference/configuration/#subscription-usage).

## The Usage page

The figures at the top are for the range you choose:

| Figure | What it is |
| --- | --- |
| Tokens, Input, Output, Cache read, Cache write | Everything in the range. |
| Cache hits | How much of the input was read from the prompt cache. |
| Per merged PR | The tokens of the tasks with pull requests that merged in the range, for each of those pull requests. Pull requests that merged before Legato was updated to count usage are left out. |
| Per workflow run | The tokens of the middle run, and of the run that nine in ten use no more than (p90). |
| Subscriptions | The tokens each subscription served, and their share of its windows. |
| Build, Review, Other | What authors used outside review loops; what [review loops](/legato/using/review-passes/) used, including the author's fixes and the steward's work; and the rest, such as the [Reeve](/legato/using/reeve/). |

Below them, group the usage by workflow, run, step, task, agent, role, model, repository, subscription, account, day or execution. Choose a row to break it down: a workflow into its runs, a run into its steps, a step into the agents that worked on it. Each choice becomes a filter you can remove.

A step is charged only for the requests its agent made while the step ran. An agent that stays running after its step (`keep_agent`, or a card's own agent) goes on with its card and role, but what it does next counts toward no step until another step gives it work.

A step keeps its name when its workflow changes, and the passes of a loop count as one step (`review/*/pass`). When a workflow changed in the range, the row lists each version by the day it was first used. A workflow that another one calls counts as the step that called it; turn on **Show called workflows on their own** to see its own steps.

Usage also shows on each workflow run's page, in **Agent info**, and on each review loop in **Shipping**.

## From the command line

```bash
legato usage report
legato usage report --group-by step --workflow ticket-to-merged-pr
legato usage report --group-by role --task LEG-731 --from 2026-11-01 --json
```

`--group-by` takes the same groups, each group is also a filter, and `--nested own` shows called workflows on their own and `--api-equivalent` adds that cost. The [Reeve](/legato/using/reeve/) can read the same report.

## How long it is kept

Each request is kept for 90 days, then only each day's sums, for a year. There, a range must be whole days. Change both in Settings › Usage.

Ask the Reeve to compare local coding and review for a repository and pull request. It counts recorded requests once and leaves ambiguous PR links out of that PR’s total. Only providers identified as local count towards known local tokens. API-equivalent amounts are estimates.
