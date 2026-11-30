package store

import "context"

// ReviewLoopFix is one thing the review loop reconciler did about a loop
// (LEG-732), for its run page and the Shipping page.
type ReviewLoopFix struct {
	At   string `db:"at" json:"at"`
	Text string `db:"text" json:"text"`
}

// AddReviewLoopFix records a fix; the same text as the loop's newest one
// records nothing.
func (s *Store) AddReviewLoopFix(ctx context.Context, loopID, at, text string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO review_loop_fixes (loop_id, at, text) SELECT ?, ?, ?
		WHERE COALESCE((SELECT text FROM review_loop_fixes WHERE loop_id = ? ORDER BY id DESC LIMIT 1), '') <> ?`,
		loopID, at, text, loopID, text)
	return err
}

// ListReviewLoopFixes returns a loop's newest fixes, newest first, at most
// limit.
func (s *Store) ListReviewLoopFixes(ctx context.Context, loopID string, limit int) ([]ReviewLoopFix, error) {
	var out []ReviewLoopFix
	err := s.db.SelectContext(ctx, &out, `SELECT at, text FROM review_loop_fixes WHERE loop_id = ? ORDER BY id DESC LIMIT ?`, loopID, limit)
	return out, err
}
