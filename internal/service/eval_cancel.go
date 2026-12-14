package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Cancelling an eval's trials (`legato eval cancel`, POST
// /api/evals/{name}/cancel, Cancel on the eval page). A pending trial
// (queued, or held by a budget) is skipped with the reason cancelled, so
// the starter never starts it. A running one ends unscored with the reason
// cancelled and its run is cancelled; the run's end tears down its world
// (RunEnded, or Sweep in the process that serves the broker when another
// process cancelled it), as for any trial whose run ended. An unscored
// trial is never counted on the scorecard.

// EvalTrialCancelled is the reason of a trial an operator cancelled:
// skipped when it had not started, unscored when it had.
const EvalTrialCancelled = "cancelled"

// ErrEvalCancelRequest is a cancel that names a trial the eval does not
// have.
var ErrEvalCancelRequest = errors.New("these trials cannot be cancelled")

// EvalCancelRequest names the trials to cancel; none is every pending and
// running trial of the eval.
type EvalCancelRequest struct {
	Trials []string `json:"trials,omitempty"`
}

// EvalCancelResult is what a cancel did, each trial as it is now: Skipped
// had not started, Cancelled were running and their run is cancelled, and
// Left are trials named that had already ended, left as they are.
type EvalCancelResult struct {
	Eval      string            `json:"eval"`
	Skipped   []store.EvalTrial `json:"skipped"`
	Cancelled []store.EvalTrial `json:"cancelled"`
	Left      []store.EvalTrial `json:"left,omitempty"`
}

// Cancel cancels an eval's pending and running trials, or only those
// named: ErrEvalNotFound for an eval that neither loads nor has trials,
// ErrEvalCancelRequest for a named trial that is not the eval's. A trial
// of any mode with a run of its own is cancelled the same way; a shadow
// review (no run of its own) is left as it is.
func (p *EvalPure) Cancel(ctx context.Context, name string, req EvalCancelRequest) (EvalCancelResult, error) {
	result := EvalCancelResult{Eval: name, Skipped: []store.EvalTrial{}, Cancelled: []store.EvalTrial{}}
	trials, err := p.db.ListEvalTrials(ctx, store.EvalTrialFilter{EvalName: name})
	if err != nil {
		return result, err
	}
	if len(trials) == 0 && !slices.ContainsFunc(p.evals(ctx), func(l workflowengine.LoadedEval) bool { return l.Name == name }) {
		return result, fmt.Errorf("%w: %s", ErrEvalNotFound, name)
	}
	for _, id := range req.Trials {
		if !slices.ContainsFunc(trials, func(t store.EvalTrial) bool { return t.ID == id }) {
			return result, fmt.Errorf("%w: eval %s has no trial %s", ErrEvalCancelRequest, name, id)
		}
	}
	skipped, err := p.db.SkipPendingEvalTrials(ctx, name, req.Trials, EvalTrialCancelled)
	if err != nil {
		return result, err
	}
	result.Skipped = append(result.Skipped, skipped...)
	// Read again: a trial the starter started meanwhile is running now.
	trials, err = p.db.ListEvalTrials(ctx, store.EvalTrialFilter{EvalName: name})
	if err != nil {
		return result, err
	}
	slices.Reverse(trials) // the oldest first
	for _, trial := range trials {
		if len(req.Trials) > 0 && !slices.Contains(req.Trials, trial.ID) ||
			slices.ContainsFunc(skipped, func(s store.EvalTrial) bool { return s.ID == trial.ID }) {
			continue
		}
		running, err := p.trialRunning(ctx, trial)
		if err != nil {
			return result, err
		}
		if !running {
			if len(req.Trials) > 0 {
				result.Left = append(result.Left, trial)
			}
			continue
		}
		if err := p.cancelRunning(ctx, trial); err != nil {
			return result, fmt.Errorf("cancelling trial %s: %w", trial.ID, err)
		}
		if now, err := p.db.GetEvalTrial(ctx, trial.ID); err == nil {
			trial = now
		}
		result.Cancelled = append(result.Cancelled, trial)
	}
	if p.opts.Queued != nil && len(result.Cancelled) > 0 {
		p.opts.Queued()
	}
	return result, nil
}

// trialRunning says whether a trial's own run has not ended.
func (p *EvalPure) trialRunning(ctx context.Context, trial store.EvalTrial) (bool, error) {
	if trial.RunID == nil || *trial.RunID == "" || trial.Status == store.EvalTrialSkipped {
		return false, nil
	}
	view, err := p.db.GetWorkflowRun(ctx, *trial.RunID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !WorkflowRunTerminal(view.Run.Status), nil
}

// cancelRunning ends a running trial unscored as cancelled, then cancels
// its run, whose end tears its world down. The trial is marked first, so
// what its end runs (the after-trial hooks) sees it unscored; if the run
// cannot be cancelled, the trial is put back as it was.
func (p *EvalPure) cancelRunning(ctx context.Context, trial store.EvalTrial) error {
	if p.workflows == nil {
		return errors.New("this Legato cannot cancel a workflow run")
	}
	if err := p.db.SetEvalTrialStatus(ctx, trial.ID, store.EvalTrialUnscored, EvalTrialCancelled); err != nil {
		return err
	}
	if _, err := p.workflows.Cancel(ctx, *trial.RunID, "the eval's trial was cancelled"); err != nil {
		if restoreErr := p.db.SetEvalTrialStatus(ctx, trial.ID, trial.Status, trial.Reason); restoreErr != nil {
			return errors.Join(err, restoreErr)
		}
		return err
	}
	return nil
}

// cancelledMeanwhile says whether a trial was cancelled while the starter
// made its world or its run: its start then fails on the claim, and the
// cancel, not the failure, says what the trial is.
func (p *EvalPure) cancelledMeanwhile(ctx context.Context, id string) bool {
	trial, err := p.db.GetEvalTrial(ctx, id)
	return err == nil && trial.Status == store.EvalTrialSkipped && trial.Reason == EvalTrialCancelled
}
