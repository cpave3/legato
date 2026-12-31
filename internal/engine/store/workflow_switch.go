package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// An operator's switch of the agent a workflow step attempt waits on
// (LEG-1134): the antigravity agent that ran out of quota is stopped and a
// fresh agent of another tool takes the attempt over, in the same checkout
// and under the same completion contract. One row per request, before
// anything is stopped: the open row is the switch a crash or a refused
// spawn left half-done, which an operator finishes by asking again; closed
// rows are the attempt's provenance.

const (
	// WorkflowSwitching is the state of a switch under way.
	WorkflowSwitching = "switching"
	// WorkflowSwitchDone is the state of a switch whose replacement runs.
	WorkflowSwitchDone = "done"
	// WorkflowSwitchFailed is the state of a switch that did not finish:
	// its attempt is suspended with the checkout intact.
	WorkflowSwitchFailed = "failed"
)

// WorkflowAgentSwitch is one request to switch a step attempt's agent.
type WorkflowAgentSwitch struct {
	ID            int64  `db:"id"`
	RunID         string `db:"run_id"`
	Path          string `db:"path"`
	AttemptID     string `db:"attempt_id"`
	FromAgent     string `db:"from_agent"`
	FromExecution string `db:"from_execution"`
	// FromSession is the agent session the switch stopped, nil when there
	// was none to stop (a switch re-issued after a crash).
	FromSession *int    `db:"from_session"`
	ToAgent     string  `db:"to_agent"`
	Model       string  `db:"model"`
	Tier        string  `db:"tier"`
	RequestedBy string  `db:"requested_by"`
	State       string  `db:"state"`
	Error       string  `db:"error"`
	CreatedAt   string  `db:"created_at"`
	EndedAt     *string `db:"ended_at"`
}

// Stale says the switch row is older than age: one still open is not
// another Legato's any more, but one a crash left, and the operator's next
// request finishes it.
func (sw WorkflowAgentSwitch) Stale(now time.Time, age time.Duration) bool {
	at, err := time.Parse("2006-01-02 15:04:05", sw.CreatedAt)
	if err != nil {
		return false
	}
	return now.Sub(at) > age
}

// BeginWorkflowAgentSwitch records a switch asked for, open until it ends.
// A CreatedAt names when it was asked for (a test may say it, so a stale
// open row can stand for a crash); empty is now.
func (s *Store) BeginWorkflowAgentSwitch(ctx context.Context, sw WorkflowAgentSwitch) (int64, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO workflow_agent_switches
		(run_id, path, attempt_id, from_agent, from_execution, from_session, to_agent, model, tier, requested_by, state, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, COALESCE(NULLIF(?, ''), datetime('now')))`,
		sw.RunID, sw.Path, sw.AttemptID, sw.FromAgent, sw.FromExecution, sw.FromSession, sw.ToAgent, sw.Model, sw.Tier, sw.RequestedBy, WorkflowSwitching, sw.CreatedAt)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// OpenWorkflowAgentSwitch is the switch still under way for an attempt,
// ErrNotFound when none is. A switch that ended, done or failed, is not
// open: its attempt waits on its replacement, or is suspended for the
// operator to finish it another way.
func (s *Store) OpenWorkflowAgentSwitch(ctx context.Context, attemptID string) (*WorkflowAgentSwitch, error) {
	var sw WorkflowAgentSwitch
	err := s.db.GetContext(ctx, &sw, `SELECT `+workflowAgentSwitchColumns+`
		FROM workflow_agent_switches WHERE attempt_id = ? AND state = ? ORDER BY id DESC LIMIT 1`, attemptID, WorkflowSwitching)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sw, nil
}

// FinishWorkflowAgentSwitch ends a switch: done when its replacement runs,
// failed with the error that left its attempt suspended and recoverable.
func (s *Store) FinishWorkflowAgentSwitch(ctx context.Context, id int64, state, failure string) error {
	if state != WorkflowSwitchDone && state != WorkflowSwitchFailed {
		return errors.New("a workflow agent switch ends done or failed")
	}
	result, err := s.db.ExecContext(ctx, `UPDATE workflow_agent_switches SET state = ?, error = ?, ended_at = datetime('now') WHERE id = ?`, state, failure, id)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil {
		return err
	} else if rows != 1 {
		return ErrNotFound
	}
	return nil
}

// LastWorkflowAgentSwitch is the newest switch of an attempt, whatever its
// state, ErrNotFound when it has none.
func (s *Store) LastWorkflowAgentSwitch(ctx context.Context, attemptID string) (*WorkflowAgentSwitch, error) {
	var sw WorkflowAgentSwitch
	err := s.db.GetContext(ctx, &sw, `SELECT `+workflowAgentSwitchColumns+`
		FROM workflow_agent_switches WHERE attempt_id = ? ORDER BY id DESC LIMIT 1`, attemptID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sw, nil
}

// ListWorkflowAgentSwitches lists a run's switches, oldest first.
func (s *Store) ListWorkflowAgentSwitches(ctx context.Context, runID string) ([]WorkflowAgentSwitch, error) {
	switches := []WorkflowAgentSwitch{}
	err := s.db.SelectContext(ctx, &switches, `SELECT `+workflowAgentSwitchColumns+`
		FROM workflow_agent_switches WHERE run_id = ? ORDER BY id`, runID)
	return switches, err
}

const workflowAgentSwitchColumns = `id, run_id, path, attempt_id, from_agent, from_execution, from_session, to_agent, model, tier, requested_by, state, error, created_at, ended_at`
