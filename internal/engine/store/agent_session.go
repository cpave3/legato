package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrAgentStateIgnored means the report did not update a running session;
// callers must not publish activity, reporting spans or notifications for it.
var ErrAgentStateIgnored = errors.New("agent state report ignored")

func agentStateResult(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrAgentStateIgnored
	}
	return err
}

const agentSessionSelect = `SELECT a.*,
	COALESCE(e.id, '') AS execution_id,
	COALESCE(json_extract(ea.identity_json, '$.account'), '') AS account,
	COALESCE(e.task_id, '') AS attribution_task_id,
	COALESCE(e.kind, '') AS execution_kind,
	COALESCE(e.workflow_run_id, '') AS workflow_run_id,
	COALESCE(e.workflow_attempt_id, '') AS workflow_attempt_id,
	COALESCE(e.label, '') AS execution_label,
	COALESCE(e.start_kind, '') AS start_kind,
	COALESCE((SELECT rw.since FROM reeve_waits rw WHERE e.id IS NOT NULL AND rw.execution_id = e.id AND rw.cleared_at IS NULL), '') AS reeve_wait_since,
	COALESCE((SELECT rw.told_at FROM reeve_waits rw WHERE e.id IS NOT NULL AND rw.execution_id = e.id AND rw.cleared_at IS NULL), '') AS reeve_wait_told_at,
	COALESCE(rc.id, '') AS run_card_task_id,
	COALESCE(NULLIF(TRIM(rc.remote_id), ''), rc.id, '') AS run_card_key,
	COALESCE(rc.title, '') AS run_card_title,
	COALESCE(e.engram, '') AS engram,
	COALESCE(e.working_dir, '') AS working_dir,
	COALESCE(c.id, 0) AS clone_id,
	COALESCE(c.repo, '') AS clone_repo,
	COALESCE(c.branch, '') AS clone_branch,
	(SELECT COUNT(*) FROM operator_items oi WHERE e.id IS NOT NULL AND oi.execution_id = e.id AND oi.status = 'open') AS open_items,
	(SELECT COUNT(*) FROM operator_items oi WHERE e.id IS NOT NULL AND oi.execution_id = e.id AND oi.status = 'open' AND oi.kind = 'done') AS open_done_items,
	(a.slot = 'main' AND (EXISTS (SELECT 1 FROM plans p WHERE p.task_id = a.task_id AND p.status = 'proposed')
		OR EXISTS (SELECT 1 FROM swarm_pending_plans sp WHERE sp.parent_task_id = a.task_id))) AS plan_pending,
	COALESCE(ws.stage, '') AS work_stage,
	COALESCE(ws.reason, '') AS work_stage_reason,
	COALESCE(ws.source, '') AS work_stage_source,
	COALESCE(ws.since, '') AS work_stage_since
	FROM agent_sessions a
	LEFT JOIN executions e ON e.agent_session_id = a.id
	LEFT JOIN execution_accounts ea ON ea.execution_id = e.id
	LEFT JOIN job_clones c ON e.working_dir != '' AND c.path = e.working_dir AND c.removed_at IS NULL
	LEFT JOIN tasks rc ON rc.id = (SELECT wr.related_task_id FROM workflow_runs wr WHERE wr.task_id = a.task_id ORDER BY wr.created_at DESC LIMIT 1)
	LEFT JOIN agent_stages ws ON ws.task_id = a.task_id AND ws.slot = a.slot
		AND ws.place_execution_id = CASE WHEN e.kind = 'workflow_agent' AND COALESCE(e.task_id, '') != a.task_id THEN e.id ELSE '' END`

func (s *Store) InsertAgentSession(ctx context.Context, a AgentSession) error {
	result, err := s.db.NamedExecContext(ctx, `
		INSERT INTO agent_sessions (task_id, slot, tmux_session, command, agent_kind, status, role, parent_task_id, subtask_id, sandboxed, docker_host_network)
		SELECT :task_id, CASE WHEN :slot = '' THEN 'main' ELSE :slot END, :tmux_session, :command, :agent_kind, :status, :role, :parent_task_id, :subtask_id, :sandboxed, :docker_host_network
		WHERE :status != 'running' OR NOT EXISTS (SELECT 1 FROM chimera_cleanup_reservations WHERE task_id = :task_id)`, a)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrConflict
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	a.ID = int(id)
	return nil
}

