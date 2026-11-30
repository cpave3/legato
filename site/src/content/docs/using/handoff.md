---
title: Hand off tasks to a worker
description: Send a task from your main instance's web board to a worker instance, which starts an agent on it, and see the task away until it comes back.
sidebar:
  order: 35
---

:::caution[Not yet released]
Handoff is built but not yet in a release: it works in Legato built from its main branch, and the details can change.
:::

A handoff sends one of your tasks to a [worker instance](/legato/running/instances/): another Legato, such as an always-on VM, that works on it while your laptop sleeps or travels. The worker makes a card for the task and starts an agent on it at once. Your own board keeps the task, read-only, in an **Away** lane until it comes back.

Before you can hand anything off, pair a worker with this Legato. See [Main and worker instances](/legato/running/instances/#pair-a-main-instance-with-a-worker). When the desktop or Android app (or your browser) already knows the worker, choose it under **From this app** in Add a worker and agree; you type no address or words. Until a worker is paired, Settings › Connections › Workers explains handoff and the board has no Away lane.

## Hand off a task

1. On the web board, drag the task's card onto the **Away** lane, or onto its folded rail. You can also open the task's menu (choose `⋯` on its card, or right-click the card) and choose **Hand off…**, or select the card and choose **Hand off…** in the panel beside the board.
2. The **Hand off** form opens for that task. Dropping a card only opens the form: nothing is handed off until you send it.
3. Fill in the form (on a phone the options stack, and the form scrolls above the buttons):
   - **Worker**: the worker that takes the task. A worker that can't take handoffs, because it has no Legato [sandbox](/legato/security/sandbox/) or its board has no columns, is listed with the reason but cannot be chosen.
   - **Purpose**: **Make a change** (the agent pushes its branches and opens pull requests: drafts, unless the repository opens them [ready for review](#drafts-or-ready-for-review)) or **Find out** (the agent answers in the task's notes and pushes nothing).
   - **Start from**: **A new branch**, named `legato/<task ID>` and made from the repository's base branch (the `base_branch` you set for it on this Legato, else GitHub's default branch), or **A pushed branch**: work you began and pushed to GitHub. For a pushed branch, type its name in **Branch**. See [Start from a pushed branch](#start-from-a-pushed-branch).
   - **Repository**: one of the repositories in Settings › Repositories that has a GitHub name. With none, type its `owner/name`. Nothing is chosen for you: **Hand off** stays unavailable until you pick one, so a task never goes to the wrong repository because you forgot to change a default. The worker's GitHub access decides what it can clone: a repository it can't clone is listed as "vm-1 can't clone it" and cannot be chosen, and a repository only the worker names is offered as "on vm-1 only".
   - **Agent tool**: the tool the worker starts: the tools installed on the worker, its own default first. A worker too old to say lists this Legato's tools.
   - **Process**: what the worker does with the task, when it has [handoff workflows](/legato/using/workflows/#when-this-worker-accepts-a-handoff): its default first (or **Built-in process** when it has none for the purpose), then its other workflows that take the purpose, each with what it does. A worker with none, or too old for them, shows no **Process**: it runs its built-in process.
   - **Managed hooks**: the worker's [managed hooks](/legato/agent-tools/managed-hooks/) that the agent tool would get, each ticked. Untick one to start the agent without it. A find-out task gets none, and a worker too old for the choice shows none.

   Below the fields, the form warns of what your agents have here and the worker's agent would not: skills and MCP connections that are on here but not there ("Not on vm-1: skill pr, MCP connection linear"). It is a warning: you can still hand off.
4. Choose **Hand off**.

The task's title, description and notes travel to the worker, with the repository and the branch. Your agent's conversation never does.

The worker fetches the repository from GitHub before it clones it, so the agent starts from what you last pushed, even when its copy was fetched only minutes ago. If the fetch fails, the handoff fails with git's reason.

An API handoff can name a Claude `account` on the worker. Only its logical name travels: its directory and login stay on the worker. The worker refuses an account it does not have. Pending starts keep the accepted account, and a resumed author keeps its original conversation account.

The worker starts the agent in its sandbox, with its tool's own permission prompts off, and a brief that tells it to work alone, record its decisions in notes, and move the card to Done when it is through. See [On the worker](/legato/running/instances/#on-the-worker). A worker [handoff workflow](/legato/using/workflows/#when-this-worker-accepts-a-handoff) starts the same agent, and may do more around it.

### Start from a pushed branch

Choose **A pushed branch** to hand off work you have already begun. Push the branch to GitHub first: Legato never pushes for you.

The worker fetches its copy of the repository before it starts, then looks for the branch there. If GitHub does not have it, the handoff fails with "branch not on GitHub", and the Away lane says so. The worker never makes a new, empty branch of that name instead. The repository's default branch fails too: hand off a branch of your own.

The agent works on your branch. Its brief tells it that the branch already has commits: read them against the default branch first, then only add commits. It never rebases, amends or force-pushes the branch, and it reuses the branch's pull request if it has one. Any new branches it stacks on top of yours are named `legato/<task ID>-<a few words>`. To make a change, it may push your branch and its own, and open pull requests (drafts, unless the repository opens them [ready for review](#drafts-or-ready-for-review)), without asking.

### Hand off a task from Jira or Burnlite

A task imported from a ticket provider, such as [Jira](/legato/integrations/jira/) or [Burnlite](/legato/integrations/burnlite/), hands off like any other. Your main keeps its link to the provider and goes on syncing it while the task is away, and after it comes back. Legato on the worker never talks to the provider.

The worker's agent may claim, add notes to and close the ticket itself, if the worker gives it access to the provider (its own MCP connection, say; yours never crosses). It does so under your task's ID (`LEGATO_HOLDER`), so a claim your own agent made earlier is the same holder's. Without access, the ticket is read only for that run. If the provider moves the task while it is away, because its ticket was claimed or closed, the task comes home in the column the provider put it in, not the worker's.

On the worker, the card shows the task in two parts: **From Jira ACME-12 (read only)** (or **From Burnlite LEG-33 (read only)**), a copy of the ticket's text taken when you handed it off, then **Legato details**, the part you wrote in Legato. Only the Legato details can be edited there; the title is read-only too. The card names the provider it came from, and moving it changes nothing in the provider. The agent's brief gives it the same two parts. When the task comes back, only its Legato details come back: its title and its text stay the provider's.

### Drafts or ready for review

To make a change, the agent opens draft pull requests unless the worker's [`pull_requests` rules](/legato/reference/configuration/#pull-requests) say otherwise for the repository. Set them on the worker, in Settings › Repositories › Pull requests:

- **Ready for review**: the agent's brief says to open its pull requests ready for review, and it may do so from its own branches without asking.
- **The agent chooses**: the brief says to open each as a draft or ready for review, as it judges, and either is allowed.
- **As drafts**: the brief says drafts, and the worker refuses any other.

The rules are the worker's own, since the worker is where the agent pushes and opens pull requests. See [Pull requests: drafts or ready](/legato/security/credential-broker/#pull-requests-drafts-or-ready).

### When a handoff is refused

The form says why, in the words of the main or the worker, and nothing is handed off:

- **The task's agent runs here.** Stop it first: two agents never work on one task. The form says so before you send anything.
- **The worker did not answer.** Nothing was sent. Handing the task to the same worker again is safe: if the worker did get it, it does not make a second card.
- **The worker has no sandbox**, or **does not know the agent tool** you chose. Choose another worker or tool.
- **The worker cannot clone the repository**, for example because its GitHub credential cannot read it.
- **Update the worker**: the worker runs a Legato too old to take a handoff, or too old for what this one needs: a ticket's text, a start from a pushed branch, a base branch other than the default, or your review settings. The message names what it lacks ("vm-1 is too old for ticket: update it"), and nothing is sent. A plain task on a new branch still goes to an older worker, and so does what that worker's release already took (a ticket from v0.7.2, review settings from v0.9.0).
- **No such process**: the worker has no handoff workflow of that name, or the workflow takes only other purposes ("vm-1's workflow build takes only make-change handoffs, not find-out"). A worker too old for handoff workflows says to update it.
- **No branch name**: starting from a pushed branch needs the branch's name.
- **No key**: a task from a ticket provider that has no ticket key cannot be handed off.

## The Away lane

Once a worker is paired, the web board has an **Away** lane after its columns. A task you hand off leaves its column for the lane. While nothing is away, the lane is folded to a narrow rail, as an empty column is; a card dropped on the rail still opens the Hand off form, and the lane opens again as soon as a task is away. Click the rail, or press `z`, to open the empty columns and the lane. The lane has a group for each worker, with the worker's name, whether your main can reach it, **Open**, which opens the worker's own web UI, and a `⋯` menu with **Open on worker** and **Remove…**. A worker with nothing away says so.

The group's header says "pulled 2 min ago" while your main hears from the worker, "unreachable since 21:40" once it has been down for 30 seconds, or "no longer accepts this main; pair again" when the worker unpaired your main (pair it again from Settings › Connections › Workers).

Each task in a group is drawn as the same card as on the rest of the board:

- its header names the source and key and the worker it is on, such as **Burnlite · LEG-390 → vm-1**;
- its title and its pull requests, one line for one or a folded stack for several, as at home but without a button: the agent on the worker fixes them;
- a strip at its foot with its state, which changes as the worker works: **Starting** while the worker clones the repository and starts the agent; then what its agent is doing, **Running**, **Needs you** (it asks you something on the worker), **Idle**, **Agent ended**, or **Interrupted on worker** when a crash on the worker took the agent (resume it from the worker's Agents page); **Done** once the card is in the worker's Done column; or **Failed** with the reason. Beside it, the column the task left and when you handed it off ("from Doing · 09:00"). Your main shows **vm-1 unreachable since 21:40** while the worker is down, **Lost on vm-1** when the worker no longer has the task, and **vm-1 no longer accepts this main** when it unpaired your main; the card's edge turns red;
- under the strip, what you can do: **Return**, or **Take back**. **Recall…** is in the card's `⋯` and right-click menu (on a phone, a long press).

Select an away card, as any card, to see the task in the panel beside the board. The panel shows the state, the worker, the purpose, where the work started, the branch, the repository, the column it left, its pull requests, **Open on <worker>**, which opens the task on the worker's board, and **Session history on <worker>**, which opens the worker's [session history](/legato/using/agents/#session-history) of that task: its agents' past conversations are kept, and restored, on the worker. The description is marked read-only while away. In your main's own session history, a conversation whose task is away shows **Away on a worker**, with a link to the worker's history instead of **Restore**.

### While its pull requests are reviewed

On a worker that runs [review passes](/legato/using/review-passes/), a task is not done when its agent finishes: a reviewer reviews its pull requests first, and the agent works through what it finds. The card's strip then shows the review in place of the agent:

- **Review pass 2 · reviewing** while a reviewer works, or **Review pass 2 · waiting for a reviewer** while the worker's reviewers are busy;
- **Review pass 2 · author fixing**, with what is still open on the right (**3 blocking · 1 comment · 1 check**), while the agent answers the findings and comments;
- **Review approved · waiting for 2 checks** once a pass is clean but the pull requests' required checks are still running;
- **Review done · approved** once a pass is clean, the reviewer approved the pull requests and their required checks passed (with "1 check answered by reply" when the agent explained a failure, a flaky test say, instead of fixing it);
- **Review stuck after pass 3:** with why, in full, on an amber edge, when it needs you: the passes reached their limit, the reviewer could not review or ran out of time, or the agent could not be brought back.

The worker runs the review as a run of the built-in `review-loop` workflow, which it starts when it takes the task: comments and failing checks count from then on, the card in Done starts the first pass, and the run ends once the pull requests are approved. Recalling, dropping or returning the task cancels it, and nothing more is posted. On the worker the run is on the **Workflows** page, linked to the card.

Every check on the pull requests counts. A failing one goes to the agent like a review comment, unless the base branch fails it too (then it is only noted), with its summary and a link; the agent fixes it on a new commit or replies. Reviews do not wait for the checks; only the task's done does.

The panel links to Legato's latest review of each pull request. When the review is stuck, the card, its panel and its Attention item offer **Return as is**, **Run another pass** (one more pass past the limit, or another try), **Message the author** (your words reach the agent on the worker, marked as from you) and **Recall** (on the card, in its menu). They are offered only while the worker can be reached: an unreachable worker's task offers only **Take back**.

When you hand off a task to such a worker, the Hand off form has a **Review passes** section: turn them off for this task, or choose another reviewer, tier or model, skill, or number of passes. It starts at the worker's own settings, and the worker refuses a choice it cannot meet before it takes the task. While a review runs, **Return** is not offered: recall the task to bring it back now. A stuck review can be returned as it is.

## Pull requests while away

Your main follows an away task's pull requests itself, with its own GitHub access, as it does for every task (see [GitHub](/legato/integrations/github/)). The worker tells your main which branches its agent pushed, in stack order. When a new branch shows up, your main looks for its pull request at once; after that, the pull request is refreshed with the others on every poll.

The task panel lists each pull request in stack order: its number (which opens it on GitHub), whether it is a draft or ready for review, its checks and its review. A branch whose pull request your main has not found yet says "no PR yet".

Attention treats them as it treats any pull request: a draft raises nothing, and a pull request marked ready that failed CI or has changes requested is a merge blocker. Its **Open task** selects the task in the Away lane.

When the task comes back, its pull requests stay as they are: your main already tracks them.

## Bring a task home

When the worker is done with a task, **return** it. Its card in the Away lane, and its panel, then offer **Return**; each worker's group offers **Return all done (N)**, which returns every task done there in one go. A task comes back with:

- its title and description as they are on the worker, if they were edited there (for a task from Jira or Burnlite, its Legato details only);
- the notes written on the worker, headed "From the worker" (your own notes stay as they were, and none comes back twice);
- the repository, and the branches its agent pushed, in the order of the Staccato stack it built, with their pull requests.

A reviewed task also comes back with a note summing up its review: the passes, Legato's reviews and any items left open.

It lands in your column with the same name as its column on the worker (usually Done), or else in the column it left. It is no longer away: you can edit it, move it and start an agent on it again. On the worker, its agent stops and its card is archived; the worker's copy of the repository is cleaned up later.

To bring a task back before it is done, **recall** it. Recall is offered in any state, and is the only way back for a handoff that **Failed**: fix the cause, then hand the task off again. A recall brings back whatever exists so far and adds a note naming the worker and the state, for example "Recalled from vm-1, where its agent was working." When the task's agent may still be at work, the board asks you to confirm first, since recalling stops it.

Return and recall are safe to repeat. If the connection drops halfway, your main finishes the return by itself the next time it hears from the worker, and nothing comes back twice. A return to a worker that does not answer fails on the spot and marks the worker unreachable; the task stays away, and trying again later is safe. A task the worker lost cannot be returned or recalled: take it back.

A task you hand off again after it came back is a new handoff, with a new card on the worker.

### Take a task back

When the worker cannot bring a task back, **take it back** without its results. **Take back** is offered on its card, and in its panel, when the task is **Unreachable**, **Lost on worker** or **Not accepted**, and never while the worker can still return or recall it. The board asks you to confirm first, and your main never does it by itself.

The task leaves the Away lane for the column it left, with a note saying it was taken back from the worker without its results, and why, and what your main last heard of its review. The notes, branches and edits made on the worker stay there. Pull requests your main already follows stay on the task.

Your main then tells the worker to **drop** the task the next time it reaches it, for as long as the worker stays paired: the worker stops the task's agent and archives its card with a note that your main took it back.

## Remove a worker

To stop using a worker, choose **Remove** under Settings › Connections › Workers, or **Remove…** in its group's `⋯` menu on the board. It first says how many of your tasks are away there ("vm-1 holds 2 away tasks"). Removing it then:

1. recalls each task it can, with its results so far;
2. takes back the rest without results: those the worker lost, and all of them once the worker does not answer;
3. forgets the worker: it leaves Settings and the Away lane, and nothing more can be handed to it;
4. tells the worker to unpair your main, which ends your main's access there.

If the worker cannot be reached, your main keeps its address and token, hidden, for up to 30 days, only to tell it to drop the tasks taken back and to unpair your main when it comes back. After 30 days your main forgets it entirely; unpair your main on the worker yourself if it ever comes back.

## Unpair a main on the worker

On the worker, **Unpair** under Settings › Connections › Main instances first says how many handoffs that main has open there ("workstation has 2 open handoffs here"). Unpairing revokes the main's token at once and closes its handoffs. Their cards stay on the worker as ordinary cards, their agents still running, each with a note that the main was unpaired: you can archive or delete them there like any other card. The main shows its tasks as **Not accepted**, and you can take them back there.

## Staying up to date

Your main keeps a connection open to each worker that holds tasks of yours, and hears of each change as it happens: you never refresh by hand. When your laptop wakes or the network comes back, it reconnects by itself, waiting a little longer after each failed try (up to a minute), and catches up on everything at once. A short drop, such as a Wi-Fi switch or the worker updating, shows nothing; the tasks are marked unreachable only after 30 seconds. A handoff to a worker that does not answer marks it unreachable at once.

**Sync providers** on the web board (or `r` in the TUI) also reconnects to every worker and pulls its tasks.

Your main never takes a task back by itself. A task the worker lost, or one on a worker that is unreachable or no longer accepts your main, stays in the lane until you take it back. Once a worker has been unreachable for 15 minutes, or no longer accepts your main, Attention says so; see [Attention and notifications](#attention-and-notifications).

Settings › Connections › Workers shows when each worker was last pulled. On the worker, Settings › Connections › Main instances shows when each main last pulled and how many of its handoffs are open there.

## Attention and notifications

Your main raises [Attention](/legato/using/attention/) only when a task needs something that only your main can do, and notifies your phone only about what the worker cannot tell you itself:

| What happened | Attention item | Section | Actions | Phone |
| --- | --- | --- | --- | --- |
| A task is **Done** on the worker | "Fix it is done on vm-1", one per task | Ready for review | **Return**, **Open on vm-1** | No: the worker's own notification says its agent finished |
| A handoff **Failed** | "Handing Fix it to vm-1 failed", with the reason | Needs intervention | **Recall**, **Open on vm-1** | Yes |
| A task is **Lost on worker** | "Fix it is lost on vm-1" | Needs intervention | **Take back**, after you confirm | Yes |
| A worker **no longer accepts this main** | "vm-1 no longer accepts this main", one per worker | Needs intervention | **Pair again**, which opens Settings › Connections › Workers | Yes |
| A worker has been **unreachable for 15 minutes** | "vm-1 unreachable since 21:40, 2 away tasks", one per worker | Needs intervention | **Open Settings › Connections › Workers** | Yes, once for each outage |
| A task's agent **needs you** | None: the lane's pill only | | | No: the worker notifies you |

Each item about a task also has **Open task**, which selects it in the Away lane. An item goes away by itself when its state is gone (the worker shows the task working again, or answers again) or when the task comes back: returned, recalled or taken back. Dismissing an item hides it in that state only; if the state changes and comes back, so does the item.

The TUI lists these items under `I`, and `legato attention list` lists them too, but return, recall and take back are done in the web UI. The phone notifications go through ntfy (see [Notifications](/legato/integrations/notifications/#away-tasks)); tapping one opens the task, or Settings › Connections › Workers, in your browser. To turn them off, set `notifications.handoff: false`. When the TUI and `legato serve` run on one database, your phone hears of each state once.

## While a task is away

The task changes only on the worker until it comes back. On your main, you cannot edit it, move it, delete it, start an agent on it or hand it off again: the web UI hides those controls, and the TUI and the `legato` command refuse them and name the worker. You can still add notes; they stay on your main.

To talk to the task's agent, open the task on the worker with **Open on <worker>**, in its web UI or the phone app.

The TUI shows away tasks in their columns.

## On a phone

On a phone, the board has an **Away** section above its columns while any task is away. Each worker that holds away tasks has one line, such as "vm-1 · 6 away · 2 done", with **Return all done (N)** when some are done. Tap the line to see its tasks: each is the same card as in the Away lane, with the same **Return** and **Take back**; long-press it for **Recall…**. Tap a card to open the task's details. Tap the line again to fold it.
