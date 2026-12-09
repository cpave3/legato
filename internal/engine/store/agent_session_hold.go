package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// HeldAgentSession is a copy of an agent session's row, taken before a
// reload stops the agent, so that the session can come back as interrupted
// when the reload cannot start the new one (LEG-1035).
type HeldAgentSession struct {
	id     int
	values map[string]any
}

// HoldAgentSession copies the row of an agent session, every column, as
// it is now.
func (s *Store) HoldAgentSession(ctx context.Context, id int) (HeldAgentSession, error) {
	row := s.db.QueryRowxContext(ctx, `SELECT * FROM agent_sessions WHERE id = ?`, id)
	values := map[string]any{}
	if err := row.MapScan(values); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		return HeldAgentSession{}, fmt.Errorf("agent session %d: %w", id, err)
	}
	return HeldAgentSession{id: id, values: values}, nil
}

// RestoreAgentSessionInterrupted puts a held session's row back, with its
// own ID, as interrupted and ended now: what pointed at the session (its
// execution, a step's attempt) points at it again, and it is listed to
// resume. It fails while a row of that ID, or a session of its tmux name,
// exists.
func (s *Store) RestoreAgentSessionInterrupted(ctx context.Context, held HeldAgentSession) error {
	if held.values == nil {
		return fmt.Errorf("agent session: nothing held to restore")
	}
	columns := make([]string, 0, len(held.values))
	for column := range held.values {
		if column != "status" && column != "ended_at" {
			columns = append(columns, column)
		}
	}
	sort.Strings(columns)
	args := make([]any, 0, len(columns))
	for _, column := range columns {
		args = append(args, held.values[column])
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(columns)), ", ")
	query := fmt.Sprintf(`INSERT INTO agent_sessions (%s, status, ended_at) VALUES (%s, ?, datetime('now'))`,
		strings.Join(columns, ", "), placeholders)
	args = append(args, AgentSessionInterrupted)
	if _, err := s.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("restoring agent session %d: %w", held.id, err)
	}
	return nil
}
