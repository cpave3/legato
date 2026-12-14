package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrExecutionTerminal = errors.New("execution is terminal")

const executionTimestamp = "2006-01-02 15:04:05.999999999"

func formatExecutionTime(value time.Time) string {
	return value.UTC().Format(executionTimestamp)
}

func (s *Store) CreateExecution(ctx context.Context, execution Execution) error {
	if execution.ID == "" || execution.StartedAt.IsZero() {
		return errors.New("execution id and start time are required")
	}
	// label, slot, start_kind, start_head, launch_tier and tool_version are named only when set: tests build executions
	// on databases from before their migrations.
	columns, marks, late := "", "", []any{}
	if execution.Label != "" {
		columns, marks, late = columns+", label", marks+", ?", append(late, execution.Label)
	}
	if execution.Slot != "" && execution.Slot != SlotMain {
		columns, marks, late = columns+", slot", marks+", ?", append(late, execution.Slot)
	}
	if execution.StartKind != "" {
		columns, marks, late = columns+", start_kind", marks+", ?", append(late, execution.StartKind)
	}
	if execution.StartHead != "" {
		columns, marks, late = columns+", start_head", marks+", ?", append(late, execution.StartHead)
	}
	if execution.LaunchTier != nil {
		columns, marks, late = columns+", launch_tier", marks+", ?", append(late, *execution.LaunchTier)
	}
	if execution.ToolVersion != nil && *execution.ToolVersion != "" {
		columns, marks, late = columns+", tool_version", marks+", ?", append(late, *execution.ToolVersion)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO executions (
			id, kind, status, task_id, execution_task_id, task_title,
			workflow_run_id, workflow_attempt_id, swarm_id, swarm_subtask_id,
			agent_session_id, agent_kind, role, working_dir, provider_session_id,
			subagent_telemetry, started_at, ended_at`+columns+`
		) VALUES (?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''), NULLIF(?, ''),
			NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, ?`+marks+`)`, append([]any{
		execution.ID, execution.Kind, execution.Status, execution.TaskID,
		execution.ExecutionTaskID, execution.TaskTitle, execution.WorkflowRunID,
		execution.WorkflowAttemptID, execution.SwarmID, execution.SwarmSubtaskID,
		execution.AgentSessionID, execution.AgentKind, execution.Role,
		execution.WorkingDir, execution.ProviderSessionID, execution.SubagentTelemetry,
		formatExecutionTime(execution.StartedAt), nullableExecutionTime(execution.EndedAt)}, late...)...)
	return err
}

func nullableExecutionTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatExecutionTime(*value)
}

// ListRunningExecutionPeers returns running executions backed by running agent
// sessions and a usable routing task ID. A blind execution (LEG-762) is no
// one's peer, nor is an eval's (eval_mark set: a shadow reviewer works in
// the real pass's checkout, LEG-1092).
func (s *Store) ListRunningExecutionPeers(ctx context.Context) ([]ExecutionPeer, error) {
	var peers []ExecutionPeer
	err := s.db.SelectContext(ctx, &peers, `
		SELECT e.id AS execution_id, e.execution_task_id AS task_id,
			e.task_title, e.kind, e.role, a.activity, e.working_dir,
			a.id AS agent_session_id, a.slot, e.read_only
		FROM executions e
		JOIN agent_sessions a ON a.id = e.agent_session_id
		WHERE e.status = 'running' AND a.status = 'running'
			AND COALESCE(e.execution_task_id, '') != ''
			AND e.blind = 0 AND e.eval_mark = ''
		ORDER BY e.started_at, e.id`)
	return peers, err
}

func (s *Store) GetExecution(ctx context.Context, id string) (*Execution, error) {
	var execution Execution
	if err := s.db.GetContext(ctx, &execution, `
		SELECT id, kind, status, COALESCE(task_id, '') AS task_id,
			COALESCE(execution_task_id, '') AS execution_task_id, task_title,
			COALESCE(workflow_run_id, '') AS workflow_run_id,
			COALESCE(workflow_attempt_id, '') AS workflow_attempt_id,
			COALESCE(swarm_id, '') AS swarm_id,
			COALESCE(swarm_subtask_id, '') AS swarm_subtask_id,
			agent_session_id, agent_kind, role, working_dir, provider_session_id,
			subagent_telemetry, start_head, launch_tier, tool_version, started_at, ended_at
		FROM executions WHERE id = ?`, id); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &execution, nil
}

func (s *Store) LinkExecutionAgentSession(ctx context.Context, executionID string, sessionID int) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE executions SET agent_session_id = ?
		WHERE id = ? AND status = 'running'`, sessionID, executionID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		if _, getErr := s.GetExecution(ctx, executionID); getErr != nil {
			return getErr
		}
		return ErrExecutionTerminal
	}
	return nil
}

