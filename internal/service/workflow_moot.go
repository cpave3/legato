package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// A step that stopped on a pull request's review (failed, or paused after a
// failure) needs the operator only while the pull request needs the step.
// It is moot, and raises nothing, once (LEG-733):
//
//   - every pull request it is about has merged or closed;
//   - the run's review loop has ended;
//   - it is the failed open of a loop, and another loop has the pull
//     request.
//
// The run stays as it is: its page still offers Retry, Skip and Stop.

// markMoot marks a run's stopped steps that are moot.
func (s *WorkflowService) markMoot(ctx context.Context, view *store.WorkflowRunView) {
	for i := range view.Steps {
		step := &view.Steps[i]
		if step.Status == WorkflowStepPaused || step.Status == "failed" {
			step.Moot = s.stepMoot(ctx, view.Run, *step)
		}
	}
}

func (s *WorkflowService) stepMoot(ctx context.Context, run store.WorkflowRun, step store.WorkflowStep) bool {
	if !reviewsPullRequest(step.ExecutorType) {
		return false
	}
	loop, err := s.store.NewestReviewLoopOfRun(ctx, run.ID)
	if err != nil {
		return false
	}
	if loop != nil && loop.State == store.ReviewLoopClosedState {
		return true
	}
	repo, numbers := s.pullRequestsOf(ctx, run, loop)
	if allOf(numbers, func(n int) (bool, error) { return s.store.PullRequestEnded(ctx, repo, n) }) {
		return true
	}
	openedNone := loop == nil && step.ExecutorType == ReviewOpenStepType
	return openedNone && allOf(numbers, func(n int) (bool, error) { return s.store.ReviewLoopCovers(ctx, repo, n, run.ID, run.CreatedAt) })
}

// allOf says whether holds is so of every pull request, and there is one;
// one that cannot be read is not.
func allOf(numbers []int, holds func(number int) (bool, error)) bool {
	for _, number := range numbers {
		if ok, err := holds(number); err != nil || !ok {
			return false
		}
	}
	return len(numbers) > 0
}

// reviewsPullRequest says whether a step type is part of reviewing a pull
// request, so it has nothing to do once the pull request has ended.
func reviewsPullRequest(executorType string) bool {
	return strings.HasPrefix(executorType, "github.pr.review") || executorType == ReviewReadyStepType
}

// pullRequestsOf are the pull requests a run reviews: its loop's, else the
// one its inputs name.
func (s *WorkflowService) pullRequestsOf(ctx context.Context, run store.WorkflowRun, loop *store.ReviewLoop) (string, []int) {
	if loop != nil {
		layers, err := s.store.ListReviewLoopPRs(ctx, loop.ID)
		if err != nil {
			return "", nil
		}
		return loop.Repo, layerNumbers(layers)
	}
	var inputs struct {
		Repo   string `json:"repo"`
		Number int    `json:"pr_number"`
	}
	if json.Unmarshal([]byte(run.InputsJSON), &inputs) != nil || inputs.Repo == "" || inputs.Number == 0 {
		return "", nil
	}
	return inputs.Repo, []int{inputs.Number}
}
