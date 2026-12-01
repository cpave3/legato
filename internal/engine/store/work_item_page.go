package store

import "context"

// What one work item's page (LEG-744) reads besides its facts.

// WorkPassSummary is what a review pass said, and its reviewer's execution.
type WorkPassSummary struct {
	LoopID      string `db:"loop_id"`
	Pass        int    `db:"pass"`
	Summary     string `db:"summary"`
	ExecutionID string `db:"execution_id"`
}

// ListWorkPassSummaries are those of the given loops.
func (s *Store) ListWorkPassSummaries(ctx context.Context, loopIDs []string) ([]WorkPassSummary, error) {
	return selectWork[WorkPassSummary](ctx, s, `SELECT loop_id, pass, summary, execution_id FROM review_loop_passes WHERE loop_id IN (?) ORDER BY loop_id, pass`, loopIDs)
}

// WorkExecution is an agent's execution, running or ended. Slot is "main"
// once its session is gone.
type WorkExecution struct {
	ID        string `db:"id"`
	TaskID    string `db:"task_id"`
	Status    string `db:"status"`
	Kind      string `db:"agent_kind"`
	Role      string `db:"role"`
	StartKind string `db:"start_kind"`
	RunID     string `db:"run_id"`
	Slot      string `db:"slot"`
	Session   string `db:"session_status"`
	Activity  string `db:"activity"`
	StartedAt string `db:"started_at"`
	EndedAt   string `db:"ended_at"`
}

const workExecutionSelect = `SELECT e.id, COALESCE(e.execution_task_id, '') AS task_id, e.status, e.agent_kind, e.role, e.start_kind, COALESCE(e.workflow_run_id, '') AS run_id,
		COALESCE(a.slot, 'main') AS slot, COALESCE(a.status, '') AS session_status, COALESCE(a.activity, '') AS activity, e.started_at, COALESCE(e.ended_at, '') AS ended_at
	FROM executions e LEFT JOIN agent_sessions a ON a.id = e.agent_session_id`

// ListWorkExecutions are a task's executions, the newest first, at most
// limit of them.
func (s *Store) ListWorkExecutions(ctx context.Context, taskID string, limit int) ([]WorkExecution, error) {
	return selectAllWork[WorkExecution](ctx, s, workExecutionSelect+` WHERE e.task_id = ? OR e.execution_task_id = ? ORDER BY e.started_at DESC, e.id DESC LIMIT ?`, taskID, taskID, limit)
}

// ListWorkExecutionsByID are the given executions, the newest first.
func (s *Store) ListWorkExecutionsByID(ctx context.Context, ids []string) ([]WorkExecution, error) {
	return selectWork[WorkExecution](ctx, s, workExecutionSelect+` WHERE e.id IN (?) ORDER BY e.started_at DESC, e.id DESC`, ids)
}

// BrieferExecutions are the executions that wrote the given loops' briefs.
func (s *Store) BrieferExecutions(ctx context.Context, loopIDs []string) ([]string, error) {
	return selectWork[string](ctx, s, `SELECT execution_id FROM review_briefs WHERE loop_id IN (?) AND execution_id <> ''`, loopIDs)
}
