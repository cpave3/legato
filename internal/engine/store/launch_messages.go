package store

import (
	"context"
	"time"
)

// LaunchMessage is a message an agent was launched with that has not been
// delivered yet.
type LaunchMessage struct {
	ExecutionID string `db:"execution_id"`
	Position    int    `db:"position"`
	TaskID      string `db:"task_id"`
	Slot        string `db:"slot"`
	TmuxSession string `db:"tmux_session"`
	AgentKind   string `db:"agent_kind"`
	PromptFile  string `db:"prompt_file"`
	Message     string `db:"message"`
	Owner       string `db:"owner"`
	// SetupStatus is the file the pane's shell writes when the setup of the
	// agent's fresh clone ends; "" when there is no setup to wait for.
	SetupStatus string `db:"setup_status"`
}

// InsertLaunchMessages keeps an execution's launch messages, in order.
func (s *Store) InsertLaunchMessages(ctx context.Context, messages []LaunchMessage) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range messages {
		if _, err := tx.ExecContext(ctx, `INSERT INTO launch_messages (execution_id, position, task_id, slot, tmux_session, agent_kind, prompt_file, message, owner, setup_status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, m.ExecutionID, m.Position, m.TaskID, m.Slot, m.TmuxSession, m.AgentKind, m.PromptFile, m.Message, m.Owner, m.SetupStatus); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListLaunchMessages lists every message not yet delivered, by execution
// and in order.
func (s *Store) ListLaunchMessages(ctx context.Context) ([]LaunchMessage, error) {
	messages := []LaunchMessage{}
	err := s.db.SelectContext(ctx, &messages, `SELECT execution_id, position, task_id, slot, tmux_session, agent_kind, prompt_file, message, owner, setup_status
		FROM launch_messages ORDER BY created_at, execution_id, position`)
	return messages, err
}

// OwnsLaunchMessage checks whether a pending message still belongs to its deliverer.
func (s *Store) OwnsLaunchMessage(ctx context.Context, executionID string, position int, owner string) (bool, error) {
	var owned bool
	err := s.db.GetContext(ctx, &owned, `SELECT EXISTS (SELECT 1 FROM launch_messages WHERE execution_id = ? AND position = ? AND owner = ?)`, executionID, position, owner)
	return owned, err
}

// CompleteLaunchMessage removes an accepted message only for its deliverer.
func (s *Store) CompleteLaunchMessage(ctx context.Context, executionID string, position int, owner string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM launch_messages WHERE execution_id = ? AND position = ? AND owner = ?`, executionID, position, owner)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// AdoptLaunchMessages gives an execution's messages from their owner to
// another, reporting false when another process took them first.
func (s *Store) AdoptLaunchMessages(ctx context.Context, executionID, from, to string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE launch_messages SET owner = ? WHERE execution_id = ? AND owner = ?`, to, executionID, from)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteLaunchMessages drops an execution's messages.
func (s *Store) DeleteLaunchMessages(ctx context.Context, executionID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM launch_messages WHERE execution_id = ?`, executionID)
	return err
}

// TouchLaunchOwner records that a deliverer of launch messages is alive at
// the given time.
func (s *Store) TouchLaunchOwner(ctx context.Context, owner string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO launch_owners (owner, seen_unix_ms) VALUES (?, ?)
		ON CONFLICT (owner) DO UPDATE SET seen_unix_ms = excluded.seen_unix_ms`, owner, at.UnixMilli())
	return err
}

// ListOrphanedLaunchMessages lists the messages not yet delivered whose owner
// is not self and was last seen alive before seenBefore, or never, by
// execution and in order.
func (s *Store) ListOrphanedLaunchMessages(ctx context.Context, self string, seenBefore time.Time) ([]LaunchMessage, error) {
	messages := []LaunchMessage{}
	err := s.db.SelectContext(ctx, &messages, `SELECT m.execution_id, m.position, m.task_id, m.slot, m.tmux_session, m.agent_kind, m.prompt_file, m.message, m.owner, m.setup_status
		FROM launch_messages m LEFT JOIN launch_owners o ON o.owner = m.owner
		WHERE m.owner <> ? AND (o.owner IS NULL OR o.seen_unix_ms < ?)
		ORDER BY m.created_at, m.execution_id, m.position`, self, seenBefore.UnixMilli())
	return messages, err
}

// PruneLaunchOwners forgets the owners last seen before seenBefore that own
// no message.
func (s *Store) PruneLaunchOwners(ctx context.Context, seenBefore time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM launch_owners WHERE seen_unix_ms < ?
		AND NOT EXISTS (SELECT 1 FROM launch_messages m WHERE m.owner = launch_owners.owner)`, seenBefore.UnixMilli())
	return err
}
