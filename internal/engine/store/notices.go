package store

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// What the operator was told of, in handoff_notices (LEG-30, LEG-747): a row
// for each state a notification was sent of, so that a state is told of once,
// whichever process or surface it is first seen by, and not again after a
// restart.

// ClaimNotice records that the operator is told of notice at at. It says
// whether this call recorded it: only that caller sends the notification.
func (s *Store) ClaimNotice(ctx context.Context, notice, at string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO handoff_notices (notice, sent_at) VALUES (?, ?) ON CONFLICT(notice) DO NOTHING`, notice, at)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// BaselineNotices records, once for each mark, notices that stood before
// anything was told of by it: they are told of never. It says whether this
// call did.
func (s *Store) BaselineNotices(ctx context.Context, mark string, notices []string, at string) (bool, error) {
	first := false
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		const insert = `INSERT INTO handoff_notices (notice, sent_at) VALUES (?, ?) ON CONFLICT(notice) DO NOTHING`
		result, err := tx.ExecContext(ctx, insert, mark, at)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return err
		}
		first = true
		for _, notice := range notices {
			if _, err := tx.ExecContext(ctx, insert, notice, at); err != nil {
				return err
			}
		}
		return nil
	})
	return first && err == nil, err
}
