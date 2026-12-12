package store

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// ReviewPassFingerprint is one file a pass's pull request changes from its
// base, by patch ID (reviewscope.Fingerprints). Nothing reads them under
// the legato-v1 preset; later presets compare passes by them.
type ReviewPassFingerprint struct {
	PR int `db:"pr"`
	// BaseSHA and HeadSHA are the commits the ID was taken between: the
	// pin's base SHA and head.
	BaseSHA string `db:"base_sha"`
	HeadSHA string `db:"head_sha"`
	Path    string `db:"path"`
	OldPath string `db:"old_path"`
	Status  string `db:"status"`
	Binary  bool   `db:"binary"`
	PatchID string `db:"patch_id"`
}

// RecordReviewPassFingerprints replaces the fingerprints of a pass of the
// task's loop with files. A pass the loop does not have is ErrNotFound.
func (s *Store) RecordReviewPassFingerprints(ctx context.Context, taskID string, pass int, files []ReviewPassFingerprint) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		l, _, err := getReviewLoopPassOf(ctx, tx, taskID, pass)
		if err != nil {
			return err
		}
		if err := deletePassFingerprints(ctx, tx, l.ID, pass); err != nil {
			return err
		}
		for _, f := range files {
			if _, err := tx.ExecContext(ctx, `INSERT INTO review_pass_fingerprints
				(loop_id, pass, pr, path, old_path, status, binary, patch_id, base_sha, head_sha) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				l.ID, pass, f.PR, f.Path, f.OldPath, f.Status, f.Binary, f.PatchID, f.BaseSHA, f.HeadSHA); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReviewPassFingerprints are a pass's fingerprints, by pull request then
// path; none for a pass the task's loop does not have.
func (s *Store) ReviewPassFingerprints(ctx context.Context, taskID string, pass int) ([]ReviewPassFingerprint, error) {
	l, err := currentReviewLoop(ctx, s.db, taskID)
	if err != nil || l == nil {
		return nil, err
	}
	var out []ReviewPassFingerprint
	err = s.db.SelectContext(ctx, &out, `SELECT pr, base_sha, head_sha, path, old_path, status, binary, patch_id
		FROM review_pass_fingerprints WHERE loop_id = ? AND pass = ? ORDER BY pr, path`, l.ID, pass)
	return out, err
}

func deletePassFingerprints(ctx context.Context, tx *sqlx.Tx, loopID string, pass int) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM review_pass_fingerprints WHERE loop_id = ? AND pass = ?`, loopID, pass)
	return err
}
