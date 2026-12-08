package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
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
}

// RunScores are a run's live scores, by step path, attempt and scorer.
type RunScores struct {
	RunID  string          `json:"run_id"`
	Scores []EvalScoreView `json:"scores"`
}

// EvalScoreReader reads scores; it writes none.
type EvalScoreReader struct {
	db *store.Store
}

// NewEvalScoreReader reads db's scores.
func NewEvalScoreReader(db *store.Store) *EvalScoreReader {
	return &EvalScoreReader{db: db}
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
	out := &RunScores{RunID: runID, Scores: make([]EvalScoreView, 0, len(scores))}
	for _, score := range scores {
		view := EvalScoreView{EvalScore: score, Evidence: map[string]any{}, Coverage: map[string]Coverage{}, ObservedVariant: json.RawMessage("{}")}
		// codeeval-ignore lost-errors/ignored-error: the columns are written by mustJSON; one that does not parse is served empty, as no evidence or coverage, never a failed read of the run's other scores
		_ = json.Unmarshal([]byte(score.EvidenceJSON), &view.Evidence)
		_ = json.Unmarshal([]byte(score.CoverageJSON), &view.Coverage)
		if json.Valid([]byte(score.ObservedVariantJSON)) {
			view.ObservedVariant = json.RawMessage(score.ObservedVariantJSON)
		}
		out.Scores = append(out.Scores, view)
	}
	return out, nil
}
