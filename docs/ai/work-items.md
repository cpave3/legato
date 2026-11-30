# Work items

Which state each work item is in, worked out in one place from facts with the time they were read (Mission Control, LEG-736; built in LEG-739). It runs **in shadow**: no screen reads it yet, and the disagreement log says where the surfaces that work out their own answer differ.

A **work item** is a card (`tasks.id`) and every thread tied to it ([Database](database.md) § Links). Not a work item: a Reeve session, a run's own task, a swarm part, and an ephemeral task with nothing live.

## Files

| File | What it holds |
| --- | --- |
| `internal/service/work_facts.go`, `work_facts_read.go` | `WorkFacts`, the sources and budgets; one read of the facts of any number of cards |
| `internal/service/work_state.go` | `Derive(facts, now)`, the table |
| `internal/service/work_predicates.go`, `work_conditions_read.go`, `work_cycles.go`, `work_unblocks.go` | Conditions: the predicates; what each item waits for and what is known of it; loops; what waits for an item |
| `internal/service/work_declare.go`, `work_blocked_check.go` | Declaring and clearing conditions, and who may; the steward's |
| `internal/service/work_containment.go` | Whether a commit contains another, from the repository cache (`running`) |
| `internal/service/work_engine.go`, `work_engine_times.go` | `WorkEngine`: recompute, sweep, `List`, `Get`, `Facts`, `History`, `Sources`, `Carried`; when each item was read, as computed or heard |
| `internal/service/worker_work.go` | What a main keeps of the state a worker sends |
| `internal/service/work_view.go` | `View` and `Show`, what the API serves |
| `internal/service/work_disagreements.go` | The disagreement log |
| `internal/engine/store/work_items.go`, `work_disagreements.go`, `work_conditions.go`, `work_condition_facts.go` | The tables, and the bulk reads of facts and conditions |
| `internal/server/work_items.go`, `work_conditions.go` | The API and the live message |
| `internal/cli/work.go`, `mcp_work.go`, `cmd/legato/work_cmd.go` | `legato work`, its broker operations, `declare_block` and `clear_block` |
| `cmd/legato/work_links_runtime.go`, `work_items_ipc.go` | `startWork`: links, engine, log, in each process; what they tell each other |

## Facts

`readWorkFacts` reads everything tied to a set of cards in one go: a query or two for each kind of thread, whatever the number of cards, and besides them a read of each live run (its steps), each ready brief that is its loop's newest written one, as the review queue has it (its items), each ready tour (its chapters) and each repository with a pull request. A closed loop is read for 7 days (`workLoopKept`) after it closed, and past that only when it ended approved and one of its pull requests is open: the rules that read a loop's approval (`ready_to_merge`, `needs_review`, `landing`) need no other, and an older one ends no day and is no progress. A card one of whose threads cannot be read has no facts that time: it keeps its last row, at that row's time (so it falls behind), is logged once, and stops no other card. A fact **copies** what another part of Legato says and judges nothing: a pull request's verdict (`PRStatus`, LEG-725), a loop's phase, reason, steward and passes, a live run's steps under way or stopped, an agent's activity, glance and stage, plans, briefs, queue entries, pending approvals and open operator items, the open handoff on its main (`away`) or worker (`handoff`). Each carries `read_at`. Facts are not kept: `GET /api/work-items/{task_id}` reads them again, in any process.

**Waits** (`WorkWaitFact`) are what Legato already records a thread waits for before it starts or goes on: a reviewer slot, a swarm slot or step, a handoff not started, an answer of the Reeve, a step's managed hooks, an author that cannot be told, a step waiting on its service. They are copied with their `since`; those an item cannot end by itself are conditions (§ Conditions). There is no agent limit and so no start queue and no `queued` state (LEG-738).

## States

`Derive` is pure: no store, no clock, no function declared elsewhere, held by a test, so a fixture of facts (`internal/service/testdata/work_items/*.json`) is a test of it. It is the only code that says needs you, blocked, stalled or ready. First match wins:

