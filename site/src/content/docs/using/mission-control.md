---
title: Mission
description: Where every piece of work is, what is blocked, and what needs you, on one page of the web UI.
sidebar:
  order: 35
---

**Mission** is the first page in the web UI's navigation. It shows every [work item](/legato/reference/glossary/) (a card and everything tied to it: its runs, agents, pull requests and reviews) in one of five lanes. Legato works out where each one stands in one place, and the page shows what it found.

| Lane | What is in it |
| --- | --- |
| **Needs you** | What only you can do: answer a question, decide a plan, merge a pull request. Each row has one button, ranked by how much other work it frees (with an inline **Unblocks** chip when it does), then by how long it has waited. Expand a row's chevron to inspect its live agent (**Go to agent**), PR checks and conditions inline. |
| **Stalled** | Work that made no progress for too long. **Legato · healing** says when Legato tries next. **Nudge** does the one thing that fits, such as telling the agent or running a paused step again. |
| **Blocked** | Work that waits for something else, grouped by what clears it (shown as a tab whenever anything is blocked). Work that waits for the blocked work is indented beneath it. |
| **Moving** | Work that goes on, with when it last moved. **slow** in amber says how long one of its threads has gone without progress, once half the time is over after which it counts as stalled. |
| **Done today** | What finished since midnight, newest first. |

The tabs under the header count each lane and keep one lane in focus at a time (`?lane=`). The badge on **Mission** counts **Needs you**. Every title opens [that work's own page](#one-piece-of-work).

## The buttons

Every button reads first: Legato checks that the row still holds. If it does not, the row moves and a line above the lanes says why, such as "#511 changed: checks running". If it cannot be checked, the row says that and nothing happens.

- **Merge** and **Review** open the pull request on GitHub. Legato never merges. The row then says **Waiting for GitHub**, and GitHub is read every 15 seconds for 5 minutes. **Open again** takes you back there.
- **Decide** offers the choices in place: another review pass, a message to the author, ending a review, a gate's options, or what can be done about stalled work. What ends something asks first.
- **Answer** takes an agent's question in place. An approval that needs a signature opens the tray.
- **Open plan**, **Work through brief** and **Bring home** open the page where you do that.
- **Check** reads a row that is **Last known**. It moves, or becomes a normal row.

A row never leaves because you pressed something. It leaves when what it asks for is done, and shows on your other devices what was pressed. After 10 minutes without a change it is as it was. There is nothing to dismiss. The same decisions are in [Attention](/legato/using/attention/#decisions), the rail on the right: what you do in one place shows in the other.

**Park…**, on the work's own page and under **Decide**, is the other way out. Give a reason, and Legato lists the runs, reviews, agents and requests it would stop. Confirm the list to stop them. The card stays where it is.

## One piece of work

A title opens the page of that work: everything tied to it, and why it is where it is. **Open in Mission** on a card, and **Mission Control** in an agent's Related work, lead there too.

- **At the top**: its state and for how long, what it unblocks, and as of when. If it needs you, what to decide, the facts behind that, and the choices. They work as [on the page](#the-buttons), and **Park…** is beside them. Other things to decide are listed beneath. Work that stalled has **Nudge** here; work that is blocked links to what it waits for.
- **The strip** shows where the work has been and what is ahead: built, each run of review passes, re-entries after an approval, the brief, and the merge. Dashed stages are ahead, with what each waits on.
- **Review loop** lists each pass with its verdict and one line. **Pull requests and CI** says where each pull request stands, and as of when. A review that also covers another card's pull requests says so.
- **Links** says what the work frees and what it waits for. **Add a wait** declares one more: a pull request to merge, a ticket to close, or another card's work to run here. **Clear** takes a declared one away. Both show on the other work's page at once.
- **Agents**, **Workflow runs**, **Card**, **Review brief**, **Attention**, **Cost** and **State history** follow. The cost is the [token usage](/legato/using/token-usage/) of the work's agents, or **Not measured**. The history has each change of state with its cause.
- **Why this state** has the rule that decided the state, and every fact it was read from.

On a phone the sections after **Agents** are rows that open.

## How current it is

The header says when the page last read the work, with **Refresh**. A compact footer bar beneath the active tab shows how many agents work, how much memory is free and the machine's load, when the states were last worked out, when GitHub was last read, and a link to the board for any cards in Doing or Review with nothing running.

- **Something is behind**, such as GitHub: a notice says since when. What rests on it is listed apart under **May need you**, with **Last known** and a **Check** button that reads it now. The count is then a range, such as **1–4**, and the badge says **1+**.
- **Nothing needs you** is said only when nothing is behind. It also names what likely needs you next.
- **Legato stopped working out states**: everything shown is as it last was, and the buttons are off. **Try again** asks again.

## Untied threads

A run, review loop, agent or pull request that Legato cannot tie to a card lives in the **Untied** tab (shown whenever any untied threads exist), with kind filters when more than one kind is present. **Choose a card** ties it to one. If Legato later finds another card for it, that card wins. An agent that is restarted needs its card chosen again. One whose card is archived says so, and none is chosen for it. What waits for you among them is an alert in Attention.

## On a phone

**Mission** is the first tab. The bell in its header opens the [Attention sheet](/legato/using/attention/#the-rail). On any page, **More › Attention** opens the same sheet. New approvals update the count without opening it.

On a wide screen the rail on the right is folded on this page until you open it, and Legato remembers that for this page alone.
