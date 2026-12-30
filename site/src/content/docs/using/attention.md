---
title: Attention and approvals
description: What agents ask, the decisions of your work and alerts in one list, and the requests from agents that wait for your decision.
sidebar:
  order: 40
---

Attention is one list of what Legato has for you: what an agent waits for your word on now, the decisions of your work, and alerts. Approvals are the requests from agents that wait for your answer, such as "may I run this command?". Attention is the rail on the right of every page of the web UI, and you can answer from wherever you are.

## Attention

**Needs you** on [Mission Control](/legato/using/mission-control/) is the one place that says what your work needs from you. Attention lists the same decisions, beside what agents ask and alerts. A decision in Attention and its row on Mission Control are one thing: decide it in either place, and it leaves both.

Attention has one order, the same everywhere:

1. **Asked now**: approvals, questions and actions an agent waits on.
2. **Decisions** of your work, as Mission Control ranks them: what frees most first, then the oldest. Those that are **Last known** come after.
3. **Alerts**: what to know of at once.
4. The rest that waits for you: workflow triggers, Argus, a Reeve that wants to talk.
5. **For information**: everything else, in the list of every item only.

### Decisions

Each piece of work has one entry, its leading decision: an agent's question, a plan, a review brief, a gate or a manual step, a review that stopped, a pull request to merge or to review, a card to bring home from a worker, work that stalled, or pieces of work that wait for each other. Its title opens [that work's page](/legato/using/mission-control/#one-piece-of-work), and its button does what the button on Mission Control does: it reads first, and says what it waits for after you press it. While Legato works out no states, the buttons are off.

A decision has no **Dismiss**. It goes when it is made or no longer needed, or when you **Park** the work. A question you don't want to answer has **Don't answer**.

:::note[After the upgrade to this version]
Attention's own items for plans, pull requests, agents and workflows are gone, and decisions took their place. A decision you had dismissed comes back if it is still true.
:::

### Alerts

A security incident, approval devices that were reset, a worker that cannot be reached or no longer accepts your main, a restart that was rolled back, an agent's SSH agent that stopped working, [Obsidian Sync run by Legato](/legato/using/knowledge/#legato-runs-obsidian-sync) that needs you, and work that waits and is **tied to no card**: a run at a gate or a paused step, a review that stopped, an agent asking at its prompt, a plan, a brief, or a handoff that ended. Choose its card on Mission Control, and it becomes a decision. A thread whose card is archived says so, and has no card to choose: open it from the alert. A review's steward that you hold raises nothing. You can dismiss an alert.

### Everything else

| Source | What it lists |
| --- | --- |
| Reviews | A review tour marked ready that still has changes you have not reviewed. For information. See [Reviews](/legato/using/reviews/). |
| Pull requests not reviewed | A task you worked on here (not handed off) reached Done or the Review column with open pull requests, and no review loop reviews them. A pull request that a review loop is working on, or that Legato's latest review approved at its current head, is left out. **Start review passes** starts one [review loop](/legato/using/review-passes/#an-agent-as-the-author) on the whole stack, with Legato's built-in `review-loop` workflow. The task's agent is the author, asked to fix what the loop finds, only when Legato's author App opened the pull requests (as it does for an agent working through Legato); a pull request you or a coworker opened is reviewed as a person's. When some of the stack is approved already, it reviews the bottom pull request that is not, alone, and the item comes back for the rest when that loop ends. When a review loop has started on one of the pull requests since the item appeared, whatever started it, the button opens that loop instead of starting another. With review passes off, the item says so. Dismiss it and it comes back when someone pushes to one of them. |
| Workflow triggers | A trigger needs input or confirmation, failed, or was stopped to prevent a loop (**Run anyway**, **Pause trigger**). |
| Argus | [Argus](/legato/integrations/argus/) has an open case on one of your pull requests. It waits for you when the case needs you; otherwise it is for information. |
| Usage profiles | Defaults switched to another [usage profile](/legato/using/usage/#profiles-and-rules), including a switch back. This is information, not a change to running agents. **Open Usage** shows why; the pin action opens the controls to keep a profile. |
| Settings | You changed settings that take effect only when Legato restarts. **Restart Legato** restarts it. |
| Moving settings | Once, after the upgrade: settings set in `config.yaml` that can move into the database, so they can be changed from Settings. **Choose what to move** opens the list. |
| Engrams | An agent was asked to start as an [engram](/legato/agent-tools/engrams/), and the engram did not boot, so the agent runs as a normal session. The item says why, and goes when the agent ends. For the Reeve, the item is **The Reeve's engram did not boot** and leads to its engram in Settings. |
| Managed hooks | A [managed hook](/legato/agent-tools/managed-hooks/) could not do its job for an agent: its stop gate gave up after blocking as often as Legato allows, it failed or ran out of time three times in one session, it never answered a stop in time, or it was off at the start because something it requires, or a resource it names, was missing (that item goes once it is there, or the agent ends). The item names the hook and the agent and never says the work is fine; **Open agent** opens it. A dismissed item comes back for a later turn. Items go after seven days. |
| Updates | A new release of Legato is ready to install, or an install failed. The TUI's list leaves it out. See [Updates](/legato/running/updates/). |
| CodeEval | With `codeeval.updates` set to `ask`, a new [CodeEval](/legato/agent-tools/codeeval/) release is out for the CodeEval Legato manages (**Update CodeEval**); or installing a release failed and Legato stayed on the version it had (**Try again**). Both lead to **Settings › Agents › CodeEval**. |
| Integrations | In the last 7 days, a request from Argus did not reach an agent, a reply never reached Argus, or Argus refused the connection. |
| Burnlite access | The [Burnlite connection](/legato/integrations/burnlite/#access-burnlite-granted) reads only: Burnlite granted no `write:tasks`, so workflows cannot write tickets. It leads to **Settings › Board and tickets › Burnlite**, where **Connect again** fixes it. |
| Agents' items | An agent posted something for you with its [`for_operator` tool](/legato/agent-tools/mcp-tools/): an action only you can do, a question, finished work to look at, or anything else you must see. See [Operator items](#operator-items). |

An agent that asked the Reeve is not your concern, however long the Reeve takes: what it asks is the Reeve's to answer, and the Reeve is reminded. It is yours only when it asks you itself.

Some things are never a decision: a draft pull request; CI that is still running; a pull request that cannot merge yet; an agent that is idle or was interrupted; a run that failed. Where they stand is on Mission Control, the card and the run. A stall becomes a decision only when two nudges did not move it, or nothing can.

### Operator items

An agent often finishes its turn while it still needs you: to type a slash command, test a build in a browser, merge a pull request, answer a question it asked in plain words, or look at what it built. An idle agent raises nothing by itself, so agents are given a tool, `for_operator`, to say so. Each such item names its kind (Action, Question, Done or Other), what is needed, and what it blocks. **Open agent** takes you to the agent.

You can act on an item without opening the agent. **Copy** copies the command or slash command it gives, and **Open** opens a link. **Done** closes the item and tells the agent you did it. A question has a button for each answer it offers and a box for your own; your answer reaches the agent as your message, so it closes the agent's other items too.

An agent that posts the same title again updates its item, which comes back if you had dismissed it. Items raise no notification. An agent's items go away:

- when you next type to that agent, in its terminal or from Legato (a slash command and a macro count; messages from other agents, the Reeve and Legato itself do not). A Chimera agent's items close only on a message sent through Legato, since Chimera does not say what was typed in its own terminal.
- when the agent clears them because they no longer apply.
- when the agent ends. An agent [interrupted](/legato/using/agents/#after-a-crash-interrupted-agents) by a crash keeps them until you resume it or dismiss it.

### The rail

In the web UI, **Attention** is the column on the right of every page, in the order above. What is for information is only in the list of every item, which **All in Attention** at the foot of the rail opens; the foot says how many there are. Each entry has a main action that resolves it, such as **Merge #12**, **Work through brief** or **Allow once**, and goes by itself once it is no longer true, for example when its pull request merges.

The list of every item shows **Updated** with the time of its last successful read beside **Refresh**. While it reads, Refresh is disabled and says **Refreshing**. If a refresh fails, the previous read time stays and an error offers **Retry**.

Settings › Attention › **Attention rail** has a switch for each kind of item, under **From agents** (actions, questions) and **From Legato** (approvals, agents, workflows, plans, ready for review, merge blockers, Legato's own). All are on at first. A decision of a kind that is off is off the rail only: Mission Control still has it. The settings are kept by Legato, so every browser shows the same rail. The same section holds how you are notified: in this browser, on this computer's desktop, and on your phone by ntfy, and **What notifies** (approvals, handoffs, usage profile switches). See [Web UI](/legato/using/web-ui/#getting-around).

On a phone, the rail is the **Attention** sheet above the tab bar. When something waits, the sheet opens by itself. When you close it, it stays closed for 30 minutes on that device, also after a reload. The bell on [Mission Control](/legato/using/mission-control/) opens it at any time. A new approval, question, plan, workflow gate or review that stopped opens it again sooner. A pull request to merge or to review, or an alert, does not. The sheet does not open by itself while you type in a text box, in focus mode, on the list of every Attention item, or over another sheet. On Mission Control, which lists what needs you itself, only an approval opens it. For the agent whose page you have open, only an approval, question, plan, gate or stopped review opens it; the agent's page still shows its own card for the request, and answering in either place clears both. Change the 30 minutes in Settings › Attention › Attention rail › **On a phone** (`web.rail.snooze`).

Two more switches there apply to this device only; each phone or browser keeps its own, and both are on by default:

- **For the agent in view**: an approval, question, plan, gate or stopped review from the agent whose page you have open opens the sheet. Turn it off to leave that agent to its page.
- **For items that don't hold work**: a pull request to merge or to review, an alert and the like open the sheet. Turn it off and only approvals, questions, plans, gates and stopped reviews do.

If the browser will not store them, they stay on.

### Acting on an item

Most items have a main action, such as allowing an agent's request, merging a pull request, or opening a plan. An action that cannot be undone, such as ending a review, opens Legato’s confirmation dialog first. **Cancel** leaves the item unchanged; the other button names the action. Others take you to the page where you act. What is asked or decided on a card [away on a worker](/legato/using/handoff/) opens the card in the Away lane, or its worker.

In the web UI each item also has **Ask the Reeve**, which starts the [Reeve](/legato/using/reeve/) with what the item is about, so it can find out what is wrong.

An action that ends in **…** and needs a macro opens a list to pick from: the macros for tasks and for pull requests, your favourites first, and **Show all** for the rest. The pick runs the action.

You can dismiss an alert, and what is not a decision. Dismissing hides that item as it is now. If its source changes, the item comes back.

### Where you see it

- **Web UI**: the list of every item, which **All in Attention** at the foot of the rail opens, in the order above, in sections: **Asked now**, **Decisions**, **Alerts**, **Also waiting** and **For information**. A section with nothing is not shown.
- **TUI**: press `I` on the board. `j` and `k` select an item, `enter` runs its main action, and `d` dismisses it. On a decision, `enter` opens its pull request in the browser, its agent, or its page in the web UI; `d` says it cannot be dismissed. On an item an agent posted for you, `enter` opens the agent and `x` marks it done; `c` copies an item's command. On a worker's alert, `enter` opens **Settings › Workers** in the web UI. Return, recall and take back from the web UI.
- **Command line**:

  ```bash
  legato attention list
  legato attention list --urgency high --json
  ```

  It asks the Legato that runs. With none running, or in an agent's session, it lists what was last known. You can filter by `--producer`, `--category` and `--urgency`.
- **[Stream Deck](/legato/integrations/stream-deck/)**: the same count and list.

Nothing an eval does is in Attention: not a failed run, an approval, a plan or an agent of an eval's own task, a shadow run or a trial. Nor does it reach your phone, Mission Control, the Plans page, Learn or Home Assistant.

Every place shows the same items in the same order, with two exceptions: paired instances' change sets are only in the web rail, after what is asked here, and updates are not in the TUI.

## Approvals

An approval is a request that waits for you:

- An agent asks for permission, such as to run a command or edit a file.
- An agent asks you a question.
- An agent asks for a credential that the [credential broker](/legato/security/credential-broker/) holds.

Legato keeps each request until someone decides it, and shows it everywhere you might be. The first decision wins: once you answer in one place, the request closes everywhere. If the agent settles the request itself (you answered in its terminal) or ends, the request closes too.

Legato raises approvals for agents it talks to natively: Claude Code and Codex through Legato's bridge, and Chimera. It finds requests that an agent raised while Legato was not running when Legato starts again.

### Answering in the web UI

A task's board card says what of this waits on it: its agent's open items (**Needs you · 1 question, 1 action**), an approval (**Needs you · permission to run a command**, with **Answer**) or a plan to approve. See [Board](/legato/using/board/#cards).

While approvals wait, they are among the first in the **Attention** rail on the right of every page, as cards. Each says which agent asks, what it would do, and its options. **Deny** takes a note for the agent.

A question from an agent's own question prompt is one compact row: a button for each answer, **Reply…** for an answer of your own, **Open agent**, and **Focus**, which opens [focus mode](#focus-mode) at that question. When the agent asks several questions at once, or lets you choose more than one answer, **Answer…** opens focus mode at them. One wait is one entry: a question the agent also posted for you is not repeated. Answering the question closes the agent's other items, as a message to it does. A new approval opens the rail if you had folded it. On a phone the rail is the **Attention** sheet above the tab bar.

The rail also lists the [Reeve](/legato/using/reeve/)'s change sets that wait on instances this one is paired with, marked with the instance. They are decided there, with a device enrolled there: **◈ Approve on legato-1** opens that instance's page on the change set, and **Open legato-1 ↗** opens its page.

### Answering in the desktop app

On [Even Realities G2 glasses](/legato/integrations/even-g2/#approve-from-the-glasses), **To approve** on a Legato's active tab lists the approvals waiting. Open one to allow or deny it: choose an option, then tap again to confirm. Signed approvals and questions are shown but decided on your phone or in the web UI.

The [desktop app](/legato/running/desktop-app/) shows every server's approvals in the feed of its Legato widget, a line each, and you allow, deny or sign them there with a click and your security key, without opening the main window. A deny with a note, a question and a secret open the main window on the approval. See [Approvals in the widget's feed](/legato/running/desktop-app/#approvals-in-the-widgets-feed).

### Focus mode

When agents ask questions, the focus button in the rail's header (on a phone, beside the tray's fold arrow) opens **focus mode** at the oldest question, and a question's own **Focus** opens it at that question: the questions one at a time, in the middle of the screen with nothing else on it. Each option has a number; the agent's recommendation is marked. An agent's questions are reviewed and sent together; a single question sends from the question itself.

| Key | Does |
| --- | --- |
| `1`–`9` | Choose an option (with several allowed, turn it on or off) |
| `↑` `↓` | Move between options |
| `Enter` | Next question, review, or send |
| `←` | Back |
| `/` | Type an answer in your own words |
| `⌘ Enter` or `Ctrl Enter` | Send |
| `Esc` | Leave focus mode |

On a phone focus mode fills the screen, with **Back** and **Next** at the bottom.

Focus mode stays on until you leave it. With no question left it fades away, and a note at the top of the page says focus is on, with **Leave focus**; in the ensemble it is a small **Focus is on · Leave** pill beside the layout switch. The note never covers the page. The next question to arrive opens focus mode again. It is for this page only: a reload turns it off.

When the Legato tab is not in front, the browser shows a notification for each new approval. Click it to open the rail on that request. Turn this off in **Settings › Attention › Notify me › In this browser**.

### Answering in the TUI

On every view, the key bar says how many approvals wait, such as `◆ 2 approvals need you · ! answer`. Press `!` to see them:

| Key | Action |
| --- | --- |
| `y` | Allow, with the first option |
| `1`–`9` | Allow with that option, such as `1 for 30 minutes · 2 once` for a credential |
| `n` | Deny, or dismiss a question |
| `j` / `k` | Choose a request |
| `esc` | Close |

Answer a question in the web UI.

### Answering on your phone

Each new approval sends one notification through ntfy. It names the task and the agent tool but never the command. Tapping it opens the request in the Legato app. To set up ntfy, see [Notifications](/legato/integrations/notifications/). To stop these notifications:

```yaml
notifications:
  approvals: false
```

### Approvals that need your phone

The Reeve's change sets are approvals too: one per step, at the level of its riskiest change. A set you let run without asking never waits in the rail: it shows for a few seconds at the corner of the screen as already done (not on a phone; Settings › Reeve lists every one). See [The Reeve](/legato/using/reeve/#running-without-asking).

Some decisions are signed: only you, at an enrolled phone, with a passkey on your computer or with a key in the [desktop app](/legato/running/desktop-app/), can allow them. An agent that has the web token still cannot. The TUI and Attention can deny a signed approval but not allow it, and say to use your phone. Some also need a verification: a fingerprint or a PIN on the device, not only a touch of a security key; such an approval refuses a touch alone. Which credential requests need a signature is set by the credential's rules; see [The credential broker](/legato/security/credential-broker/).
