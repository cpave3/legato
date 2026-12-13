---
title: Review tours
description: Read an agent's change as a guided tour of chapters and notes, ask it questions, and flag what must change.
sidebar:
  order: 60
---

A review tour is an agent's change set out for you to read. The agent groups the diff into chapters in a sensible reading order, explains each one, and marks the parts that carry risk. You read the tour in the web UI or the TUI, ask the agent about any step or any lines, flag changes you want, and mark the review complete. Use a review tour when an agent has made a change you need to understand before you merge it.

A review tour is not the same as a [plan](/legato/using/plans/), which you agree before the work starts. When you use both, the review shows the plan the work was meant to follow.

This is separate from [review passes](/legato/using/review-passes/), where a second agent posts GitHub reviews and an author fixes findings. A tour's findings and numbered passes belong to your reading of the change; they are not a review loop's findings or passes. Completing a tour does not approve a pull request, mark it ready, or start the steward. A line such as "18 files in this pull request: 6 changed since pass 2, all read; 2 skimmed (lockfile)." on a GitHub review is a review pass's coverage line, not a tour's: see [The coverage line on a review](/legato/using/review-passes/#the-coverage-line-on-a-review). Likewise a review whose summary is split under directory headings comes from a review pass split into [review parts](/legato/using/review-passes/#review-parts), not from a tour's chapters. What a review pass gives its reviewer is chosen by its review preset: the built-in `scoped` preset lists the change's files and its size for the reviewer and adds that coverage line, where the default, `legato-v1`, does neither. See [Tuning one loop](/legato/using/review-passes/#tuning-one-loop) for how to choose it. To compare the two on past pull requests of Legato's own repository, run its `review-presets` eval from a checkout of it: `legato eval run review-presets` (see [Comparing review presets](/legato/using/evals/#comparing-review-presets)).

A shadow eval can also try other presets on your own review loops without changing them: each pass gets a shadow pass under the other preset, which posts nothing. The loop's run page then shows a **Shadow reviews** section, each pass's real review beside its shadow passes with their verdicts, blocking findings, tokens, wall time and prompt size, and their findings lined up where they fall on the same lines. See [Shadow reviews](/legato/using/evals/#shadow-reviews).

## Turning reviews off

By default Legato tells agents to make a review tour and a handoff packet at the end of their work. To stop that, set this in `config.yaml`:

```yaml
agents:
  reviews: false
```

Agents started after that are told to skip review tours and handoff packets unless you ask for a review. The review pages and the `legato review` commands still work, so you can still ask an agent for a tour. To give agents a different end-of-work step for one repository, add [guidance for that repository](/legato/using/agents/#guidance-for-a-repository).

## How a tour is built

Legato starts a tour by itself. When an agent starts in a Git repository, Legato records the commit it starts from. From then on, every commit the agent makes, and any uncommitted work, becomes a step of the tour for that task.

The agent then shapes the tour with `legato review` commands:

1. It makes ordinary commits with useful messages.
2. It groups the diff into **chapters**. A chapter can take hunks from several files and commits, and carries a title, a narration in Markdown, and an optional risk (`low`, `medium`, `high` or `unsure`):

   ```bash
   legato review chapter "Validate the search query" --narration-file narration.md \
     --include internal/service/search.go:2 --include web/src/Search.tsx:1 --risk high
   ```

3. It adds **notes** to single hunks or lines that need local context:

   ```bash
   legato review annotate "Empty queries return early" --file internal/service/search.go --hunk 2
   ```

   A note attaches to the newest commit unless the agent names one, and `--lines` narrows it to lines of the hunk. Notes stay attached when unrelated lines move.

4. When the work is tested, it marks the tour ready:

   ```bash
   legato review ready "Search the board by title"
   ```

`ready` records the commit the tour covers. Any hunk that no chapter includes goes into a chapter named **Remaining changes**, so nothing in the diff is left out. If the agent wrote no chapters, you read the tour commit by commit, with uncommitted work as a step named **Uncommitted changes**.

Narration can show image files, such as a screen before and after the change, with the same rules as a plan's images (see [Plans](/legato/using/plans/#image-files)). An image path is absolute, or relative to the narration file's folder.

A task can have more than one tour: the agent names each with `--name`, for example one per feature. The [CLI reference](/legato/reference/cli/) lists every `legato review` command.

:::tip
Agents learn these commands from `legato help` and `legato review --help`. A skill or a prompt that tells your agent to build a tour for each change makes tours consistent.
:::

## When a tour needs you

When the agent marks a tour ready:

- the board card's agent strip shows **ready for review** while the agent is idle;
- the tour is listed for information in [Attention](/legato/using/attention/)'s list of every item;
- it appears in the review queue.

## Reading a tour in the web UI

Open **Review** in the navigation, or go to `/review`, and choose a tour. On a wide screen the page shows the tour's steps on the left, the selected step's diff in the middle, and the questions and answers on the right. On a phone the steps and the Q&A open as panels.

- **Steps.** Each chapter shows its title, risk and narration above its diff. Notes appear with the hunks they belong to.
- **Viewed.** Each hunk has a **Viewed** box that folds it away. **Mark step reviewed** marks the whole step.
- **Ask a question.** Use **Ask question** to ask about the step. To ask about particular lines, drag across the line numbers in the diff, or click one line and then another in the same hunk. Your question is sent to the agent with those lines. Ctrl+Enter (Cmd+Enter on a Mac) sends it.
- **Answers.** The agent answers with `legato review answer`. The answer appears in the Q&A pane as soon as it is stored. Asking the latest question again replaces its answer.
- **Flag change.** Flag a chapter, or the lines you selected, as a change you require. This records a finding.
- **Complete review.** Marks every step reviewed. If the agent commits more work later, the new steps come back to the queue next to the chapters you already read.
- **Plan context.** When the task has an approved or completed plan, the tour shows the plan as it was when the review started.

On the queue page, **Select** (or `X` on a row) picks entries to remove, for example stale tours; **Remove from the queue** lists what removing does to each before you confirm. Removing a tour deletes it and its comments, but does not touch the task, the repository, the worktree or Git history. A [review brief](#the-review-brief-in-the-queue) selected with them only leaves the queue, and one whose loop waits on it is listed as staying. `J` and `K` move between rows and Enter opens one. Tours an agent is still writing are folded at the foot under **Tours still being written**. With nothing to review, the page says **Nothing to review** and offers **Open Shipping**, which lists the review loops still running. A tour or a brief opens under the same **Review** title, with its name below it and **All reviews** back to the list.

The **Handoff** view of a tour shows a [review handoff](/legato/using/review-handoff/), when the agent wrote one: a briefing on the change's behaviour, decisions and evidence.

## Reading a tour in the TUI

Press `V` on the board to open the review queue. Select a tour with `j` and `k` and open it with Enter.

| Key | Action |
| --- | --- |
| `j`, `k` | Select the next or previous step |
| `d`, `u` (or Ctrl+D, Ctrl+U) | Scroll the diff down or up |
| `g`, `G` | Jump to the top or bottom of the diff |
| Space | Mark the step reviewed, or not |
| `a` | Ask a question |
| `c` | Complete the review |
| `x` | Delete the review (confirm with `y`) |
| Esc, `q` | Back to the queue |

In the queue, `r` refreshes the list and `x` deletes the selected tour. The TUI draws narration as Markdown and shows an image as its alt text. A tour with a review brief lists its items above the steps, each with its kind, title and why; acknowledge, ask about or flag them in the web UI.

A review brief's row reads `BRIEF PR #12: 3 things need you`. Enter opens it: the items above the changes of the loop's pull requests. `j`/`k`, `d`/`u` and `g`/`G` scroll, `c` completes the brief (with items still open it asks, and `y` acknowledges them) and `x` removes it from the queue (confirm with `y`); Esc goes back.

## The review brief in the queue

When a review loop wrote a [review brief](/legato/using/review-passes/#the-review-brief), the brief is a review queue entry of its own, marked **Review brief**, with what it asks: "2 things need you", or **Nothing needs you** when the briefer found nothing, so you still see that the review happened. The task needs no review tour: with `agents.reviews` off, agents never mark a tour ready, and the brief is the review. A tour the agent started capturing but never marked ready neither hides the brief nor adds an entry.

Open it, and the page opens on **Brief**. The header names the loop's pull requests with where each stands, and a bar shows how many items need you, wait on the agent, or are settled. Each item leads with its severity, kind and state, the title, **Why it needs you**, what changed since you last settled it, the briefer's **Recommendation** and the **Check**. Under **Evidence** each anchor is one line, its file and lines linking to GitHub at the approved head; open it to read the lines. Items fall in groups: **Needs you**, **Waiting on the agent**, **Settled** (one line each, with **Change** to open one again) and, folded, **Already resolved**. On a wide screen an index beside the items jumps to any of them. **Changes** shows what the loop's pull requests change at the heads the brief was written for, each pull request on its own (a stacked one against the one below it), read from the loop's clone or, once that is gone, the repository cache.

**Complete review** takes the entry out of the queue; the line under it says what it will do. With items you have neither acknowledged nor flagged, it lists them first: **Acknowledge N and complete** records each as acknowledged and the gate goes on; **Keep reviewing** changes nothing. **Remove from the queue**, in the ⋯ menu with **Export as Markdown** and **Post to the pull requests**, takes the entry out with no outcome, but a brief whose open loop waits on an item (`human_gate: ready`) stays in the queue, where you can act on it. The brief and its loop stay either way, so Reports and posting still read it, and a later brief of the loop comes back as the same entry. A merged or closed loop's brief stays in the queue until you complete or remove it. A brief that needs nothing has **Complete** on its queue row too.

The queue falls in three groups:

- **Needs you**: a brief with items you have not acted on, or with an answer from the agent to read, and a tour with steps to review. The entry whose most severe item is highest comes first (high, then medium, then low), and among equals the one that has waited longest, so nothing sinks under newer work.
- **Waiting on the agent**: a brief whose only open items are questions the agent has not answered yet. Newest first.
- **Nothing needs you**: everything else, such as a brief you have worked through or one with nothing in it. Newest first.

Each entry says how its items stand: how many need you, how many the agent answered, how many wait on it, and how many you settled, with its most severe open item. A brief whose loop has an agent author also says what that agent is doing. The **Review** badge in the navigation counts only the entries that need you.

When you complete or remove an entry, you can **Undo** it: the entry comes back. Undo does not take back the acknowledgements a completion recorded.

When the task's tour is ready in the queue (with `agents.reviews` on), the tour carries the brief instead: it opens on **Brief**, the steps and diff stay one tab away under **Remaining changes**, and the brief has no entry of its own. Once every step of the tour is reviewed, the brief gets its own entry again. On each item, in either place:

- **Acknowledge** (`A`): you looked, and it stands. One click, with **Undo**; you can also change it to a question or a flag while the brief is current. An acknowledgement carried over from an earlier brief stays.
- **Ask the agent** (`Q`): a composer of its own takes your question to the agent that wrote the change (the loop's author), which answers with `legato review answer <item-id>`. Questions and answers read as a thread under the item: who and when, the newest answer marked **New answer**, earlier exchanges folded, answers drawn as Markdown with tables and code. Under a question still waiting, the item says whether it reached the agent or is queued until the agent starts. The thread stays with the item in a later brief. A loop whose author is a person takes no question: **Ask on GitHub** opens the pull request.
- **Flag a change** (`F`): a composer of its own takes what should change. The item goes back to the review loop as a blocking finding: the author is told, fixes or answers it, a pass reviews that, the loop confirms it at GitHub's heads, and a new brief lists what changed. legato-reviews' approval on GitHub stands until the author pushes. A loop that has ended takes no flag: request a follow-up plan instead.

`J` and `K` move between the items still open, and the keys act on the one in focus.

An item can carry the briefer's **recommendation**: what it suggests you do. A question or a flag cannot be undone, since it has already gone to the agent or the loop.

A later brief marks each item new, changed or unchanged. Legato decides by what the item is about (the lines it points at, and whether its severity went up), not by how the briefer worded it this time. An unchanged item you acknowledged keeps your acknowledgement and note and is folded under **Already resolved**, with the revision you acknowledged it in; it needs nothing more, and you can still ask about or flag it, which records a new outcome. A changed item starts open again and says what you did with it before, such as "You acknowledged this in revision 2: “fine for now”. It has changed since." Items the latest change resolved are folded under **Resolved since the last brief**. **Post to PR** posts the brief to the pull requests as the reviewer App, one comment each (stack-wide items on the top one), and posting again updates the same comments; `review_passes.brief_post` posts each brief as soon as it is written. **Export** downloads it as Markdown. The TUI lists the items above the steps or the changes; act on them in the web UI. Reports counts the items by kind and what you did with them, so a kind you only ever acknowledge shows up.

## Findings and follow-up plans

A finding is a change you require, attached to a chapter or to lines. Findings are kept apart from questions and answers.

When you choose **Request follow-up plan**, Legato records the request and then tells the task's agent. The request is kept if the agent is not running. The agent answers with an ordinary [plan](/legato/using/plans/), linked to the review:

```bash
legato plan submit <bundle> --review-pass <pass-id> --finding <finding-id>
```

You approve that plan as you approve any other. When the agent completes it, its findings are resolved and the review starts a new **pass**: a fresh round of chapters, numbered, with the completed plan as its context. Earlier passes stay on the page under their numbers, so you can see each round.

## Regenerating a tour

When a tour is badly organised, choose **Regenerate review** and tell the agent what to change, for example "Focus on API compatibility, reduce chapter size". The agent rebuilds the current pass from the same starting commit. An agent can do the same:

```bash
legato review restart --feedback "Focus on error handling"
```

Regenerating replaces the current pass. A follow-up plan, by contrast, keeps the earlier pass and adds a new one.

`legato review discard` removes a tour completely, as **Delete review** does. Neither touches the repository.

## Review briefings on the branch

Some agents write a review briefing for the pull request a branch will become: HTML pages under `.review/<branch-slug>/`, committed with the branch. On GitHub, the PR Review Briefings browser extension shows them. Legato shows them earlier, before the pull request exists.

In the web UI, open the agent and its **Artifacts** panel. Each page of the briefing is a tab after the agent's artifacts, with the branch's own folder first. Legato finds the pages that the branch adds or changes compared with `origin/HEAD` (else `main`, else `master`), committed or not. It reads the list again every 15 seconds and when the window gets the focus. A new or changed page marks the **Artifacts** switch, but never opens the panel by itself.

## Sharing a review on GitHub

Review tours do not post reviews to GitHub. [Review passes](/legato/using/review-passes/) do, through a separate reviewer App. To share an agent's explanation of a change, have it write a [review handoff](/legato/using/review-handoff/) and export it as Markdown for a pull request description or comment. GitHub remains the place for the discussion and the verdict.

## Task history

A task's detail panel in the web UI lists all its plans and review tours, including completed, rejected and superseded ones, and how they link to each other. The plan and review queues show only the work that needs you.

Internals (the tour model, passes and lineage, the API) are in [docs/ai/reviews.md](https://github.com/cpave3/legato/blob/main/docs/ai/reviews.md) on GitHub.