func (s *Store) RecordExecutionActivity(ctx context.Context, executionID, state, workingDir string) error {
	return s.RecordExecutionActivityAt(ctx, executionID, state, workingDir, time.Now().UTC())
}

func (s *Store) RecordExecutionActivityAt(ctx context.Context, executionID, state, workingDir string, at time.Time) error {
	if state != "" && state != ActivityWorking && state != ActivityWaiting && state != ActivityError {
		return fmt.Errorf("invalid execution activity %q", state)
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var status string
	if err := tx.GetContext(ctx, &status, `SELECT status FROM executions WHERE id = ?`, executionID); err != nil {
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		return err
	}
	if status != ExecutionRunning {
		return ErrExecutionTerminal
	}

	var current ExecutionActivity
	err = tx.GetContext(ctx, &current, `
		SELECT id, execution_id, state, started_at, ended_at, COALESCE(working_dir, '') AS working_dir
		FROM execution_activity WHERE execution_id = ? AND ended_at IS NULL`, executionID)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil && current.State == state {
		return tx.Commit()
	}
	stamp := formatExecutionTime(at)
	if err == nil {
		if _, err := tx.ExecContext(ctx, `UPDATE execution_activity SET ended_at = ? WHERE id = ?`, stamp, current.ID); err != nil {
			return err
		}
	}
	if state != "" {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO execution_activity (execution_id, state, started_at, working_dir)
			VALUES (?, ?, ?, NULLIF(?, ''))`, executionID, state, stamp, workingDir); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) TerminalizeExecution(ctx context.Context, executionID, status string) error {
	return s.TerminalizeExecutionAt(ctx, executionID, status, time.Now().UTC())
}

func (s *Store) TerminalizeExecutionAt(ctx context.Context, executionID, status string, at time.Time) error {
	return s.terminalizeExecution(ctx, executionID, status, runEndForStatus(status), at)
}

// TerminalizeExecutionEndingRuns ends an execution as TerminalizeExecution
// does, and its conversations' live runs for runEnd: RunExited, RunStopped,
// RunLost or RunInterrupted.
func (s *Store) TerminalizeExecutionEndingRuns(ctx context.Context, executionID, status, runEnd string) error {
	switch runEnd {
	case RunExited, RunStopped, RunLost, RunInterrupted:
	default:
		return fmt.Errorf("invalid run end reason %q", runEnd)
	}
	return s.terminalizeExecution(ctx, executionID, status, runEnd, time.Now().UTC())
}

func (s *Store) terminalizeExecution(ctx context.Context, executionID, status, runEnd string, at time.Time) error {
	if status == ExecutionRunning || (status != ExecutionSucceeded && status != ExecutionFailed && status != ExecutionCancelled && status != ExecutionLost) {
		return fmt.Errorf("invalid terminal execution status %q", status)
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var current string
	if err := tx.GetContext(ctx, &current, `SELECT status FROM executions WHERE id = ?`, executionID); err != nil {
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		return err
	}
	if current != ExecutionRunning {
		return tx.Commit()
	}
	stamp := formatExecutionTime(at)
	if _, err := tx.ExecContext(ctx, `UPDATE execution_activity SET ended_at = ? WHERE execution_id = ? AND ended_at IS NULL`, stamp, executionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subagent_activity SET ended_at = ? WHERE execution_id = ? AND ended_at IS NULL`, stamp, executionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE executions SET status = ?, ended_at = ? WHERE id = ? AND status = 'running'`, status, stamp, executionID); err != nil {
		return err
	}
	if err := endConversationRuns(ctx, tx, executionID, runEnd, stamp); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetExecutionDurations(ctx context.Context, executionID string) (map[string]time.Duration, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.state, CAST(ROUND(SUM(MAX(0,
			(julianday(MIN(COALESCE(a.ended_at, e.ended_at, datetime('now')), COALESCE(e.ended_at, datetime('now')))) - julianday(a.started_at)) * 86400
		))) AS INTEGER)
		FROM execution_activity a
		JOIN executions e ON e.id = a.execution_id
		WHERE a.execution_id = ?
		GROUP BY a.state`, executionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]time.Duration)
	for rows.Next() {
		var state string
		var seconds int64
		if err := rows.Scan(&state, &seconds); err != nil {
			return nil, err
		}
		result[state] = time.Duration(seconds) * time.Second
	}
	return result, rows.Err()
}

