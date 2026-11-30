package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// WorkConditionRow is a declared condition of a work item (LEG-740): Source
// is the kind of who declared it, DeclaredBy who, ClearedAt "" while it
// stands.
type WorkConditionRow struct {
	ID         int64  `db:"id"`
	TaskID     string `db:"task_id"`
	Predicate  string `db:"predicate"`
	Target     string `db:"target"`
	Source     string `db:"source"`
	DeclaredBy string `db:"declared_by"`
	Reason     string `db:"reason"`
	CreatedAt  string `db:"created_at"`
	ClearedAt  string `db:"cleared_at"`
	ClearedBy  string `db:"cleared_by"`
}

// WorkConditionMet is who cleared a condition that came true.
const WorkConditionMet = "met"

// PutWorkCondition adds a condition, or gives the standing one of the same
// item, predicate and target.
func (s *Store) PutWorkCondition(ctx context.Context, row WorkConditionRow) (WorkConditionRow, error) {
	_, err := s.db.NamedExecContext(ctx, `INSERT INTO work_conditions (task_id, predicate, target, source, declared_by, reason, created_at)
		VALUES (:task_id, :predicate, :target, :source, :declared_by, :reason, :created_at)
		ON CONFLICT (task_id, predicate, target) WHERE cleared_at = '' DO NOTHING`, row)
	if err != nil {
		return WorkConditionRow{}, err
	}
	var kept WorkConditionRow
	err = s.db.GetContext(ctx, &kept, `SELECT * FROM work_conditions WHERE task_id = ? AND predicate = ? AND target = ? AND cleared_at = ''`,
		row.TaskID, row.Predicate, row.Target)
	return kept, err
}

// GetWorkCondition is one condition, standing or cleared; ErrNotFound for
// none.
func (s *Store) GetWorkCondition(ctx context.Context, id int64) (*WorkConditionRow, error) {
	var row WorkConditionRow
	err := s.db.GetContext(ctx, &row, `SELECT * FROM work_conditions WHERE id = ?`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &row, err
}

// ListWorkConditions are the standing conditions of the given tasks, of
// every task for nil, oldest first.
func (s *Store) ListWorkConditions(ctx context.Context, taskIDs []string) ([]WorkConditionRow, error) {
	if taskIDs == nil {
		var rows []WorkConditionRow
		err := s.db.SelectContext(ctx, &rows, `SELECT * FROM work_conditions WHERE cleared_at = '' ORDER BY id`)
		return rows, err
	}
	return selectWork[WorkConditionRow](ctx, s, `SELECT * FROM work_conditions WHERE cleared_at = '' AND task_id IN (?) ORDER BY id`, taskIDs)
}

const clearWorkCondition = `UPDATE work_conditions SET cleared_at = ?, cleared_by = ? WHERE id = ? AND cleared_at = ''`

// ClearWorkCondition clears a standing condition; ErrNotFound for none.
func (s *Store) ClearWorkCondition(ctx context.Context, id int64, by string, at time.Time) error {
	result, err := s.db.ExecContext(ctx, clearWorkCondition, at.UTC().Format(time.RFC3339), by, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// meetWorkConditions clears the conditions that came true.
func meetWorkConditions(ctx context.Context, tx *sqlx.Tx, ids []int64, at time.Time) error {
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, clearWorkCondition, at.UTC().Format(time.RFC3339), WorkConditionMet, id); err != nil {
			return err
		}
	}
	return nil
}
