package service

import (
	"context"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// concurrentTick schedules one transition, then advance reloads the run.
// A waiting executor yields to other passes. Each pass has exactly one
// frontier, its first unfinished step. The attempt claim and loop state
// compare-and-swap arbitrate between hosts, including after a restart.
func (s *WorkflowService) concurrentTick(ctx context.Context, at *runAt, scope workflowengine.Scope, state workflowengine.LoopState) (bool, error) {
	runID, old, loop := at.view.Run.ID, at.row.LoopStateJSON, at.step.Loop
	active := 0
	var pending string
	for i := range state.Passes {
		pass := &state.Passes[i]
		if !pass.Open {
			continue
		}
		parent := workflowengine.PassPath(at.path, i)
		row, done := passStep(at, parent)
		if done {
			inner, err := s.passScope(at, scope, i)
			if err != nil {
				return false, err
			}
			status, reason := passOutcome(at.view, parent)
			pass.Result = at.definition.PassResult(at.path, inner, status, reason)
			pass.Open = false
			if pass.Result["status"] == workflowengine.PassFailed && loop.Failure() != workflowengine.OnFailureContinue {
				state.Draining = fmt.Sprintf("pass %d failed: %v", i, pass.Result["error"])
			}
			if err := s.store.SetWorkflowLoopState(ctx, runID, at.path, old, state.Encode()); err != nil {
				return false, conflictIsNotMoved(err)
			}
			return true, nil
		}
		if row.Status == "pending" {
			if pending == "" {
				pending = row.Path
			}
		} else {
			active++
		}
	}
	if state.Draining != "" {
		if active > 0 {
			return false, nil
		}
		state.EndedBy = workflowengine.LoopEndedFailure
		return s.failLoop(ctx, runID, at.path, s.latestAttemptID(at.view, at.path, at.row.LatestAttempt), fmt.Errorf("%s", state.Draining), state.Outputs(), &store.LoopStateWrite{Old: old, New: state.Encode()})
	}
	if pending != "" {
		child, err := s.loadExecution(ctx, runID, pending)
		if err != nil {
			return false, err
		}
		if child.row.Status != "pending" || child.view.Run.Status != "running" || child.view.Run.CurrentStepID != at.path {
			return false, nil
		}
		child.concurrent = true
		if _, err := s.runStep(ctx, child, false, false); err != nil {
			return false, conflictIsNotMoved(err)
		}
		return true, nil
	}
	if active >= loop.Width() {
		return false, nil
	}
	index := len(state.Passes)
	ended := workflowengine.LoopEndedMax
	if index < loop.Limit() {
		pass := workflowengine.LoopPass{Index: index, Open: true, Body: true}
		found, err := s.takeItem(at, scope, &state, &pass)
		if err != nil {
			state.Cursor--
			state.Draining = err.Error()
			if err := s.store.SetWorkflowLoopState(ctx, runID, at.path, old, state.Encode()); err != nil {
				return false, conflictIsNotMoved(err)
			}
			return true, nil
		}
		if found {
			state.Passes = append(state.Passes, pass)
			rows := stepInstances(runID, workflowengine.PassPath(at.path, index), &index, at.step.Steps)
			if err := s.store.AdvanceWorkflowLoop(ctx, runID, at.path, old, state.Encode(), rows, at.path); err != nil {
				return false, conflictIsNotMoved(err)
			}
			s.changed(ctx, runID, at.path, WorkflowChangeLoopPass)
			return true, nil
		}
		ended = workflowengine.LoopEndedItems
	}
	if active != 0 {
		return false, nil
	}
	return s.endLoop(ctx, at, old, state, ended)
}

func passStep(at *runAt, parent string) (store.WorkflowStep, bool) {
	for _, step := range at.step.Steps {
		row := at.rows[workflowengine.StepPath(parent, step.ID)]
		if row.AdvanceDue {
			return row, false
		}
		switch row.Status {
		case "succeeded", "skipped":
		case "failed":
			if step.OnFailure != workflowengine.OnFailureContinue {
				return row, true
			}
		default:
			return row, false
		}
	}
	return store.WorkflowStep{}, true
}
