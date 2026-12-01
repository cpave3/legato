# Work items

Which state each work item is in, worked out in one place from facts with the time they were read (Mission Control, LEG-736; built in LEG-739). Mission Control, the cards, the agent lists, the run page and the counts read it (§ Elsewhere); the disagreement log says where what is left differs.

A **work item** is a card (`tasks.id`) and every thread tied to it ([Database](database.md) § Links). Not a work item: a Reeve session, a run's own task, a swarm part, and an ephemeral task with nothing live.

## Files

| File | What it holds |
| --- | --- |
| `internal/service/work_facts.go`, `work_facts_read.go` | `WorkFacts`, the sources and budgets; one read of the facts of any number of cards |
| `internal/service/work_state.go` | `Derive(facts, now)`, the table |
| `internal/service/work_decision.go` | Decisions: the type, the kinds, what is never one, what clears each; pure, as `work_state.go` is |
| `internal/service/work_decision_read.go`, `work_needs_you.go` | What decisions need besides the facts; the rows of Needs you as they are served |
| `internal/service/work_decision_log.go`, `work_measures.go`, `internal/engine/store/work_decisions.go` | The decisions in the log of states, the measures, and what is kept |
| `internal/service/work_park.go`, `internal/server/work_park.go`, `cmd/legato/work_nudge_runtime.go` | Park, its API, and what stops each thing |
| `internal/service/work_stall.go` | The progress clock: which thread stalled, what heals it, what a nudge does; pure, as `work_state.go` is |
| `internal/service/work_clock_read.go`, `work_nudge.go` | The facts of the clock; `Nudge`, `Heal` and `WorkActors`, what is done about a stall |
| `internal/engine/store/work_stalls.go`, `internal/leaf/toolclock/`, `internal/server/work_nudge.go` | What the clock keeps; the tool calls a bridge reports; the API |
| `internal/service/work_predicates.go`, `work_conditions_read.go`, `work_cycles.go`, `work_unblocks.go` | Conditions: the predicates; what each item waits for and what is known of it; loops; what waits for an item |
| `internal/service/work_declare.go`, `work_declare_check.go`, `work_cards.go`, `work_blocked_check.go` | Declaring and clearing conditions, and who may; what may be declared; cards by ID and by a provider's key; the steward's |
| `internal/service/pr_declared.go` | Reading the pull requests a declaration alone waits for; whose GitHub token Legato reads with |
| `internal/service/work_containment.go` | Whether a commit contains another, from the repository cache (`running`) |
| `internal/service/work_engine.go`, `work_engine_times.go` | `WorkEngine`: recompute, sweep, `List`, `Get`, `Facts`, `History`, `Sources`, `Carried`; when each item was read, as computed or heard |
| `internal/service/worker_work.go` | What a main keeps of the state a worker sends |
| `internal/service/work_view.go` | `View` and `Show`, what the API serves |
| `internal/service/work_lifecycle.go`, `work_explain.go`, `work_item_threads.go`, `internal/engine/store/work_item_page.go` | What one item's page is served besides its state and facts: its stages, its rule and facts in words, its threads |
| `internal/service/work_disagreements.go` | The disagreement log |
| `internal/service/work_shown.go`, `internal/server/work_shown.go`, `web/src/lib/cardWork.ts`, `card-work-types.ts` | What other surfaces show of the work (§ Elsewhere) |
| `internal/engine/store/work_items.go`, `work_disagreements.go`, `work_conditions.go`, `work_condition_facts.go` | The tables, and the bulk reads of facts and conditions |
| `internal/server/work_items.go`, `work_conditions.go` | The API and the live message |
| `internal/cli/work.go`, `mcp_work.go`, `cmd/legato/work_cmd.go` | `legato work`, its broker operations, `declare_block` and `clear_block` |
| `cmd/legato/work_links_runtime.go`, `work_items_ipc.go` | `startWork`: links, engine, log, in each process; what they tell each other |

## Facts

`readWorkFacts` reads everything tied to a set of cards in one go: a query or two for each kind of thread, whatever the number of cards, and besides them a read of each live run (its steps), each ready brief that is its loop's newest written one, as the review queue has it (its items), each ready tour (its chapters) and each repository with a pull request. A closed loop is read for 7 days (`workLoopKept`) after it closed, and past that only when it ended approved and one of its pull requests is open: the rules that read a loop's approval (`ready_to_merge`, `needs_review`, `landing`) need no other, and an older one ends no day and is no progress. A card one of whose threads cannot be read has no facts that time: it keeps its last row, at that row's time (so it falls behind), is logged once, and stops no other card. A fact **copies** what another part of Legato says and judges nothing: a pull request's verdict (`PRStatus`, LEG-725), a loop's phase, reason, steward and passes, the names of its failing checks, a live run's steps under way or stopped, an agent's activity, glance and stage, plans, briefs, queue entries, pending approvals and open operator items, the open handoff on its main (`away`) or worker (`handoff`). Each carries `read_at`. Facts are not kept: `GET /api/work-items/{task_id}` reads them again, in any process.

**Waits** (`WorkWaitFact`) are what Legato already records a thread waits for before it starts or goes on: a reviewer slot, a swarm slot or step, a handoff not started, an answer of the Reeve, a step's managed hooks, an author that cannot be told, a step waiting on its service. They are copied with their `since`; those an item cannot end by itself are conditions (§ Conditions). There is no agent limit and so no start queue and no `queued` state (LEG-738).

## States

`Derive` is pure: no store, no clock, no function declared elsewhere, held by a test, so a fixture of facts (`internal/service/testdata/work_items/*.json`) is a test of it. It is the only code that says needs you, blocked, stalled or ready. First match wins:

