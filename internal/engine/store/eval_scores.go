package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// The scores evals give runs (LEG-912, spec LEG-905 § Scoring engine), and
// when each scorer digest was first loaded.

// EvalScorerLoad is the first load of a scorer, at one digest, in a valid
// live eval.
type EvalScorerLoad struct {
	EvalName      string `db:"eval_name"`
	ScorerName    string `db:"scorer_name"`
	ScorerDigest  string `db:"scorer_digest"`
	EvalDigest    string `db:"eval_digest"`
	FirstLoadedMs int64  `db:"first_loaded_ms"`
}

// RecordEvalScorerLoad keeps the first load of a scorer digest and returns
// it: a later load of the same digest changes nothing.
func (s *Store) RecordEvalScorerLoad(ctx context.Context, load EvalScorerLoad) (EvalScorerLoad, error) {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO eval_scorer_loads (eval_name, scorer_name, scorer_digest, eval_digest, first_loaded_ms)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT (eval_name, scorer_name, scorer_digest) DO NOTHING`,
		load.EvalName, load.ScorerName, load.ScorerDigest, load.EvalDigest, load.FirstLoadedMs); err != nil {
		return EvalScorerLoad{}, err
	}
	var out EvalScorerLoad
	err := s.db.GetContext(ctx, &out, `SELECT eval_name, scorer_name, scorer_digest, eval_digest, first_loaded_ms FROM eval_scorer_loads
		WHERE eval_name = ? AND scorer_name = ? AND scorer_digest = ?`, load.EvalName, load.ScorerName, load.ScorerDigest)
	return out, err
}

// EvalScore is one score of a run by one scorer at one digest: of the run
// (StepPath "", Attempt 0) or of a step instance's final attempt.
type EvalScore struct {
	ID           int64  `db:"id" json:"id"`
	RunID        string `db:"run_id" json:"run_id"`
	StepPath     string `db:"step_path" json:"step_path,omitempty"`
	Attempt      int    `db:"attempt" json:"attempt,omitempty"`
	ScorerName   string `db:"scorer_name" json:"scorer"`
	ScorerDigest string `db:"scorer_digest" json:"scorer_digest"`
	ScorerKind   string `db:"scorer_kind" json:"kind"`
	EvalName     string `db:"eval_name" json:"eval"`
	EvalDigest   string `db:"eval_digest" json:"eval_digest"`
	// SubjectDigest is the run's definition digest.
	SubjectDigest string   `db:"subject_digest" json:"subject_digest"`
	Status        string   `db:"status" json:"status"`
	Type          string   `db:"score_type" json:"type"`
	Unit          string   `db:"unit" json:"unit,omitempty"`
	Value         *float64 `db:"value" json:"value"`
	Label         string   `db:"label" json:"label,omitempty"`
	Pass          *bool    `db:"pass" json:"pass"`
	ErrorCode     string   `db:"error_code" json:"error_code,omitempty"`
	Reason        string   `db:"reason" json:"reason"`
	// EvidenceJSON, CoverageJSON and ObservedVariantJSON are JSON objects.
	EvidenceJSON        string `db:"evidence_json" json:"-"`
	CoverageJSON        string `db:"coverage_json" json:"-"`
	ObservedVariantJSON string `db:"observed_variant_json" json:"-"`
	// By is auto, rescore or human.
	By             string `db:"scored_by" json:"by"`
	JudgeExecution string `db:"judge_execution" json:"judge_execution,omitempty"`
	Tries          int    `db:"tries" json:"tries"`
	PendingSinceMs *int64 `db:"pending_since_ms" json:"pending_since_ms,omitempty"`
	ScoredMs       *int64 `db:"scored_ms" json:"scored_ms,omitempty"`
	SupersededMs   *int64 `db:"superseded_at_ms" json:"superseded_at_ms,omitempty"`
	CreatedMs      int64  `db:"created_ms" json:"created_ms"`
	UpdatedMs      int64  `db:"updated_ms" json:"updated_ms"`
}

const evalScoreColumns = `id, run_id, step_path, attempt, scorer_name, scorer_digest, scorer_kind, eval_name, eval_digest,
	subject_digest, status, score_type, unit, value, label, pass, error_code, reason, evidence_json, coverage_json,
	observed_variant_json, scored_by, judge_execution, tries, pending_since_ms, scored_ms, superseded_at_ms, created_ms, updated_ms`

// PutEvalScore writes a score over the live row of its key (run, step path,
// attempt, scorer name and digest), or as a new one, and says whether it
// wrote. Its tries count up. A scored row of the key is never replaced:
// writers that raced to score it (the sweep, a re-score, another process)
// leave the first, and are told written false. Nor does it write over the
// operator's score (SetHumanEvalScore) with one that is not, nor writes a
// row beside it at another digest (an edited human scorer's waiting row:
// the operator's score stays the current one). A pending,
// unknown, error or skipped row is replaced.
func (s *Store) PutEvalScore(ctx context.Context, score EvalScore) (bool, error) {
	now := time.Now().UnixMilli()
	if score.By == "" {
		score.By = "auto"
	}
	for _, field := range []*string{&score.EvidenceJSON, &score.CoverageJSON, &score.ObservedVariantJSON} {
		if *field == "" {
			*field = "{}"
		}
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO eval_scores (run_id, step_path, attempt, scorer_name, scorer_digest, scorer_kind,
		eval_name, eval_digest, subject_digest, status, score_type, unit, value, label, pass, error_code, reason, evidence_json,
		coverage_json, observed_variant_json, scored_by, judge_execution, tries, pending_since_ms, scored_ms, created_ms, updated_ms)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?
		WHERE ? = 'human' OR NOT EXISTS (SELECT 1 FROM eval_scores h WHERE h.run_id = ? AND h.step_path = ? AND h.eval_name = ?
			AND h.scorer_name = ? AND h.scored_by = 'human' AND h.superseded_at_ms IS NULL)
		ON CONFLICT (run_id, step_path, attempt, scorer_name, scorer_digest) WHERE superseded_at_ms IS NULL DO UPDATE SET
			scorer_kind = excluded.scorer_kind, eval_name = excluded.eval_name, eval_digest = excluded.eval_digest,
			subject_digest = excluded.subject_digest, status = excluded.status, score_type = excluded.score_type, unit = excluded.unit,
			value = excluded.value, label = excluded.label, pass = excluded.pass, error_code = excluded.error_code,
			reason = excluded.reason, evidence_json = excluded.evidence_json, coverage_json = excluded.coverage_json,
			observed_variant_json = excluded.observed_variant_json, scored_by = excluded.scored_by, judge_execution = excluded.judge_execution,
			tries = eval_scores.tries + 1,
			pending_since_ms = CASE WHEN excluded.status = 'pending' THEN COALESCE(eval_scores.pending_since_ms, excluded.pending_since_ms) END,
			scored_ms = excluded.scored_ms, updated_ms = excluded.updated_ms
		WHERE eval_scores.status <> 'scored' AND (eval_scores.scored_by <> 'human' OR excluded.scored_by = 'human')`,
		score.RunID, score.StepPath, score.Attempt, score.ScorerName, score.ScorerDigest, score.ScorerKind,
		score.EvalName, score.EvalDigest, score.SubjectDigest, score.Status, score.Type, score.Unit, score.Value, score.Label,
		score.Pass, score.ErrorCode, score.Reason, score.EvidenceJSON, score.CoverageJSON, score.ObservedVariantJSON,
		score.By, score.JudgeExecution, pendingSince(score.Status, now), scoredAt(score.Status, now), now, now,
		score.By, score.RunID, score.StepPath, score.EvalName, score.ScorerName)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func pendingSince(status string, now int64) *int64 {
	if status == "pending" {
		return &now
	}
	return nil
}

