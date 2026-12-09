package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// WorkflowCommandClaim says which host runs a command.run attempt, and
// until when its command may still be running (LEG-1033).
type WorkflowCommandClaim struct {
	AttemptID string
	Holder    string
	Claimed   time.Time
	Expires   time.Time
	// CloneID is the job clone the command runs in, 0 when none.
	CloneID int64
}

// ClaimWorkflowCommand claims a command.run attempt for holder until the
// given time. Only the first claim of an attempt wins: a claim never moves
// to another host, which finds the attempt waiting past Expires and knows
// its holder stopped.
func (s *Store) ClaimWorkflowCommand(ctx context.Context, attemptID, holder string, now, until time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO workflow_command_claims (attempt_id, holder, claimed_ms, expires_ms) VALUES (?, ?, ?, ?)`,
		attemptID, holder, now.UnixMilli(), until.UnixMilli())
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

// SetWorkflowCommandClone records the job clone a claimed attempt's
// command runs in, so a host that finds its holder gone removes it.
func (s *Store) SetWorkflowCommandClone(ctx context.Context, attemptID string, cloneID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE workflow_command_claims SET clone_id = ? WHERE attempt_id = ?`, cloneID, attemptID)
	return err
}

// GetWorkflowCommandClaim is an attempt's claim, ErrNotFound when it has
// none.
func (s *Store) GetWorkflowCommandClaim(ctx context.Context, attemptID string) (*WorkflowCommandClaim, error) {
	var row struct {
		AttemptID string `db:"attempt_id"`
		Holder    string `db:"holder"`
		Claimed   int64  `db:"claimed_ms"`
		Expires   int64  `db:"expires_ms"`
		CloneID   int64  `db:"clone_id"`
	}
	err := s.db.GetContext(ctx, &row, `SELECT attempt_id, holder, claimed_ms, expires_ms, clone_id FROM workflow_command_claims WHERE attempt_id = ?`, attemptID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &WorkflowCommandClaim{AttemptID: row.AttemptID, Holder: row.Holder, Claimed: time.UnixMilli(row.Claimed), Expires: time.UnixMilli(row.Expires), CloneID: row.CloneID}, nil
}

// PruneWorkflowCommandClaims removes the claims of attempts that no
// longer wait: their steps have ended.
func (s *Store) PruneWorkflowCommandClaims(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM workflow_command_claims WHERE attempt_id NOT IN
		(SELECT id FROM workflow_step_attempts WHERE status = 'waiting')`)
	return err
}