| State | Lane | Rule (`rule`) |
| --- | --- | --- |
| the worker's | that state's | `worker:<rule>` for a card away on a worker that sends a state this Legato knows; `away`, its summary as a state, for one that does not (§ Handed-off cards) |
| `done` | Done until local midnight, then none | `prs_ended` every pull request merged or closed; `done_column` none, and the card in Done. Nothing live either way |
| `parked` | none | `nothing_live` not done, and nothing live |
| `needs_decision` | Needs you | `question`, `approval`, `agent_asks`, `plan`, `gate`, `manual_step`, `brief`, `stuck_loop`, `cycle`: raw, every open one counts (LEG-742 admits fewer). `brief`: a ready brief with things the operator has not worked through, whether or not a gate waits for that; one taken out of the review queue only while its gate does. `cycle`: "Break the loop: …", an item in a loop of conditions |
| `blocked` | Blocked | `condition` it has an unmet condition, none of its open pull requests can land without it, and nothing of it moves: no agent works, no step is under way, no loop reviews. "Waits for #12 to merge (its schema first), and 1 more" |
| `ready_to_merge` | Needs you | `layers_ready` the verdict of every open pull request that can land is ready, at the head its loop approves when it has one |
| `needs_review` | Needs you | `only_review_left` the rest that can land wait only for a required review, by their verdicts: branch protection that asks for approvals may block for another reason: raw |
| `in_review` | Moving | `loop_open` an open loop that has not approved it; `head_moved` one that approved another head |
| `landing` | Moving | `approved` its loop, and something takes it on: the steward watches, checks of an open pull request run, or a step marks it ready (running or paused). Not while its steward is held, nor while it waits with nothing to land: that, and one that closed with checks failing and nobody on it, is `building` |
| `building` | Moving | `agent_running`, `step_running`, `open_thread` |

`stalled_nudge` and `stalled_healing` (LEG-741) are reserved: their lane is served, always empty. Live: an open run, a loop of its own, a handoff, a running agent; an open pull request keeps an item from done and parked.

## Conditions

A **condition** is a predicate over a target that an item waits for (LEG-740). It answers `met`, `unmet` or `unknown` from facts alone (`workPredicates`), each in one function. **Unknown never clears and never creates a block by itself**: a target whose source is past its budget, or that nothing is known of, answers unknown, and the condition then counts as it was last known (`last_known: true` with `answer: unmet`), as the item's own row has it. `merged` alone is met whatever the age of the read: nothing undoes a merge.

| Predicate | Target | Met when |
| --- | --- | --- |
| `closed` | a ticket's key, or a card's ID | the card's ticket is closed (Burnlite by its state, Jira by its status category), or a card of no ticket is in Done. A blocker with no card here is open while the blocked ticket lists it |
| `merged` | `owner/name#12` | the pull request merged (`pr_status`); one closed instead never meets it |
| `decided` | a card's ID | the item is not `needs_decision` by anything of its own |
| `running` | `<task>@<instance>` | every pull request of the card merged and the commit the instance runs contains them all |
| `reviewed_by` | `owner/name reviewers` | the pull request's merge waits for no required review |
| `waits` | a wait's reason | never asked: it goes with the wait |

`running` reads this Legato's commit from its version and a worker's from its advert (`commit`), and each merge commit from `pr_status` (PR tracking reads a merged one again that has none); whether the one contains the other is read from the repository cache and remembered (`CommitContainment`). A repository with no copy, or whose copy lacks a commit, is unknown: the operator clears it.

