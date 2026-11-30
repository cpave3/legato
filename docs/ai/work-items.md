# Work items

Which state each work item is in, worked out in one place from facts with the time they were read (Mission Control, LEG-736; built in LEG-739). It runs **in shadow**: no screen reads it yet, and the disagreement log says where the surfaces that work out their own answer differ.

A **work item** is a card (`tasks.id`) and every thread tied to it ([Database](database.md) § Links). Not a work item: a Reeve session, a run's own task, a swarm part, and an ephemeral task with nothing live.

## Files

| File | What it holds |
| --- | --- |
| `internal/service/work_facts.go`, `work_facts_read.go` | `WorkFacts`, the sources and budgets; one read of the facts of any number of cards |
| `internal/service/work_state.go` | `Derive(facts, now)`, the table |
| `internal/service/work_engine.go` | `WorkEngine`: recompute, sweep, `List`, `Get`, `Facts`, `History`, `Sources`, `Carried` |
| `internal/service/work_view.go` | `View` and `Show`, what the API serves |
| `internal/service/work_disagreements.go` | The disagreement log |
| `internal/engine/store/work_items.go`, `work_disagreements.go` | The tables, and the bulk reads of facts |
| `internal/server/work_items.go` | The API and the live message |
| `cmd/legato/work_links_runtime.go` | `startWork`: links, engine, log, in each process |

## Facts

`readWorkFacts` reads everything tied to a set of cards in one go, one query for each kind of thread, whatever the number of cards. A fact **copies** what another part of Legato says and judges nothing: a pull request's verdict (`PRStatus`, LEG-725), a loop's phase, reason, steward and passes, a live run's steps under way or stopped, an agent's activity, glance and stage, plans, briefs, queue entries, pending approvals and open operator items, the open handoff on its main (`away`) or worker (`handoff`). Each carries `read_at`. Facts are not kept: `GET /api/work-items/{task_id}` reads them again, in any process.

**Waits** (`WorkWaitFact`) are what Legato already records a thread waits for before it starts or goes on: a reviewer slot, a swarm slot or step, a handoff not started, an answer of the Reeve, a step's managed hooks, an author that cannot be told, a step waiting on its service. They are copied with their `since` and decide no state yet: there is no agent limit and so no start queue and no `queued` state (LEG-738). Conditions (LEG-740) make blocked items of them.

## States

`Derive` is pure: no store, no clock, no function declared elsewhere, held by a test, so a fixture of facts (`internal/service/testdata/work_items/*.json`) is a test of it. It is the only code that says needs you, blocked, stalled or ready. First match wins:

| State | Lane | Rule (`rule`) |
| --- | --- | --- |
| the worker's | the worker's | `worker:<rule>` for a card away on a worker that sends its state; `away` (building) with its summary for one that does not |
| `done` | Done until local midnight, then none | `prs_ended` every pull request merged or closed; `done_column` none, and the card in Done. Nothing live either way |
| `parked` | none | `nothing_live` not done, and nothing live |
| `needs_decision` | Needs you | `question`, `approval`, `agent_asks`, `plan`, `gate`, `manual_step`, `brief`, `stuck_loop`: raw, every open one counts (LEG-742 admits fewer) |
| `ready_to_merge` | Needs you | `layers_ready` every open pull request's verdict is ready, at the head its loop approves when it has one |
| `needs_review` | Needs you | `only_review_left` the rest wait only for a required review: raw |
| `in_review` | Moving | `loop_open` an open loop that has not approved it; `head_moved` one that approved another head |
| `landing` | Moving | `approved` |
| `building` | Moving | `agent_running`, `step_running`, `open_thread` |

`blocked` (LEG-740), `stalled_nudge` and `stalled_healing` (LEG-741) are reserved: their lanes are served, always empty. Live: an open run, a loop of its own, a handoff, a running agent; an open pull request keeps an item from done and parked.

## Recompute

One process computes, the one that serves the broker, after its links are right (`WorkLinks.After`): the cards an event concerns (250 ms coalesced), and every card in a sweep, at start and each minute. The sweep finds what no event announced, ends Done's day and drops the item of a card that went. A row of `work_items` is written only when the item or the sources behind it changed, and every row of one write has its `revision`; each change of state is a row of `work_state_log` with its cause, kept 90 days ([Database](database.md) § Work items). Other processes serve the rows, and hear of each write and sweep over IPC (`work_items_changed`) as `EventWorkItemsChanged`.

**As of**: `as_of` is when an item's facts were last read, whether or not they changed anything, kept in memory and told with each sweep. A process that heard nothing yet serves the rows' own times.

## Sources

| Source | Budget | Read |
| --- | --- | --- |
| `github` | 10 min | the oldest open pull request's read |
| `agents`, `runs` | 60 s | with the facts; for the whole, behind once a sweep is missed (2 min) |
| `tickets` (`of`: the provider) | 15 min | the provider's last pull that worked |
| `worker` (`of`: its instance) | 60 s | when the worker was last heard; behind too while the state it sent rests on a source behind there |