| State | Lane | Rule (`rule`) |
| --- | --- | --- |
| the worker's | that state's | `worker:<rule>` for a card away on a worker that sends a state this Legato knows; `away`, its summary as a state, for one that does not (§ Handed-off cards) |
| `done` | Done until local midnight, then none | `prs_ended` every pull request merged or closed; `done_column` none, and the card in Done. Nothing live either way |
| `parked` | none | `parked_by_operator` the operator parked it, and nothing of it is live or began since; `nothing_live` not done, and nothing live |
| `needs_decision` | Needs you | a decision that is no plain merge or review leads (§ Decisions): `question`, `approval`, `agent_asks`, `plan`, `gate`, `manual_step`, `brief`, `stuck_loop`, `cycle`, `merge_despite`, `stalled`, `bring_home` |
| `ready_to_merge` | Needs you | `layers_ready` a merge leads: the verdict of every open pull request that can land is ready, at the head its loop approves when it has one, no check of it fails, on its base too or not (§ Failing checks), and the merge is the operator's |
| `needs_review` | Needs you | `only_review_left` a review leads: the rest that can land wait only for a required review the operator can give, by their verdicts: branch protection that asks for approvals may block for another reason. A failing check is in the reason |
| `blocked` | Blocked | `condition` it has an unmet condition, none of its open pull requests can land without it, and nothing of it moves: no agent works, no step is under way, no loop reviews. "Waits for #12 to merge (its schema first), and 1 more" |
| `stalled_nudge` | Stalled | the rule of the stall (§ The progress clock), which nothing heals, or no longer |
| `stalled_healing` | Stalled | the same, while Legato has a try left |
| `in_review` | Moving | `loop_open` an open loop that has not approved it; `head_moved` one that approved another head |
| `landing` | Moving | `merges_itself` it is ready and auto-merge is on, or it is in the merge queue; `approved` its loop, and something takes it on: the steward watches, checks of an open pull request run, or a step marks it ready (running or paused). Not while its steward is held, nor while it waits with nothing to land: that, and one that closed with checks failing and nobody on it, is `building` |
| `building` | Moving | `agent_running`, `step_running`, `open_thread` |

Live: an open run, a loop of its own, a handoff, a running agent; an open pull request keeps an item from done and parked.

### Failing checks

The shared verdict calls a pull request ready when its only failing checks fail on its base too (`CheckFailingOnBase`), and the review loops, Shipping and the steward go by that. A work item does not: a check that fails, required or not, on the base or not, holds `ready_to_merge`, since which of them to merge past is the operator's to say, and nothing says it in advance. Facts copy the names (`failing`, `failing_on_base`, and GitHub's `merge_state`). Once nobody else can do anything about it, it is the decision `merge` by `merge_despite`, whose verb names what fails ("Merge #12 despite e2e failing"): pressing it is the acknowledgement. Until then the item is `landing` or `building` as its other threads say, and its reason says "#12 is mergeable, but e2e failing (also failing on main)", after what else goes on. Someone else can: of a check its base fails too, while anything of the item moves; of one of its own, while an agent of the item runs or can be resumed, or a loop that concerns it is open. That the base fails it too is context, no excuse. `needs_review` names them as well. A check that runs, required or not, holds it by the verdict (`running`). Where Shipping says ready and the item does not, the disagreement log says so.

Known gap: a check that GitHub has not created yet (an E2E workflow that starts late) and that no ruleset requires is not waited for. What Legato reads of the base's history is its push runs, which do not say which checks a pull request of these files gets, so it is not guessed.

## Decisions

