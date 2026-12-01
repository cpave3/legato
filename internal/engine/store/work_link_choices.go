package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// WorkLinkChoice is the card the operator chose for a thread that nothing
// ties to one (LEG-743).
type WorkLinkChoice struct {
	Kind     string `db:"kind"`
	ThreadID string `db:"thread_id"`
	TaskID   string `db:"task_id"`
	ChosenBy string `db:"chosen_by"`
}

// ChooseWorkLink keeps a choice and ties the thread to its card, if it is a
// thread tied to no work, or by a choice before (via), whose card it gives;
// ErrNotFound for another. The choice is kept with the link, so that a sweep
// finds both or neither.
func (s *Store) ChooseWorkLink(ctx context.Context, choice WorkLinkChoice, via string, at time.Time) (before string, err error) {
	stamp := at.UTC().Format(time.RFC3339)
	err = withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		var link WorkLink
		err := tx.GetContext(ctx, &link, workLinkSelect+` WHERE kind = ? AND thread_id = ? AND (task_id IS NULL OR via = ?)`, choice.Kind, choice.ThreadID, via)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		before = link.TaskID
		if _, err := tx.ExecContext(ctx, `INSERT INTO work_link_choices (kind, thread_id, task_id, chosen_by, chosen_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (kind, thread_id) DO UPDATE SET task_id = excluded.task_id, chosen_by = excluded.chosen_by, chosen_at = excluded.chosen_at`,
			choice.Kind, choice.ThreadID, choice.TaskID, choice.ChosenBy, stamp); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE work_links SET task_id = ?, via = ?, updated_at = ? WHERE kind = ? AND thread_id = ?`,
			choice.TaskID, via, stamp, choice.Kind, choice.ThreadID)
		return err
	})
	return before, err
}

// ListWorkLinkChoices is every choice.
func (s *Store) ListWorkLinkChoices(ctx context.Context) ([]WorkLinkChoice, error) {
	var choices []WorkLinkChoice
	err := s.db.SelectContext(ctx, &choices, `SELECT kind, thread_id, task_id, chosen_by FROM work_link_choices`)
	return choices, err
}