**Sources.** Worked out with the item each time, never kept: `ticket` (the open blockers of `remote_meta.blocked_by`, Burnlite's and Jira's, their keys resolved to cards through `tasks.remote_id`, else shown bare), `stack` (`merged` of the open pull request whose branch its own is based on, another card's or no card's, on that pull request alone (`on`): the base GitHub gives, else the one recorded with the branch, else the clone's recorded stack), `shared_loop` (`decided` of the card that owns an open loop that holds its pull requests), `review` (`reviewed_by`, where a required review is all the merge waits for and the operator has approved this head or opened it, by the login whose token Legato reads GitHub with) and `wait` (a free swarm agent, its swarm's earlier step, its agent to start, its agent's managed hooks). A condition worked out that is met, or unknown and not unmet before, is left out; a ticket's blocker is listed as unknown.

**Declared.** `work_conditions` ([Database](database.md) § Work items) keeps what someone said an item waits for, until it is cleared or comes true (the process that computes clears it, `cleared_by` `met`). Nothing is read from a pull request's text, and none is made of failures that look alike. `WorkEngine.DeclareCondition(by, task, on, reason)` takes `on` as `merged:owner/name#12`, `closed:KEY` or `running:KEY[@instance]` (`here`, or none, is this Legato; a paired worker by name or instance ID), in any process; the same one again gives the one that stands. The reason is required, one line of at most 500 bytes; 20 stand on one card at most.

| Who (`source`) | Declares on | Clears | By |
| --- | --- | --- | --- |
| `agent` (`declared_by`: its execution) | its own card alone, by its link | what an agent or the steward declared on it | `declare_block`/`clear_block`, `legato work` in a session. Refused: the reviewer and briefer slots, a read-only execution, one that does not run, one tied to no card |
| `steward` (the loop's ID) | the card of the pull request a check of its loop fails on | what the steward declared | `legato review-pass answer --replied --blocked-by` (below) |
| `operator`, `reeve` | any card | any | `legato work` on the host, the API. The Reeve's token may not call the API's changes, so what it proposes and the operator approves is recorded as the operator's (its own is LEG-748) |

Refused: what is no condition, a ticket or card Legato does not have, an instance it is not paired with, a pull request closed without merging (`ErrConditionInvalid`); a caller who may not (`ErrConditionNotAllowed`); one met already (`ErrConditionMet`); one that closes a loop, which it names (`ErrConditionCycle`); a card away on a worker (`ErrTaskAway`); no such work item (`store.ErrNotFound`).

**The steward** declares when a loop's author answers a failing check's item with `--replied --blocked-by merged:owner/name#12` (`WorkEngine.AnswerBlockedCheck`): the reply is the answer and, cut to length, the reason; the card is the one linked to the pull request the check fails on, which must be a layer of that loop, so a shared loop's author may say it of another card's layer too. Whether the steward watches yet or the loop is at its first passes, the declaration is the loop's. What cannot be declared answers nothing. When the operator answers for the loop it is the operator's.

**Blocked** outranks `ready_to_merge`: a pull request that merges after another offers no Merge. A condition holds the whole item, or the one pull request it is `on` and those of the item stacked on it; while another can land, the item is judged by that one. An agent still building is `building`, with its conditions listed. A stack's upper pull request is in review while its base is open, and blocked once approved.

**Loops** are found over what is waited for, not over items (`workGraph`): two items may wait for each other at different points (one for the other's decision, the other for its merge). A merge needs what holds its whole item and what holds it alone; a card's closing and running need each of its merges; a decision needs nothing. A loop that would be declared is refused; one worked out is the decision `cycle`.

**Downstream.** `unblocks` of an item is the distinct items in flight that wait for something of it by an unmet condition, directly and then through others; an item in no lane counts for nothing itself. `blocked` of the list is the Blocked lane by what clears it, what frees most first. A recompute takes in the items that wait for what changed, in turn, those whose pull requests share a loop or a stack with its own, and those that wait for a pull request that was read.

Declaring publishes `EventWorkConditionsChanged` here and tells the other processes over IPC (`work_conditions_changed`, with the instance ID); the process that computes works the card out again (cause `conditions`).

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

- `GET /api/work-items`: `{as_of, revision, sources: [{name, of?, read_at, behind?}], lanes: {needs_you, stalled, blocked, moving, done}, items, blocked: [{predicate, target, label, of?, unblocks}], untied: [{kind, thread_id, title?, since?}], parked, load}`. `items` are those of a lane, so the counts add up to them; `parked` counts the parked ones, and items done before today are in neither. `untied` is `WorkLinks.Untied`, read then. `load` is `GET /api/agents/load`'s answer ([Web UI](web-ui.md) § Load).
- An item: `{task_id, key, title?, column?, state, lane?, reason?, rule, pass?, last_progress_at?, conditions, decision?, unblocks: {count, items: [{task_id, key, title?, state, lane, direct}]}, behind, worker?: {instance_id, name, as_of?}, revision, as_of}`. `conditions` are those not met, `[{id?, predicate, target, label, source, declared_by?, reason?, on?, answer, last_known?, of?: {task_id, key}}]`, `id` a declared one's, none for an item that is done; `decision` is absent until LEG-742. `worker` is the worker of a card away on one, `as_of` when it worked the state out, absent from one that sends none.
- `GET /api/work-items/{task_id}`: the item's fields, its state as it is kept, at its `as_of`; `facts` as they are **now**, read at `facts_read_at`, so they may say what the state does not yet; `sources` (`agents` and `runs` as the state has them, each other as it was last read); and `history` (`[{id, task_id, from_state, to_state, reason, cause, at}]`, newest first, 200 at most). `404` for no item.
- `GET /api/work-items/disagreements[?open=true]`: below.
- `POST /api/work-items/{task_id}/conditions` `{on, reason}`: `201` with the condition, `{id, task_id, predicate, target, label, source, declared_by, reason, created_at}`. `DELETE /api/work-items/{task_id}/conditions/{id}`, or `…/conditions?on=<condition>`: `{"status": "ok"}`. `task_id` is the card's ID or its ticket's key. Both are `ClassChange`, the operator's: `400` for no condition, `403` not allowed, `404` no item or none that stands, `409` met already, a loop or an away card.
- WebSocket `work_items_changed` `{task_ids, revision}`, for each write of this process's engine or another's; `{resync: true, revision}` with no `task_ids` when any may have changed. A sweep that found nothing is not sent: its time is in the next read's `as_of`.

## Handed-off cards

A worker's engine derives the state of its own card, and its summary rows (pull and Events) carry it as `work`: `{state, lane, reason, rule, pass, last_progress_at, conditions, decision, behind?, as_of}` (`service.WorkerWork`, `WorkEngine.Carried`; given to the handoff service by `carryWork`). None while its engine has worked out nothing. A state that could not be read (a database error) is not none: the handoff's row is left out of that send, neither sent nor told gone, and a pull, whose missing rows a main takes for lost, fails instead; the main keeps what it has. `behind` names what it rests on that is past its budget there, with `agents` and `runs` once its engine misses a sweep, by the worker's own clock: the main compares no clocks. `EventWorkItemsChanged` wakes the stream. A row that differs only in activity or `work` goes at most once a second, and one that differs only in `as_of` once a minute; the main keeps that one without telling its board (`publishRow`).

The main keeps it with the away row (`last_summary`, `AwayTask.Work`) and `Derive` copies it, its rule as `worker:<rule>`: the main never derives it again. It trusts no more of it than it must (`keptWork`): a state it does not know is none, every text is cut at 500 bytes, 20 conditions are kept (without their IDs and cards, which are the worker's), and the lane is the state's own, worked out here; `done` leaves Done when this Legato's day of its last progress ends (and a progress more than 5 minutes to come is no day). Each row may change the item, but the log of states has at most one change a minute of a card away on a worker (`workerChangeEvery`): what the worker said meanwhile is left out, the next is logged from the last one logged, and where it settled is logged by the next recompute, the sweep at the latest. The bound is kept across a restart: it starts from the log. Name and `as_of` are joined as the item is served (`workersOf`), so a state that still holds writes nothing.

A worker that sends no `work` (an older one) gives its summary as the board words it, by `away`, "Away on vm-1: working": needs you is `needs_decision`, in review `in_review`, done `done` (its day by the card's own progress here), and any other word (starting, working, idle, ended, interrupted, coming back, failed, lost, unreachable, not accepted) `building`. A handoff the worker lost gives up its state, and says lost.

## The disagreement log

At each recompute, two seconds later and beside the engine (`WorkDisagreements.Run`, so a slow surface never holds it up and the surfaces have heard the same event), each item is held against four surfaces:

| `surface` | What it says (`surface_says`) | Agrees when |
| --- | --- | --- |
| `card` | the board card's needs-you block (`NeedsYouByTask`), its main agent's waiting, or its worker's needs you: `needs you: approval, question, plan, agent, …` or `nothing`. An interrupted agent is no needs you; an ephemeral task has no card | both or neither say needs you (the item by its lane) |
| `attention` | the open items of the needs-you tier tied to the item by its links: their signal kinds, or `nothing` | the same |
| `run` | which of its live runs say `NeedsAttention`: their IDs, or `nothing` | a run that asks has an item in Needs you; a `gate` or `manual_step` item has a run that asks |
| `shipping` | its own loops (open, or approved while a run of it goes on) as `judgeShipping` has them: `ready: <phase>`, `needs you: <phase>`, or the phase | ready or needs you has an item in Needs you; `ready_to_merge` has Ready; `needs_review` and `stuck_loop` have needs you |

A disagreement is recorded once: `{id, task_id, surface, item_says (the state), surface_says, rule, revision (the item's), at, resolved_at?}`. Either answer changing resolves it and records another; agreeing again, or the item going, resolves it, and one that returns is recorded anew. A resolved one is dropped 30 days after it was recorded. A surface that fails, or that this process does not have (runs, without a workflow service), leaves its rows as they are. It reads what those surfaces read, for the recomputed items only, and changes nothing of them: the board's sources once for a comparison (`NeedsYouReaders`, which the board reads too, Attention's items among them), the agents and links in bulk, and each live run and shown loop as its page does. With nothing to record, resolve or drop it writes nothing. Rows of a second or two are a surface that had not caught up.

## What later tickets add

The progress clock and stalls (LEG-741), decisions (LEG-742), the page (LEG-743 to LEG-745), the board, agent lists and TUI reading the engine (LEG-746), the Reeve and the rest of `legato work` (`list`, `show`) on this API (LEG-748), and retiring what the surfaces work out themselves (LEG-749).
