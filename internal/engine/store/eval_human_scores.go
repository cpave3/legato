package store

import (
	"context"
	"fmt"
	"time"
)

// The operator's human scores (LEG-915, spec LEG-905 § Scorers): one
// current score per run, step path, eval and scorer name, whatever the
// scorer's digest, each earlier one kept, superseded.

// ScoredByHuman is the by of a score the operator set.
const ScoredByHuman = "human"

// SetHumanEvalScore makes score (scored by the operator) the current one of
// its run, step path, eval and scorer name: every live human-kind row of
// that name, the operator's or one waiting for them at any digest, is
// superseded in the same transaction. It returns the row written.
func (s *Store) SetHumanEvalScore(ctx context.Context, score EvalScore) (*EvalScore, error) {
	now := time.Now().UnixMilli()
	score.By = ScoredByHuman
	for _, field := range []*string{&score.EvidenceJSON, &score.CoverageJSON, &score.ObservedVariantJSON} {
		if *field == "" {
			*field = "{}"
		}
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE eval_scores SET superseded_at_ms = ?, updated_ms = ?
		WHERE run_id = ? AND step_path = ? AND eval_name = ? AND scorer_name = ? AND scorer_kind = ? AND superseded_at_ms IS NULL`,
		now, now, score.RunID, score.StepPath, score.EvalName, score.ScorerName, score.ScorerKind); err != nil {
		return nil, fmt.Errorf("superseding the earlier score: %w", err)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO eval_scores (run_id, step_path, attempt, scorer_name, scorer_digest, scorer_kind,
		eval_name, eval_digest, subject_digest, status, score_type, unit, value, label, pass, error_code, reason, evidence_json,
		coverage_json, observed_variant_json, scored_by, judge_execution, tries, pending_since_ms, scored_ms, created_ms, updated_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, '', 1, NULL, ?, ?, ?)`,
		score.RunID, score.StepPath, score.Attempt, score.ScorerName, score.ScorerDigest, score.ScorerKind,
		score.EvalName, score.EvalDigest, score.SubjectDigest, score.Status, score.Type, score.Unit, score.Value, score.Label,
		score.Pass, score.Reason, score.EvidenceJSON, score.CoverageJSON, score.ObservedVariantJSON, score.By, now, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	var out EvalScore
	if err := tx.GetContext(ctx, &out, `SELECT `+evalScoreColumns+` FROM eval_scores WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return &out, tx.Commit()
}

// SupersededHumanScores are a run's earlier human scores, the operator's
// only (never the rows that waited for them), newest first.
func (s *Store) SupersededHumanScores(ctx context.Context, runID string) ([]EvalScore, error) {
	var out []EvalScore
	err := s.db.SelectContext(ctx, &out, `SELECT `+evalScoreColumns+` FROM eval_scores
		WHERE run_id = ? AND scored_by = ? AND superseded_at_ms IS NOT NULL ORDER BY superseded_at_ms DESC, id DESC`, runID, ScoredByHuman)
	return out, err
}

// SupersedeHumanEvalScore supersedes the operator's current score of a run,
// step path, eval and scorer name, at any digest, writing none in its place,
// and says whether there was one: a precision score whose findings are no
// longer all marked (LEG-1090), so the scorer waits for the operator again.
func (s *Store) SupersedeHumanEvalScore(ctx context.Context, runID, stepPath, evalName, scorerName string) (bool, error) {
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `UPDATE eval_scores SET superseded_at_ms = ?, updated_ms = ?
		WHERE run_id = ? AND step_path = ? AND eval_name = ? AND scorer_name = ? AND scored_by = ? AND superseded_at_ms IS NULL`,
		now, now, runID, stepPath, evalName, scorerName, ScoredByHuman)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
