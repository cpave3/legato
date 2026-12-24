## State wiring

Which part of Legato owns each fact, what else holds a copy or a view of it, and how each copy hears of a change. Written for LEG-780, after a design approved on its canvas left the workflow gate that asked about it waiting: the gate held a second copy of the design's verdict, and nothing on the workflow side listened.

`TestEveryEventTypeIsInTheStateWiringDoc` (`internal/engine/events`) fails when an event type has no row here. Add the row when you add the type.

### The rule for new features

- **One owner per decision.** Each fact a person decides (a verdict, a choice, an approval) is stored in one place. Every other surface is a view of that place, or acts by calling the owner. A gate, a needs-you item, a card or a notification never keeps its own copy of the answer.
- **Events wake; the store decides.** The event bus is in memory, belongs to one process, and drops an event when a subscriber's buffer is full (`internal/engine/events/bus.go`). IPC (`cmd/legato/ipc.go`) carries only some events between processes. A subscriber that changes state must re-read the store when woken. It must also reconcile from the store at start and on an interval, so a missed event, an event from another process, or a change made while it was not running is still acted on. `WorkflowService.StartBoundGateLoop` and `StartPlanPublishLoop` follow this pattern, as do the Attention producers and the work links.
- **Follow the thing, not its ID, when the ID can be replaced.** If what you wait on can be closed and replaced (a pull request on a branch), store the stable key you can find it by again (the branch), not only the number.

"Event" below means an event wakes the copy. "Reconcile" means the copy re-reads the store at start and on an interval. "Neither" means it does not hear of a change at all.

### Decision surfaces

