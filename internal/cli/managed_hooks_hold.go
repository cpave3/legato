package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The pending-stop hold (LEG-700): while a Claude Code agent's managed stop
// hooks run, its Stop does not settle it. Legato's state hook and the
// managed-hooks runner both report the Stop with the same stop_id, and
// pending_stops pairs the two whichever comes first (store.PairPendingStop).
// The runner's outcome decides: a block keeps the agent working, anything
// else settles it with the one "finished". See docs/ai/managed-hooks.md
// § The stop hold.

// stopHoldGrace is added to the longest stop timeout for a held stop's
// deadline, which the backstop (LEG-701) acts on.
const stopHoldGrace = 5 * time.Second

// stopHoldDefault is the deadline's timeout when the spawn recorded none.
const stopHoldDefault = 120 * time.Second

// ManagedHookStopID is a main-loop Stop's identity, which Legato's state hook
// and the runner each compute from the payload Claude Code gave them: its
// session, its transcript and a hash of the payload in canonical JSON, so
// whitespace, a trailing newline or key order cannot tell them apart (G1).
// "" for a payload that is not a JSON object.
func ManagedHookStopID(payload []byte) string {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var fields map[string]any
	if err := dec.Decode(&fields); err != nil || fields == nil {
		return ""
	}
	canonical, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	session, _ := fields["session_id"].(string)
	transcript, _ := fields["transcript_path"].(string)
	body := sha256.Sum256(canonical)
	sum := sha256.Sum256([]byte(session + "\x00" + transcript + "\x00" + hex.EncodeToString(body[:])))
	return hex.EncodeToString(sum[:16])
}

// holdStop is the state hook's side of a main-loop Stop. hold is true when
// the Stop must not settle the agent: the gate is still running (gate names
// it), or it already blocked, or the stop was settled already. An execution
// with no managed stop hook is never held.
func holdStop(ctx context.Context, s *store.Store, executionID, stopID string, now time.Time) (hold bool, gate string, err error) {
	if executionID == "" || stopID == "" {
		return false, "", nil
	}
	names, longest, err := s.ExecutionStopHooks(ctx, executionID)
	if err != nil || len(names) == 0 {
		return false, "", err
	}
	pair, err := s.PairPendingStop(ctx, store.PendingStop{ExecutionID: executionID, StopID: stopID, Side: store.PendingStopState, Deadline: stopDeadline(now, longest)})
	if err != nil {
		return false, "", err
	}
	switch {
	case pair.First:
		return true, "checking " + strings.Join(names, ", "), nil
	case pair.Other != nil:
		return pair.Other.Outcome == ManagedHookBlock, "", nil
	}
	// A repeat of a stop already paired: it changes nothing.
	return true, "", nil
}

func stopDeadline(now time.Time, longest time.Duration) time.Time {
	if longest <= 0 {
		longest = stopHoldDefault
	}
	return now.Add(longest + stopHoldGrace)
}

// StopHoldOp is the broker op a bridge that runs its agent's managed stop
// hooks itself (an ACP agent) holds a stop through before its runner runs:
// the state hook's side of the pairing, which its agent tool has no hook
// to give (LEG-979).
const StopHoldOp = "agent.stop_hold"

func brokerStopHold(db *store.Store) BrokerOp {
	return func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
		var args struct {
			StopID string `json:"stop_id"`
		}
		if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.StopID) == "" || len(args.StopID) > 128 {
			return nil, refuse("bad_request", "stop_id is required")
		}
		if err := applyStopHold(ctx, db, caller, args.StopID); err != nil {
			return nil, refuse("rejected", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	}
}

// applyStopHold holds a bridge's stop while its managed stop hooks run:
// the stops of the execution still held are superseded (a bridge runs one
// at a time, so an older one is one whose answer never came), and the
// agent's card names the hooks it waits on. Its activity is the bridge's to
// report, and the runner's answer settles it (pairRunnerStop).
func applyStopHold(ctx context.Context, s *store.Store, caller BrokerCaller, stopID string) error {
	taskID, executionID := caller.TaskID, caller.ExecutionID
	session, err := s.GetRunningAgentSession(ctx, taskID, executionID)
	if err != nil {
		return fmt.Errorf("getting agent session: %w", err)
	}
	if session.ExecutionID != executionID {
		return fmt.Errorf("execution %q does not own the running agent of task %s", executionID, taskID)
	}
	if err := s.SupersedePendingStops(ctx, executionID); err != nil {
		return err
	}
	_, gate, err := holdStop(ctx, s, executionID, stopID, time.Now().UTC())
	if err != nil || gate == "" {
		return err
	}
	if err := s.SetAgentHookGate(ctx, session.ID, gate); err != nil {
		return err
	}
	ipc.Broadcast(ipc.Message{Type: "agent_state", TaskID: taskID, Status: session.Activity})
	return nil
}

// stopOutcome is a runner report's outcome for its stop: block when any
// hook blocked, else the first run's.
func stopOutcome(runs []ManagedHookRun) string {
	outcome := ManagedHookPass
	for i, run := range runs {
		if run.Outcome == ManagedHookBlock {
			return ManagedHookBlock
		}
		if i == 0 {
			outcome = run.Outcome
		}
	}
	return outcome
}

