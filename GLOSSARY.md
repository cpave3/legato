# Legato

A board of tasks and the AI coding agents that work on them, run as one or more Legato instances.

## Language

### People

**Operator**:
The human who runs a Legato and works with its agents: the one who starts, messages, reloads and approves. Every text Legato gives an agent (messages, prompts, tool guidance, refusals) names them so.
_Avoid_: the person, the user, the human

### Instances and handoff

**Main instance**:
A Legato a person works from, which owns its tasks. A person may have several, such as a workstation and a laptop.
_Avoid_: home instance, local instance, source

**Worker instance**:
A Legato that works on tasks handed to it by main instances. One worker may serve several main instances.
_Avoid_: remote, VM, cloud instance, delegate

**Instance ID**:
The identity of one Legato, made once and never changed. Other instances know it by this, not by its name.
_Avoid_: instance name, server name

**Handoff**:
A main instance sending one of its tasks to a worker instance to be worked on there.
_Avoid_: delegation, push, offload

**Make-a-change handoff**:
A handoff whose agent changes the code and ends in pull requests.
_Avoid_: fix handoff

**Find-out handoff**:
A handoff whose agent answers a question in notes and pushes nothing.
_Avoid_: investigation, read-only handoff

**Handoff workflow**:
A worker instance's workflow with a handoff trigger: the process a handed-off task goes through there, in place of the built-in one. A main may name one; the worker's default runs otherwise.
_Avoid_: handoff process, worker pipeline

**Away**:
The state of a task on its main instance while a worker instance holds it.
_Avoid_: delegated, remote

**Recall**:
A main instance taking an away task back before the worker has finished with it.

**Return**:
An away task coming back to its main instance with what the worker did.

**Take back**:
A main instance ending an away task by itself, without the worker's results, when the worker cannot be reached or no longer has the task.
_Avoid_: force recall, abandon

### Agents on a task

**Agent slot**:
A place on a task for one agent at a time, with its own terminal session, execution and saved conversation. A task has a main slot and may have named slots.
_Avoid_: agent seat, lane, second agent

**Main slot**:
The slot of a task's own agent: the handoff's author, and any session the person starts. Anything that addresses "the task's agent" without naming a slot means it.
_Avoid_: primary agent, default agent

**Named slot**:
A slot other than the main one, such as `reviewer`, or one a workflow's `agent.run` step names, such as `triage`. Only Legato starts agents in one; the person can attach to or stop them.
_Avoid_: extra slot, side agent

**Blind agent**:
An agent that sees only what it was given, enforced by Legato's sandbox, the broker and Legato's tools rather than asked of it: none of its tool's other conversations, no resources, credentials or peers. The goldfish critic of the refine workflow is one.
_Avoid_: isolated agent, sandboxed agent (every sandboxed agent is not blind)

