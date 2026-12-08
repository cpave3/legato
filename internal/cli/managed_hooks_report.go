package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
)

// The host side of the managed-hooks runner's reports (LEG-699): the broker
// op agent.managed_hooks, which records each run in managed_hook_runs and
// tells the other Legato processes. See docs/ai/managed-hooks.md § Runs.

// IPCManagedHookRuns is the IPC message a recorded report sends: TaskID the
// task, Content the execution.
const IPCManagedHookRuns = "managed_hook_runs"

// runnerOutcomes are the outcomes a runner may report. The host's own
// (unreported, skipped:step-complete) are never taken from an agent.
var runnerOutcomes = map[string]bool{
	ManagedHookPass: true, ManagedHookBlock: true, ManagedHookFailed: true,
	ManagedHookTimeout: true, ManagedHookCapped: true, ManagedHookCanary: true,
}

// managedHookMaxEarlier bounds the outbox reports one call may carry.
const managedHookMaxEarlier = 200

// brokerManagedHooks is agent.managed_hooks: a runner's report, with any
// earlier ones from its outbox, for the caller's own execution only. A run
// already recorded under its report's ID is not recorded again: a report
// the host recorded but whose answer the runner missed comes back.
func brokerManagedHooks(db *store.Store, deps BrokerDeps) BrokerOp {
	return func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
		var report ManagedHooksReport
		if err := json.Unmarshal(raw, &report); err != nil {
			return nil, refuse("bad_request", "the arguments do not read")
		}
		if err := recordManagedHooks(ctx, db, deps, caller, report); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	}
}

// recordManagedHooks records a runner's report for the caller, as the
// broker op does: for a runner in the sandbox, or a bridge that reaches
// the store itself.
func recordManagedHooks(ctx context.Context, db *store.Store, deps BrokerDeps, caller BrokerCaller, report ManagedHooksReport) error {
	if len(report.Earlier) > managedHookMaxEarlier {
		return refuse("bad_request", fmt.Sprintf("at most %d earlier reports", managedHookMaxEarlier))
	}
	reports := append(append([]ManagedHooksReport{}, report.Earlier...), report)
	var runs []store.ManagedHookRun
	for _, r := range reports {
		if r.TaskID != "" && r.TaskID != caller.TaskID || r.ExecutionID != "" && r.ExecutionID != caller.ExecutionID {
			return refuse("forbidden", "a session can act only for itself")
		}
		for seq, run := range r.Runs {
			if !runnerOutcomes[run.Outcome] {
				return refuse("bad_request", fmt.Sprintf("the outcome %q is not a runner's", run.Outcome))
			}
			if run.Event == "" {
				run.Event = r.Event
			}
			runs = append(runs, store.ManagedHookRun{
				ExecutionID: caller.ExecutionID, TaskID: caller.TaskID,
				Hook: cutRunes(run.Hook, 64), Event: cutRunes(run.Event, 32), Outcome: run.Outcome,
				DurationMS: max(run.DurationMS, 0), Turn: max(run.Turn, 0), StopID: cutRunes(run.StopID, 128),
				Feedback: cutRunes(run.Feedback, ManagedHookFeedbackExcerpt),
				ReportID: cutRunes(r.ReportID, 64), Seq: seq,
			})
		}
	}
	if err := db.RecordManagedHookRuns(ctx, runs); err != nil {
		return err
	}
	if len(runs) > 0 {
		ipc.Broadcast(ipc.Message{Type: IPCManagedHookRuns, TaskID: caller.TaskID, Content: caller.ExecutionID})
	}
	for _, r := range reports {
		if err := pairRunnerStop(ctx, db, deps, caller, r); err != nil {
			return refuse("rejected", err.Error())
		}
	}
	return nil
}
