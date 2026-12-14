package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/cpave3/legato/internal/engine/store"
)

// Releasing an eval's held trials (`legato eval release`, POST
// /api/evals/{name}/release, Release on the eval page). A pure cell its
// eval's own budget holds stays pending, and keeps the eval snapshot it
// was made with, so changing the eval file never frees it. Release marks
// the trials over budget, as `legato eval run --over-budget` makes them,
// and puts them back in the queue: the starter asks again with the eval's
// own trial and token caps lifted. evals.budgets, the global caps
// (evals.trials_per_day, evals.tokens_per_day), meter_ceiling and latched
// usage rules still apply, so a released trial they hold is held again.

// ErrEvalReleaseRequest is a release that names a trial the eval does not
// have.
var ErrEvalReleaseRequest = errors.New("these trials cannot be released")

// EvalReleaseRequest names the trials to release; none is every trial of
// the eval a budget holds.
type EvalReleaseRequest struct {
	Trials []string `json:"trials,omitempty"`
}

// EvalReleaseResult is what a release did: Released are pending again,
// over budget, and Left are trials named that it could not release (one
// that started, ended, waits its turn, or a meter holds), left as they are.
type EvalReleaseResult struct {
	Eval     string            `json:"eval"`
	Released []store.EvalTrial `json:"released"`
	Left     []store.EvalTrial `json:"left,omitempty"`
}

// Release releases an eval's held trials, or only those named:
// ErrEvalNotFound for an eval that neither loads nor has trials,
// ErrEvalReleaseRequest for a named trial that is not the eval's.
func (p *EvalPure) Release(ctx context.Context, name string, req EvalReleaseRequest) (EvalReleaseResult, error) {
	result := EvalReleaseResult{Eval: name, Released: []store.EvalTrial{}}
	trials, err := p.db.ListEvalTrials(ctx, store.EvalTrialFilter{EvalName: name})
	if err != nil {
		return result, err
	}
	if len(trials) == 0 && !p.loads(ctx, name) {
		return result, fmt.Errorf("%w: %s", ErrEvalNotFound, name)
	}
	byID := map[string]store.EvalTrial{}
	for _, t := range trials {
		byID[t.ID] = t
	}
	for _, id := range req.Trials {
		if _, ok := byID[id]; !ok {
			return result, fmt.Errorf("%w: %s has no trial %s", ErrEvalReleaseRequest, name, id)
		}
	}
	released, err := p.db.ReleaseEvalTrials(ctx, name, req.Trials, []string{EvalBudgetSpent}, EvalPendingQueued)
	if err != nil {
		return result, err
	}
	result.Released = append(result.Released, released...)
	for _, id := range req.Trials {
		if !slices.ContainsFunc(released, func(t store.EvalTrial) bool { return t.ID == id }) {
			result.Left = append(result.Left, byID[id])
		}
	}
	if len(released) > 0 && p.opts.Queued != nil {
		p.opts.Queued()
	}
	return result, nil
}

// loads says some evals folder has an eval of the name.
func (p *EvalPure) loads(ctx context.Context, name string) bool {
	for _, l := range p.evals(ctx) {
		if l.Name == name {
			return true
		}
	}
	return false
}
