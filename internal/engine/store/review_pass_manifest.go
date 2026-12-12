package store

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// A review pass's manifest and prompt (LEG-1075): the manifest is what the
// pass's review stages decided, written when the pass starts and added to
// later; the prompt is the full prompt its reviewer was given. The store
// keeps both as text and knows nothing of what the manifest holds. See
// docs/ai/database.md § Loop record.

// SetHandoffReviewPassManifest writes the manifest of a task's loop's pass
// and, when prompt is not nil, its prompt. ErrNotFound when the loop has
// no such pass.
func (s *Store) SetHandoffReviewPassManifest(ctx context.Context, taskID string, pass int, manifest string, prompt *string) error {
	return s.reviewWrite(ctx, taskID, false, func(tx *sqlx.Tx, l *ReviewLoop) error {
		query, args := `UPDATE review_loop_passes SET manifest = ? WHERE loop_id = ? AND pass = ?`, []any{manifest, l.ID, pass}
		if prompt != nil {
			query, args = `UPDATE review_loop_passes SET manifest = ?, prompt = ? WHERE loop_id = ? AND pass = ?`, []any{manifest, *prompt, l.ID, pass}
		}
		result, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}
