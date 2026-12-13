package store

import (
	"context"
	"fmt"
	"time"
)

// The operator's marks of captured review findings (LEG-1090): each finding
// of a trial's run marked real or false, one current mark per finding, each
// earlier one kept, superseded, as human scores are.

// The marks a finding takes.
const (
	FindingReal  = "real"
	FindingFalse = "false"
)

// EvalFindingMark is the operator's mark of one captured review finding:
// the Finding-th of the effect Effect of the step instance StepPath of the
// run. Digest is the finding as marked.
type EvalFindingMark struct {
	ID           int64  `db:"id" json:"-"`
	RunID        string `db:"run_id" json:"run_id"`
	StepPath     string `db:"step_path" json:"step_path"`
	Effect       string `db:"effect" json:"effect"`
	Finding      int    `db:"finding" json:"finding"`
	Digest       string `db:"digest" json:"digest"`
	Mark         string `db:"mark" json:"mark"`
	MarkedMs     int64  `db:"marked_ms" json:"marked_ms"`
	SupersededMs *int64 `db:"superseded_at_ms" json:"-"`
}

const findingMarkColumns = `id, run_id, step_path, effect, finding, digest, mark, marked_ms, superseded_at_ms`

// SetEvalFindingMark makes mark the current one of its finding, the one
// before it superseded in the same transaction, and returns the row
// written.
func (s *Store) SetEvalFindingMark(ctx context.Context, mark EvalFindingMark) (*EvalFindingMark, error) {
	if mark.Mark != FindingReal && mark.Mark != FindingFalse {
		return nil, fmt.Errorf("a finding is marked %s or %s, not %q", FindingReal, FindingFalse, mark.Mark)
	}
	now := time.Now().UnixMilli()
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE eval_finding_marks SET superseded_at_ms = ?
		WHERE run_id = ? AND step_path = ? AND effect = ? AND finding = ? AND superseded_at_ms IS NULL`,
		now, mark.RunID, mark.StepPath, mark.Effect, mark.Finding); err != nil {
		return nil, fmt.Errorf("superseding the earlier mark: %w", err)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO eval_finding_marks (run_id, step_path, effect, finding, digest, mark, marked_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, mark.RunID, mark.StepPath, mark.Effect, mark.Finding, mark.Digest, mark.Mark, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	var out EvalFindingMark
	if err := tx.GetContext(ctx, &out, `SELECT `+findingMarkColumns+` FROM eval_finding_marks WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return &out, tx.Commit()
}

// EvalFindingMarks are a run's current finding marks, by step path, effect
// and finding.
func (s *Store) EvalFindingMarks(ctx context.Context, runID string) ([]EvalFindingMark, error) {
	var out []EvalFindingMark
	err := s.db.SelectContext(ctx, &out, `SELECT `+findingMarkColumns+` FROM eval_finding_marks
		WHERE run_id = ? AND superseded_at_ms IS NULL ORDER BY step_path, effect, finding`, runID)
	return out, err
}
