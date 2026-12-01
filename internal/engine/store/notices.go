package store

import (
	"context"
	"slices"
	"strings"
	"time"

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

// ReleaseNotice lets go of a notice that could not be sent, so that it is
// claimed again, unless it was tried as often as tries.
func (s *Store) ReleaseNotice(ctx context.Context, notice string, tries int, at string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		var tried int
		if err := tx.GetContext(ctx, &tried, `SELECT COUNT(*) FROM handoff_notices WHERE substr(notice, 1, length(?1) + 1) = ?1 || '!'`, notice); err != nil {
			return err
		}
		tried++
		if _, err := tx.ExecContext(ctx, `INSERT INTO handoff_notices (notice, sent_at) VALUES (? || '!' || ?, ?) ON CONFLICT(notice) DO NOTHING`, notice, tried, at); err != nil {
			return err
		}
		if tried >= tries {
			return nil
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM handoff_notices WHERE notice = ?`, notice)
		return err
	})
}

// PruneNotices drops the notices recorded before a time but those of open, and
// how often each of those was tried.
func (s *Store) PruneNotices(ctx context.Context, open []string, before time.Time) error {
	var old []string
	if err := s.db.SelectContext(ctx, &old, `SELECT notice FROM handoff_notices WHERE datetime(sent_at) < datetime(?)`, before.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	for _, notice := range old {
		of := notice
		if i := strings.LastIndex(notice, "!"); i >= 0 {
			of = notice[:i]
		}
		if slices.Contains(open, notice) || slices.Contains(open, of) {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM handoff_notices WHERE notice = ?`, notice); err != nil {
			return err
		}
	}
	return nil
}
