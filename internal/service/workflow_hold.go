package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Held steps (LEG-727). An agent completes its step (or reports Finished)
// in a turn its managed stop hooks may not let end: a blocked Stop sends it
// back to work, and the step's outputs and the next step must see what it
// then did. So the step is held, still waiting_agent, until the agent's
// turn ends: the gate passed, failed open or was capped. Fails open too
// when the agent ends, its turn ends in an error, or the step's timeout
// passes. See docs/ai/managed-hooks.md § Held steps.

// WorkflowChangeStepHeld: a step's agent gave its signal, and the step
// waits for its turn to end.
const WorkflowChangeStepHeld = "step_held"

// awaitsStop says whether an agent that gave a signal at since may still be
// sent back to work by its managed stop hooks: it runs, has stop hooks, and
// its turn has not ended since.
func (s *WorkflowService) awaitsStop(ctx context.Context, session *store.AgentSession, since time.Time) (bool, error) {
	if session == nil || session.Status != "running" || session.ExecutionID == "" {
		return false, nil
	}
	hooks, _, err := s.store.ExecutionStopHooks(ctx, session.ExecutionID)
	if err != nil || len(hooks) == 0 {
		return false, err
	}
	ended, err := time.Parse(time.RFC3339Nano, session.TurnEndedAt)
	return err != nil || ended.Before(since), nil
}

// beginsHold is awaitsStop for a new hold, whose agent's hooks must also be
// known to run: a recorded run, its canary at least (none with
// disableAllHooks). A hold that stands does not ask it again, since a
// resumed agent's canary comes only once it has started.
func (s *WorkflowService) beginsHold(ctx context.Context, session *store.AgentSession, since time.Time) (bool, error) {
	if waits, err := s.awaitsStop(ctx, session, since); err != nil || !waits {
		return false, err
	}
	runs, err := s.store.ManagedHookRuns(ctx, session.ExecutionID, 1)
	return len(runs) > 0, err
}

// holdable says whether a step's signals are held: an agent doing work, not
// an interview's borrowed agent.
func holdable(executorType string) bool {
	return workflowAgentStep(executorType) || executorType == "agent.message"
}

// holdCompletion holds an agent's completion of its step when its managed
// stop hooks may still send it back to work. held says it did.
func (s *WorkflowService) holdCompletion(ctx context.Context, attempt store.WorkflowStepAttempt, outputsJSON string, values, artifacts map[string]string) (held bool, err error) {
	if !holdable(attempt.ExecutorType) {
		return false, nil
	}
	session, err := attemptAgentSession(ctx, s.store, attempt)
	if err != nil {
		return false, ignoreNotFound(err)
	}
	now := time.Now()
	if waits, err := s.beginsHold(ctx, session, now); err != nil || !waits {
		return false, err
	}
	valuesJSON, _ := json.Marshal(values)
	artifactsJSON, _ := json.Marshal(artifacts)
	if err := s.store.HoldWorkflowStep(ctx, store.WorkflowStepHold{AttemptID: attempt.ID, RunID: attempt.RunID, Path: attempt.Path, Signal: workflowengine.SignalComplete,
		OutputsJSON: outputsJSON, ValuesJSON: string(valuesJSON), ArtifactsJSON: string(artifactsJSON)}, now); err != nil {
		return false, err
	}
	s.changed(ctx, attempt.RunID, attempt.Path, WorkflowChangeStepHeld)
	return true, nil
}

// holdFinished is holdCompletion for a Finished report of the agent at.
func (s *WorkflowService) holdFinished(ctx context.Context, step store.WorkflowStep, attempt store.WorkflowStepAttempt, session *store.AgentSession, at time.Time) (held bool, err error) {
	if !holdable(step.ExecutorType) {
		return false, nil
	}
	if waits, err := s.beginsHold(ctx, session, at); err != nil || !waits {
		return false, err
	}
	if err := s.store.HoldWorkflowStep(ctx, store.WorkflowStepHold{AttemptID: attempt.ID, RunID: step.RunID, Path: step.Path, Signal: workflowengine.SignalFinished,
		OutputsJSON: "{}", ValuesJSON: "{}", ArtifactsJSON: "{}"}, at); err != nil {
		if errors.Is(err, store.ErrWorkflowStateConflict) {
			return true, nil
		}
		return false, err
	}
	s.changed(ctx, step.RunID, step.Path, WorkflowChangeStepHeld)
	return true, nil
}

