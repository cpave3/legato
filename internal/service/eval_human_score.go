package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The operator's human score (LEG-915, spec LEG-905 § Scorers): one current
// score per run, step and scorer name (not digest), set and changed from the
// run page, each earlier one kept, superseded. Only the operator's web
// session sets one (the route is never the Reeve's or an integration's);
// agents and the Reeve read. A human score is never an Attention item: it
// is told only as EventEvalScoresChanged.

// ErrHumanScoreRefused is a human score that cannot be set: an eval that
// does not cover the run, a scorer that is not its human scorer, a step the
// scorer does not score, or a choice it does not declare.
var ErrHumanScoreRefused = errors.New("human score refused")

// HumanScore is the operator's choice for one scorer of one run: of the
// run (StepPath "") or of a step instance (a loop step's pass's path).
type HumanScore struct {
	RunID    string `json:"-"`
	Eval     string `json:"eval"`
	Scorer   string `json:"scorer"`
	StepPath string `json:"step_path,omitempty"`
	// Label is one of the scorer's choices (HumanChoices): a label of a
	// label scorer, pass or fail of a pass scorer.
	Label string `json:"label"`
}

// The choices of a pass human scorer.
const (
	HumanPass = "pass"
	HumanFail = "fail"
)

// HumanChoices are what the operator may choose for a human scorer: a label
// scorer's labels, pass and fail for a pass scorer, none for any other.
func HumanChoices(scorer workflowengine.Scorer) []string {
	switch scorer.Type {
	case workflowengine.ScoreLabel:
		return slices.Clone(scorer.Labels)
	case workflowengine.ScorePass:
		return []string{HumanPass, HumanFail}
	}
	return nil
}

func refuseHuman(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrHumanScoreRefused, fmt.Sprintf(format, args...))
}

// SetHumanScore makes the operator's choice the current human score of its
// run, step and scorer, superseding the one before (kept) and any row that
// waited for it, and tells of it (Changed). ErrTraceRunNotFound for a run
// the store does not have; ErrHumanScoreRefused for what cannot be set.
func (s *EvalScoring) SetHumanScore(ctx context.Context, h HumanScore) (*store.EvalScore, error) {
	view, err := s.db.GetWorkflowRun(ctx, h.RunID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrTraceRunNotFound, h.RunID)
	}
	if err != nil {
		return nil, err
	}
	if !WorkflowRunTerminal(view.Run.Status) {
		return nil, refuseHuman("run %s has not ended", h.RunID)
	}
	loaded, ok := s.evalCovering(ctx, h.Eval, view.Run)
	if !ok {
		return nil, refuseHuman("no valid eval %q scores runs of %s", h.Eval, view.Run.WorkflowName)
	}
	scorer := loaded.Eval.Scorer(h.Scorer)
	if scorer == nil || scorer.Kind != workflowengine.ScorerKindHuman {
		return nil, refuseHuman("eval %s has no human scorer %q", h.Eval, h.Scorer)
	}
	choices := HumanChoices(*scorer)
	if !slices.Contains(choices, h.Label) {
		return nil, refuseHuman("scorer %s takes %v, not %q", h.Scorer, choices, h.Label)
	}
	target, ok := humanTarget(view, *scorer, h.StepPath)
	if !ok {
		return nil, refuseHuman("scorer %s scores %s, not step %q of this run", h.Scorer, scorer.At, h.StepPath)
	}
	score, err := s.humanScoreOf(ctx, view, loaded, *scorer, target)
	if err != nil {
		return nil, err
	}
	humanOutcome(&score, *scorer, h.Label)
	written, err := s.db.SetHumanEvalScore(ctx, score)
	if err != nil {
		return nil, err
	}
	w := &scoresWritten{}
	w.add(written.RunID, written.EvalName)
	s.Changed(w.payload())
	return written, nil
}

// humanScoreOf is the operator's score of the scorer's target, scored,
// with the run's observed variant and its evidence; the caller puts the
// outcome on it.
func (s *EvalScoring) humanScoreOf(ctx context.Context, view *store.WorkflowRunView, loaded workflowengine.LoadedEval, scorer workflowengine.Scorer, target scoreTarget) (store.EvalScore, error) {
	observed, err := ObserveRunVariant(ctx, s.db, view.Run.ID)
	if err != nil {
		return store.EvalScore{}, err
	}
	score := store.EvalScore{RunID: view.Run.ID, StepPath: target.path, ScorerName: scorer.Name, ScorerDigest: loaded.ScorerDigests[scorer.Name],
		ScorerKind: scorer.Kind, EvalName: loaded.Name, EvalDigest: loaded.Digest, SubjectDigest: view.Run.DefinitionDigest,
		Status: workflowengine.ScoreScored, Type: scorer.Type, Reason: "set by the operator", ObservedVariantJSON: mustJSON(observed)}
	evidence := map[string]any{"run": view.Run.ID}
	if target.attempt != nil {
		score.Attempt = target.attempt.AttemptNumber
		evidence["attempt"] = target.attempt.ID
	}
	score.EvidenceJSON = mustJSON(evidence)
	return score, nil
}

// humanOutcome puts a choice on a score: a label with its pass (through
// pass_labels, none without them), or a pass as 1 or 0.
func humanOutcome(score *store.EvalScore, scorer workflowengine.Scorer, choice string) {
	if scorer.Type == workflowengine.ScorePass {
		pass := choice == HumanPass
		value := 0.0
		if pass {
			value = 1
		}
		score.Value, score.Pass = &value, &pass
		return
	}
	score.Label = choice
	if len(scorer.PassLabels) > 0 {
		pass := slices.Contains(scorer.PassLabels, choice)
		score.Pass = &pass
	}
}

// evalCovering is the valid eval of that name that scores the run: one
// whose subject is the run's workflow, or that bound the run as its trial.
func (s *EvalScoring) evalCovering(ctx context.Context, name string, run store.WorkflowRun) (workflowengine.LoadedEval, bool) {
	if s.opts.Evals == nil {
		return workflowengine.LoadedEval{}, false
	}
	for _, loaded := range s.opts.Evals(ctx) {
		if loaded.Name != name || !loaded.Valid || loaded.Eval == nil {
			continue
		}
		if loaded.Eval.Subject.Workflow == run.WorkflowName || runBoundTo(run, name) {
			return loaded, true
		}
	}
	return workflowengine.LoadedEval{}, false
}

// runBoundTo says an eval bound the run to one of its variants.
func runBoundTo(run store.WorkflowRun, eval string) bool {
	var bound struct {
		Eval string `json:"eval"`
	}
	return run.VariantJSON != "" && json.Unmarshal([]byte(run.VariantJSON), &bound) == nil && bound.Eval == eval
}

// humanTarget is what a human score of the scorer at stepPath is of: the run
// for a run scorer (stepPath ""), else that instance of its step at its
// final attempt.
func humanTarget(view *store.WorkflowRunView, scorer workflowengine.Scorer, stepPath string) (scoreTarget, bool) {
	for _, target := range scoreTargets(view, scorer) {
		if target.path == stepPath {
			return target, true
		}
	}
	return scoreTarget{}, false
}