// InsertAgentSessionReturningID inserts a session and returns the new row's ID.
func (s *Store) InsertAgentSessionReturningID(ctx context.Context, a AgentSession) (int, error) {
	result, err := s.db.NamedExecContext(ctx, `
		INSERT INTO agent_sessions (task_id, slot, tmux_session, command, agent_kind, status, role, parent_task_id, subtask_id, sandboxed, docker_host_network)
		SELECT :task_id, CASE WHEN :slot = '' THEN 'main' ELSE :slot END, :tmux_session, :command, :agent_kind, :status, :role, :parent_task_id, :subtask_id, :sandboxed, :docker_host_network
		WHERE :status != 'running' OR NOT EXISTS (SELECT 1 FROM chimera_cleanup_reservations WHERE task_id = :task_id)`, a)
	if err != nil {
		return 0, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if rows == 0 {
		return 0, ErrConflict
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return int(id), nil
}

func (s *Store) ListAgentSessions(ctx context.Context) ([]AgentSession, error) {
	var sessions []AgentSession
	err := s.db.SelectContext(ctx, &sessions,
		agentSessionSelect+" WHERE a.status = 'running' ORDER BY a.started_at DESC")
	return sessions, err
}

// GetAgentSessionByTaskID returns the running session of the task's main
// slot: the task's agent, to anything that addresses it without a slot.
func (s *Store) GetAgentSessionByTaskID(ctx context.Context, taskID string) (*AgentSession, error) {
	return s.GetAgentSessionInSlot(ctx, taskID, SlotMain)
}

// GetAgentSessionInSlot returns the running session of one of the task's slots.
func (s *Store) GetAgentSessionInSlot(ctx context.Context, taskID, slot string) (*AgentSession, error) {
	var a AgentSession
	err := s.db.GetContext(ctx, &a,
		agentSessionSelect+" WHERE a.task_id = ? AND a.slot = ? AND a.status = 'running' ORDER BY a.started_at DESC LIMIT 1", taskID, slotOrMain(slot))
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("agent session for task %s, slot %s: %w", taskID, slotOrMain(slot), ErrNotFound)
	}
	return &a, err
}

// LatestAgentSessionInSlot returns the newest session of one of the task's
// slots, whatever its status.
func (s *Store) LatestAgentSessionInSlot(ctx context.Context, taskID, slot string) (*AgentSession, error) {
	var a AgentSession
	err := s.db.GetContext(ctx, &a,
		agentSessionSelect+" WHERE a.task_id = ? AND a.slot = ? ORDER BY a.started_at DESC, a.id DESC LIMIT 1", taskID, slotOrMain(slot))
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("agent session for task %s, slot %s: %w", taskID, slotOrMain(slot), ErrNotFound)
	}
	return &a, err
}

// GetRunningAgentSession returns the running session a caller inside it
// names: the one of executionID on the task, in whichever slot, or the main
// slot's when executionID is empty.
func (s *Store) GetRunningAgentSession(ctx context.Context, taskID, executionID string) (*AgentSession, error) {
	if executionID == "" {
		return s.GetAgentSessionByTaskID(ctx, taskID)
	}
	var a AgentSession
	err := s.db.GetContext(ctx, &a,
		agentSessionSelect+" WHERE a.task_id = ? AND e.id = ? AND a.status = 'running' LIMIT 1", taskID, executionID)
	if err == sql.ErrNoRows {
		// A session whose execution is not linked yet, or a legacy one: the
		// main slot's, which the caller checks against executionID.
		return s.GetAgentSessionByTaskID(ctx, taskID)
	}
	return &a, err
}

// ListTaskAgentSessions returns the running sessions of every slot of a task,
// the main slot's first.
func (s *Store) ListTaskAgentSessions(ctx context.Context, taskID string) ([]AgentSession, error) {
	var sessions []AgentSession
	err := s.db.SelectContext(ctx, &sessions,
		agentSessionSelect+" WHERE a.task_id = ? AND a.status = 'running' ORDER BY a.slot != 'main', a.slot, a.started_at DESC", taskID)
	return sessions, err
}

func (s *Store) GetAgentSessionByID(ctx context.Context, id int) (*AgentSession, error) {
	var a AgentSession
	err := s.db.GetContext(ctx, &a, agentSessionSelect+" WHERE a.id = ?", id)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return &a, err
}

func (s *Store) GetAgentSessionByTmuxName(ctx context.Context, tmuxSession string) (*AgentSession, error) {
	var a AgentSession
	err := s.db.GetContext(ctx, &a,
		agentSessionSelect+" WHERE a.tmux_session = ?", tmuxSession)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("agent session %s: %w", tmuxSession, ErrNotFound)
	}
	return &a, err
}

