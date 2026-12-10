---
title: Proof
description: A built-in plugin. Agents submit proof that their work does what it claims, with evidence you can check, and you read it from the Plugins menu.
sidebar:
  order: 68
---

Proof is a [plugin](/legato/agent-tools/plugins/) that ships with Legato. An agent uses it to show you that its work does what it claims: for each claim, what it checked, how, and what it saw. You read the proof in Legato, next to the agent.

## Turn it on

Proof starts off. Turn it on in **Settings › Agents › Plugins**. Then:

- Agents get a tool named `submit_proof` (`plugin_proof__submit_proof`). An agent learns it when its session starts, so reload an agent that was already running.
- The **Plugins** menu of an agent's view gets **Show proof**, with the number of proofs submitted for the task.

## What an agent submits

The tool's description tells agents to use it after they finish or change behaviour. A submission has a title, a summary of the verdict, and up to 30 cases. Each case is a claim, a verdict (shown, not shown, or partial), and at least one piece of evidence:

- **A note**: text.
- **A command**: the command, what it printed, and its exit code. Legato keeps the first 20,000 characters of the output, and the page says when it was cut.
- **A screenshot**: an image in the agent's work tree, up to 10 MiB. Legato keeps a copy, so it stays after the work tree is cleaned.
- **A video**: an mp4 or webm in the work tree, up to 512 MiB, such as a screen recording or a narrated walk-through made with [libretto](https://github.com/cpave3/libretto). It may come with a poster (an image shown before it plays, such as libretto's `.contact.png`) and libretto's `.manifest.json`, which gives its chapters and captions. Legato keeps copies of all three.
- **A link**: an address and a label.

A case with no evidence is refused, and the agent is told why. Legato records the time, the agent's session, and the head commit of its branch.

Each call adds a new submission. Earlier ones stay.

## Read it

**Show proof** lists the task's submissions, newest first, with when each was made, its commit, and how many cases were shown. A submission is marked **Stale** when the branch has moved past its commit. Choose one to read its summary and each case, with its evidence: commands with their output and exit code, screenshots (click one to enlarge it), videos, and links, which ask before they open. A new submission appears while the page is open.

A video plays in the page with its own controls, its caption, its length and size. It never starts by itself. It streams, so it starts at once and you can seek anywhere without waiting for the whole file. With a manifest, its chapters are listed below it (click one to jump there) and its captions show in the player, which can turn them off. A video rendered with its captions in the picture gets none. **Full window** plays it over the whole window; **Escape** or **Close** brings it back. Where the browser has no player for the video's format, the page says so instead.

For a task away on a worker, the proof is kept on the worker, and the page says so: open the agent on that Legato.

The badge counts every submission for the task, stale ones too, since the menu can't tell which commit is the branch's head. The page marks those that are stale.
