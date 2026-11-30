---
title: Mission Control
description: Where every piece of work is, what is blocked, and what needs you, on one page of the web UI.
sidebar:
  order: 35
---

**Mission** is the first page in the web UI's navigation. It shows every [work item](/legato/reference/glossary/) (a card and everything tied to it: its runs, agents, pull requests and reviews) in one of five lanes. Legato works out where each one stands in one place, and the page shows what it found.

| Lane | What is in it |
| --- | --- |
| **Needs you** | What only you can do: answer a question, decide a plan, merge a pull request. Each row has one button, and they are ranked by how much other work they free, then by how long they have waited. |
| **Stalled** | Work that made no progress for too long. **Healing itself** says when Legato tries next. **Nudge** does the one thing that fits, such as telling the agent or running a paused step again. |
| **Blocked** | Work that waits for something else, grouped by what clears it. Work that waits for the blocked work is indented beneath it. |
| **Moving** | Work that goes on, with when it last moved. **slow** in amber says how long one of its threads has gone without progress, once half the time is over after which it counts as stalled. |
| **Done today** | What finished since midnight, newest first. |

The strip at the top counts each lane's rows and leads to it. The badge on **Mission** counts **Needs you**. Every title opens its card on the board.

## The buttons

**Merge** and **Review** open the pull request on GitHub; Legato never merges. The others open the page where you decide: the plan, the brief, the run, the agent. A row leaves by itself once what it asks for is done. There is nothing to dismiss.

## How current it is

The header says how many agents work, how much memory is free and the machine's load, when the states were last worked out, and when GitHub was last read.

- **Something is behind**, such as GitHub: a notice says since when. What rests on it is listed apart under **May need you**, with **Last known** and a **Check** button that opens it. The count is then a range, such as **1–4**, and the badge says **1+**.
- **Nothing needs you** is said only when nothing is behind. It also names what likely needs you next.
- **Legato stopped working out states**: everything shown is as it last was, and the buttons are off. **Try again** asks again.

## Not tied to any work

A run, review loop, agent or pull request that Legato cannot tie to a card is listed under **Not tied to any work**. **Choose a card** ties it to one. If Legato later finds another card for it, that card wins. An agent that is restarted needs its card chosen again.

At the foot, a link to the board counts the cards in Doing or Review with nothing running.

## On a phone

**Mission** is the first tab. The bell in its header opens the [needs-you sheet](/legato/using/attention/#the-needs-you-rail). While you are on this page, only an approval opens the sheet by itself.

On a wide screen the rail on the right is folded on this page until you open it, and Legato remembers that for this page alone.