// pairRunnerStop is the runner's side of a main-loop Stop: it settles the
// agent when the state hook's report is already held, unless the gate
// blocked.
func pairRunnerStop(ctx context.Context, s *store.Store, deps BrokerDeps, caller BrokerCaller, report ManagedHooksReport) error {
	if report.Event != "stop" || report.StopID == "" || len(report.Runs) == 0 {
		return nil
	}
	names, longest, err := s.ExecutionStopHooks(ctx, caller.ExecutionID)
	if err != nil || len(names) == 0 {
		return err
	}
	now := time.Now().UTC()
	outcome := stopOutcome(report.Runs)
	pair, err := s.PairPendingStop(ctx, store.PendingStop{ExecutionID: caller.ExecutionID, StopID: report.StopID, Side: store.PendingStopRunner, Outcome: outcome, Deadline: stopDeadline(now, longest)})
	if err != nil || pair.Other == nil {
		return err
	}
	return releaseHeldStop(ctx, s, caller.TaskID, caller.ExecutionID, outcome == ManagedHookBlock, now, deps.Push, deps.OS)
}

// releaseHeldStop ends a held stop: its gate is cleared, and unless the
// agent carries on (blocked), it settles idle, or background with jobs
// running, with the one notification.
func releaseHeldStop(ctx context.Context, s *store.Store, taskID, executionID string, blocked bool, now time.Time, pushNotifier, osNotifier service.Notifier) error {
	session, err := s.GetRunningAgentSession(ctx, taskID, executionID)
	if err != nil {
		return fmt.Errorf("getting agent session: %w", err)
	}
	if session.ExecutionID != executionID {
		return nil
	}
	if err := s.SetAgentHookGate(ctx, session.ID, ""); err != nil {
		return err
	}
	if blocked || session.Activity != store.ActivityWorking {
		ipc.Broadcast(ipc.Message{Type: "agent_state", TaskID: taskID, Status: session.Activity})
		return nil
	}
	activity := ""
	if len(session.BackgroundJobs) > 0 {
		activity = store.ActivityBackground
	}
	if err := s.SetAgentHookState(ctx, session.ID, activity, session.BackgroundJobs, ""); err != nil {
		if errors.Is(err, store.ErrAgentStateIgnored) {
			return nil
		}
		return err
	}
	return settleActivity(ctx, s, session, taskID, executionID, activity, "", now, pushNotifier, osNotifier)
}

// ManagedHookUnreported is the outcome the host records for a held stop the
// runner never answered by its deadline. Never taken from a runner.
const ManagedHookUnreported = "unreported"

// SweepPendingStops is the backstop (LEG-701): each stop the state hook
// holds whose runner has not answered by its deadline is resolved as
// unreported, a run is recorded for each of the execution's stop hooks, and
// the agent settles with its one notification. It returns how many it
// settled. Only one process of a data folder runs it (managed-hooks.lock),
// and each stop is resolved in one statement, so none settles twice; a
// runner's report that comes later pairs with nothing.
func SweepPendingStops(ctx context.Context, s *store.Store, now time.Time, pushNotifier, osNotifier service.Notifier) (int, error) {
	overdue, err := s.OverduePendingStops(ctx, now)
	if err != nil {
		return 0, err
	}
	settled := 0
	var errs []error
	for _, stop := range overdue {
		ok, err := s.ResolvePendingStop(ctx, stop.ExecutionID, stop.StopID, ManagedHookUnreported)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !ok {
			continue
		}
		settled++
		if err := backstopStop(ctx, s, stop, now, pushNotifier, osNotifier); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", stop.ExecutionID, err))
		}
	}
	return settled, errors.Join(errs...)
}

func backstopStop(ctx context.Context, s *store.Store, stop store.PendingStop, now time.Time, pushNotifier, osNotifier service.Notifier) error {
	names, _, err := s.ExecutionStopHooks(ctx, stop.ExecutionID)
	if err != nil {
		return err
	}
	execution, err := s.GetExecution(ctx, stop.ExecutionID)
	if err != nil {
		return err
	}
	taskID := execution.ExecutionTaskID
	if taskID == "" {
		taskID = execution.TaskID
	}
	turn, err := s.LatestManagedHookTurn(ctx, stop.ExecutionID)
	if err != nil {
		return err
	}
	runs := make([]store.ManagedHookRun, 0, len(names))
	for _, name := range names {
		runs = append(runs, store.ManagedHookRun{ExecutionID: stop.ExecutionID, TaskID: taskID, Hook: name, Event: "stop",
			Outcome: ManagedHookUnreported, Turn: turn, StopID: stop.StopID,
			Feedback: "no answer from the runner by the stop's deadline"})
	}
	if err := s.RecordManagedHookRuns(ctx, runs); err != nil {
		return err
	}
	ipc.Broadcast(ipc.Message{Type: IPCManagedHookRuns, TaskID: taskID, Content: stop.ExecutionID})
	err = releaseHeldStop(ctx, s, taskID, stop.ExecutionID, false, now, pushNotifier, osNotifier)
	if errors.Is(err, store.ErrNotFound) {
		// The agent ended meanwhile: nothing is left to settle.
		return nil
	}
	return err
}
