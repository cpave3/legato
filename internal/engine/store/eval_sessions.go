package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/leaf/evalsession"
)

// BeginEvalSession binds a trial's controls before the bridge starts.
func (s *Store) BeginEvalSession(ctx context.Context, id string, plan evalsession.Plan) error {
	if err := plan.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO eval_sessions(execution_id,plan) VALUES (?,?)", id, string(data))
	return err
}

func (s *Store) EvalSessionPlan(ctx context.Context, id string) (*evalsession.Plan, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT plan FROM eval_sessions WHERE execution_id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var plan evalsession.Plan
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}

func (s *Store) RecordVerifiedEdit(ctx context.Context, id string, elapsed int64) error {
	_, err := s.db.ExecContext(ctx, "UPDATE eval_sessions SET first_verified_ms=? WHERE execution_id=? AND first_verified_ms IS NULL AND report IS NULL", elapsed, id)
	return err
}

func (s *Store) EndEvalSession(ctx context.Context, id string, r evalsession.Report) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, "UPDATE eval_sessions SET report=? WHERE execution_id=? AND report IS NULL", string(data), id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("no pending eval session for %s", id)
	}
	return nil
}

// EvalSession returns (nil,true,nil) while the bridge is running.
func (s *Store) EvalSession(ctx context.Context, attempt string) (*evalsession.Report, bool, error) {
	var raw *string
	var first *int64
	err := s.db.QueryRowContext(ctx, `SELECT report,first_verified_ms FROM eval_sessions s JOIN executions e ON s.execution_id=e.id WHERE e.workflow_attempt_id=?`, attempt).Scan(&raw, &first)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil || raw == nil {
		return nil, true, err
	}
	var r evalsession.Report
	if err := json.Unmarshal([]byte(*raw), &r); err != nil {
		return nil, true, err
	}
	r.FirstVerifiedMS = first
	return &r, true, nil
}
