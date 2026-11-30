package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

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
// sent back to work by its managed stop hooks: it runs, has stop hooks
// known to run (a recorded run, its canary at least; none with
// disableAllHooks), and its turn has not ended since.
func (s *WorkflowService) awaitsStop(ctx context.Context, session *store.AgentSession, since time.Time) (bool, error) {
	if session == nil || session.Status != "running" || session.ExecutionID == "" {
		return false, nil
	}
	hooks, _, err := s.store.ExecutionStopHooks(ctx, session.ExecutionID)
	if err != nil || len(hooks) == 0 {
		return false, err
	}
	live, err := s.store.HasManagedHookRun(ctx, session.ExecutionID)
	if err != nil || !live {
		return false, err
	}
	ended, err := time.Parse(time.RFC3339Nano, session.TurnEndedAt)
	return err != nil || ended.Before(since), nil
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
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	now := time.Now()
	if waits, err := s.awaitsStop(ctx, session, now); err != nil || !waits {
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
	if waits, err := s.awaitsStop(ctx, session, at); err != nil || !waits {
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
		if err := s.releaseHeldStep(ctx, hold, false); err != nil {
			errs = append(errs, fmt.Errorf("run %s step %s: %w", hold.RunID, hold.Path, err))
		}
	}
	return errors.Join(errs...)
}

// releaseHeldStep records a held step once its agent's turn has ended, or
// whatever the agent does when forced.
func (s *WorkflowService) releaseHeldStep(ctx context.Context, hold store.WorkflowStepHold, force bool) error {
	at, err := s.loadExecution(ctx, hold.RunID, hold.Path)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(at.view.Attempts, func(a store.WorkflowStepAttempt) bool { return a.ID == hold.AttemptID })
	if index < 0 || at.view.Attempts[index].Status != "waiting_agent" {
		return nil
	}
	attempt := at.view.Attempts[index]
	if !force {
		if waits, err := s.heldAgentAtWork(ctx, attempt, hold); err != nil || waits {
			return err
		}
	}
	if hold.Signal == workflowengine.SignalFinished {
		if err := s.resolveAgentWait(ctx, at.row, attempt, workflowengine.SignalFinished); err != nil {
			return err
		}
		return s.store.DeleteWorkflowStepHold(ctx, hold.AttemptID)
	}
	outputs, err := s.heldOutputs(ctx, at, attempt, hold)
	if err != nil {
		if failErr := s.failRecorded(ctx, hold.RunID, hold.Path, hold.AttemptID, outputsUnavailable(err)); failErr != nil && !errors.Is(failErr, store.ErrWorkflowStateConflict) {
			return failErr
		}
		return s.store.DeleteWorkflowStepHold(ctx, hold.AttemptID)
	}
	if err := s.recordCompletion(ctx, at, attempt, outputs); err != nil {
		if errors.Is(err, store.ErrWorkflowStateConflict) {
			return nil
		}
		return err
	}
	if err := s.store.DeleteWorkflowStepHold(ctx, hold.AttemptID); err != nil {
		log.Printf("workflow run %s step %s: forgetting its hold: %v", hold.RunID, hold.Path, err)
	}
	if s.recordOnly {
		return nil
	}
	_, err = s.advanceRecorded(ctx, hold.RunID, hold.Path)
	return err
}

// heldAgentAtWork says whether a held step's agent may still be sent back
// to work: its turn has not ended, or it is interrupted and a resume brings
// it back.
func (s *WorkflowService) heldAgentAtWork(ctx context.Context, attempt store.WorkflowStepAttempt, hold store.WorkflowStepHold) (bool, error) {
	session, err := attemptAgentSession(ctx, s.store, attempt)
	if errors.Is(err, store.ErrNotFound) {
		if attempt.AgentSessionID == nil {
			return false, nil
		}
		gone, err := s.store.GetAgentSessionByID(ctx, *attempt.AgentSessionID)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return err == nil && gone.Status == store.AgentSessionInterrupted, err
	}
	if err != nil {
		return false, err
	}
	return s.awaitsStop(ctx, session, hold.Since())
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

// heldOf is an attempt's hold as a run shows it, or nil.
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
