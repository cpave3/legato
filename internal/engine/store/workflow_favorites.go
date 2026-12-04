package store

import (
	"context"
	"fmt"
)

// ListWorkflowFavorites is the operator's favourite workflows on each kind
// of page the browser extension's sidebar reads, each kind's in its order
// (LEG-795).
func (s *Store) ListWorkflowFavorites(ctx context.Context) (map[string][]string, error) {
	var rows []struct {
		Kind     string `db:"kind"`
		Workflow string `db:"workflow"`
	}
	if err := s.db.SelectContext(ctx, &rows, `SELECT kind, workflow FROM workflow_favorites ORDER BY kind, position`); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, row := range rows {
		out[row.Kind] = append(out[row.Kind], row.Workflow)
	}
	return out, nil
}

// SetWorkflowFavorites replaces a kind of page's favourite workflows with
// workflows, in that order; none forgets the kind.
func (s *Store) SetWorkflowFavorites(ctx context.Context, kind string, workflows []string) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM workflow_favorites WHERE kind = ?`, kind); err != nil {
		return err
	}
	for i, workflow := range workflows {
		if _, err := tx.ExecContext(ctx, `INSERT INTO workflow_favorites (kind, workflow, position) VALUES (?, ?, ?)`, kind, workflow, i); err != nil {
			return fmt.Errorf("favourite %q: %w", workflow, err)
		}
	}
	return tx.Commit()
}