| Fact | Owner (source of truth) | Other copies and views | How they hear | Verdict |
|---|---|---|---|---|
| A design's verdict | `designs.status` (`DesignService`) | A gate with `design:`; the work engine's decision; Attention; the canvas | Gate: event (`EventDesignChanged`, `EventWorkflowChanged`) plus reconcile (`CheckBoundGates`, 30 s, at start). Others: links and work engine on events plus their sweep | **wired** (LEG-780). Was a gap: the gate was a second decision. |
| A plan's verdict | `plans.status` (`PlanService`) | A gate with `plan:`; a `plan.publish` step with `approval: required`; the work engine's decision; the Plans page | Gate as for designs. `plan.publish`: event plus reconcile (`CheckPlanPublishes`) | **wired** (LEG-780 for gates) |
| A gate's choice | The step's `choice` output. A bound gate has no choice of its own: it is its subject's verdict, recorded on the subject first (`gateExecutor.Act`) | Needs-you item (`gate:` decision); run page; Mission Control; phone | Work engine: `EventWorkflowChanged` plus sweep. A bound subject's own decision is not offered (`WorkPlanFact.Gated`) | **wired** |
| Revising a bound subject | The workflow's revise steps (the gate's revise option) | The subject's own "changes requested" message to its author | While a bound gate waits, the subject sends no message, and Request changes is refused when the gate has no revise option | **wired** (LEG-780). Was a gap: canvas revisions ran outside the loop. |
| A review brief's outcome | `review_brief_items` | `github.pr.review.wait mode: brief`; the `brief` decision | Both count the same rows (`briefPending`); `EventWorkflowChanged` plus the review engine's 15 s tick | **wired** |
| An approval | `approval_requests` (`ApprovalService`) | Needs-you `ask` decision; Attention; tray; ntfy | Read from the rows; `EventApprovalChanged` (with IPC) plus sweeps. Pressing the item decides nothing; the approval's own endpoint does | **wired** |
| An operator item | `operator_items` | Needs-you `ask` decision; Attention | IPC `operator_items_changed` plus sweep | **wired** |
| An agent's stage | `agent_stage_events` (`WorkStageService`) | Steps waiting on the agent; the agent lists | Steps read the events table above a watermark; `EventAgentStageChanged` (with IPC) plus the 30 s advance tick | **wired** |
| A merge wait (`github.pr.wait`) | The pull request on GitHub, cached in `pr_status` | The step's resolved `repo` + `pr_number` | `EventPRStatusUpdated` plus a 2-minute reconcile | **gap**: it follows a fixed number. A PR closed and replaced on the same branch fails the wait (or pauses it on the old number), and a read that keeps failing waits silently. LEG-781 |
| A merge wait's attempt left `running` | The attempt row (`workflow_step_attempts`), written `running` before `github.pr.wait`'s `Start` reads GitHub | The run page; the card's agent and ticket, which later steps stop and close | Reconcile: the PR-wait check (at start, every 2 minutes, on `EventPRStatusUpdated`) moves an attempt still `running` 2 minutes after it started to `waiting` (`adoptOrphanedPRWaits`), then checks it like any other | **wired** (LEG-790). Was a gap: a process that stopped, or whose context ended, during that first read wrote no outcome, and the check read only `waiting` attempts, so LEG-771's wait, started in the shutdown window of a restart, sat 11 hours after its PR merged. Every other executor that waits on its own service (`github.pr.review.*`, `gate`, `plan.publish`, `agent.compact`) still has this gap; only `workflow.run` has its own reconcile (`ReconcileChildRuns`). LEG-791 |
| A stack merge wait (review loop and steward) | Each layer's pull request | `reviewRun.Stack` numbers | The steward's watch | **gap**: a closed layer is dropped, never replaced by a new PR on its branch, although the branch is stored. LEG-781 |
| Whether a pull request merges | GitHub (`mergeable`, `mergeStateStatus`), cached in `pr_status`, the one copy every reader writes and every surface reports | Mission Control, Shipping, the card, merge waits, the work engine | Every read writes the cache; `EventPRStatusUpdated` | **wired** (LEG-780). Was a gap: a transient `UNKNOWN` replaced a settled `MERGEABLE`. See below. |
| A card's column | `tasks.status` plus `task_transitions` | `task_entered_column` triggers; the review engine's wake | `moveCard` records a transition and publishes `EventCardMoved`. `legato task update --status` (agents use it) writes the column only | **gap**: an agent's or the CLI's move fires no trigger. Triggers are event-only, and their `Reconcile` replays only existing requests. LEG-782 |
| A swarm sub-task's status | `swarm_subtasks` | The swarm panel | `EventAgentDied` only, published in the process that owns the broker, never sent over IPC | **gap**: a missed death leaves the sub-task live. LEG-783 |
| A run waiting for its agent to end | The agent session | `agent_ended` steps | At start, then `EventAgentDied` (broker owner only); no interval | **gap**: same as above, until a restart. LEG-783 |
| A new changes-requested review | GitHub | `pr_changes_requested` triggers; the stage milestone | The review is marked seen (`RecordPRReviews`) before `EventPRChangesRequested` is published, and nothing reconciles | **gap**: a dropped event loses the trigger for good. LEG-784 |
| Who answers an agent's question to the Reeve | The Reeve while it is open; the operator once unanswered (`reeve_waits`, opened only by a `message_reeve` of kind `question`, ended by the Reeve's answer, the operator's turn or the agent reaching Finished) | The agent's glance; the work engine's decisions; Attention's untied agents; the Reeve watcher; Shipping's author (`storedAgent`, `WaitingOnReeve`) | Each reads `sessionReeveWait` at read time; `reeve_wait_changed` IPC plus the watcher's `ReeveWaitsDue` wake the lists | **wired** (LEG-1026). Was a gap twice: before LEG-787 status reports filled Needs you; LEG-787 then made every wait the Reeve's forever, and Shipping read the raw row, so finished authors whose last message was a report showed "Waiting on the Reeve" for hours. Now only a question waits, Finished ends a wait, an unanswered question is Needs you with a `question` decision, and Shipping applies the lists' rule |
| What a Shipping row leads with | The work engine's decision (`work_items`) | The Shipping row (`work`, `also`), Mission Control | The engine's sweep and events; Shipping reads it per request | **wired**. Was hidden in LEG-787: the Reeve "question" above outranked the loop's brief gate (`compareOffers` puts questions first); with no such question the brief leads, and the loop's own decisions stay under Also |
| The step a loop's run waits at | The run (`workflow_runs.current_step_id` and its waiting attempt) | Shipping's `step` (and the step its actions go to) | Read per request (`waitingRunStep`) | **wired** (LEG-787). Was a gap: Shipping looked the step up only when the loop had actions, so an approved loop at its brief gate showed `step: null` |
| How a loop whose pull requests ended ended | GitHub's pull request state (the reviewer App's read, else `pr_status`) | `review_loops.outcome`; the run's outputs; Shipping's summary | Read once at the end (`closedOutcome`); Shipping reads the layers' `pr_status` per request (`layersSummary`) | **wired** (LEG-787). Was a gap: with no open pull request left, a loop ended `closed` unless a steward's fresh watch had seen the merge, so merged loops said "Closed, not merged" |
| Which loop is a card's on Shipping | Each `review-loop` run's own loop record (one per run and step) | Shipping's rows | Read per request; `foldReplaced` lists an ended loop a newer loop of the same card and repository replaced under that newer row | **wired** (LEG-787). Was a gap: a run again on a card's pull requests (LEG-757's parent called review-loop twice; LEG-705's second run was by hand) listed the card twice. The records stay two: each run's loop is its own history |
| Whether a review prompt is held | The review loop claim in the store | The review-prompt Attention item | Also reads the review engine's in-memory state, which one process has | **unverified**: serve and the TUI may disagree for a moment. LEG-785 |

