package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SetExecutionBrokerToken records the hash of the token an execution's
// agent-side processes present to the broker.
func (s *Store) SetExecutionBrokerToken(ctx context.Context, executionID, hash string) error {
	result, err := s.db.ExecContext(ctx, "UPDATE executions SET broker_token_hash = ? WHERE id = ?", hash, executionID)
	if err != nil {
		return err
	}
	return expectOneRow(result)
}

// ExecutionByBrokerToken returns the running execution whose broker token
// has this hash. A terminal execution's token resolves to nothing.
func (s *Store) ExecutionByBrokerToken(ctx context.Context, hash string) (*Execution, error) {
	if hash == "" {
		return nil, ErrNotFound
	}
	var id string
	err := s.db.GetContext(ctx, &id, "SELECT id FROM executions WHERE broker_token_hash = ? AND status = ?", hash, ExecutionRunning)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetExecution(ctx, id)
}

// SetExecutionReadOnly marks an execution as one that may look but not
// change: the credential broker refuses its writes.
func (s *Store) SetExecutionReadOnly(ctx context.Context, executionID string) error {
	return s.setExecutionFlag(ctx, executionID, "read_only")
}

// ExecutionReadOnly says whether an execution may only look.
func (s *Store) ExecutionReadOnly(ctx context.Context, executionID string) (bool, error) {
	return s.executionFlag(ctx, executionID, "read_only")
}

// SetExecutionBlind marks an execution as blind (LEG-762): it sees only what
// it was given, and the broker and Legato's MCP server serve it only what
// its tool and its workflow step need.
func (s *Store) SetExecutionBlind(ctx context.Context, executionID string) error {
	return s.setExecutionFlag(ctx, executionID, "blind")
}

// ExecutionBlind says whether an execution is blind; false for one this
// store does not know.
func (s *Store) ExecutionBlind(ctx context.Context, executionID string) (bool, error) {
	return s.executionFlag(ctx, executionID, "blind")
}

// executionFlags are the boolean columns of an execution that are set once
// and never cleared.
var executionFlags = map[string]bool{"read_only": true, "blind": true}

// setExecutionFlag sets one of an execution's flags; ErrNotFound for an
// execution this store does not know.
func (s *Store) setExecutionFlag(ctx context.Context, executionID, column string) error {
	if !executionFlags[column] {
		return errors.New("no such execution flag: " + column)
	}
	result, err := s.db.ExecContext(ctx, `UPDATE executions SET `+column+` = 1 WHERE id = ?`, executionID)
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

// executionFlag reads one of an execution's flags; false for an execution
// this store does not know.
func (s *Store) executionFlag(ctx context.Context, executionID, column string) (bool, error) {
	if !executionFlags[column] {
		return false, errors.New("no such execution flag: " + column)
	}
	var set bool
	err := s.db.GetContext(ctx, &set, `SELECT `+column+` FROM executions WHERE id = ?`, executionID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return set, err
}

// An execution's eval mark (LEG-921): ExecutionEvalShadow for the agent of
// a shadow run, ExecutionEvalTrial for a pure trial's. Any other
// execution's is "".
const (
	ExecutionEvalShadow = "shadow"
	ExecutionEvalTrial  = "eval"
)

// SetExecutionEvalMark marks an execution as a trial's agent. The mark is
// set once: setting another is refused, and it is never cleared.
func (s *Store) SetExecutionEvalMark(ctx context.Context, executionID, mark string) error {
	if mark != ExecutionEvalShadow && mark != ExecutionEvalTrial {
		return fmt.Errorf("an execution's eval mark is %s or %s, not %q", ExecutionEvalShadow, ExecutionEvalTrial, mark)
	}
	result, err := s.db.ExecContext(ctx, `UPDATE executions SET eval_mark = ? WHERE id = ? AND eval_mark IN ('', ?)`, mark, executionID, mark)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 1 {
		return nil
	}
	current, err := s.ExecutionEvalMark(ctx, executionID)
	if err != nil {
		return err
	}
	var exists bool
	if err := s.db.GetContext(ctx, &exists, `SELECT EXISTS(SELECT 1 FROM executions WHERE id = ?)`, executionID); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return fmt.Errorf("execution %s is marked %s already", executionID, current)
}

// ExecutionEvalMark is an execution's eval mark: "" for one that is no
// trial's, or that this store does not know.
func (s *Store) ExecutionEvalMark(ctx context.Context, executionID string) (string, error) {
	var mark string
	err := s.db.GetContext(ctx, &mark, `SELECT eval_mark FROM executions WHERE id = ?`, executionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return mark, err
}
