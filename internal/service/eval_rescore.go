package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Re-scoring (LEG-913, spec LEG-905 § Scoring engine): a live eval's
// scorers, at their current digests, over the runs of its subject that
// ended in a window of the operator's local time, whether or not the eval
// was loaded then; a pure eval's over the runs of its trials that ended in
// the window. It never replaces a scored row of the same digest; an
// unknown or error row, or one skipped because the sandbox was off, only
// with RetryErrors. A pending row is left to the sweep. It reuses each
// run's reference snapshots: a run with none scores its references
// unknown.

// ErrEvalRescoreRequest is a re-score that cannot be made as asked: an
// eval that is not a valid live eval, a scorer it does not have, or a
// window that does not read.
var ErrEvalRescoreRequest = errors.New("cannot re-score")

// EvalRescoreRequest is a re-score: the eval, the window (local times, as
// ParseEvalTime reads them; either may be empty), one scorer or all, and
// its flags.
type EvalRescoreRequest struct {
	Eval        string `json:"eval"`
	Since       string `json:"since,omitempty"`
	Until       string `json:"until,omitempty"`
	Scorer      string `json:"scorer,omitempty"`
	RetryErrors bool   `json:"retry_errors,omitempty"`
	// OverBudget lifts the eval's own token and trial caps (Budget), never
	// meter_ceiling or a latched usage rule.
	OverBudget bool `json:"over_budget,omitempty"`
}

// EvalRescorePlan is what a re-score will do: the runs it reads, the
// scores it will write and, of those, the judgements (model scorers), and
// the live rows it keeps as they are.
type EvalRescorePlan struct {
	Eval       string   `json:"eval"`
	Since      string   `json:"since,omitempty"`
	Until      string   `json:"until,omitempty"`
	Scorers    []string `json:"scorers"`
	Runs       int      `json:"runs"`
	Scores     int      `json:"scores"`
	Judgements int      `json:"judgements"`
	Kept       int      `json:"kept"`
	RunIDs     []string `json:"run_ids"`
}

// EvalRescoreResult is what a re-score did: its plan, and the scores it
// wrote by status.
type EvalRescoreResult struct {
	Plan    EvalRescorePlan `json:"plan"`
	Scored  int             `json:"scored"`
	Unknown int             `json:"unknown"`
	Errors  int             `json:"errors"`
	Pending int             `json:"pending"`
	Skipped int             `json:"skipped"`
}

// evalTimeLayouts are the forms a re-score's window reads, in the
// operator's zone unless they give one.
var evalTimeLayouts = []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"}

// ParseEvalTime reads a time of a re-score's window in loc: a date (the
// start of that local day; for an until, the start of the next, so the
// day is in the window), a local date and time, or RFC 3339 with its own
// zone.
func ParseEvalTime(text string, loc *time.Location, until bool) (time.Time, error) {
	text = strings.TrimSpace(text)
	if day, err := time.ParseInLocation("2006-01-02", text, loc); err == nil {
		if until {
			day = day.AddDate(0, 0, 1)
		}
		return day, nil
	}
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return at.In(loc), nil
	}
	for _, layout := range evalTimeLayouts {
		if at, err := time.ParseInLocation(layout, text, loc); err == nil {
			return at, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a date (2006-01-02), a local time (2006-01-02 15:04) or an RFC 3339 time", text)
}

// rescoreDue says a re-score writes a live row of the same digest again.
func rescoreDue(retryErrors bool) func(store.EvalScore) bool {
	return func(score store.EvalScore) bool {
		switch score.Status {
		case workflowengine.ScoreUnknown, workflowengine.ScoreError:
			return retryErrors
		case workflowengine.ScoreSkipped:
			return retryErrors && strings.HasPrefix(score.Reason, "sandbox_off")
		}
		// Scored stays; pending is the sweep's.
		return false
	}
}

// rescoreJob is a re-score made ready: the eval, its scorers and runs.
type rescoreJob struct {
	loaded  workflowengine.LoadedEval
	scorers []workflowengine.Scorer
	plan    EvalRescorePlan
}

// prepare reads the eval, the window and the runs, and counts what a
// re-score will write.
func (s *EvalScoring) prepare(ctx context.Context, req EvalRescoreRequest) (rescoreJob, error) {
	var job rescoreJob
	found := false
	if s.opts.Evals != nil {
		for _, loaded := range s.opts.Evals(ctx) {
			if loaded.Name == req.Eval {
				job.loaded, found = loaded, true
			}
		}
	}
	if !found {
		return job, fmt.Errorf("%w: %s", ErrEvalNotFound, req.Eval)
	}
	e := job.loaded.Eval
	switch {
	case !job.loaded.Valid || e == nil:
		return job, fmt.Errorf("%w: eval %s is not valid (legato eval validate %s)", ErrEvalRescoreRequest, req.Eval, req.Eval)
	case e.Kind == workflowengine.EvalLive && e.Subject.Workflow == "":
		return job, fmt.Errorf("%w: eval %s is a live eval of no workflow", ErrEvalRescoreRequest, req.Eval)
	case e.Kind != workflowengine.EvalLive && e.Kind != workflowengine.EvalPure:
		return job, fmt.Errorf("%w: eval %s is not a live or pure eval", ErrEvalRescoreRequest, req.Eval)
	}
	for _, scorer := range e.Scorers {
		if req.Scorer == "" || scorer.Name == req.Scorer {
			job.scorers = append(job.scorers, scorer)
			job.plan.Scorers = append(job.plan.Scorers, scorer.Name)
		}
	}
	if len(job.scorers) == 0 {
		return job, fmt.Errorf("%w: eval %s has no scorer %q", ErrEvalRescoreRequest, req.Eval, req.Scorer)
	}
	since, until, err := s.window(req)
	if err != nil {
		return job, err
	}
	job.plan.Eval = req.Eval
	if since != nil {
		job.plan.Since = since.Format(time.RFC3339)
	}
	if until != nil {
		job.plan.Until = until.Format(time.RFC3339)
	}
	// A live eval's runs are its subject's; a pure eval's, its own trials'
	// (their kept files are what a skill_check reads again).
	var runs []string
	if e.Kind == workflowengine.EvalPure {
		runs, err = s.db.PureTrialRunsEndedBetween(ctx, job.loaded.Name, since, until)
	} else {
		runs, err = s.db.RunsEndedBetween(ctx, e.Subject.Workflow, since, until)
	}
	if err != nil {
		return job, err
	}
	job.plan.RunIDs, job.plan.Runs = runs, len(runs)
	due := rescoreDue(req.RetryErrors)
	for _, runID := range runs {
		view, err := s.db.GetWorkflowRun(ctx, runID)
		if err != nil {
			return job, err
		}
		for _, scorer := range job.scorers {
			if err := s.countTargets(ctx, &job.plan, view, scorer, job.loaded.ScorerDigests[scorer.Name], due); err != nil {
				return job, err
			}
		}
	}
	return job, nil
}

// window is a re-score's since and until, in the operator's zone.
func (s *EvalScoring) window(req EvalRescoreRequest) (since, until *time.Time, err error) {
	loc := s.opts.Location
	if loc == nil {
		loc = time.Local
	}
	for _, bound := range []struct {
		text  string
		until bool
		into  **time.Time
	}{{req.Since, false, &since}, {req.Until, true, &until}} {
		if strings.TrimSpace(bound.text) == "" {
			continue
		}
		at, err := ParseEvalTime(bound.text, loc, bound.until)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %v", ErrEvalRescoreRequest, err)
		}
		*bound.into = &at
	}
	if since != nil && until != nil && !since.Before(*until) {
		return nil, nil, fmt.Errorf("%w: since %s is not before until %s", ErrEvalRescoreRequest, since.Format(time.RFC3339), until.Format(time.RFC3339))
	}
	return since, until, nil
}

