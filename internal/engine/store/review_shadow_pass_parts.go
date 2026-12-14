package store

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// ReviewShadowPassPart is one review part of a shadow pass whose variant's
// preset partitions (LEG-1100): its shadow reviewer's slot and execution,
// its group (the service's ReviewGroup, as JSON), its prompt, and its
// submission (JSON) once accepted. A shadow pass of one part has none.
type ReviewShadowPassPart struct {
	Part        int    `db:"part" json:"part"`
	Slot        string `db:"slot" json:"slot"`
	Group       string `db:"group_json" json:"group"`
	State       string `db:"state" json:"state"`
	ExecutionID string `db:"execution_id" json:"execution_id,omitempty"`
	Prompt      string `db:"prompt" json:"prompt,omitempty"`
	Submission  string `db:"submission" json:"submission,omitempty"`
}

// SetReviewShadowPassParts replaces a shadow pass's parts.
func (s *Store) SetReviewShadowPassParts(ctx context.Context, shadowPassID string, parts []ReviewShadowPassPart) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM review_shadow_pass_parts WHERE shadow_pass_id = ?`, shadowPassID); err != nil {
			return err
		}
		for _, p := range parts {
			if _, err := tx.ExecContext(ctx, `INSERT INTO review_shadow_pass_parts
				(shadow_pass_id, part, slot, group_json, state, execution_id, prompt, submission) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				shadowPassID, p.Part, p.Slot, p.Group, p.State, p.ExecutionID, p.Prompt, p.Submission); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReviewShadowPassParts are a shadow pass's parts in order; none for a
// shadow pass of one part.
func (s *Store) ReviewShadowPassParts(ctx context.Context, shadowPassID string) ([]ReviewShadowPassPart, error) {
	var out []ReviewShadowPassPart
	err := s.db.SelectContext(ctx, &out, `SELECT part, slot, group_json, state, execution_id, prompt, submission
		FROM review_shadow_pass_parts WHERE shadow_pass_id = ? ORDER BY part`, shadowPassID)
	return out, err
}

// UpdateReviewShadowPassPart writes one part of a shadow pass back: its
// state, execution and submission (its slot, group and prompt never
// change). ErrNotFound when the shadow pass has no such part.
func (s *Store) UpdateReviewShadowPassPart(ctx context.Context, shadowPassID string, p ReviewShadowPassPart) error {
	result, err := s.db.ExecContext(ctx, `UPDATE review_shadow_pass_parts SET state = ?, execution_id = ?, submission = ?
		WHERE shadow_pass_id = ? AND part = ?`, p.State, p.ExecutionID, p.Submission, shadowPassID, p.Part)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// shadowPassPlaces is how many evals.max_concurrent places, and trials, a
// shadow pass p counts as: one per part, one when it has none (LEG-1100).
const shadowPassPlaces = `MAX(1, (SELECT COUNT(*) FROM review_shadow_pass_parts q WHERE q.shadow_pass_id = p.id))`
