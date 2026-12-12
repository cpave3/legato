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

// A run's scores as the API serves them (LEG-934): every live score of the
// run, with its evidence, the coverage of what it read and the variant the
// run was observed to run, decoded from the columns that keep them.

// EvalScoreView is one live score with its JSON columns as JSON.
type EvalScoreView struct {
	store.EvalScore
	Evidence map[string]any      `json:"evidence"`
	Coverage map[string]Coverage `json:"coverage"`
	// ObservedVariant is the run's variant as observed when it was scored
	// (ObserveRunVariant), as kept.
	ObservedVariant json.RawMessage `json:"observed_variant"`
	// The operator's side of a human scorer's score (LEG-915), set on
	// human-kind scores only. Choices are what the scorer declares now
	// (HumanChoices), none when the eval no longer declares it; Choice is
	// the one chosen, "" while pending; Stale says the choice is no longer
	// declared; History are the operator's earlier choices, newest first.
	Choices []string          `json:"choices,omitempty"`
	Choice  string            `json:"choice,omitempty"`
	Stale   bool              `json:"stale,omitempty"`
	History []HumanScoreEntry `json:"history,omitempty"`
	// MarksFindings says the scorer is a precision scorer the evals declare
	// now (LEG-1090): the operator marks Findings, the review findings in
	// its scope, real or false, instead of choosing.
	MarksFindings bool            `json:"marks_findings,omitempty"`
	Findings      []ReviewFinding `json:"findings,omitempty"`
}

// HumanScoreEntry is one earlier human score, superseded.
type HumanScoreEntry struct {
	Choice string `json:"choice"`
	Label  string `json:"label,omitempty"`
	Pass   *bool  `json:"pass"`
	// Value is a precision score's (a ratio), nil for a choice.
	Value        *float64 `json:"value,omitempty"`
	ScoredMs     int64    `json:"scored_ms"`
	SupersededMs int64    `json:"superseded_at_ms"`
}

// RunScores are a run's live scores, by step path, attempt and scorer.
type RunScores struct {
	RunID  string          `json:"run_id"`
	Scores []EvalScoreView `json:"scores"`
}

// EvalScoreReader reads scores; it writes none.
type EvalScoreReader struct {
	db    *store.Store
	evals func(context.Context) []workflowengine.LoadedEval
}

// NewEvalScoreReader reads db's scores.
func NewEvalScoreReader(db *store.Store) *EvalScoreReader {
	return &EvalScoreReader{db: db}
}

// WithEvals reads the evals as loaded now (EvalService.List), for the
// choices a human scorer declares and whether a human score is stale.
func (r *EvalScoreReader) WithEvals(evals func(context.Context) []workflowengine.LoadedEval) *EvalScoreReader {
	r.evals = evals
	return r
}

// RunScores are a run's live scores; ErrTraceRunNotFound for a run the
// store does not have. A run no eval scored has none, an empty list.
func (r *EvalScoreReader) RunScores(ctx context.Context, runID string) (*RunScores, error) {
	if _, err := r.db.GetWorkflowRun(ctx, runID); errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrTraceRunNotFound, runID)
	} else if err != nil {
		return nil, err
	}
	scores, err := r.db.ListEvalScores(ctx, store.EvalScoreFilter{RunID: runID})
	if err != nil {
		return nil, err
	}
	scores = currentHumanScores(scores)
	history, err := r.db.SupersededHumanScores(ctx, runID)
	if err != nil {
		return nil, err
	}
	declared := r.humanScorers(ctx)
	out := &RunScores{RunID: runID, Scores: make([]EvalScoreView, 0, len(scores))}
	var findings []ReviewFinding // read once, for the first precision scorer
	for _, score := range scores {
		view := EvalScoreView{EvalScore: score, Evidence: map[string]any{}, Coverage: map[string]Coverage{}, ObservedVariant: json.RawMessage("{}")}
		// codeeval-ignore lost-errors/ignored-error: the columns are written by mustJSON; one that does not parse is served empty, as no evidence or coverage, never a failed read of the run's other scores
		_ = json.Unmarshal([]byte(score.EvidenceJSON), &view.Evidence)
		_ = json.Unmarshal([]byte(score.CoverageJSON), &view.Coverage)
		if json.Valid([]byte(score.ObservedVariantJSON)) {
			view.ObservedVariant = json.RawMessage(score.ObservedVariantJSON)
		}
		if score.ScorerKind == workflowengine.ScorerKindHuman {
			humanView(&view, declared, history)
			if err := r.addFindings(ctx, &view, declared, &findings); err != nil {
				return nil, err
			}
		}
		out.Scores = append(out.Scores, view)
	}
	return out, nil
}

