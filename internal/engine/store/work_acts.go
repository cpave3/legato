package store

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// What the operator pressed of a decision (LEG-745), kept until the decision
// ends or a time passes: what a work item shows as waiting for the truth.

// WorkActRow is a decision the operator acted on.
type WorkActRow struct {
	ID       int64  `db:"id"`
	TaskID   string `db:"task_id"`
	Decision string `db:"decision"`
	Kind     string `db:"kind"`
	Choice   string `db:"choice"`
	Label    string `db:"label"`
	ActedBy  string `db:"acted_by"`
	ActedAt  string `db:"acted_at"`
}

// ListWorkActs is every press that is kept: those of the last minutes.
func (s *Store) ListWorkActs(ctx context.Context) ([]WorkActRow, error) {
	return selectAllWork[WorkActRow](ctx, s, `SELECT id, task_id, decision, kind, choice, label, acted_by, acted_at FROM work_acts ORDER BY id`)
}

// KeepWorkAct keeps what was pressed, in place of an earlier press of the same
// decision, and gives its ID, which no other press has.
func (s *Store) KeepWorkAct(ctx context.Context, act WorkActRow) (int64, error) {
	var id int64
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM work_acts WHERE task_id = ? AND decision = ?`, act.TaskID, act.Decision); err != nil {
			return err
		}
		result, err := tx.NamedExecContext(ctx, `INSERT INTO work_acts (task_id, decision, kind, choice, label, acted_by, acted_at)
			VALUES (:task_id, :decision, :kind, :choice, :label, :acted_by, :acted_at)`, act)
		if err != nil {
			return err
		}
		id, err = result.LastInsertId()
		return err
	})
	return id, err
}

// DropWorkAct drops one press of a task, and says whether it stood.
func (s *Store) DropWorkAct(ctx context.Context, taskID string, id int64) (bool, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM work_acts WHERE task_id = ? AND id = ?`, taskID, id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}