// unlinkedExecutionGrace is how long a running execution may go without an
// agent session before it is taken for an orphan: a spawn records its
// execution, then starts its pane, then links the session, within seconds.
const unlinkedExecutionGrace = 10 * time.Minute

// lostExecutionCondition selects running executions that no running agent
// session backs: none linked (and the spawn long past), or one that is gone
// or not running.
const lostExecutionCondition = `e.status='running' AND (
	(e.agent_session_id IS NULL AND e.started_at <= ?)
	OR (e.agent_session_id IS NOT NULL AND NOT EXISTS (
		SELECT 1 FROM agent_sessions a WHERE a.id=e.agent_session_id AND a.status='running')))`

// ReconcileLostExecutions marks lost the running executions no running agent
// session backs. The condition is checked as the rows are written, in one
// transaction, so a spawn that links its session meanwhile is never marked.
func (s *Store) ReconcileLostExecutions(ctx context.Context) (int, error) {
	now := time.Now().UTC()
	cutoff := formatExecutionTime(now.Add(-unlinkedExecutionGrace))
	stamp := formatExecutionTime(now)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// The first statement writes, so the transaction holds SQLite's write
	// lock from it on: both statements see the same rows, and no link can
	// land between them.
	if _, err := tx.ExecContext(ctx, `UPDATE execution_activity SET ended_at = ?
		WHERE ended_at IS NULL AND execution_id IN (SELECT e.id FROM executions e WHERE `+lostExecutionCondition+`)`, stamp, cutoff); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subagent_activity SET ended_at = ?
		WHERE ended_at IS NULL AND execution_id IN (SELECT e.id FROM executions e WHERE `+lostExecutionCondition+`)`, stamp, cutoff); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agent_conversations SET last_seen_at = ? WHERE id IN (
		SELECT conversation_id FROM agent_conversation_runs WHERE ended_at IS NULL AND execution_id IN (
			SELECT e.id FROM executions e WHERE `+lostExecutionCondition+`))`, stamp, cutoff); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE agent_conversation_runs SET ended_at = ?, end_reason = ?
		WHERE ended_at IS NULL AND execution_id IN (SELECT e.id FROM executions e WHERE `+lostExecutionCondition+`)`, stamp, RunLost, cutoff); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE executions SET status = ?, ended_at = ? WHERE id IN (
		SELECT e.id FROM executions e WHERE `+lostExecutionCondition+`)`, ExecutionLost, stamp, cutoff)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}

func (s *Store) ExecutionHealth(ctx context.Context) (int, *time.Time, error) {
	var row struct {
		Count  int     `db:"count"`
		Oldest *string `db:"oldest"`
	}
	if err := s.db.GetContext(ctx, &row, `SELECT COUNT(*) AS count, MIN(started_at) AS oldest FROM executions WHERE status='running'`); err != nil {
		return 0, nil, err
	}
	if row.Oldest == nil {
		return row.Count, nil, nil
	}
	oldest, err := time.Parse(executionTimestamp, *row.Oldest)
	if err != nil {
		return 0, nil, err
	}
	return row.Count, &oldest, nil
}

func (s *Store) ActivityEpoch(ctx context.Context) (time.Time, error) {
	var epoch time.Time
	err := s.db.GetContext(ctx, &epoch, `SELECT activity_epoch FROM reporting_metadata WHERE id = 1`)
	return epoch, err
}