// countTargets adds a run's targets of one scorer to the plan.
func (s *EvalScoring) countTargets(ctx context.Context, plan *EvalRescorePlan, view *store.WorkflowRunView, scorer workflowengine.Scorer, digest string, due func(store.EvalScore) bool) error {
	keys := []store.EvalScoreKey{}
	targets := scoreTargets(view, scorer)
	if len(targets) == 0 {
		keys = append(keys, store.EvalScoreKey{RunID: view.Run.ID, StepPath: scorer.At.Step, ScorerName: scorer.Name, Digest: digest})
	}
	for _, target := range targets {
		key := store.EvalScoreKey{RunID: view.Run.ID, StepPath: target.path, ScorerName: scorer.Name, Digest: digest}
		if target.attempt != nil {
			key.Attempt = target.attempt.AttemptNumber
		}
		keys = append(keys, key)
	}
	for _, key := range keys {
		existing, err := s.db.GetEvalScore(ctx, key)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if existing != nil && !due(*existing) {
			plan.Kept++
			continue
		}
		plan.Scores++
		if scorer.Kind == workflowengine.ScorerKindModel && len(targets) > 0 {
			plan.Judgements++
		}
	}
	return nil
}

// PreviewRescore says what a re-score will do, writing nothing.
func (s *EvalScoring) PreviewRescore(ctx context.Context, req EvalRescoreRequest) (EvalRescorePlan, error) {
	job, err := s.prepare(ctx, req)
	return job.plan, err
}

// Rescore scores the runs of the window as its plan says, and returns the
// plan with what it wrote.
func (s *EvalScoring) Rescore(ctx context.Context, req EvalRescoreRequest) (EvalRescoreResult, error) {
	job, err := s.prepare(ctx, req)
	if err != nil {
		return EvalRescoreResult{Plan: job.plan}, err
	}
	result := EvalRescoreResult{Plan: job.plan}
	written := &scoresWritten{}
	defer func() { s.Changed(written.payload()) }()
	policy := scorePolicy{by: "rescore", due: rescoreDue(req.RetryErrors), overBudget: req.OverBudget, written: written, tally: func(score store.EvalScore) {
		switch score.Status {
		case workflowengine.ScoreScored:
			result.Scored++
		case workflowengine.ScoreUnknown:
			result.Unknown++
		case workflowengine.ScoreError:
			result.Errors++
		case workflowengine.ScorePending:
			result.Pending++
		case workflowengine.ScoreSkipped:
			result.Skipped++
		}
	}}
	s.scoring.Lock()
	defer s.scoring.Unlock()
	for _, runID := range job.plan.RunIDs {
		for _, scorer := range job.scorers {
			if err := s.scoreRunAs(ctx, job.loaded, scorer, runID, policy); err != nil {
				return result, fmt.Errorf("scoring run %s with %s: %w", runID, scorer.Name, err)
			}
		}
	}
	return result, nil
}
