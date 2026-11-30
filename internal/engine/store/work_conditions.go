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

// SameAs says two conditions are of the same task, predicate and target.
func (r WorkConditionRow) SameAs(other WorkConditionRow) bool {
	return r.TaskID == other.TaskID && r.Predicate == other.Predicate && r.Target == other.Target
}

// WorkConditionMet is who cleared a condition that came true.
const WorkConditionMet = "met"

// ErrWorkConditionsFull: as many conditions stand on the task as may.
var ErrWorkConditionsFull = errors.New("no more conditions may stand on it")

// standingWorkConditions are the conditions that stand: those of an archived
// task are none's.
const standingWorkConditions = `SELECT c.* FROM work_conditions c JOIN tasks t ON t.id = c.task_id AND t.archived_at IS NULL WHERE c.cleared_at = ''`

// DeclareWorkCondition adds a condition, when fewer than most stand on its
// task (ErrWorkConditionsFull). One of the same task, predicate and target
// that stands already is given as it is, or, where takes says so (nil never
// does), becomes the source's, declarer's and reason's of row; before is
// then what it was.
func (s *Store) DeclareWorkCondition(ctx context.Context, row WorkConditionRow, most int, takes func(standing WorkConditionRow) bool) (kept WorkConditionRow, before *WorkConditionRow, err error) {
	err = withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		// The write comes first: it keeps other declarations out of the count.
		result, err := tx.ExecContext(ctx, `INSERT INTO work_conditions (task_id, predicate, target, source, declared_by, reason, created_at)
			SELECT ?, ?, ?, ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM work_conditions WHERE task_id = ? AND cleared_at = '') < ?
			ON CONFLICT (task_id, predicate, target) WHERE cleared_at = '' DO NOTHING`,
			row.TaskID, row.Predicate, row.Target, row.Source, row.DeclaredBy, row.Reason, row.CreatedAt, row.TaskID, most)
		if err != nil {
			return err
		}
		err = tx.GetContext(ctx, &kept, `SELECT * FROM work_conditions WHERE task_id = ? AND predicate = ? AND target = ? AND cleared_at = ''`,
			row.TaskID, row.Predicate, row.Target)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrWorkConditionsFull
		}
		if added, _ := result.RowsAffected(); err != nil || added > 0 {
			return err
		}
		standing := kept
		before = &standing
		if takes == nil || !takes(standing) {
			return nil
		}
		kept.Source, kept.DeclaredBy, kept.Reason = row.Source, row.DeclaredBy, row.Reason
		return setWorkCondition(ctx, tx, kept, standing)
	})
	return kept, before, err
}

// setWorkCondition gives a standing condition whose it is, unless it is no
// longer as it was.
func setWorkCondition(ctx context.Context, db sqlx.ExecerContext, to, from WorkConditionRow) error {
	_, err := db.ExecContext(ctx, `UPDATE work_conditions SET source = ?, declared_by = ?, reason = ?
		WHERE id = ? AND cleared_at = '' AND source = ? AND declared_by = ? AND reason = ?`,
		to.Source, to.DeclaredBy, to.Reason, from.ID, from.Source, from.DeclaredBy, from.Reason)
	return err
}

// UndoWorkCondition makes a condition that DeclareWorkCondition gave what it
// was before, none for nil, unless something changed it since.
func (s *Store) UndoWorkCondition(ctx context.Context, declared WorkConditionRow, before *WorkConditionRow) error {
	if before != nil {
		return setWorkCondition(ctx, s.db, *before, declared)
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM work_conditions WHERE id = ? AND cleared_at = '' AND source = ? AND declared_by = ? AND reason = ?`,
		declared.ID, declared.Source, declared.DeclaredBy, declared.Reason)
	return err
}

// PruneWorkConditions drops the conditions cleared before a time.
func (s *Store) PruneWorkConditions(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM work_conditions WHERE cleared_at <> '' AND cleared_at < ?`, before.UTC().Format(time.RFC3339))
	return err
}

// GetWorkCondition is one condition, standing or cleared; ErrNotFound for
// none.
func (s *Store) GetWorkCondition(ctx context.Context, id int64) (*WorkConditionRow, error) {
	rows, err := selectAllWork[WorkConditionRow](ctx, s, `SELECT * FROM work_conditions WHERE id = ?`, id)
	if err == nil && len(rows) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &rows[0], nil
}

// ListWorkConditions are the standing conditions of the given tasks, of
// every task for nil, oldest first.
func (s *Store) ListWorkConditions(ctx context.Context, taskIDs []string) ([]WorkConditionRow, error) {
	if taskIDs == nil {
		return selectAllWork[WorkConditionRow](ctx, s, standingWorkConditions+` ORDER BY c.id`)
	}
	return selectWork[WorkConditionRow](ctx, s, standingWorkConditions+` AND c.task_id IN (?) ORDER BY c.id`, taskIDs)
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
