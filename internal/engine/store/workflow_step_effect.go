package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// States of a WorkflowStepEffect.
const (
	// WorkflowEffectPending: an attempt began to make it and did not learn
	// whether it did.
	WorkflowEffectPending = "pending"
	// WorkflowEffectDone: it is made, and Key, RemoteID and URL name it.
	WorkflowEffectDone = "done"
	// WorkflowEffectCaptured: a trial's step would have made it, and
	// Payload says what it would have sent; nothing was sent (LEG-917).
	WorkflowEffectCaptured = "captured"
)

// WorkflowStepEffect is something a step instance made outside Legato, such
// as a ticket, kept by run, step path and effect so that every attempt of
// the step finds it (LEG-640).
type WorkflowStepEffect struct {
	RunID     string
	Path      string
	Effect    string
	AttemptID string
	State     string
	Provider  string
	Target    string
	Summary   string
	Key       string
	RemoteID  string
	URL       string
	// Payload is a captured effect's: what the step would have sent, as
	// JSON.
	Payload   string
	StartedAt time.Time
	UpdatedAt time.Time
}

type stepEffectRow struct {
	RunID     string `db:"run_id"`
	Path      string `db:"path"`
	Effect    string `db:"effect"`
	AttemptID string `db:"attempt_id"`
	State     string `db:"state"`
	Provider  string `db:"provider"`
	Target    string `db:"target"`
	Summary   string `db:"summary"`
	Key       string `db:"key"`
	RemoteID  string `db:"remote_id"`
	URL       string `db:"url"`
	Payload   string `db:"payload"`
	StartedAt string `db:"started_at"`
	UpdatedAt string `db:"updated_at"`
}

func (r stepEffectRow) effect() WorkflowStepEffect {
	started, _ := time.Parse(time.RFC3339Nano, r.StartedAt)
	updated, _ := time.Parse(time.RFC3339Nano, r.UpdatedAt)
	return WorkflowStepEffect{RunID: r.RunID, Path: r.Path, Effect: r.Effect, AttemptID: r.AttemptID, State: r.State,
		Provider: r.Provider, Target: r.Target, Summary: r.Summary, Key: r.Key, RemoteID: r.RemoteID, URL: r.URL, Payload: r.Payload,
		StartedAt: started, UpdatedAt: updated}
}

const stepEffectColumns = `run_id, path, effect, attempt_id, state, provider, target, summary, key, remote_id, url, payload,
		started_at, updated_at`

// BeginWorkflowStepEffect records a pending effect, unless the step already
// has a record of it: then it returns that one and begun is false.
func (s *Store) BeginWorkflowStepEffect(ctx context.Context, e WorkflowStepEffect) (WorkflowStepEffect, bool, error) {
	if e.StartedAt.IsZero() {
		e.StartedAt = time.Now()
	}
	stamp := e.StartedAt.UTC().Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx, `INSERT INTO workflow_step_effects
		(run_id, path, effect, attempt_id, state, provider, target, summary, started_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (run_id, path, effect) DO NOTHING`,
		e.RunID, e.Path, e.Effect, e.AttemptID, WorkflowEffectPending, e.Provider, e.Target, e.Summary, stamp, stamp)
	if err != nil {
		return WorkflowStepEffect{}, false, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return WorkflowStepEffect{}, false, err
	}
	got, err := s.GetWorkflowStepEffect(ctx, e.RunID, e.Path, e.Effect)
	if err != nil {
		return WorkflowStepEffect{}, false, err
	}
	if got == nil {
		return WorkflowStepEffect{}, false, errors.New("workflow step effect: the record vanished")
	}
	return *got, rows == 1, nil
}

// GetWorkflowStepEffect is a step's record of an effect, or nil.
func (s *Store) GetWorkflowStepEffect(ctx context.Context, runID, path, effect string) (*WorkflowStepEffect, error) {
	var row stepEffectRow
	err := s.db.GetContext(ctx, &row, `SELECT `+stepEffectColumns+` FROM workflow_step_effects WHERE run_id = ? AND path = ? AND effect = ?`, runID, path, effect)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e := row.effect()
	return &e, nil
}

// FinishWorkflowStepEffect records that the effect is made, and what it is.
func (s *Store) FinishWorkflowStepEffect(ctx context.Context, runID, path, effect, key, remoteID, url string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE workflow_step_effects SET state = ?, key = ?, remote_id = ?, url = ?, updated_at = ?
		WHERE run_id = ? AND path = ? AND effect = ?`,
		WorkflowEffectDone, key, remoteID, url, time.Now().UTC().Format(time.RFC3339Nano), runID, path, effect)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		if err != nil {
			return err
		}
		return ErrWorkflowStateConflict
	}
	return nil
}

// DropWorkflowStepEffect removes a step's record of an effect: the attempt
// learned it made nothing.
func (s *Store) DropWorkflowStepEffect(ctx context.Context, runID, path, effect string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM workflow_step_effects WHERE run_id = ? AND path = ? AND effect = ?`, runID, path, effect)
	return err
}

// CaptureWorkflowStepEffect records a captured effect: what a trial's step
// would have sent (e.Payload, JSON) and to which provider. A later attempt
// of the step replaces it, so the record is the last attempt's.
func (s *Store) CaptureWorkflowStepEffect(ctx context.Context, e WorkflowStepEffect) error {
	if e.StartedAt.IsZero() {
		e.StartedAt = time.Now()
	}
	stamp := e.StartedAt.UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `INSERT INTO workflow_step_effects
		(run_id, path, effect, attempt_id, state, provider, target, summary, key, remote_id, url, payload, started_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (run_id, path, effect) DO UPDATE SET attempt_id = excluded.attempt_id, state = excluded.state,
			provider = excluded.provider, target = excluded.target, summary = excluded.summary, key = excluded.key,
			remote_id = excluded.remote_id, url = excluded.url, payload = excluded.payload, updated_at = excluded.updated_at`,
		e.RunID, e.Path, e.Effect, e.AttemptID, WorkflowEffectCaptured, e.Provider, e.Target, e.Summary, e.Key, e.RemoteID, e.URL, e.Payload, stamp, stamp)
	return err
}

// ListCapturedWorkflowStepEffects are a run's captured effects, in the
// order they were captured.
func (s *Store) ListCapturedWorkflowStepEffects(ctx context.Context, runID string) ([]WorkflowStepEffect, error) {
	var rows []stepEffectRow
	if err := s.db.SelectContext(ctx, &rows, `SELECT `+stepEffectColumns+` FROM workflow_step_effects
		WHERE run_id = ? AND state = ? ORDER BY started_at, path, effect`, runID, WorkflowEffectCaptured); err != nil {
		return nil, err
	}
	effects := make([]WorkflowStepEffect, len(rows))
	for i, row := range rows {
		effects[i] = row.effect()
	}
	return effects, nil
}

// ListWorkflowStepEffects are every effect record of a run, made or
// captured, in the order they began.
func (s *Store) ListWorkflowStepEffects(ctx context.Context, runID string) ([]WorkflowStepEffect, error) {
	var rows []stepEffectRow
	if err := s.db.SelectContext(ctx, &rows, `SELECT `+stepEffectColumns+` FROM workflow_step_effects
		WHERE run_id = ? ORDER BY started_at, path, effect`, runID); err != nil {
		return nil, err
	}
	effects := make([]WorkflowStepEffect, len(rows))
	for i, row := range rows {
		effects[i] = row.effect()
	}
	return effects, nil
}