func scoredAt(status string, now int64) *int64 {
	if status == "pending" {
		return nil
	}
	return &now
}

// EvalScoreFilter narrows ListEvalScores; empty fields match all. Only
// live rows (not superseded) are listed.
type EvalScoreFilter struct {
	RunID      string
	EvalName   string
	ScorerName string
	Status     string
	Kind       string
}

// ListEvalScores lists live scores, by run, step path, attempt and scorer.
func (s *Store) ListEvalScores(ctx context.Context, f EvalScoreFilter) ([]EvalScore, error) {
	where := []string{"superseded_at_ms IS NULL"}
	var args []any
	for _, c := range []struct{ column, value string }{
		{"run_id", f.RunID}, {"eval_name", f.EvalName}, {"scorer_name", f.ScorerName}, {"status", f.Status}, {"scorer_kind", f.Kind},
	} {
		if c.value != "" {
			where = append(where, c.column+" = ?")
			args = append(args, c.value)
		}
	}
	var out []EvalScore
	err := s.db.SelectContext(ctx, &out, `SELECT `+evalScoreColumns+` FROM eval_scores WHERE `+strings.Join(where, " AND ")+`
		ORDER BY run_id, step_path, attempt, scorer_name, id`, args...)
	return out, err
}

// EvalScoreKey is one live score's key.
type EvalScoreKey struct {
	RunID, StepPath    string
	Attempt            int
	ScorerName, Digest string
}