### Events

| Event | Published by | Acted on by | Missed event made up by | Verdict |
|---|---|---|---|---|
| `EventCardMoved` | `moveCard` (`service/board.go`), task return | Column triggers, review engine wake, handoffs, Attention, links, web, TUI | Handoffs and links: sweep. Triggers: nothing | **gap** (column triggers; see the card's column above) |
| `EventCardUpdated` | Board, task return, worker connections, IPC `task_update` | Web, TUI, handoff loops and Attention, links | Their tickers | wired |
| `EventCardsRefreshed` | Board, sync, handoffs, review engine | Web, Scope, handoff loops, Attention producers, links | Sweeps. The TUI does not subscribe, and reloads on card moves and updates | wired |
| `EventSyncStarted` | Sync | TUI status bar | View | wired |
| `EventSyncCompleted` | Sync | TUI status bar | View | wired |
| `EventSyncFailed` | Sync | TUI status bar | View | wired |
| `EventSyncError` | Sync | TUI status bar | View | wired |
| `EventTransitionFailed` | Sync | TUI status bar | View | wired |
| `EventAuthFailed` | Sync | TUI status bar | View | wired |
| `EventRateLimited` | Sync | TUI status bar | View | wired |
| `EventAgentStarted` | Agent spawn | Approval watcher, Scope, credential and Docker hosts, Attention producers, MQTT, handoffs, web, TUI | Their tickers (Scope's start handler is event-only, unverified impact). Not sent over IPC | wired |
| `EventAgentCompleted` | Workflow agent steps | Attention producers, MQTT, handoffs | Sweeps | wired |
| `EventAgentActivityChanged` | Agent service, IPC `agent_state` | Held steps, conversation text, Reeve, MQTT, handoffs, links | Held steps: the 30 s advance tick | wired |
| `EventPRStatusUpdated` | The `pr_status` cache, PR branches, IPC `pr_linked` | Merge waits, steward schedule, Attention, links, web, TUI | Merge waits: 2 min; links: sweep | wired |
| `EventAgentDied` | Agent service (the broker owner's reconcile) | `agent_ended` steps, advance waits, swarm, credential broker, Scope, stacks, session recovery, approval watcher, Attention, web, TUI | Swarm and `agent_ended`: nothing (start only). Not sent over IPC | **gap** (swarm sub-tasks, `agent_ended`) |
| `EventAgentChimeraDiscovered` | Agent service, bridges (binding, held messages), IPC `agents_changed` | Approval watcher, links and work items, web | Watcher's 15 s reconcile; links: sweep | wired |
| `EventSwarmChanged` | Swarm service, swarm server, TUI, IPC `swarm_changed` | Web, TUI | View | wired (LEG-780: `legato serve` now passes the IPC message on) |
| `EventPlanProposed` | IPC `plan_proposed` | Web, TUI, stage milestone | The pending plan is read on load | wired (LEG-780: `legato serve` now passes it on) |
| `EventReviewChanged` | Review service, IPC | Review Attention, stage milestone, links, web, TUI | Sweeps | wired |
| `EventPlanChanged` | Plan service, IPC `plan_changed` | Bound gates, `plan.publish`, stage milestone, work Attention, links, MQTT, web, TUI | Bound gates and `plan.publish`: 30 s reconcile | wired |
| `EventWorkflowChanged` | Workflow service and its loops, review brief and passes, agents, IPC | Advance loop, bound gates, review engine, work Attention, links, web | Advance: 30 s; bound gates: 30 s; review engine: 15 s | wired |
| `EventWorkflowTriggerChanged` | Trigger service | Trigger Attention, web | Sweep | wired |
| `EventAttentionChanged` | Attention service | Teller, CLI, MQTT, web, TUI | Teller interval | wired (each process reconciles its own) |
| `EventLearningChanged` | Learning service | Web | View; not sent over IPC | wired |
| `EventAgentUIChanged` | Agent UI service, IPC | Web, TUI | View | wired |
| `EventPluginRecordsChanged` | Plugin service (a store tool's record), IPC `plugin_records_changed` | Web (`plugin_records_changed`: the Plugins menu's badges, an open plugin page's `legato.on("records")`) | View | wired |
| `EventApprovalChanged` | Approval service (with IPC), IPC | Approval, device and native-security Attention, links, MQTT, web, TUI | Sweeps | wired |
| `EventDelegationChanged` | Delegations, case replies | Integration Attention, links | Sweeps | wired |
| `EventUpdateChanged` | Update service, CodeEval service (and IPC `codeeval_changed` from `legato codeeval`) | Update Attention, CodeEval Attention, web | Sweep | wired |
| `EventHandoffChanged` | Handoff worker, drop, return, workflow, review caller | Handoff pull, review prompt, links | Sweeps | wired |
| `EventSettingsChanged` | Settings | Settings Attention, CodeEval Attention, usage poller | Sweep; not sent over IPC | wired |
| `EventReeveSpoke` | Reeve voice | Web | View | wired |
| `EventMQTTInvalidated` | IPC | MQTT publisher | Snapshot re-read | wired |
| `EventServerThemeChanged` | Theme preference | Theme runtime, MQTT, web | Re-read | wired |
| `EventServerThemeInvalidated` | IPC | Theme runtime, MQTT, web | Re-read | wired |
| `EventScopeChanged` | Scope service, IPC | Web | View | wired |
| `EventPRChangesRequested` | PR reviews (after marking the review seen) | `pr_changes_requested` triggers, stage milestone | Nothing | **gap** (at most once) |
| `EventOperatorItemsChanged` | IPC | Operator-items Attention, links | Sweep | wired |
| `EventAgentStageChanged` | Stage service (with IPC), agent waits, IPC | Advance waits, web, MQTT, handoffs, links | 30 s advance tick | wired |
| `EventWorkMilestone` | PR branches, review passes | Stage milestones | Nothing, by design: a milestone moves a stage once, when it happens, and a stage is the agent's own report after that | wired (by design) |
| `EventSubscriptionUsageChanged` | Usage poller | Usage Attention, web | Re-read | wired |
| `EventSubscriptionUsageInvalidated` | IPC | Usage Attention, web | Re-read | wired |
| `EventSubscriptionUsageRefreshRequested` | IPC | Usage poller | Its own interval | wired |
| `EventToolsChanged` | IPC | Update service | Re-check | wired |
| `EventManagedHookRunsRecorded` | IPC | Managed-hook Attention, web | Sweep | wired |
| `EventCredentialChannelsChanged` | Credential channel host | Credential-socket Attention | Sweep | wired |
| `EventWorkItemsChanged` | Work engine, IPC | Work engine times, teller, work Attention, handoffs, MQTT, web, TUI | Engine sweep | wired |
| `EventWorkConditionsChanged` | Declared conditions, IPC | Links | Sweep | wired |
| `EventDesignChanged` | Design service, IPC `design_changed` | Bound gates, work Attention, links, web | Bound gates: 30 s reconcile | wired (LEG-780; it moves no stage, unlike a plan's, since a design is not the gate to implementation) |
| `EventKnowledgeRoomChanged` | `KnowledgeRooms` (`KnowledgeRoomOptions.Changed`: an add, a save, a pairing, a close), on the bus of the process that changed it and as IPC `knowledge_room_changed` | Web (`StartKnowledgeRoomEvents` wakes that room's sockets, which send the updates and state the editor lacks) | Reconcile: each room socket polls every 5 s (`roomSocketPoll`), so a missed wake costs at most that | wired (LEG-1048) |
| `EventKnowledgeChanged` | The process that wrote a knowledge page, after the write (`knowledge_create`), as IPC `knowledge_changed` | Web (task activity refresh, LEG-843) | None needed: a missed one is made up for when the task's activity is next fetched | wired (LEG-836) |
| `EventEvalScoresChanged` | `EvalScoring.Write`/`Changed` (`service/eval_scoring.go`), the one write path of eval scores (the broker owner's listener and sweep; later human scores, judges and re-scores), as IPC `eval_scores_changed` (`cmd/legato/eval_scores_ipc.go`, of this Legato only) | Web (`eval_scores_changed`: the run's Scores card and the eval page refetch) | None needed: a missed one is made up for when the scores are next fetched (`GET /api/workflow-runs/{run_id}/scores`) | wired (LEG-934) |

`EventAgentOutput` was declared and never published or read; LEG-780 removed it.

### Tool calls (LEG-906)

An agent's tool calls are owned by `agent_tool_calls`, and whether they are complete by the execution's capture record (`agent_tool_captures`); see [Database](database.md) § Agent tool calls. One writer: `service.ToolCallCapture`, a `ToolCallObserver` of the `ApprovalWatcher`, which holds one stream per running native agent in each Legato process. Each watch reads the endpoint's snapshot (the calls made before) and then the stream from the snapshot's `lastEventId`; a reattach to an execution captured before (after a restart) replays the ring from the record's `last_event_id`, and the replayed events reach only the capture, as the other listeners had them already. Two processes watching the same agent write the same rows (unique on execution and call ID). Readers (the trace, LEG-909) read the rows and the record; nothing keeps a copy. A Chimera agent in a named slot is not watched until LEG-878 binds its stream, so its record stays `not_captured (not_attached)`.

### Bound gates (LEG-780)

A gate with `design:` or `plan:` is that subject's decision. See [Workflows internals](workflows.md) § Gates bound to a design or plan for the behaviour; in brief:

- `verdicts: {approve, revise, reject}` names the option each verdict is (Approve, Revise, Stop by default; no revise when the gate offers none). Every option of a bound gate must be a verdict, checked when the file loads and when the gate starts.
- When the gate opens, a published or changes-requested subject goes back to proposed, so its page offers the verdict again on its latest revision.
- A verdict on the subject resolves the gate (`CheckBoundGates`): approve and reject choose their options (Stop ends the run), changes requested chooses revise, and a withdrawn subject fails the step.
- A choice on the gate records the verdict on the subject first, and a verdict the subject refuses (a plan's unanswered required questions) refuses the choice.
- **Revisions belong to the loop.** While the gate waits, Request changes on the subject is the gate's revise, and the subject sends its author no message: the workflow's revise steps revise. With no revise option, Request changes is refused.
- The work engine offers the gate's decision alone (`WorkPlanFact.Gated`), and its details show the subject as it stands (`GateDetails.Subject`).
- A bound subject on a card other than the run's is marked when that card is next read, by an event on it or the sweep.

### The merge state

GitHub answers `UNKNOWN` while it works out again whether a pull request merges, for example after a push to its base branch. PR tracking, the steward's watch, Shipping's Refresh and merge waits each read on their own schedule, and each read writes the one cache (`recordPRStatuses`, `service/pr_status_cache.go`). Until LEG-780 a settled `CONFLICTING` stood through an `UNKNOWN` at the same head, but a settled `MERGEABLE` did not. So whichever reader caught GitHub recomputing flipped Mission Control from Ready to "GitHub is working out if it merges", and the next read flipped it back.

Decision (LEG-780, agreed with the Reeve): a settled `MERGEABLE` stands through an `UNKNOWN` at the same head too, marked `Rechecking`.

- **What the operator sees:** the verdict is `rechecking` ("Was ready: GitHub is checking again whether it merges"), in Ready's tone. It stays unsettled, so PR tracking reads it again within a minute.
- **What acts on it:** nothing. `rechecking` is not `ready`, and every merge action, ready count and notification checks `PRReady`, so none treats it as Ready until GitHub settles. The work engine's predicates treat it as `unknown` (`prSettling`).
- **What still moves:** a card whose only pull request was ready leaves Ready to merge while GitHub rechecks, since that state offers the merge. This keeps LEG-725's promise that Legato never claims Ready on a value GitHub has not settled.
- **A new head** is a new question: nothing of the old answer stands.
- **Several readers are not a second copy:** they share the one cache, which owns the fact. No ticket.