**Refinement**:
A refine workflow's run over one artifact: rounds of a critic's findings, each blocking or minor, and the author's answers in the artifact, until no blocking finding is left (clean), the last round (max_rounds) or the author cannot answer (stuck).
_Avoid_: review (that is a pull request's), critique loop

**Goldfish critic**:
A refinement's critic that sees only the artifact, a fresh blind agent each round, and asks what is unclear, so the artifact ends up standing on its own. The author it questions holds the context: the elephant.
_Avoid_: blind reviewer, fresh-eyes agent

**Informed critic**:
A refinement's critic that sees the brief, the artifact and earlier rounds, and judges whether the artifact is correct and complete.
_Avoid_: reviewer, judge

**Interrupted agent**:
An agent that was running when Legato last stopped and whose tmux session was gone when it started again, because the machine or tmux went down. It is kept until it is resumed, replaced or dismissed. An agent whose session ends while Legato runs has ended, not been interrupted.
_Avoid_: crashed agent, lost agent, dead agent

**Conversation**:
One provider conversation of one agent tool, named by its session ID: a Claude Code session, a Codex thread, a Chimera session. A conversation has one or more runs.
_Avoid_: transcript (the tool's file of it), chat

**Run**:
One execution a conversation was live in. A conversation resumed three times has three runs. A run usually has one conversation; `/clear`, `/resume` or `/background` give it several, each ending the last as replaced.

**Session history**:
The list of conversations Legato knows on this instance, each with its runs, kept after its agent and its task are gone.
_Avoid_: agent history, past agents

**Operator item**:
Something an agent posts with `for_operator` for the operator to see or act on: an action only the operator can do, a question, finished work, or anything else that needs them. It is an Attention item. Every kind counts as needing the operator except finished work (a done note), which puts the agent in Finished.
_Avoid_: ask, request, notification

**Start kind**:
What started an agent: the operator's board, the TUI, a macro, a workflow, a handoff, a review, the Reeve and the like, or the way an earlier one was brought back (a reload, an interruption). Recorded on the agent's execution. It limits nothing.
_Avoid_: source, origin, trigger

**Stage**:
Where an agent's work stands: Exploring, Planning, Implementing, Reviewing or Finished. Legato infers it for each agent place (a task's slot, or a workflow agent) from what the operator sets, what the agent reports, milestones such as a plan approved or a pull request merged, and edits. It is separate from what the agent is doing now and from the card's column. The Reeve has none. Not a **Review stage**.
_Avoid_: progress, phase, status

**Glance**:
The group every list of agents sorts an agent into: Needs you, Your turn (idle mid-work, nothing blocking), Working, or Finished. It is worked out on the server from the agent's activity, open operator items, pending plans and stage.
_Avoid_: section, bucket

**Attention**:
What Legato lists for the operator in one order: what agents ask now, the work's decisions, alerts, then the rest. A decision there is the one on Mission Control: made in either place, it is gone from both.
_Avoid_: inbox, notifications

**Attention rail**:
The column on the right of every web page that shows Attention, filtered by the rail settings: what agents ask now first, then decisions, then alerts. Only Mission Control says Needs you of work.
_Avoid_: needs-you rail, sidebar, inbox, tray

**Alert**:
An Attention item of no work item that the operator must know of at once: a security incident, a worker that cannot be reached, a restart rolled back, a thread that waits and is tied to no card. It can be dismissed; a decision cannot.
_Avoid_: warning, decision

**Plugin**:
A folder in Legato's plugins folder, or one Legato ships (a built-in plugin, which starts off), with a `PLUGIN.yaml`. It adds entries to the Plugins menu of an agent's view, each opening one of the plugin's own pages, and tools agents can call. A page can run the plugin's actions on demand and read the records its tools kept. Not a Claude Code plugin.

**Plugin record**:
What one call of a plugin's store tool kept for a task: the agent's input, with copies of the files it named, the time, the session and the head commit.

**Managed hook**:
A hook the operator keeps in Legato's managed-hooks folder, which Legato gives to the agents it starts, translated for each agent tool, on unless something turns it off (a setting, a spawn, a workflow or its step, a handoff). It is never a repository's own hook, nor one in the operator's agent-tool settings.
_Avoid_: operator hook, global hook, Legato hook

### Work

**Work item**:
A card and every thread tied to it. Swarm parts are part of their parent card's.
_Avoid_: job, unit of work

**Thread**:
One piece of a work item under way: a workflow run, review loop, pull request, agent, brief, Attention item, approval, operator item, handoff, clone or plan. Each belongs to one work item, or is not tied to any work.
_Avoid_: stream, child

**Work state**:
Where a work item stands, worked out from its facts in one place: done, parked, needs decision, ready to merge, needs review, in review, landing, building, blocked or stalled.
_Avoid_: status, phase

**Lane**:
A group of work items by what they need next: needs you, stalled, blocked, moving or done today. A parked item, and one done before today, is in none.
_Avoid_: column, bucket

**Condition**:
Something a work item waits for, worked out from its facts or declared: a pull request to merge, a ticket to close, a decision, an instance to run something, or a required review. It is met, unmet or unknown.
_Avoid_: dependency, blocker (a ticket's own blockers are one source of conditions)

**Stall**:
A thread of a work item that made no progress past its threshold. Progress is a push, a step, phase or pass change, a check that finishes, an answer, or a working agent's tool call; working by itself is not.
_Avoid_: stuck (a review loop's own phase), hung, blocked (waits for a condition)

**Healing**:
What Legato tries by itself about a stall: the review loop reconciler, a prompt to continue, a resume, a retry of a paused ready step. Each has a bounded number of tries.

**Nudge**:
The one thing the operator or the Reeve may have done about a stall that nothing heals. Two without progress make the stall the operator's decision.
_Avoid_: ping, poke

**Decision**:
An act of a work item that only the operator can take, with one button, and a check that clears it. Nothing else puts a work item in Needs you; one leads, and the item's others are beside it.
_Avoid_: alert, task, to-do, attention item

**Last known**:
Said of a decision or condition that rests on a source past its budget: as it was when last read.

**Act**:
To press a decision's button. What the decision rests on is read again first, and one that no longer holds is refused with the state the work item is in. What was pressed then waits for the truth: the row leaves only when that changes.
_Avoid_: submit, resolve, dismiss

**Park**:
To take a work item out of Needs you without deciding: the operator stops everything of it that runs, with a reason, and its card stays where it is. It lasts until work on it begins again.
_Avoid_: dismiss, snooze, archive

**Declare**:
To say that a work item waits for something. An agent declares for its own card, the steward for the card of the agent that answers its failing check, the operator for any. Nothing is declared by what a pull request's text says.
_Avoid_: flag, mark as blocked

**Unblocks**:
The work items that wait for one, directly or through others.
_Avoid_: downstream, dependents

**Disagreement**:
A surface saying otherwise than a work item's state, kept with both answers.
_Avoid_: conflict, mismatch

### Delivery and review

**Ship**:
The initiative shorthand for workflow delivery, review loops and optional post-approval stewardship. It is not a separate command or screen, and does not mean automatic merge.

**Design**:
A set of live HTML frames an agent submits to a task as immutable revisions, which the operator views on a canvas, pins comments on and decides like a plan. Only agents change a design. Separate from a plan, which is a document.
_Avoid_: mock-up, artboard, Claude Design artifact

**Frame**:
One screen of a design: an HTML file with a width and a height, run in a sandbox on the design content origin.
_Avoid_: artboard, page

**Pin**:
A comment on a point of a frame, kept as fractions of the frame and the revision it was made on, with the frame's untrusted hint of what was there. Not a Scope pin, which is on a live page.
_Avoid_: anchor, annotation

**Design content origin**:
The second listener that serves only the files of design revisions, so a design's code never shares an origin with Legato.
_Avoid_: design server, preview host

**Review tour**:
An agent-authored reading route through a change for the operator, with chapters, narration and questions. Completing it records that reading, not a GitHub approval. Its numbered passes and operator findings are separate from review-loop passes and findings.

**Chapter**:
A group of changes in a review tour, with a title and explanation, arranged in reading order.

**Review handoff**:
An optional, revision-bound packet beside a review tour that explains behaviour, decisions, evidence and maintenance risks. It is not a task handoff to a worker, and is not a GitHub review.
_Avoid_: handoff (without review, when referring to the packet)

### Review passes

**Review loop**:
The review passes on one set of pull requests, from the first pass until it is approved, goes stuck or is ended. A workflow run starts it, through the built-in `review-loop` workflow (which other workflows call with `workflow.run`) or the review loop steps; a handoff's worker starts one for each make-a-change handoff with review passes. An agent-authored loop may later continue past approval as a steward.
_Avoid_: review cycle, review session

**Loop record**:
The engine's record of one review loop, with its ID `rl-…` (the review loop ID), owned by the workflow run that opened it. It holds a claim on each of its pull requests until it closes.
_Avoid_: ledger row, review state

**Author**:
Whoever fixes and answers a review loop's findings: the branch's owner, or a board task's agent when asked.
_Avoid_: developer, PR owner

**Review part**:
One reviewer's share of a **Review pass**, covering one group of its files. A pass has one review part unless its Partition makes more; their submissions are merged into the pass's one review per pull request.
_Avoid_: shard, chunk, batch, sub-pass

**Review pass**:
One review of a review loop's pull requests by its reviewers (one per **Review part**), at heads pinned when it starts, ending in a GitHub review per pull request. The first reviews them in full; a later one reviews what changed since its baseline pass, unless it is widened, and rules on the earlier blocking findings.
_Avoid_: review round, review cycle, auto-review, automated review, review tour

**Reviewer**:
The agent in a task's reviewer slot that does a review pass, and only looks. It is independent by structure: its own slot, a read-only checkout, and a brief that fences what it reads. A reviewer on the author's own tool and model gives a warning.
_Avoid_: review agent, critic

**Review brief**:
The short list, written after a review loop approves, of only what needs the operator: decisions made for them, what is irreversible or wide, what is unverified, deviations, disputed or waived findings and follow-ups, each with why a person must look and a two-minute check. "Nothing needs you" is a valid brief. It is not a summary of the change, nor a review handoff.
_Avoid_: summary, PR description, briefing (the `.review/` pages on a branch are review briefings)

**Briefer**:
The fresh, read-only agent in a task's briefer slot that writes a review brief, on the reviewer's settings, never the author's agent.
_Avoid_: summariser

**Finding**:
One problem a reviewer reports on one pull request, kept with a stable ID across passes.
_Avoid_: comment, issue

**Blocking**:
A finding that must be fixed or answered before the work is done.

**Nit**:
A finding that is optional: the author may skip it.

**Repeated nit**:
A nit a pass leaves out of its review because an earlier finding of the loop covers the same lines. It is kept and shown, never posted.
_Avoid_: suppressed nit

**Ruling**:
A later pass's judgement on an earlier blocking finding: resolved, or open with why.
_Avoid_: verdict (the whole pass's outcome)

**Clean pass**:
A review pass with no blocking finding and no open ruling. It approves the pull requests.
_Avoid_: green review, LGTM

**Counted comment**:
A comment on a pull request that the author must answer: from the repository's owners, members or collaborators, or from a listed bot.
_Avoid_: feedback comment, external feedback

**Counted check**:
A check a review loop holds a pull request to: one branch protection requires on its base, else one the instance lists. In any loop whose author is an agent or a handoff's, a failing one is a feedback item; after approval, the steward sends it to the author.
_Avoid_: required CI, gate

**Steward**:
The part of a review loop that looks after an agent-authored pull request from approval until it is merged, closed, idle or ended. It sends the author what GitHub reports (failing counted checks, new counted comments and reviews) and re-enters review on each push. It never merges the pull request or enables auto-merge. The author makes fixes; review and ready actions remain part of the loop.
_Avoid_: PR Steward, babysitter, watcher, shepherd

**Re-entry**:
One return of an approved, stewarded pull request to review because a watched head moved: one however many layers moved, counted against the loop's limit.
_Avoid_: re-review, round

**Watch**:
The steward's waiting between re-entries.
_Avoid_: poll, monitor

**Held**:
A steward the operator told to stop watching: it sends the author nothing and starts no review pass, but a merge, a close or idleness still ends its loop. Watch again resumes it, and a push made while it was held re-enters review once.
_Avoid_: paused, stopped, gated

**Feedback item**:
One thing the author must handle after a review pass: a finding, a counted comment or a failing counted check, each with its ID and the author's answer.

**Reviewer App**:
The second GitHub App a Legato instance posts review passes as. Only Legato holds its credential; no agent is given it.

**Review stage**:
A fixed point in every review pass where review modules decide one part of that pass. A single review stage takes exactly one module; a list review stage takes an ordered list, combined by the stage's own rule. There are ten: Skip, Baseline, Widening, File annotators, Partition, Prompt sections, Reviewer runner, Submission rules, Finding post-processors and Publisher. What a loop reviews is not one. Always written in full, never "stage" alone. Not a **Stage**.
_Avoid_: stage (alone), seam, phase, part, stacking stage

**Review module**:
One way of doing a review stage's part. It has a name, a version and options, and declares whether it is deterministic and which modules it requires and conflicts with.
_Avoid_: driver, plugin, strategy, component

**Review preset**:
A named, versioned choice of a review module and its options for every review stage. A review loop freezes its preset when it opens. `legato-v1` is the review pass as it was before review presets, and the default; `scoped` is the built-in preset that adds the file classes, widening, the change's scope and size in the prompt, and the coverage line; `scoped+fingerprints`, `scoped+groups` and `scoped+nits` are `scoped` with one module changed each, to measure it.
_Avoid_: review profile, recipe, config, variant

### Running Legato

**Reeve**:
The agent of a Legato instance itself, which helps the person run and configure that instance rather than work on a task. Each instance has its own.
_Avoid_: Legato agent, admin agent, management agent, steward, operator

**Reeve prime**:
The Reeve of the instance the person is working from at the moment. It reaches the Reeves of instances paired with its own, and lets them reach it back.
_Avoid_: master Reeve, home Reeve, main Reeve

**Reeve pairing**:
A pairing by phrase between two instances that lets their Reeves message each other, for instances that are not already a main and a worker.
_Avoid_: Reeve link, peer pairing

**Change set**:
The changes the Reeve proposes together for one step, approved or denied as one and carried out by Legato in order.
_Avoid_: batch, plan, transaction

**Pinned setting**:
A setting, or one entry of a list, whose value comes from the instance's `config.yaml`. Only an edit to that file changes it; the web UI and the Reeve show it as pinned.
_Avoid_: locked setting, configured setting, read-only setting

**File-only setting**:
A setting that lives only in `config.yaml` and never in the database: what the instance needs to start, to unseal its secrets, to be reached, and to trust a signature.
_Avoid_: bootstrap setting, static setting

**Check**:
One thing `legato doctor` verifies about the machine Legato runs on, with its result (ok, missing, not signed in, failed) and the fix. A **required** check failing means part of Legato cannot work.
_Avoid_: prerequisite, health check, probe

**Token usage**:
What the model requests of Legato's agents used: tokens, the subscription that served each request and its share of that subscription's windows, with what each request was for (task, role, workflow step, review loop).
_Avoid_: usage alone, subscription usage (how much of a plan's limits is used)

**Subscription usage**:
How much of a Claude or Codex subscription's usage limits the operator has used: each window (5-hour, weekly) with its percent and when it resets, as Legato last read it on its own machine. Not token usage, nor the token counts Manticore records.
_Avoid_: quota, usage alone, tokens

**Usage profile**:
A named choice of agent and optional tier for new work, with an optional reviewer agent and tier for new review passes. Selected by usage rules, a fallback or an operator's pin; it never changes running work. Tiers, not raw models, define its model choices.
_Avoid_: model profile, account profile

**Usage rule**:
A named threshold on one qualified Claude or Codex subscription meter that selects a usage profile. Lower explicit order wins, with names breaking ties. Its match holds until the captured reset has passed and a fresh post-reset reading is below the threshold.
_Avoid_: routing rule, quota rule

**Repository default**:
The usage profile new work in a repository (an exact `owner/name`, or `owner/*`) starts from, in place of the fallback. Usage rules and an operator's pin can still switch it, and an explicit launch choice always wins; it is a starting point, not a lock. Repositories with the same repository default share one switch and reset hold.
_Avoid_: repository pin, repository lock, repo account

### Engrams

**Engram**:
One named individual kept by the engram CLI, with its own memories, open threads and handoffs, that an agent session can be started as. The CLI itself is "the engram CLI".
_Avoid_: identity, persona, profile

**Place key**:
How engram names where a session runs: `repo:<host>/<path>` for a repository, `dir:<path>` for a folder. Engram bindings are kept under it.
_Avoid_: scope (engram's word for any key a record can carry)

**Engram binding**:
An engram bound to a place key, so the spawn dialog lists it under "This repo" (or "This folder") there. Made by ticking Remember; kept in the database only.

**Default engram**:
The engram bound to a place that is pre-selected there when the task has no engram of its own. At most one per place.

### Legato Scope

**Pin**:
A comment the operator places on an element of a live page, with the context captured there (the page, selectors, styles, a screenshot, the component source when known).
_Avoid_: annotation, mark. Not a pinned setting

**Batch**:
The pins sent together with one press of Send.

**Pool**:
The sent pins a Legato instance keeps, by origin, until agents handle them.

**Origin subscription**:
A task slot's claim on an origin (such as `http://localhost:5173`), so that batches sent from it are pushed to that slot's agent. One slot holds an origin at a time; the newest subscriber takes over.
_Avoid_: scope, which means swarm file-ownership globs

### Automations

**Macro**:
A named, editable piece of text the operator sends to an agent. It can be sent to a running agent as it is, or started from a card or a pull request, where it also starts the task's agent if none is running.
_Avoid_: Action, saved prompt, recipe

**Due time**:
The moment a schedule says a workflow should run. Each due time makes at most one run.

**Missed run**:
A due time that passed while no Legato was running.

**Loop stop**:
The limit that pauses a trigger which has started the same workflow for the same item too often, and asks the operator.

**Workflow graph**:
The drawing of a workflow's triggers and steps, built from its definition. It is read-only; the YAML is the source of truth.
_Avoid_: flow chart, diagram, canvas

**Gate**:
Where a run waits for the operator. A step that does not start by itself: one that waits for the operator (`trigger: manual`, `start: manual`) or for the agent before it to end (`trigger: agent_ended`). Also a `gate` step, which asks the operator to choose one of its options (Stop ends the run as stopped), and a paused step.

**Paused step**:
A step that failed under `on_failure: pause`. Its run waits for the operator to Retry it, Skip it (its outputs are missing) or Stop the run. Not a suspended step.

**Suspended step**:
An `agent.run` step whose agent was interrupted. It is still open: resuming the agent goes on with it, on the same attempt. Its run is suspended too. Not a failed step.
_Avoid_: paused step, interrupted step

### Knowledge base

**Knowledge base**:
The shared store of knowledge pages an instance is configured with; in v1 an Obsidian vault, or a folder in one, outside Legato's data folder. Agents and workflows search, read and write it.
_Avoid_: memory (engram's), learning or ledger (Legato Learn's), note (task note), wiki

**Knowledge root**:
The folder that holds the pages: the vault, or the folder in it.
_Avoid_: knowledge folder

**Knowledge page** ("page" where clear):
One Markdown file under the root, addressed by its path.
_Avoid_: note, entry, article, artifact

**Knowledge driver**:
What stores the pages (Obsidian in v1).
_Avoid_: provider (ticket providers), backend, adapter (agent tools)

**Room** (knowledge room):
A knowledge page open for live editing in the web UI, by the operator and the agent paired with it. One room per page; it saves the page a few seconds after the edits stop.
_Avoid_: session (an agent's), document, editor

### Evals

**Eval**:
A named measure of one subject: its scorers, variants and budget, plus for a pure eval its cases, repeats and schedule.
_Avoid_: suite, benchmark, experiment

**Pure eval**:
An eval that runs its subject on its own cases, isolated, with no effects outside its fixtures.
_Avoid_: offline eval, synthetic eval

**Live eval**:
An eval that scores the real runs of a workflow, and may try variants on them by rotate or shadow.
_Avoid_: online eval, production eval, monitor

**Subject**:
The workflow an eval measures, and the step in it that variants change.
_Avoid_: target, system under test

**Case**:
One fixture plus the inputs a pure eval gives its subject.
_Avoid_: test case, sample, scenario

**Fixture**:
The world a case starts in: a repository at a ref (cloned through the repository cache) or a folder of files committed once in scratch, plus seeded Legato state: the trial's task in the hidden Evals workspace, pages in the trial's own knowledge root, and the Reeve's scripted answers; plus, for a review eval, its pull requests (base and head refs, titles, comments, checks) and the author's scripted pushes.
_Avoid_: seed, setup, environment

**Variant**:
One choice of agent tool and tier (and account), or of usage profile, or a **Review preset** with the reviewer's agent tool, tier and account, that a subject runs under. The baseline variant changes nothing. Bound to a run, it applies when the steps it lists start their agents, ahead of the step, its macro and the usage profile.
_Avoid_: arm, config, model

**Trial**:
One workflow run, or one shadow review of a real loop, that an eval scores: a run the eval started, or a real run of a live eval's workflow that ended after the eval's scorer was loaded (an earlier run only when re-scored).
_Avoid_: eval run, repeat, pass, round

**Rotate**:
A live eval's mode that gives each real run of its workflow one variant, whose effects are real: the variant with the fewest trials, the baseline included, or the baseline while a usage rule or meter holds the variant back.
_Avoid_: A/B test, round robin

**Shadow run**:
An extra run of a variant that an eval starts just after a real run (its primary), on the same definition, inputs and schedule time, whose side effects are captured, not sent. At most one per eval and primary; each is a trial. A review loop's eval has shadow reviews instead.
_Avoid_: dry run, replay, held run

**Shadow review**:
A variant's review of a real **Review loop**: one **Shadow pass** for each of its passes. It is a trial.
_Avoid_: shadow run, side review

**Shadow pass**:
A **Review pass** under a variant's preset, at a real pass's pins, whose review is captured, not posted.
_Avoid_: dry pass, ghost pass

**Captured effect**:
A side effect a shadow or pure trial would have made, recorded and shown instead of sent: a step effect in state `captured`, with its payload and provider.
_Avoid_: held, suppressed, mocked

**Stand-in**:
What an eval gives in place of something real: a captured effect's placeholder (`captured:<run>/<step path>`), the Reeve's scripted answers, a trial's own knowledge root.
_Avoid_: mock, fake, stub

**Scorer**:
A named rule that reads a trial's outputs, effects and trace and gives a score, for the run or for one step (one per loop pass, of the step's final attempt). Each scorer version (its digest) scores the runs that end after it was first loaded.
_Avoid_: judge, grader, check, metric

**Model scorer**:
A scorer whose score comes from a blind agent judging a prepared view against a rubric.
_Avoid_: judge, LLM-as-judge, critic

**Score**:
One scorer's result for one trial or step, at one scorer version: a pass, a ratio, a label or an amount, with a reason. Only a scored score counts; one that could not be computed is unknown, in error or skipped, with why, and one still to come is pending: none of them is a fail.
_Avoid_: grade, verdict, ruling, finding

**Scorecard**:
An eval's scores as observed variant × scorer, for each subject version, at each scorer's current version. Only scored scores count; the rest are counted apart, and a run that ran another variant than it was assigned is shown and not counted.
_Avoid_: report, leaderboard

**Trace**:
A trial's step-by-step record, built when read: inputs, outputs, agent, model, tokens, time, tool calls and effects, each with its coverage.
_Avoid_: log, transcript, history

**Coverage**:
How much of a trace signal is known: captured, partial (with a reason), not captured, pruned or not applicable. A signal that is not known has no value, never zero.
_Avoid_: completeness, confidence, quality

### Neighbouring terms

**Delegation**:
A request from Argus that a Legato fix or find out something about a case. Not a handoff.

**Remote ticket**:
A task that comes from a ticket provider such as Jira or Burnlite. Not a task on a worker instance.