An item's `behind` names those past their budgets; being behind changes no state by itself.

## API

All are reads (`ClassRead`, so the Reeve may call them), authenticated as the rest, served by any process from what is kept; `503` without the engine, `405` for another method.

- `GET /api/work-items`: `{as_of, revision, sources: [{name, of?, read_at, behind?}], lanes: {needs_you, stalled, blocked, moving, done}, items, untied: [{kind, thread_id, title?, since?}], parked, load}`. `items` are those of a lane, so the counts add up to them; `parked` counts the parked ones, and items done before today are in neither. `untied` is `WorkLinks.Untied`, read then. `load` is `GET /api/agents/load`'s answer ([Web UI](web-ui.md) § Load).
- An item: `{task_id, key, title?, column?, state, lane?, reason?, rule, pass?, last_progress_at?, conditions, decision?, behind, worker?: {instance_id, name, as_of?}, revision, as_of}`. `conditions` is `[]` and `decision` absent until LEG-740 and LEG-742. `worker` is the worker of a card away on one, `as_of` when it worked the state out, absent from one that sends none.
- `GET /api/work-items/{task_id}`: the item's fields, with `facts`, the `sources` those rest on, and `history` (`[{id, task_id, from_state, to_state, reason, cause, at}]`, newest first, 200 at most). `404` for no item.
- `GET /api/work-items/disagreements[?open=true]`: below.
- WebSocket `work_items_changed` `{task_ids, revision}`, for each write of this process's engine or another's. A sweep that found nothing is not sent: its time is in the next read's `as_of`.

## Handed-off cards

A worker's engine derives the state of its own card, and its summary rows (pull and Events) carry it as `work`: `{state, lane, reason, rule, pass, last_progress_at, conditions, decision, behind?, as_of}` (`service.WorkerWork`, `WorkEngine.Carried`; given to the handoff service by `carryWork`). None while its engine has worked out nothing. `behind` names what it rests on that is past its budget there, with `agents` and `runs` once its engine misses a sweep, by the worker's own clock: the main compares no clocks. `EventWorkItemsChanged` wakes the stream. A row that differs only in activity or `work` goes at most once a second, and one that differs only in `as_of` once a minute; the main keeps that one without telling its board (`publishRow`).

The main keeps it with the away row (`last_summary`, `AwayTask.Work`) and `Derive` copies it whole, its rule as `worker:<rule>`: the main never derives it again. Name and `as_of` are joined as the item is served (`workersOf`), so a state that still holds writes nothing. A worker that sends no `work` (an older one) gives its summary: `building` by `away`, "Away on vm-1: working". A handoff the worker lost gives up its state, and says lost.

## The disagreement log

At each recompute, two seconds later and beside the engine (`WorkDisagreements.Run`, so a slow surface never holds it up and the surfaces have heard the same event), each item is held against four surfaces:

| `surface` | What it says (`surface_says`) | Agrees when |
| --- | --- | --- |
| `card` | the board card's needs-you block (`NeedsYouByTask`), its main agent's waiting, or its worker's needs you: `needs you: approval, question, plan, agent, …` or `nothing`. An interrupted agent is no needs you; an ephemeral task has no card | both or neither say needs you (the item by its lane) |
| `attention` | the open items of the needs-you tier tied to the item by its links: their signal kinds, or `nothing` | the same |
| `run` | which of its live runs say `NeedsAttention`: their IDs, or `nothing` | a run that asks has an item in Needs you; a `gate` or `manual_step` item has a run that asks |
| `shipping` | its own loops (open, or approved while a run of it goes on) as `judgeShipping` has them: `ready: <phase>`, `needs you: <phase>`, or the phase | ready or needs you has an item in Needs you; `ready_to_merge` has Ready; `needs_review` and `stuck_loop` have needs you |

A disagreement is recorded once: `{id, task_id, surface, item_says (the state), surface_says, rule, revision (the item's), at, resolved_at?}`. Either answer changing resolves it and records another; agreeing again, or the item going, resolves it, and one that returns is recorded anew. A resolved one is dropped 30 days after it was recorded. A surface that fails, or that this process does not have (runs, without a workflow service), leaves its rows as they are. It reads what those surfaces read, in bulk, for the recomputed items only, and changes nothing of them. Rows of a second or two are a surface that had not caught up.

## What later tickets add

Conditions and `blocked` (LEG-740), the progress clock and stalls (LEG-741), decisions (LEG-742), the page (LEG-743 to LEG-745), the board, agent lists and TUI reading the engine (LEG-746), the Reeve and the CLI on this API (LEG-748), and retiring what the surfaces work out themselves (LEG-749).
