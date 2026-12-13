package store

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// ReviewPassPart is one review part of a pass its Partition split among
// several reviewers (LEG-1098): its reviewer's slot and execution, its
// group (the service's ReviewGroup, as JSON), its prompt, and its
// submission (JSON) once accepted. A pass of one part has none. See
// docs/ai/database.md § Loop record.
type ReviewPassPart struct {
	Part        int    `db:"part"`
	Slot        string `db:"slot"`
	Group       string `db:"group_json"`
	State       string `db:"state"`
	ExecutionID string `db:"execution_id"`
	StartedAt   string `db:"started_at"`
	Deaths      int    `db:"deaths"`
	Prompt      string `db:"prompt"`
	Submission  string `db:"submission"`
}

// SetReviewPassParts replaces the parts of a pass of the task's loop. A
// pass the loop does not have is ErrNotFound.
func (s *Store) SetReviewPassParts(ctx context.Context, taskID string, pass int, parts []ReviewPassPart) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		l, _, err := getReviewLoopPassOf(ctx, tx, taskID, pass)
		if err != nil {
			return err
		}
		if err := deletePassParts(ctx, tx, l.ID, pass); err != nil {
			return err
		}
		for _, p := range parts {
			if _, err := tx.ExecContext(ctx, `INSERT INTO review_pass_parts
				(loop_id, pass, part, slot, group_json, state, execution_id, started_at, deaths, prompt, submission)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				l.ID, pass, p.Part, p.Slot, p.Group, p.State, p.ExecutionID, p.StartedAt, p.Deaths, p.Prompt, p.Submission); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReviewPassParts are a pass's parts in order; none for a pass of one part
// or one the task's loop does not have.
func (s *Store) ReviewPassParts(ctx context.Context, taskID string, pass int) ([]ReviewPassPart, error) {
	l, err := currentReviewLoop(ctx, s.db, taskID)
	if err != nil || l == nil {
		return nil, err
	}
	var out []ReviewPassPart
	err = s.db.SelectContext(ctx, &out, `SELECT part, slot, group_json, state, execution_id, started_at, deaths, prompt, submission
		FROM review_pass_parts WHERE loop_id = ? AND pass = ? ORDER BY part`, l.ID, pass)
	return out, err
}

// UpdateReviewPassPart writes one part of a pass of the task's loop back:
// its state, execution, start, deaths and submission (its slot, group and
// prompt never change). ErrNotFound when the pass has no such part.
func (s *Store) UpdateReviewPassPart(ctx context.Context, taskID string, pass int, p ReviewPassPart) error {
	l, err := currentReviewLoop(ctx, s.db, taskID)
	if err != nil {
		return err
	}
	if l == nil {
		return ErrNotFound
	}
	result, err := s.db.ExecContext(ctx, `UPDATE review_pass_parts SET state = ?, execution_id = ?, started_at = ?, deaths = ?, submission = ?
		WHERE loop_id = ? AND pass = ? AND part = ?`, p.State, p.ExecutionID, p.StartedAt, p.Deaths, p.Submission, l.ID, pass, p.Part)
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

func deletePassParts(ctx context.Context, tx *sqlx.Tx, loopID string, pass int) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM review_pass_parts WHERE loop_id = ? AND pass = ?`, loopID, pass)
	return err
}

// ReviewPassPartsOfLoop are every pass's parts of a loop, by pass, each in
// order: a pass of one part has none (LEG-1094, the shadow comparison).
func (s *Store) ReviewPassPartsOfLoop(ctx context.Context, loopID string) (map[int][]ReviewPassPart, error) {
	var rows []struct {
		Pass int `db:"pass"`
		ReviewPassPart
	}
	err := s.db.SelectContext(ctx, &rows, `SELECT pass, part, slot, group_json, state, execution_id, started_at, deaths, prompt, submission
		FROM review_pass_parts WHERE loop_id = ? ORDER BY pass, part`, loopID)
	out := map[int][]ReviewPassPart{}
	for _, row := range rows {
		out[row.Pass] = append(out[row.Pass], row.ReviewPassPart)
	}
	return out, err
}
