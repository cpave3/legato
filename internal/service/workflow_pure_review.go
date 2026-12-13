package service

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// A pure trial's review loop (LEG-1088): its open step reviews the trial's
// review fixture. placeReviewInTrialWorld names the loop's repository with
// the trial repository of the step's run (TrialReviewRepo), so every
// GitHub seam of the loop is the fixture's stand-ins (review_trial.go).
// The author is scripted in phase 3, so an agent author, a steward and a
// brief (whose gate waits for the operator) are refused; a brief left to
// this Legato's setting is off.

// placeReviewInTrialWorld readies a pure trial's review open step; any
// other step, or a run that is no pure trial, is left as it is.
func (s *WorkflowService) placeReviewInTrialWorld(ctx context.Context, run store.WorkflowRun, step *ResolvedWorkflowStep) error {
	return placeReviewInTrial(ctx, s.store, run, step)
}

// placeReviewInTrial is placeReviewInTrialWorld on the store: the workflow
// service's start of the step and the run caller's open of its loop, which
// reads the step's inputs again (waitingStep), both run it. It may run on
// a step it readied before.
func placeReviewInTrial(ctx context.Context, db *store.Store, run store.WorkflowRun, step *ResolvedWorkflowStep) error {
	if run.TrialMode != store.TrialPure || step.Type != ReviewOpenStepType {
		return nil
	}
	refused := func(format string, args ...any) error {
		return &WorkflowStepError{Code: WorkflowStepShadowRefused,
			Message: fmt.Sprintf("%s in a pure trial: ", step.Type) + fmt.Sprintf(format, args...)}
	}
	trial, err := trialOfRun(ctx, db, run.ID)
	if err != nil {
		return refused("this run's trial cannot be found: %v", err)
	}
	var e workflowengine.Eval
	if err := json.Unmarshal([]byte(trial.EvalJSON), &e); err != nil {
		return refused("trial %s's eval cannot be read: %v", trial.ID, err)
	}
	c, ok := caseNamed(&e, trial.CaseName)
	if !ok || len(c.Fixture.Pulls) == 0 || c.Fixture.Repo == "" {
		return refused("a review loop reviews its trial's fixture pull requests, and case %q has none", trial.CaseName)
	}
	repo, _ := step.With["repo"].(string)
	repo = strings.TrimSpace(repo)
	if !strings.EqualFold(repo, c.Fixture.Repo) && repo != TrialReviewRepo(step.RunID, c.Fixture.Repo) {
		return refused("it reviews only its fixture's repository, %s, not %q", c.Fixture.Repo, repo)
	}
	for _, key := range []string{"agent_author", "steward", "brief"} {
		if !present(step.With[key]) {
			continue
		}
		on, err := inputBool(step.With, key)
		if err != nil {
			return refused("%v", err)
		}
		if on {
			return refused("%s is not run: the author is scripted by the fixture's pushes", key)
		}
	}
	with := maps.Clone(step.With)
	with["repo"] = TrialReviewRepo(step.RunID, c.Fixture.Repo)
	// The brief is off whatever this Legato's review_passes.brief says:
	// its gate would wait for the operator.
	with["brief"] = false
	if gate, _ := with["human_gate"].(string); strings.TrimSpace(gate) == "" {
		with["human_gate"] = HumanGateNone
	}
	step.With = with
	return nil
}