// UpdateAgentSessionStatus ends the task's main slot's running session.
func (s *Store) UpdateAgentSessionStatus(ctx context.Context, taskID string, status string) error {
	return s.UpdateAgentSessionStatusInSlot(ctx, taskID, SlotMain, status)
}

// UpdateAgentSessionStatusInSlot ends one slot's running session.
func (s *Store) UpdateAgentSessionStatusInSlot(ctx context.Context, taskID, slot, status string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_sessions SET status = ?, ended_at = datetime('now')
		WHERE task_id = ? AND slot = ? AND status = 'running'`, status, taskID, slotOrMain(slot))
	return err
}

// UpdateAgentSessionSwarmRole updates swarm metadata on the currently running
// session for taskID. Use nil subtaskID for conductors.
func (s *Store) UpdateAgentSessionSwarmRole(ctx context.Context, taskID, role, parentTaskID string, subtaskID *string) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE agent_sessions
		SET role = ?, parent_task_id = ?, subtask_id = ?
		WHERE task_id = ? AND slot = 'main' AND status = 'running'`,
		role, parentTaskID, subtaskID, taskID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// activityChanged keeps when a session's activity last changed, for the
// progress clock (LEG-741); its variables are the activity and activityNow.
const activityChanged = `activity_at = CASE WHEN activity IS NOT ? THEN ? ELSE activity_at END`

func activityNow() string { return time.Now().UTC().Format(time.RFC3339) }

// UpdateAgentActivity sets legacy activity unless a plugin/mod owns the session.
func (s *Store) UpdateAgentActivity(ctx context.Context, taskID string, activity string) error {
	return s.setLegacyActivity(ctx, activity, `task_id = ? AND slot = 'main'`, taskID)
}

// UpdateAgentActivityForSession sets legacy activity unless a plugin/mod owns it.
func (s *Store) UpdateAgentActivityForSession(ctx context.Context, id int, activity string) error {
	return s.setLegacyActivity(ctx, activity, `id = ?`, id)
}

// setLegacyActivity keeps, as SetAgentHookState does, when a turn ended:
// a bridge with no hooks of its own (an ACP agent) reports its turns here,
// and held workflow steps wait for their end.
func (s *Store) setLegacyActivity(ctx context.Context, activity, where string, of any) error {
	return agentStateResult(s.db.ExecContext(ctx, `
		UPDATE agent_sessions SET activity = ?, `+activityChanged+`,
			turn_ended_at = CASE WHEN activity IN ('working', 'waiting') AND ? NOT IN ('working', 'waiting') THEN ? ELSE turn_ended_at END
		WHERE `+where+` AND status = 'running' AND hook_source NOT IN ('mod', 'plugin')`,
		activity, activity, activityNow(), activity, time.Now().UTC().Format(pendingStopTime), of))
}

// GetAgentActivityCounts returns the count of running agent sessions grouped by activity state.
// If excludeTaskID is non-empty, that task's session is excluded from counts.
// needsOperatorActivity is a running session's activity as counted: one
// whose execution has an open operator item that is not a done note waits
// on the operator, unless it is in error.
const needsOperatorActivity = `CASE WHEN a.activity != 'error' AND EXISTS (
		SELECT 1 FROM executions e JOIN operator_items oi ON oi.execution_id = e.id
		WHERE e.agent_session_id = a.id AND oi.status = 'open' AND oi.kind != 'done') THEN 'waiting' ELSE a.activity END`

func (s *Store) GetAgentActivityCounts(ctx context.Context, excludeTaskID string) (working, waiting, errors, idle int, err error) {
	type row struct {
		Activity string `db:"activity"`
		Count    int    `db:"cnt"`
	}

	var query string
	var rows []row

	// The Reeve is left out of every count.
	const notReeve = ` AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id = a.task_id AND t.kind = '` + TaskKindReeve + `')`
	if excludeTaskID != "" {
		query = `SELECT ` + needsOperatorActivity + ` AS activity, COUNT(*) AS cnt FROM agent_sessions a WHERE a.status = 'running' AND a.task_id != ?` + notReeve + ` GROUP BY 1`
		err = s.db.SelectContext(ctx, &rows, query, excludeTaskID)
	} else {
		query = `SELECT ` + needsOperatorActivity + ` AS activity, COUNT(*) AS cnt FROM agent_sessions a WHERE a.status = 'running'` + notReeve + ` GROUP BY 1`
		err = s.db.SelectContext(ctx, &rows, query)
	}
	if err != nil {
		return 0, 0, 0, 0, err
	}

	for _, r := range rows {
		switch r.Activity {
		case "working":
			working = r.Count
		case "waiting":
			waiting = r.Count
		case "error":
			errors = r.Count
		default:
			idle += r.Count
		}
	}
	return working, waiting, errors, idle, nil
}

func (s *Store) FinishAgentSession(ctx context.Context, id int) error {
	result, err := s.db.ExecContext(ctx, `UPDATE agent_sessions SET status = 'dead', ended_at = datetime('now') WHERE id = ? AND status = 'running'`, id)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}
func (s *Store) DeleteAgentSession(ctx context.Context, id int) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM agent_sessions WHERE id = ?", id)
	return err
}