// GetEvalScore is the live score of a key; ErrNotFound when there is none.
func (s *Store) GetEvalScore(ctx context.Context, key EvalScoreKey) (*EvalScore, error) {
	var out EvalScore
	err := s.db.GetContext(ctx, &out, `SELECT `+evalScoreColumns+` FROM eval_scores WHERE run_id = ? AND step_path = ? AND attempt = ?
		AND scorer_name = ? AND scorer_digest = ? AND superseded_at_ms IS NULL`, key.RunID, key.StepPath, key.Attempt, key.ScorerName, key.Digest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &out, err
}

// runEndedAt is when a run of workflow_runs r ended: its completed_at, or
// for a failed run (which keeps none, since it may be retried) its last
// step's.
const runEndedAt = `COALESCE(r.completed_at, (SELECT MAX(s.completed_at) FROM workflow_steps s WHERE s.run_id = r.id), '')`

// RunsToScore are the runs of a workflow that ended (succeeded, failed,
// cancelled or stopped) at or after sinceMs, or that an eval bound a
// variant to (always scored by it), with no live score of the scorer at
// that digest, nor the operator's at any (a human scorer edited after the
// operator scored waits on nothing): the oldest first, at most limit.
func (s *Store) RunsToScore(ctx context.Context, workflow, evalName, scorerName, scorerDigest string, sinceMs int64, limit int) ([]string, error) {
	since := time.UnixMilli(sinceMs).UTC().Format("2006-01-02 15:04:05")
	var out []string
	err := s.db.SelectContext(ctx, &out, `SELECT r.id FROM workflow_runs r
		WHERE r.workflow_name = ? AND r.status IN ('succeeded', 'failed', 'cancelled', 'stopped')
		AND (`+runEndedAt+` >= ? OR (r.variant_json <> '' AND json_valid(r.variant_json) AND json_extract(r.variant_json, '$.eval') = ?))
		AND NOT EXISTS (SELECT 1 FROM eval_scores e WHERE e.run_id = r.id AND e.scorer_name = ? AND (e.scorer_digest = ? OR e.scored_by = 'human')
			AND e.eval_name = ? AND e.superseded_at_ms IS NULL)
		ORDER BY `+runEndedAt+`, r.id LIMIT ?`, workflow, since, evalName, scorerName, scorerDigest, evalName, limit)
	return out, err
}

// MarkTokenUsagePass records that the token usage capture began a pass at
// ms.
func (s *Store) MarkTokenUsagePass(ctx context.Context, ms int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO token_usage_passes (id, began_ms) VALUES (1, ?)
		ON CONFLICT (id) DO UPDATE SET began_ms = MAX(began_ms, excluded.began_ms)`, ms)
	return err
}

// TokenUsagePassBegan is when the token usage capture last began a pass;
// ok is false when it never has.
func (s *Store) TokenUsagePassBegan(ctx context.Context) (ms int64, ok bool, err error) {
	err = s.db.GetContext(ctx, &ms, `SELECT began_ms FROM token_usage_passes WHERE id = 1`)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return ms, err == nil, err
}

// RunsEndedBetween are the runs of a workflow that ended (succeeded,
// failed, cancelled or stopped) at or after since and before until, each
// optional: the oldest first. A re-score reads them, whether or not any
// eval was loaded when they ended.
func (s *Store) RunsEndedBetween(ctx context.Context, workflow string, since, until *time.Time) ([]string, error) {
	query := `SELECT r.id FROM workflow_runs r WHERE r.workflow_name = ? AND r.status IN ('succeeded', 'failed', 'cancelled', 'stopped')
		AND datetime(` + runEndedAt + `) IS NOT NULL`
	args := []any{workflow}
	if since != nil {
		query += ` AND datetime(` + runEndedAt + `) >= datetime(?)`
		args = append(args, since.UTC().Format("2006-01-02 15:04:05"))
	}
	if until != nil {
		query += ` AND datetime(` + runEndedAt + `) < datetime(?)`
		args = append(args, until.UTC().Format("2006-01-02 15:04:05"))
	}
	var out []string
	err := s.db.SelectContext(ctx, &out, query+` ORDER BY datetime(`+runEndedAt+`), r.id`, args...)
	return out, err
}
