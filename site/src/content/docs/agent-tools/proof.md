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
- **A screenshot**: a file in the agent's work tree. Legato keeps a copy, so it stays after the work tree is cleaned.
- **A link**: an address and a label.

A case with no evidence is refused, and the agent is told why. Legato records the time, the agent's session, and the head commit of its branch.

Each call adds a new submission. Earlier ones stay.

## Read it

**Show proof** lists the task's submissions, newest first, with when each was made, its commit, and how many cases were shown. A submission is marked **Stale** when the branch has moved past its commit. Choose one to read its summary and each case, with its evidence: commands with their output and exit code, screenshots (click one to enlarge it), and links, which ask before they open. A new submission appears while the page is open.

The badge counts every submission for the task, stale ones too, since the menu can't tell which commit is the branch's head. The page marks those that are stale.