// DeleteDeadAgentSessions removes the ended sessions of the task's main slot.
func (s *Store) DeleteDeadAgentSessions(ctx context.Context, taskID string) error {
	return s.DeleteDeadAgentSessionsInSlot(ctx, taskID, SlotMain)
}

// DeleteDeadAgentSessionsInSlot removes one slot's ended sessions.
func (s *Store) DeleteDeadAgentSessionsInSlot(ctx context.Context, taskID, slot string) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM agent_sessions WHERE task_id = ? AND slot = ? AND status != 'running'`, taskID, slotOrMain(slot))
	return err
}

// UpdateChimeraDiscovery stores the Chimera session ID and endpoint discovered
// from the lockfile after spawning a Chimera agent via tmux. The endpoint is
// private (loopback only) and must not be exposed in public API DTOs.
func (s *Store) UpdateChimeraDiscovery(ctx context.Context, taskID, chimeraSessionID, endpoint string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_sessions
		SET chimera_session_id = ?, chimera_endpoint = ?, native_off = 0
		WHERE task_id = ? AND slot = 'main' AND status = 'running'`,
		chimeraSessionID, endpoint, taskID)
	return err
}

// UpdateChimeraDiscoveryForSession binds discovery to the exact running agent
// row observed before endpoint verification. This prevents a stale endpoint
// from being attached to a replacement process for the same task.
func (s *Store) UpdateChimeraDiscoveryForSession(ctx context.Context, agentSessionID int, chimeraSessionID, endpoint string) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE agent_sessions
		SET chimera_session_id = ?, chimera_endpoint = ?, native_off = 0
		WHERE id = ? AND status = 'running'`,
		chimeraSessionID, endpoint, agentSessionID)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return ErrNotFound
	}
	return nil
}

// ClearChimeraDiscoveryForSession clears a stale binding only if the exact
// running row still has the endpoint and Chimera session observed by the caller.
func (s *Store) ClearChimeraDiscoveryForSession(ctx context.Context, agentSessionID int, chimeraSessionID, endpoint string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE agent_sessions
		SET chimera_session_id = NULL, chimera_endpoint = NULL, last_event_id = NULL
		WHERE id = ? AND status = 'running'
			AND chimera_session_id = ? AND chimera_endpoint = ?`,
		agentSessionID, chimeraSessionID, endpoint)
	if err != nil {
		return false, err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return updated == 1, nil
}

// UpdateChimeraLastEventID stores the latest SSE event ID consumed for this
// agent session, enabling gap-free replay on reconnect.
func (s *Store) UpdateChimeraLastEventID(ctx context.Context, taskID, eventID string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE agent_sessions SET last_event_id = ?
		WHERE task_id = ? AND slot = 'main' AND status = 'running'`, eventID, taskID)
	return err
}

// KeepAgentSessionOnTmux clears a running agent's native binding, as
// ClearChimeraDiscoveryForSession does, and marks it as switched to its
// terminal on purpose (native_off), so a restart does not bind it again.
func (s *Store) KeepAgentSessionOnTmux(ctx context.Context, agentSessionID int, chimeraSessionID, endpoint string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE agent_sessions
		SET chimera_session_id = NULL, chimera_endpoint = NULL, last_event_id = NULL, native_off = 1
		WHERE id = ? AND status = 'running'
			AND chimera_session_id = ? AND chimera_endpoint = ?`,
		agentSessionID, chimeraSessionID, endpoint)
	if err != nil {
		return false, err
	}
	updated, err := result.RowsAffected()
	return updated == 1, err
}

// AgentSessionInterrupted is the status of a session whose agent was running
// when Legato last stopped and whose tmux session was gone when it started
// again: a crash, not an ending. It stays listed until it is resumed,
// replaced or dismissed.
const AgentSessionInterrupted = "interrupted"