// ReleaseHeldSteps records each held step whose agent's turn has ended, and
// (in a host) advances its run. Found from the tables, so a host that was
// down, or an event lost, misses nothing; of the hosts that see the same
// step, the record's claim on the attempt lets one through.
func (s *WorkflowService) ReleaseHeldSteps(ctx context.Context) error {
	holds, err := s.store.ListWorkflowStepHolds(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, hold := range holds {
		if err := s.releaseHeldStep(ctx, hold); err != nil {
			errs = append(errs, fmt.Errorf("run %s step %s: %w", hold.RunID, hold.Path, err))
		}
	}
	return errors.Join(errs...)
}

// releaseHeldStep records a held step once its agent's turn has ended.
func (s *WorkflowService) releaseHeldStep(ctx context.Context, hold store.WorkflowStepHold) error {
	at, err := s.loadExecution(ctx, hold.RunID, hold.Path)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(at.view.Attempts, func(a store.WorkflowStepAttempt) bool { return a.ID == hold.AttemptID })
	if index < 0 {
		return nil
	}
	attempt := at.view.Attempts[index]
	if waits, err := s.heldAgentAtWork(ctx, attempt, hold); err != nil || waits {
		return err
	}
	if hold.Signal == workflowengine.SignalFinished {
		err = s.resolveAgentWait(ctx, at.row, attempt, workflowengine.SignalFinished)
	} else {
		err = s.recordHeldCompletion(ctx, at, attempt, hold)
	}
	// Another host recorded it first, or the step failed meanwhile.
	if errors.Is(err, store.ErrWorkflowStateConflict) {
		return nil
	}
	return errors.Join(err, s.forgetHold(ctx, attempt.ID))
}

// forgetHold drops an attempt's hold once the attempt no longer waits.
func (s *WorkflowService) forgetHold(ctx context.Context, attemptID string) error {
	holds, err := s.store.ListWorkflowStepHolds(ctx)
	if err != nil || slices.ContainsFunc(holds, func(h store.WorkflowStepHold) bool { return h.AttemptID == attemptID }) {
		return err
	}
	return s.store.DeleteWorkflowStepHold(ctx, attemptID)
}

// recordHeldCompletion records a held completion and, in a host, advances
// the run. Outputs that cannot be collected again fail the step.
func (s *WorkflowService) recordHeldCompletion(ctx context.Context, at *runAt, attempt store.WorkflowStepAttempt, hold store.WorkflowStepHold) error {
	outputs, err := s.heldOutputs(ctx, at, attempt, hold)
	if err != nil {
		return s.failRecorded(ctx, hold.RunID, hold.Path, hold.AttemptID, outputsUnavailable(err))
	}
	if err := s.recordCompletion(ctx, at, attempt, outputs); err != nil || s.recordOnly {
		return err
	}
	_, err = s.advanceRecorded(ctx, hold.RunID, hold.Path)
	return err
}

// heldAgentAtWork says whether a held step's agent may still be sent back
// to work: its turn has not ended, or it is interrupted and a resume brings
// it back. A step whose timeout has run out waits no longer: it gave its
// signal in time.
func (s *WorkflowService) heldAgentAtWork(ctx context.Context, attempt store.WorkflowStepAttempt, hold store.WorkflowStepHold) (bool, error) {
	if hold.PastDeadline(time.Now()) {
		return false, nil
	}
	session, err := attemptAgentSession(ctx, s.store, attempt)
	if err == nil {
		return s.awaitsStop(ctx, session, hold.Since())
	}
	if !errors.Is(err, store.ErrNotFound) || attempt.AgentSessionID == nil {
		return false, ignoreNotFound(err)
	}
	gone, err := s.store.GetAgentSessionByID(ctx, *attempt.AgentSessionID)
	if err != nil {
		return false, ignoreNotFound(err)
	}
	return gone.Status == store.AgentSessionInterrupted, nil
}

func ignoreNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// heldOutputs are a held completion's outputs, with each file the agent
// changed while the step was held collected again. One it has removed since
// keeps its first copy.
func (s *WorkflowService) heldOutputs(ctx context.Context, at *runAt, attempt store.WorkflowStepAttempt, hold store.WorkflowStepHold) (string, error) {
	var values, artifacts map[string]string
	_ = json.Unmarshal([]byte(hold.ValuesJSON), &values)
	_ = json.Unmarshal([]byte(hold.ArtifactsJSON), &artifacts)
	if len(artifacts) == 0 {
		return hold.OutputsJSON, nil
	}
	request, err := s.outputRequest(ctx, at, attempt, values, artifacts)
	if err != nil {
		return "", err
	}
	changed, err := s.collector.Changed(ctx, request)
	if err != nil || !changed {
		return hold.OutputsJSON, err
	}
	outputs, err := s.collector.CollectAgain(ctx, request)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(outputs)
	return string(encoded), err
}

// heldOf is a waiting attempt's hold as a run shows it, or nil.
func (s *WorkflowService) heldOf(ctx context.Context, attempt store.WorkflowStepAttempt, session *store.AgentSession) *store.WorkflowHeld {
	hold, err := s.store.WorkflowStepHoldOf(ctx, attempt.ID)
	if err != nil || hold == nil {
		return nil
	}
	held := &store.WorkflowHeld{Signal: hold.Signal, Since: hold.HeldAt}
	if session != nil && session.Activity == store.ActivityWorking {
		held.Checking = session.HookGate
	}
	return held
}

// enrichAgentAttempt fills what a run shows of an attempt that waits on its
// agent: its hold, what the agent is doing, and whether it needs the
// operator. quiet is a step that waits only for its agent to end, which
// does not need the operator while the agent sits idle.
func (s *WorkflowService) enrichAgentAttempt(ctx context.Context, attempt *store.WorkflowStepAttempt, quiet bool) {
	session, err := attemptAgentSession(ctx, s.store, *attempt)
	if err != nil {
		session = nil
	}
	attempt.Held = s.heldOf(ctx, *attempt, session)
	if quiet || !workflowAgentStep(attempt.ExecutorType) {
		return
	}
	if session != nil {
		attempt.AgentActivity = session.Activity
	}
	attempt.AttentionReason = agentAttentionReason(session, attempt.Held != nil)
	attempt.NeedsAttention = attempt.AttentionReason != ""
}

// agentAttentionReason is why a step's agent needs the operator, "" when it
// does not. A held step's needs the operator only to answer it: a host
// records the step once its agent's turn ends.
func agentAttentionReason(session *store.AgentSession, held bool) string {
	switch {
	case session != nil && session.Activity == store.ActivityWaiting:
		return "agent waiting for input"
	case held:
		return ""
	case session == nil:
		return "agent session ended before step completion"
	case session.Activity == store.ActivityWorking:
		return ""
	case session.Activity == store.ActivityError:
		return "agent error before step completion"
	}
	return "agent idle before step completion"
}

// startHeldReleases releases held steps as agents' activity changes, until
// the returned function is called; StartAdvanceLoop also does at each
// reconcile.
func (s *WorkflowService) startHeldReleases(ctx context.Context, bus *events.Bus) func() {
	activity, stop := bus.SubscribeInvalidations(events.EventAgentActivityChanged)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-activity:
				s.releaseHeldLogged(ctx)
			}
		}
	}()
	return stop
}

func (s *WorkflowService) releaseHeldLogged(ctx context.Context) {
	if err := s.ReleaseHeldSteps(ctx); err != nil && ctx.Err() == nil {
		log.Printf("workflows: held steps: %v", err)
	}
}

// settleHeld leaves a held step whose agent is gone for good to the
// workflow host, which records it (held true).
func (a *agentService) settleHeld(ctx context.Context, attempt store.WorkflowStepAttempt) (held bool, err error) {
	hold, err := a.store.WorkflowStepHoldOf(ctx, attempt.ID)
	if err != nil || hold == nil {
		return false, err
	}
	if attempt.Status == store.WorkflowSuspended && attempt.AgentSessionID != nil {
		// It waits again, on the agent that is gone.
		gone := store.AgentSession{ID: *attempt.AgentSessionID, TmuxSession: attempt.TmuxSession, AgentKind: attempt.AgentKind}
		err = a.store.ResumeWorkflowStep(ctx, attempt.RunID, attempt.Path, attempt.ID, gone)
	}
	return true, err
}
