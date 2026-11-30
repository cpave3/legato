package store

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
)

// WorkDisagreement is a surface that says otherwise than a work item's
// state: both answers, the rule the state came by, and the item's revision.
// ResolvedAt is when they agreed again, or either answer changed, "" while
// it stands.
type WorkDisagreement struct {
	ID          int64  `db:"id" json:"id"`
	TaskID      string `db:"task_id" json:"task_id"`
	Surface     string `db:"surface" json:"surface"`
	ItemSays    string `db:"item_says" json:"item_says"`
	SurfaceSays string `db:"surface_says" json:"surface_says"`
	Rule        string `db:"rule" json:"rule"`
	Revision    int64  `db:"revision" json:"revision"`
	At          string `db:"at" json:"at"`
	ResolvedAt  string `db:"resolved_at" json:"resolved_at,omitempty"`
}

const workDisagreementSelect = `SELECT id, task_id, surface, item_says, surface_says, rule, revision, at, resolved_at FROM work_disagreements`

// ListWorkDisagreements are the newest first, only those that stand for
// open.
func (s *Store) ListWorkDisagreements(ctx context.Context, open bool, limit int) ([]WorkDisagreement, error) {
	rows := []WorkDisagreement{}
	err := s.db.SelectContext(ctx, &rows, workDisagreementSelect+` WHERE NOT ? OR resolved_at = '' ORDER BY id DESC LIMIT ?`, open, limit)
	return rows, err
}

// OpenWorkDisagreements are those that stand of the given tasks.
func (s *Store) OpenWorkDisagreements(ctx context.Context, taskIDs []string) ([]WorkDisagreement, error) {
	return selectWork[WorkDisagreement](ctx, s, workDisagreementSelect+` WHERE resolved_at = '' AND task_id IN (?)`, taskIDs)
}

// ApplyWorkDisagreements resolves some, then records others, in one
// transaction.
func (s *Store) ApplyWorkDisagreements(ctx context.Context, resolved []int64, recorded []WorkDisagreement, at time.Time) error {
	if len(resolved) == 0 && len(recorded) == 0 {
		return nil
	}
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		for _, id := range resolved {
			if _, err := tx.ExecContext(ctx, `UPDATE work_disagreements SET resolved_at = ? WHERE id = ?`, at.UTC().Format(time.RFC3339), id); err != nil {
				return err
			}
		}
		return insertWork(ctx, tx, `INSERT INTO work_disagreements (task_id, surface, item_says, surface_says, rule, revision, at)
			VALUES (:task_id, :surface, :item_says, :surface_says, :rule, :revision, :at)`, recorded)
	})
}

// SettleWorkDisagreements resolves those whose task is no work item any
// more, and drops the resolved ones recorded before a time. With none to
// settle it only reads.
func (s *Store) SettleWorkDisagreements(ctx context.Context, at, before time.Time) error {
	var settle []struct {
		ID    int64 `db:"id"`
		Stood bool  `db:"stood"`
	}
	if err := s.db.SelectContext(ctx, &settle, `SELECT id, resolved_at = '' AS stood FROM work_disagreements
		WHERE (resolved_at = '' AND NOT EXISTS (SELECT 1 FROM work_items i WHERE i.task_id = work_disagreements.task_id))
			OR (resolved_at <> '' AND at < ?)`, before.UTC().Format(time.RFC3339)); err != nil || len(settle) == 0 {
		return err
	}
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		for _, row := range settle {
			query, args := `DELETE FROM work_disagreements WHERE id = ?`, []any{row.ID}
			if row.Stood {
				query, args = `UPDATE work_disagreements SET resolved_at = ? WHERE id = ?`, []any{at.UTC().Format(time.RFC3339), row.ID}
			}
			if _, err := tx.ExecContext(ctx, query, args...); err != nil {
				return err
			}
		}
		return nil
	})
}