// humanKey is what one current human score is of: a run's step path, eval
// and scorer name.
type humanKey struct{ step, eval, scorer string }

func humanKeyOf(score store.EvalScore) humanKey {
	return humanKey{score.StepPath, score.EvalName, score.ScorerName}
}

// currentHumanScores drops a human scorer's waiting rows where the operator
// has scored it: a scorer edited after the operator's score may wait again
// at its new digest, but the operator's score stays the current one.
func currentHumanScores(scores []store.EvalScore) []store.EvalScore {
	set := map[humanKey]bool{}
	for _, score := range scores {
		if score.By == store.ScoredByHuman {
			set[humanKeyOf(score)] = true
		}
	}
	return slices.DeleteFunc(scores, func(score store.EvalScore) bool {
		return score.ScorerKind == workflowengine.ScorerKindHuman && score.By != store.ScoredByHuman && set[humanKeyOf(score)]
	})
}

// humanScorers are the human scorers the evals declare now, by eval and
// name.
func (r *EvalScoreReader) humanScorers(ctx context.Context) map[[2]string]workflowengine.Scorer {
	out := map[[2]string]workflowengine.Scorer{}
	if r.evals == nil {
		return out
	}
	for _, loaded := range r.evals(ctx) {
		if !loaded.Valid || loaded.Eval == nil {
			continue
		}
		for _, scorer := range loaded.Eval.Scorers {
			if scorer.Kind == workflowengine.ScorerKindHuman {
				out[[2]string{loaded.Name, scorer.Name}] = scorer
			}
		}
	}
	return out
}

// humanView adds the operator's side to a human scorer's score: the choices
// declared now, the one chosen, whether it is stale and the earlier ones.
func humanView(view *EvalScoreView, declared map[[2]string]workflowengine.Scorer, history []store.EvalScore) {
	scorer, ok := declared[[2]string{view.EvalName, view.ScorerName}]
	if ok {
		view.Choices = HumanChoices(scorer)
	}
	if view.Status == workflowengine.ScoreScored {
		view.Choice = humanChoice(view.EvalScore)
		view.Stale = !ok || (!scorer.MarksFindings() && !slices.Contains(view.Choices, view.Choice))
	}
	key := humanKeyOf(view.EvalScore)
	for _, earlier := range history {
		if humanKeyOf(earlier) != key || earlier.SupersededMs == nil {
			continue
		}
		entry := HumanScoreEntry{Choice: humanChoice(earlier), Label: earlier.Label, Pass: earlier.Pass, SupersededMs: *earlier.SupersededMs}
		if earlier.Type == workflowengine.ScoreRatio {
			entry.Value = earlier.Value
		}
		if earlier.ScoredMs != nil {
			entry.ScoredMs = *earlier.ScoredMs
		}
		view.History = append(view.History, entry)
	}
}

// humanChoice is the choice a human score holds: its label, or pass or fail.
func humanChoice(score store.EvalScore) string {
	if score.Type == workflowengine.ScorePass && score.Pass != nil {
		if *score.Pass {
			return HumanPass
		}
		return HumanFail
	}
	return score.Label
}

// addFindings adds a precision scorer's findings to its score: those in its
// scope, each with the operator's mark. *read holds the run's findings,
// read on the first call.
func (r *EvalScoreReader) addFindings(ctx context.Context, view *EvalScoreView, declared map[[2]string]workflowengine.Scorer, read *[]ReviewFinding) error {
	scorer, ok := declared[[2]string{view.EvalName, view.ScorerName}]
	if !ok || !scorer.MarksFindings() {
		return nil
	}
	if *read == nil {
		findings, err := readRunFindings(ctx, r.db, view.RunID)
		if err != nil {
			return err
		}
		if findings == nil {
			findings = []ReviewFinding{}
		}
		*read = findings
	}
	view.MarksFindings = true
	view.Findings = findingsAt(*read, view.StepPath)
	return nil
}
