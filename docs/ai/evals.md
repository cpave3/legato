## The eval mark

What an eval does is never shown to the operator as their work (LEG-916, spec LEG-905). Two task metadata marks say a task is an eval's, under `legato` (`internal/service/eval_mark.go`):

- `legato.eval` (`EvalMarkKey`), `{eval, trial}`: fixture tasks, the own task of every run an eval starts and each eval's hidden judge task (no `trial`). `MarkEval`.
- `legato.eval_shadow` (`EvalShadowMarkKey`), `{eval, trial}`: a shadow run's own task. `MarkEvalShadow`.

A mark that is there and neither null nor false marks its task; `EvalMarkOf` reads one from metadata. Task metadata under `legato.` cannot be set through the generic metadata path (`ValidateTaskMetadataPath`), so only Legato marks.

**Runs.** `WithEvalRun(ctx, key, mark)` makes each run `WorkflowService` starts under `ctx` an eval run: `createRun` marks its own task as it makes it, before any step starts. A child run (`workflow.run`) is marked as its parent's task is (`markRunTask` copies the marks), and the predicates follow `parent_run_id` too, so a run an eval run called is an eval run even if its task was made unmarked.

**One predicate, `IsEval`**, in its forms:

| Form | Says |
| --- | --- |
| `IsEval(ctx, db, taskID)` | the task is marked, or is the own task of a run an eval run called (`store.TaskEvalMarked`) |
| `IsEvalRun(ctx, db, runID)` | the run's own task is marked, or an eval run called it (`store.RunEvalMarked`) |
| `ReadEvalMarks(ctx, db)` → `EvalMarks` | every eval task, run and execution at once (`store.ListEvalMarked`), for a producer that asks of many: `IsEval`, `IsEvalRun`, `IsEvalExecution` (an execution that runs on or concerns an eval task, or that an eval run started), `IsEvalUntied` (an untied thread by kind, ID and page) |
| `EvalReader` | `EvalMarks(ctx)`, for a producer with no store: `WorkflowService` and `StoreEvals{DB}` are ones |

A shadow's agent is attributed to the primary's card (its `task_id`), which is no eval task: ask of its execution (`IsEvalExecution`) or its run, not of the task an item names.

**Who checks.** Every producer of what the operator is shown: the Attention registry (`Reconcile`, `List`, `Upsert`) and each producer, `workflow_failed`, `work_untied` and `engram_boot_failed` among them; work links (`dropEvalLinks`) and work items (`workCompute.run`); approvals (Attention, MQTT, and `Submit`'s ntfy); agent notifications (`MaybeNotifyAgent`); untied threads; column, Learn and event triggers (`CaptureTransition`, `Fire`; a chat event names no task, and a shadow's chat messages are captured, never sent); Learn evidence (`CollectTaskEvidence`, `Record`, `CreateReflectionRequest`: `ErrEvalLearning`); the Plans page and its counts (`listedPlans`); the Reeve's snapshot of Attention; MQTT (`MQTTPublisher.UseEvals`).

**The guards** (`internal/service`):

- `eval_producers_test.go` (`TestEveryProducerChecksIsEvalOrIsExempt`) walks `cmd/` and `internal/` (not the store) for the producers its patterns name explicitly (`evalProducerPatterns`: an Attention producer's `Snapshot`, a call that writes or lists Attention items, work links, work items, approvals, a notification, untied threads, trigger requests, Learn evidence, plans, and MQTT's reads), and fails unless each calls an `IsEval*` form (or a `dropEval*` helper, itself held to calling one) or is exempt in `evalExempt` with a reason. It fails when a pattern finds nothing, when an exempt function is no producer any more, and when an exempt one checks anyway. A new kind of producer is a new pattern there.
- `eval_invisible_test.go` (`TestAnEvalTasksItemsAreShownNowhere`) seeds one item of each kind (a failed run, an approval, an approval of an eval's agent on the primary's card, a plan, `engram_boot_failed`, a column move, a Learn candidate, a work item, an agent ready) on a task with each mark and on an unmarked twin, and checks each surface (Attention, untied, ntfy, MQTT, the Plans page and its counts, triggers, Learn, work items) shows the twin's and never the marked one's.