// ListInterruptedAgentSessions returns the interrupted sessions, newest first.
func (s *Store) ListInterruptedAgentSessions(ctx context.Context) ([]AgentSession, error) {
	var sessions []AgentSession
	err := s.db.SelectContext(ctx, &sessions,
		agentSessionSelect+" WHERE a.status = 'interrupted' ORDER BY a.started_at DESC, a.id DESC")
	return sessions, err
}

// GetInterruptedAgentSession returns the interrupted session of the task's
// main slot.
func (s *Store) GetInterruptedAgentSession(ctx context.Context, taskID string) (*AgentSession, error) {
	var a AgentSession
	err := s.db.GetContext(ctx, &a,
		agentSessionSelect+" WHERE a.task_id = ? AND a.slot = 'main' AND a.status = 'interrupted' ORDER BY a.id DESC LIMIT 1", taskID)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("interrupted agent of task %s: %w", taskID, ErrNotFound)
	}
	return &a, err
}

// EndInterruptedAgentSession marks the interrupted sessions of one of the
// task's slots as ended.
func (s *Store) EndInterruptedAgentSession(ctx context.Context, taskID, slot string) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE agent_sessions SET status = 'dead' WHERE task_id = ? AND slot = ? AND status = 'interrupted'`, taskID, slotOrMain(slot))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("interrupted agent of task %s: %w", taskID, ErrNotFound)
	}
	return err
}

// SetAgentHookState sets one running session's activity and background jobs
// together, and marks where its state comes from (HookSourcePlugin, HookSourceMod, or ""
// to leave the mark as it is).
func (s *Store) SetAgentHookState(ctx context.Context, id int, activity string, jobs BackgroundJobs, source string) error {
	return agentStateResult(s.db.ExecContext(ctx, `
		UPDATE agent_sessions SET activity = ?, `+activityChanged+`, background_jobs = ?,
			turn_ended_at = CASE WHEN activity IN ('working', 'waiting') AND ? NOT IN ('working', 'waiting') THEN ? ELSE turn_ended_at END,
			hook_source = CASE WHEN ? = '' THEN hook_source ELSE ? END
		WHERE id = ? AND status = 'running' AND (hook_source <> 'mod' OR ? = 'mod')`,
		activity, activity, activityNow(), jobs, activity, time.Now().UTC().Format(pendingStopTime), source, source, id, source))
}

// SetChimeraHookState atomically saves activity, active jobs, child lifecycle
// evidence and background shells from the same ordered mod record.
func (s *Store) SetChimeraHookState(ctx context.Context, id int, activity string, jobs BackgroundJobs, children string, shells BackgroundShells) error {
	return agentStateResult(s.db.ExecContext(ctx, `
		UPDATE agent_sessions SET activity = ?, `+activityChanged+`, background_jobs = ?, chimera_subagents = ?, background_shells = ?, hook_source = 'mod'
		WHERE id = ? AND status = 'running'`, activity, activity, activityNow(), jobs, children, shells, id))
}

// SetAgentHeldMessages keeps how many messages wait in a running session that
// was stopped from its terminal, and says whether that changed.
func (s *Store) SetAgentHeldMessages(ctx context.Context, id, held int) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE agent_sessions SET held_messages = ?1 WHERE id = ?2 AND status = 'running' AND held_messages <> ?1`, held, id)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

// agentToolEvery is how often a session's tool calls are written, at most.
const agentToolEvery = 30 * time.Second

// RecordAgentTool keeps that a running session called a tool at at, and since
// when one runs (zero for none), for the progress clock (LEG-741). The call's
// time is written at most every 30 seconds; a start or an end always.
func (s *Store) RecordAgentTool(ctx context.Context, sessionID int, at, since time.Time) error {
	running := ""
	if !since.IsZero() {
		running = since.UTC().Format(time.RFC3339)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE agent_sessions SET last_tool_at = MAX(last_tool_at, ?1), tool_since = ?2
		WHERE id = ?3 AND status = 'running' AND (tool_since <> ?2 OR last_tool_at < ?4)`,
		at.UTC().Format(time.RFC3339), running, sessionID, at.Add(-agentToolEvery).UTC().Format(time.RFC3339))
	return err
}

// TouchAgentTool is RecordAgentTool of a caller that does not know which calls
// run.
func (s *Store) TouchAgentTool(ctx context.Context, sessionID int, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agent_sessions SET last_tool_at = ?1 WHERE id = ?2 AND status = 'running' AND last_tool_at < ?3`,
		at.UTC().Format(time.RFC3339), sessionID, at.Add(-agentToolEvery).UTC().Format(time.RFC3339))
	return err
}