A **decision** (`WorkDecision`, LEG-742) is the one way into Needs you: an act only the operator can take, with one button. `{id, kind, verb, target, reason, since, cleared_when, choices?, run?, unblocks?, last_known?}`: `id` is its kind and its thread (`merge:acme/widget#12`) and stays while it stands, `verb` is the button's words, `target` where it opens (a path of the web UI, or a pull request's address), `since` since when it can be decided (kept from when it was first seen, with the item's row), `cleared_when` the named predicate over the facts that clears it, `run` the live run it is of with that run's step (`{id, step?}`, `runOf`: the step itself, the one whose agent asks, the one that waits for that merge, or the loop's run). `newWorkDecision` refuses one without a thread, a verb, a target, or a predicate it knows, so one with no way out cannot be made. Each is **offered** from the facts and stands until its predicate holds (`offers`, `admit`): there is no dismiss and no snooze.

| `kind` | Verb | Opens | Cleared (`cleared_when`) |
| --- | --- | --- | --- |
| `question` | Answer ("Open request" of an agent's action) | the approval, or the agent | `answered`: answered or withdrawn. An agent that waits at its own prompt is one too, unless that is asked of the operator already, or of the Reeve |
| `approval` | Answer | the approval | `decided` |
| `plan` | Open plan | the plan (a swarm's: its card) | `plan_verdict`: on that revision (`plan:<id>@<revision>`); a new one is a decision of its own |
| `brief` | Open brief | the brief | `brief_worked_through`: stale, or every thing has an outcome and no gate waits on it. One taken out of the review queue waits only while its gate does |
| `gate`, `manual_step` | the step's title | its run | `step_settled`: settled, moot, or waiting for its agent |
| `stuck_review` | Decide: Run another pass (or Watch again), Message the author, End the review | its run | `review_not_stuck`: an author that runs again is not yet one that can be told, so it stands until the reconciler has the loop go on |
| `merge` | Merge #12 (despite …) | the pull request | `merged_or_not_ready`: merged, closed, pushed to, or ready no more |
| `review` | Review #12 | the pull request | `reviewed_or_not_needed`: the operator's approval at this head, a request for changes, or no review is all that is left |
| `bring_home` | Bring home (Take back, of one the worker lost) | the card | `handoff_closed`; a card away on a worker that is done with it, failed it or lost it, as last known while the worker is not reached |
| `stall` | Decide: the thread's own actions | the stall's run, agent or card | `progress`: the stall is the operator's no more |
| `cycle` | Break the loop: the declared conditions, to clear | the card | `loop_broken` |
| `away` | Open on vm-1 | the card | `worker_moved_on`; a worker that asks for the operator with no decision this Legato can read (an older one) |

**Never a decision**, held by a test each: what an agent, the steward, the reconciler, the Reeve or a teammate could do; CI failing, conflicts or changes requested; an agent that is idle, interrupted, restarting or not bound; a pull request with an unmet condition, one whose loop's approval is not at its head, and one stacked on another of the item, which merges first; and information (what an agent says it did, runs that ended, and all of Attention: its items are no facts).

**Whose merge it is.** The operator's when they opened the pull request (`github.operator_login`), one of Legato's Apps or another bot did, or who did, or who the operator is, is not known. Another person's is theirs: the item waits by the condition `merged_by` (source `merge`) and is blocked on them. With auto-merge on, or in the merge queue, GitHub merges it: `landing`.

**One leads.** An item has one row, its `decision`; `also` has the rest. A question or an approval leads, then what frees most (the merge of one of several pull requests frees what waits for that merge, any other all that waits for the item, as the rows had it), then the oldest.

**Rank, and last known** (`needsYou`). Rows are ranked by how many items wait for theirs (`unblocks`), then by `since`, then by key. A decision that rests on a source past its budget (a merge or review, and a stall that rests on it: `github`; a card away: `worker`, behind too while it is not reached; every one: `agents` and `runs`) is `last_known`: in `may_need_you`, unranked. The count is a range, `min` sure and `max` with those. `certain` says no source is behind: only with that, and `max` 0, does nothing need the operator. `next` is then what likely will (`nextLikely`): an item that lands, unless GitHub merges it, else the one furthest through review. The navigation summary's `mission` is `{min, max}`.

**Away.** A main has the decisions of the worker's state as the worker sent them: only those it could have made itself, at an https address or a path of the worker's web UI, without their choices.

### Park

`WorkEngine.Park` is the other way out, and the operator's alone. It lists first: the item's live runs, with those they started, whosever card these are (they end with them), its open loops, its running agents, the requests and notes that wait, its proposed plans and its brief in the queue, with a word (`confirm`) for that list. With that word it stops them, each by its own path (`WorkActors`: cancel the run, close the loop as cancelled, stop the agent if it is still the execution listed (`KillExecutionInSlot`, `ErrAgentReplaced`), withdraw the approval, close the note, reject the plan, take the brief out of the queue), and no other: a list that changed meanwhile is refused (`ErrParkChanged`). The card stays where it is. `work_parks` keeps the reason, with the pull requests at their heads and the decisions it had; the item is `parked` by `parked_by_operator` until work on it begins again, which ends the park for good: a run, loop, handoff or agent, a pull request opened or pushed to, a plan, or something asked. Nothing is stopped unless this process can do all of it; what could not be stopped all the same fails the park (`ErrParkFailed`), and what was kept before stands. One cut short (a crash) is none. A card away on a worker, and one handed here, are refused: theirs to park elsewhere.

### Measures

Each decision that enters or leaves is a line of `work_state_log` with `decision`, `event` and `since` (not among an item's `history`): `entered`; `decided`, by the operator's act; `parked`; `left`, without; `unknown`, where nothing tells (an agent's own prompt, a stall, a loop, a swarm's plan). It is told as the decision leaves, from the threads themselves: a plan's verdict (unknown of an earlier revision), an approval that was decided, a step that went on, a pull request that merged, the operator's review, a stuck review that went on without the reconciler (a fix of its in the last 2 minutes) or was ended. Those of a card that is archived, deleted or handed off are decided. Of a card away only its `bring_home` is logged here.

`GET /api/work-items/measures?days=7` counts them, with the median seconds from decidable to decided, and the operator's acts that were never a decision (answers, verdicts and merges of threads tied to a card, by the IDs they would have had; not those while the card was away, nor what GitHub or another person merged): from the first decision logged on. `without_act` and `never_a_row` should be 0.

## Conditions

A **condition** is a predicate over a target that an item waits for (LEG-740). It answers `met`, `unmet` or `unknown` from facts alone (`workPredicates`), each in one function. **Unknown never clears and never creates a block by itself**: a target whose source is past its budget, or that nothing is known of, answers unknown, and the condition then counts as it was last known (`last_known: true` with `answer: unmet`), as the item's own row has it. `merged` alone is met whatever the age of the read: nothing undoes a merge.

| Predicate | Target | Met when |
| --- | --- | --- |
| `closed` | a ticket's key as its blocked ticket lists it, or a card's ID where it was declared | the card's ticket is closed (Burnlite by its state, Jira by its status category), or a card of no ticket is in Done. A blocker with no card here is open while the blocked ticket lists it |
| `merged` | `owner/name#12` | the pull request merged (`pr_status`); one closed instead never meets it |
| `decided` | a card's ID | the item is not `needs_decision` by anything of its own |
| `running` | `<task>@<instance>` | every pull request of the card merged and the commit the instance runs contains them all |
| `reviewed_by` | `owner/name#12`, the item's own | its merge waits for no required review. Pushed to since it was read, or while GitHub works its merge out, it is as last known |
| `merged_by` | `owner/name#12`, the item's own | it merged, or is ready no more: another person's to merge (§ Decisions) |
| `waits` | a wait's reason | never asked: it goes with the wait |

`running` reads this Legato's commit from its version and a worker's from its advert (`commit`), and each merge commit from `pr_status` (PR tracking reads a merged one again that has none); whether the one contains the other is read from the repository cache and remembered (`CommitContainment`). No answer is one for a minute. A recompute asks only what is remembered (`Contained`): git runs beside it, never under the engine's lock, and the next sweep has the answer. While a commit of Legato's own repository (`releaseRepo`) is not in the cache, `RepositoryService.Ensure` is asked to fetch it, in the background, once in `repository_cache.max_age` (a minute at least); until then it is unknown, and the operator may clear it. Declaring `running` of a card with a pull request of another repository is refused: no instance's commit says anything of it.

**Sources.** Worked out with the item each time, never kept: `ticket` (the open blockers of `remote_meta.blocked_by`, Burnlite's and Jira's, their keys resolved to cards of the same provider through `tasks.remote_id`, else shown bare: two providers may have tickets of one key), `stack` (`merged` of the open pull request whose branch its own is based on, another card's or no card's, on that pull request alone (`on`): the base GitHub gives, else the one recorded with the branch, else the clone's recorded stack), `shared_loop` (`decided` of the card that owns an open loop that holds its pull requests), `review` (`reviewed_by`, where a required review is all the merge waits for and the operator has approved this head or opened it, by the login whose token Legato reads GitHub with, `github.operator_login`, learned again each day, and forgotten at once for another token, which `github.operator_token` tells from a hash of it), `merge` (`merged_by`, of a ready pull request another person opened) and `wait` (a free swarm agent, its swarm's earlier step, its agent to start, its agent's managed hooks). A condition worked out that is met, or unknown and not unmet before, is left out; a ticket's blocker is listed as unknown.

**Declared.** `work_conditions` ([Database](database.md) § Work items) keeps what someone said an item waits for, until it is cleared or comes true (the process that computes clears it, `cleared_by` `met`). Nothing is read from a pull request's text, and none is made of failures that look alike. `WorkEngine.DeclareCondition(by, task, on, reason)` takes `on` as `merged:owner/name#12`, `closed:KEY` or `running:KEY[@instance]` (`here`, or none, is this Legato; a paired worker by name or instance ID), in any process. A key is the declaring card's provider's ticket, else a card's ID, else the one card's that has it; one of two cards is refused, and what is kept is the card's ID. The reason is required, one line of at most 500 bytes; control characters and those that turn the direction of text are dropped from it and from `on`; a repository's name has at most 140 bytes and a number fits 32 bits. 20 stand on one card at most, counted in the write that adds one.

One that stands is given as it is, whatever else holds (the cap, its repository), unless the caller outranks who declared it (operator, then Reeve, steward, agent): then its source, declarer and reason become the caller's, and only who may clear that clears it. A cleared one is dropped after 90 days, with the log of states.

A pull request is **read once** as it is declared, unless it was read within its budget: one that GitHub does not have (or does not let Legato read) is refused, one that cannot be read now, or takes over 10 seconds, stands unknown. An agent, and the steward on an agent's answer, names pull requests of repositories Legato works in alone: a configured or saved repository, or one that a card's code context, a tracked branch or a review loop names. Of another it is told only that, whether or not the pull request exists; nothing is read. The operator and the Reeve name any. What a declaration alone waits for is read apart from everything else afterwards ([Pull requests](pr-tracking.md) § Where a pull request stands).

| Who (`source`) | Declares on | Clears | By |
| --- | --- | --- | --- |
| `agent` (`declared_by`: its execution) | its own card alone, as the owner rules say now (a link may not be written yet) | what an agent or the steward declared on it | `declare_block`/`clear_block`, `legato work` in a session. Refused: the reviewer and briefer slots, a read-only execution, one that does not run, one tied to no card |
| `steward` (the loop's ID) | the card of the pull request a check of its loop fails on | what the steward declared | `legato review-pass answer --replied --blocked-by` (below) |
| `operator`, `reeve` | any card | any | `legato work` on the host, the API. The Reeve's token may not call the API's changes, so what it proposes and the operator approves is recorded as the operator's (its own is LEG-748) |

Refused: what is no condition, a ticket or card Legato does not have, an instance it is not paired with, a pull request that does not exist or closed without merging, `running` of a card outside Legato's own repository (`ErrConditionInvalid`); a caller who may not, a repository Legato does not work in (`ErrConditionNotAllowed`); one met already (`ErrConditionMet`); one that closes a loop, which it names (`ErrConditionCycle`); a card away on a worker (`ErrTaskAway`); no such work item (`store.ErrNotFound`).

**The steward** declares when a loop's author answers a failing check's item with `--replied --blocked-by merged:owner/name#12` (`WorkEngine.AnswerBlockedCheck`): the reply is the answer and, cut to length, the reason; the card is the one of the pull request the check fails on, which must be a layer of that loop and the agent's own card's, whose agent must be running and may declare itself (`AgentCaller`: not read-only, not a reviewer or briefer): of another card's layer of a shared loop it is refused, and the operator says it. Whether the steward watches yet or the loop is at its first passes, the declaration is the loop's. The answer and the declaration are one: what cannot be declared answers nothing, and an answer that cannot be kept undoes what was declared with it. When the operator answers for the loop it is the operator's.

**Blocked** outranks `ready_to_merge`: a pull request that merges after another offers no Merge. A condition holds the whole item, or the one pull request it is `on`; while another can land, the item is judged by that one. An agent still building is `building`, with its conditions listed. **A stack holds landing alone**: a pull request stacked on one that waits (a `stack` condition, or the item's own held one) is held only once its own work is finished, that is, its loop approved it, or no check of it fails and it is ready, or waits only for a review that someone has begun to give (an approval at this head, or a review someone else owes). A draft, a failing one, one nobody has reviewed and one whose checks run are as they would be without the stack: building, or needs review. So a stack's upper pull request is in review while its base is open, and blocked once approved.

**Loops** are found over what is waited for, not over items (`workGraph`): two items may wait for each other at different points (one for the other's decision, the other for its merge). A merge needs what holds its whole item and what holds it alone; a card's closing and running need each of its merges; a decision needs nothing. A loop that would be declared is refused; one worked out is the decision `cycle`. Both are found over the same edges: the unmet conditions of every card (never an unknown one; the rows' for cards not read now), and each card's own stack, whichever is being worked out. What an archived card or one away on a worker waits for is no edge; an archived card's conditions are not read, answered or counted at all.

**Downstream.** `unblocks` of an item is the distinct items in flight that wait for something of it by an unmet condition, directly and then through others; an item in no lane counts for nothing itself. `blocked` of the list is the Blocked lane by what clears it, what frees most first: a ticket's blocker and a card declared to close are one, and each owed review is its own pull request's. A recompute takes in the items that wait for what changed, in turn, those whose pull requests share a loop or a stack with its own, and those that wait for a pull request that was read.

Declaring publishes `EventWorkConditionsChanged` here and tells the other processes over IPC (`work_conditions_changed`, with the instance ID); the process that computes works the card out again (cause `conditions`).

## The progress clock

A thread that makes no progress past its threshold is a **stall** (LEG-741, `work_stall.go`). Progress is a push, a step, phase or pass change, a check finishing, an answer, or a working agent's tool call; `working` by itself is not. Every clock is a time among the facts, so a restart resets none.

| `rule` | Thread | Clock from | Stalled after | Nudge |
| --- | --- | --- | --- | --- |
| `agent_quiet` | a working agent, not a reviewer or briefer | its last tool call, or when it began to work | 20 min; 45 min from the start of a call that runs, when that is later, and for a session whose calls' starts nothing tells (`no_starts`) | tell it |
| `agent_stopped` | the agent a step waits for: idle, in error, interrupted, gone | since it is | 2 min; 20 min for one that has reported no activity yet | prompt the step; resume the agent |
| `author_away` | a loop whose author cannot be told | `away_since` | at once | tell it, or resume it |
| `author_quiet` | a loop's author told of the pass, with answers open, not at work | when it stopped, or the pass ended | 10 min | tell it, or resume it |
| `pass_slow` | a review pass | its start | `review_passes.pass_timeout` | tell the reviewer |
| `pass_unstarted` | a pass that nothing holds back: waits for a reviewer while a slot is free, or on `start` | the slot free (the last pass that ended), or `waiting_since` | 5 min | start the pass |
| `checks_slow` | a check run, while no agent of the item is at work | its start | twice the median of its last 20 runs, at least 20 min | tell the agent |
| `checks_failing` | an approved layer a steward watches whose checks fail, told of at this head, its author not at work | when it was told (`review_loop_items.told_at`), or the loop confirmed this head when that is later | 30 min | tell the author |
| `step_paused` | a paused step | when it paused | at once | run it again |

Each threshold is multiplied by `work.stall_multiplier`, read at each recompute; the pass timeout is `review_passes.pass_timeout` (`WorkLimits`). Counts (3 tries, 2 nudges) are not. A card away on a worker has its worker's answer. Only an item's own loops count, not one a steward holds.

**At work**, of a loop's author: it works with a tool call in the last 20 minutes (or a call that runs), it has a background job that wakes it, its stop hooks check, or it waits for the operator. An author at work on failing checks is not stalled by them; it is once it stops.

**Not a stall**: a pass that waits for a taken slot, for its busy author or for GitHub; what is ready; what waits for something: an item whose every pull request is held by a condition has no stall of its agents and authors, whether or not another thread of it moves; an agent that waits for the Reeve or has an open operator item; an `agent.interview` step, one that waits only for its agent to end, or one held for its hooks; a person as author; a commit status (no start is known: `ci/stack` waits for an approval by design); a ready step whose loop is still reviewing. A rule that rests on GitHub (`checks_slow`, `checks_failing`, a paused ready step) makes no stall while `github` is past its budget, and keeps one that stood (`StalledBy`).

**A stall's key** is its rule, its thread and a mark of what would be progress: the attempt of a step, the head of failing checks, the pass and its answers, the last tool call. Tries and nudges are kept by it (`work_stall_acts`, 90 days), so progress starts the count again and a restart does not. Of a step, whose key stays through its attempt, what came before counts no longer once its agent called tools (or a paused step ran) for over 10 minutes after the last act (`moved_at`): an answer to a prompt is no such progress.

**Healing** (`stall.healing`: `act`, `try`, `of`, `next_at`). Legato's own tries are three, spaced evenly over 10 minutes: `prompt_step` (the step's Prompt to continue), `resume_agent` (an interrupted agent that an open step waits on, a main slot's, one in a sweep; any other interrupted agent stays the operator's) and `retry_step` (a ready step GitHub failed, `ready_failed` or no code, neither gated nor held). `reconcile` is LEG-732's: an author that cannot be told or is interrupted, a ready step refused for its heads; it looks each minute, so ten tries are counted from the clock, whatever its own wait does. `WorkEngine.Heal` makes the tries, after each sweep and beside it, in the process that computes. It reads the facts again before each, and keeps the try before it is made; one that fails counts.

**Nudge** (`stall.nudge`: `act`, `label`, `nudges`, `offered`, `again_at`) does that one thing: `POST /api/work-items/{task_id}/nudge`, the operator's or the Reeve's, who has one for each stall, until it makes progress. Facts are read first. A message opens with `[legato nudge]`. It is logged in `work_state_log` (`from` and `to` the same, cause `nudge by operator`) and counted before it is made, whether or not it works; one that this process cannot make (a pass, where the review engine runs elsewhere) is dropped. The same stall offers the next once its threshold passed again (5 minutes at least).

**Decide.** Once the threshold passed after the second nudge without progress, the item is `needs_decision` by `stalled`, with the decision `stall`, whose choices are the thread's own actions. So is, at once, a stall that nothing of these moves: a step whose agent is gone, a paused ready step that is gated or held, a slow check of an item with no agent to tell.

**What the facts rest on.** `agent_sessions.last_tool_at` (at most every 30 s), `tool_since` and `activity_at`: see [Agent states](agent-states.md) § Progress. `review_loops.waiting_on`/`waiting_since` and `author_stopped_*` replace what the review engine kept in memory; a transition never writes them. `check_runs` has the newest 20 runs of each check that passed or failed, recorded with every read of GitHub.

## Recompute

One process computes, the one that serves the broker, after its links are right (`WorkLinks.After`): the cards an event concerns (250 ms coalesced), and every card in a sweep, at start and each minute. The sweep finds what no event announced, ends Done's day and drops the item of a card that went. A row of `work_items` is written only when the item or the sources behind it changed, and every row of one write has its `revision`; each change of state is a row of `work_state_log` with its cause, kept 90 days ([Database](database.md) § Work items). Other processes serve the rows, and hear of each write and sweep over IPC (`work_items_changed`) as `EventWorkItemsChanged`. An IPC broadcast reaches every Legato of the user, whatever its data folder: the message carries the Legato's instance ID (`service.InstanceID`), and `workItemsHearer` drops another's, as it drops this process's own. `workItemsTeller` sends one message at a time, what is told meanwhile as one (`toldTogether`), each socket waited for 2 seconds (`ipc.BroadcastEach`). A message names 200 items (`WorkItemsNamed`); of more it names none and says `resync`: any may have changed.

Events name their cards where that is cheap (`events.CardsPayload`): the calls owed to a worker, a worker that goes down or is heard again (the cards away on it), and a ticket sync (the cards it changed, an empty list for none). One with no payload, or with no list, asks for a sweep, at most one in 5 seconds.

**As of**: an item's `as_of` is when its facts were last read, whether or not they changed anything, kept in memory and told with each write and sweep. The list's is the last **sweep** known of, when every item was read: one event's recompute moves neither it nor the `agents` and `runs` sources. Once the last sweep is over 2 minutes old (`workEngineLate`), every item is served `behind` on `agents` and `runs`, in every answer, whoever computes. A process that has heard no sweep (at most a minute, while an owner lives) never claims to be fresh: it serves every item behind, as of when the newest row was written, as it first found it.

## Sources

| Source | Budget | Read |
| --- | --- | --- |
| `github` | 10 min, or `github.resolved_poll_interval_seconds` + 2 min: 12 min by default | the oldest open pull request's read |
| `agents`, `runs` | 60 s | with the sweep; behind once one is missed (2 min) |
| `tickets` (`of`: the provider) | 15 min, or twice its `sync_interval_seconds` + 1 min | the provider's last pull that worked |
| `worker` (`of`: its instance) | 60 s | when the worker was last heard; behind too while the state it sent rests on a source behind there |

`github` and `tickets` are read again on schedules of their own, so a budget (`NewWorkBudgets`) is at least the interval, the tick that looks for what is due (a minute for PR tracking; at most the interval itself for the ticket sync) and a minute for the read: one that is read on time never goes in and out of `behind`, which would write its rows each time. An item's `behind` names those past their budgets; being behind changes no state by itself.

## API

The reads are `ClassRead`, so the Reeve may call them, authenticated as the rest, served by any process from what is kept; `503` without the engine, `405` for another method.

- `GET /api/work-items`: `{as_of, revision, sources: [{name, of?, read_at, behind?}], lanes: {needs_you, stalled, blocked, moving, done}, needs_you: {min, max, certain, items: [task_id], may_need_you: [task_id], next?: {task_id, key, text}}, items, blocked: [{predicate, target, label, of?, unblocks}], untied: [{kind, thread_id, title?, since?}], parked, parked_started, load}`. `items` are those of a lane, so the counts add up to them (`lanes.needs_you` counts those last known too); `parked` counts the parked ones, `parked_started` those of them in a column named Doing or Review, and items done before today are in neither. `untied` is `WorkLinks.Untied`, read then. `load` is `GET /api/agents/load`'s answer ([Web UI](web-ui.md) § Load).
- An item: `{task_id, key, title?, column?, state, lane?, reason?, rule, pass?, last_progress_at?, slow?: {since, at}, conditions, stall?, decision?, also?, unblocks: {count, items: [{task_id, key, title?, state, lane, direct}]}, behind, worker?: {instance_id, name, as_of?}, revision, as_of}`. `conditions` are those not met, `[{id?, predicate, target, label, source, declared_by?, reason?, on?, answer, last_known?, of?: {task_id, key}}]`, `id` a declared one's, none for an item that is done; `stall` is `{key, rule, since, healing? | nudge?}`; `decision` and `also` as above (§ Decisions). `slow`, of a moving item, is the first of its clocks to be half way to a stall: since when it runs, and when half its threshold is over (`WorkFacts.slow`; none by a source past its budget). `worker` is the worker of a card away on one, `as_of` when it worked the state out, absent from one that sends none.
- `GET /api/work-items/{task_id}`: the item's fields, its state as it is kept, at its `as_of`; `facts` as they are **now**, read at `facts_read_at`, so they may say what the state does not yet; `sources` (`agents` and `runs` as the state has them, each other as it was last read); and `history` (`[{id, task_id, from_state, to_state, reason, cause, at}]`, newest first, 200 at most). `404` for no item. With them, for its page (below): `state_since`, `repos`, `because`, `why`, `lifecycle`, `prs`, `agents`, `attention`, `cards`.
- `GET /api/work-items/disagreements[?open=true]`: below.
- `POST /api/work-items/{task_id}/conditions` `{on, reason}`: `201` with the condition, `{id, task_id, predicate, target, label, source, declared_by, reason, created_at}`. `DELETE /api/work-items/{task_id}/conditions/{id}`, or `…/conditions?on=<condition>`: `{"status": "ok"}`. `task_id` is the card's ID or its ticket's key. Both are `ClassChange`, the operator's: `400` for no condition, `403` not allowed, `404` no item or none that stands, `409` met already, a loop or an away card.
- `POST /api/work-items/{task_id}/nudge`: `200` `{task_id, act, label, nudges}`; `403` not allowed, `404` no item, `409` nothing to nudge (not stalled, healing, yours to decide), nudged already, or a card away, `502` it failed, or this process cannot make it. `ClassChange`.
- `POST /api/work-items/{task_id}/threads` `{kind, thread_id}`, kind `run`, `loop` or `agent` (its execution): ties a thread tied to no work, or by such a choice before, to the card ([Database](database.md) § Links), `200` `{status}`; `400` another kind, `403` not allowed, `404` no card, or no such thread, `409` a card away. `ClassChange`.
- `POST /api/work-items/{task_id}/park` `{reason, confirm?}`: `200` `{task_id, key, reason, stops: [{act, id, label}], confirm, parked}`; without `confirm` it only lists. `400` no reason, `403` not allowed, `404` no item, `409` the list changed, or a card away, `502` something could not be stopped. `ClassRisky`.
- `GET /api/work-items/measures[?days=7]` (90 at most): `{days, since?, entered, decided, parked, without_act, unknown, never_a_row, decide_seconds, left: [line], acts: [{decision, task_id, title?, at}]}`.
- WebSocket `work_items_changed` `{task_ids, revision}`, for each write of this process's engine or another's; `{resync: true, revision}` with no `task_ids` when any may have changed. A sweep that found nothing is not sent: its time is in the next read's `as_of`.

### One item's page

`Show` adds what the drill-down (LEG-744, [Web UI](web-ui.md) § One work item) draws, so a page works out nothing. All of it is as the facts are now (`facts_read_at`), but for the state, its decision and its `conditions`, which are as kept.

- `lifecycle: [{name, status, detail?, at?}]` (`workLifecycle`, pure: facts, kept state, log): **Built**; each run of review passes, which ends with an approval, the next being a **Re-entry** (`Review passes 1–3`, `Re-entry, passes 4–5`), whose detail has why it was entered, from the change to `in_review` the log has between the two; **Brief and ready**, of an item with a loop; **Merge**, which is `now` while the leading decision is a merge (despite failing checks too), or a review no stage before it is at, with the decision's reason. `status` is `done`, `now` or `ahead`, and `detail` of one ahead what it waits on. Without a loop, Review is what its required reviews stand at (left out when none is required). None for a card away on a worker, and for one at rest without a pull request. A discarded pass is in no run.
- `why: {rule, text, facts: [{text, at?}]}` and `because: [{text, at?}]` (`work_explain.go`, pure): the rule in words (`ruleTexts`, every rule of the table has one, held by a test; `worker:<rule>` is its worker's), the facts in words, and what the leading decision rests on besides its reason: of a stuck review the last pass's line, what was pushed since and the approvals that stand; of a merge or review GitHub's word, the loop's approval of the head and who approved.
- `prs: [{repo, number, title?, url, status, waits_for?}]`: `status` is LEG-725's (`PRStatusView`), those that ended last.
- `agents: [{execution_id, task_id, agent_id?, role, kind?, status, activity?, since?, ended_at?, earlier?}]`: the newest of each role on each task, ended ones too, those that run first. A role is `author` (of a loop), `reviewer`, `briefer`, a named slot's or a swarm's own word, else `agent`; reviewers and briefers are those of the item's loops, also where another card's loop holds its pull requests. `agent_id` opens one that runs or can be resumed.
- `attention`: the open Attention items tied to it by its links, as `{id, title, reason?, tier, since?, navigation}`.
- `cards: {task_id: {key, title?}}`: the cards of its loops' pull requests. In `facts`, `Show` alone also fills each pass's `line` (its summary's first line, else why it ended, else its verdict) each layer's `task`, the card its pull request is of, and `approved`, its loop's approval being of the head it is at now; and each brief's `current`, the newest of a loop whose pull requests no newer loop holds (`work_current.go`). The lifecycle counts current briefs alone.

Cost is not here: it is `GET /api/report/usage?task=<key>` ([Token usage](token-usage.md)).

## Handed-off cards

A worker's engine derives the state of its own card, and its summary rows (pull and Events) carry it as `work`: `{state, lane, reason, rule, pass, last_progress_at, conditions, decision, behind?, as_of}` (`service.WorkerWork`, `WorkEngine.Carried`; given to the handoff service by `carryWork`). None while its engine has worked out nothing. A state that could not be read (a database error) is not none: the handoff's row is left out of that send, neither sent nor told gone, and a pull, whose missing rows a main takes for lost, fails instead; the main keeps what it has. `behind` names what it rests on that is past its budget there, with `agents` and `runs` once its engine misses a sweep, by the worker's own clock: the main compares no clocks. `EventWorkItemsChanged` wakes the stream. A row that differs only in activity or `work` goes at most once a second, and one that differs only in `as_of` once a minute; the main keeps that one without telling its board (`publishRow`).

The main keeps it with the away row (`last_summary`, `AwayTask.Work`) and `Derive` copies it, its rule as `worker:<rule>`: the main never derives it again. It trusts no more of it than it must (`keptWork`): a state it does not know is none, every text is cut at 500 bytes, 20 conditions are kept (without their IDs and cards, which are the worker's), and the lane is the state's own, worked out here; `done` leaves Done when this Legato's day of its last progress ends (and a progress more than 5 minutes to come is no day). Each row may change the item, but the log of states has at most one change a minute of a card away on a worker (`workerChangeEvery`): what the worker said meanwhile is left out, the next is logged from the last one logged, and where it settled is logged by the next recompute, the sweep at the latest. The bound is kept across a restart: it starts from the log. Name and `as_of` are joined as the item is served (`workersOf`), so a state that still holds writes nothing.

A worker that sends no `work` (an older one) gives its summary as the board words it, by `away`, "Away on vm-1: working": needs you is `needs_decision`, in review `in_review`, and any other word (starting, working, idle, ended, interrupted, coming back, unreachable, not accepted) `building`. Done, failed and lost, of any worker, are the decision `bring_home`. A handoff the worker lost gives up its state, and says lost.

## Elsewhere

What the surfaces beside Mission Control show of the work (LEG-746, `work_shown.go`). Each reads what is kept, in any process, in one batch for a whole answer (`service.WorkReader`, which `WorkEngine` is), and works out no state. Where there is no engine, or an older server, a surface says nothing of the work: none has a fallback.

- **`work`** (`CardWork`: `{task_id, key, state, lane?, reason?, pass?, last_progress_at?, decision?, behind, worker?, as_of}`, the fields named as the item's; `decision` is `{id, kind, verb, target, reason, since, choices?, run?, last_known?}`) is on the cards of `GET /api/board`, `GET /api/tasks/{id}` and its summary, and the agents of `GET /api/agents` (compact too) and the WebSocket's `agent_list`, each by the item its execution is tied to (`AgentWork`, through the links). A card away on a worker has the worker's own. Absent for a parked card; no `lane` for one done before today, which shows none. What an item unblocks is not in it.
- **Runs.** `GET /api/workflow-runs/{id}` has `work` (`RunWork`: `{item?, decisions}`, the item's decisions whose `run` is this one, the leading first). A run's `needs_attention` and `attention_reason`, in every answer of the server (the list, the stats, the agents graph, a step action's), are those decisions': `true` and the first's reason, or neither (`showRuns`, `showRunView`, `showGraphRuns`). An attempt's `needs_attention` is a decision at its step; its `attention_reason` stays why its agent stopped. `enrichWorkflowAttention` still works those out, as facts for the `workflows` Attention producer alone. The run page's Needs you list is the decisions, with the page's own controls for each (`lib/runNeedsYou.ts`); a node is Needs you when a decision is at its step. A run tied to no card has no decision, and is in Mission Control's untied lane.
- **Counts** (`WorkCounts`). `GET /api/navigation-summary`: `mission`, `lanes`, and `workflow_attention`, the runs a decision is of; `agents` is by glance. MQTT: the agents by glance under the entity IDs they had, and `work_needs_you`, `work_stalled`, `work_blocked`, `work_moving` and `work_done_today` beside them.
- **Agents.** Glance stays an agent's own state, and what groups the lists. The item's state is beside it (`WorkLine`; a line in the TUI's list, a word on its tiles; a bar of the lane's colour on a Stream Deck tile). The Stream Deck's tiles and the glasses' list go by `glance`.
- `web/src/lib/__tests__/fixtures/work-surfaces.json` is one set of items as all of this is served (`TestEverySurfaceReadsTheSameState`; `LEGATO_UPDATE_GOLDEN=1` writes it again), which the tests of the server, the web card, agent row and run page and the TUI card are drawn from.

## The disagreement log

At each recompute, two seconds later and beside the engine (`WorkDisagreements.Run`, so a slow surface never holds it up and the surfaces have heard the same event), each item is held against four surfaces:

| `surface` | What it says (`surface_says`) | Agrees when |
| --- | --- | --- |
| `card` | the work its card shows (`CardWork`): `needs you: <state>` or `nothing`. An ephemeral task has no card | both or neither say needs you (the item by its lane) |
| `attention` | the open items of the needs-you tier tied to the item by its links: their signal kinds, or `nothing` | the same |
| `run` | which of its live runs show a decision (`RunWork`): their IDs, or `nothing` | a run that asks has an item in Needs you; a `gate` or `manual_step` item has a run that asks |
| `shipping` | its own loops (open, or approved while a run of it goes on) as `judgeShipping` has them: `ready: <phase>`, `needs you: <phase>`, or the phase | ready or needs you has an item in Needs you; `ready_to_merge` has Ready; `needs_review` and `stuck_loop` have needs you |

A disagreement is recorded once: `{id, task_id, surface, item_says (the state), surface_says, rule, revision (the item's), at, resolved_at?}`. Either answer changing resolves it and records another; agreeing again, or the item going, resolves it, and one that returns is recorded anew. A resolved one is dropped 30 days after it was recorded. A surface that fails, or that this process does not have, leaves its rows as they are. It reads what those surfaces read, for the recomputed items only, and changes nothing of them: the cards' and the runs' work, Attention's items and the links in bulk, and each shown loop as its page does. The card and the run page read the engine since LEG-746, so theirs is a row only while a kept row is not what was computed. With nothing to record, resolve or drop it writes nothing. Rows of a second or two are a surface that had not caught up.

## What later tickets add

The page's actions (LEG-745), Shipping and the Attention stream reading the engine (LEG-747), the Reeve and the rest of `legato work` (`list`, `show`) on this API (LEG-748), and retiring what the surfaces work out themselves (LEG-749).
