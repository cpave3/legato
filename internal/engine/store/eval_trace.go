package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// The reads a run's trace is built from (LEG-909, spec LEG-905). Each reads
// one owner's facts inside a step attempt's window; none is a copy. Times are
// compared as milliseconds since the epoch, whatever form the owner keeps
// them in (julianday reads them all).

// msOf is a time column as milliseconds since the epoch.
func msOf(column string) string {
	return `CAST(ROUND((julianday(` + column + `) - 2440587.5) * 86400000.0) AS INTEGER)`
}

// AttemptExecution is the execution of a step attempt's agent: the one the
// attempt started, else the one of the agent session it bound (a reused or
// kept agent). ErrNotFound when it has neither.
func (s *Store) AttemptExecution(ctx context.Context, attemptID string, agentSessionID *int) (*Execution, error) {
	var id string
	err := s.db.GetContext(ctx, &id, `SELECT id FROM executions WHERE workflow_attempt_id = ?`, attemptID)
	if errors.Is(err, sql.ErrNoRows) && agentSessionID != nil {
		err = s.db.GetContext(ctx, &id, `SELECT id FROM executions WHERE agent_session_id = ?`, *agentSessionID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetExecution(ctx, id)
}

// ExecutionActivityIn is the time an execution spent in each activity state
// (working, waiting, error) inside [fromMS, toMS), in milliseconds, each span
// clipped to the execution's end; an open span runs to now. reported says
// whether the execution has any activity span at all.
func (s *Store) ExecutionActivityIn(ctx context.Context, executionID string, fromMS, toMS int64) (ms map[string]int64, reported bool, err error) {
	if err := s.db.GetContext(ctx, &reported, `SELECT EXISTS (SELECT 1 FROM execution_activity WHERE execution_id = ?)`, executionID); err != nil {
		return nil, false, err
	}
	now := time.Now().UnixMilli()
	var rows []struct {
		State string `db:"state"`
		MS    int64  `db:"ms"`
	}
	if err := s.db.SelectContext(ctx, &rows, `SELECT state, COALESCE(SUM(MAX(0, MIN(end_ms, ?) - MAX(start_ms, ?))), 0) AS ms FROM (
			SELECT a.state, `+msOf("a.started_at")+` AS start_ms,
				MIN(COALESCE(`+msOf("a.ended_at")+`, ?), COALESCE(`+msOf("e.ended_at")+`, ?)) AS end_ms
			FROM execution_activity a JOIN executions e ON e.id = a.execution_id WHERE a.execution_id = ?)
		GROUP BY state`, toMS, fromMS, now, now, executionID); err != nil {
		return nil, false, err
	}
	ms = map[string]int64{}
	for _, row := range rows {
		ms[row.State] = row.MS
	}
	return ms, reported, nil
}

// ModelUsage is the usage of one model: its requests (those with no price
// among them), tokens and cost.
type ModelUsage struct {
	Model            string `db:"model"`
	Requests         int64  `db:"requests"`
	Unpriced         int64  `db:"unpriced"`
	InputTokens      int64  `db:"input_tokens"`
	OutputTokens     int64  `db:"output_tokens"`
	CacheReadTokens  int64  `db:"cache_read_tokens"`
	CacheWriteTokens int64  `db:"cache_write_tokens"`
	CostMicroUSD     int64  `db:"cost_microusd"`
}

// UsageOfExecutionIn is an execution's usage events inside [fromMS, toMS),
// by model.
func (s *Store) UsageOfExecutionIn(ctx context.Context, executionID string, fromMS, toMS int64) ([]ModelUsage, error) {
	var rows []ModelUsage
	err := s.db.SelectContext(ctx, &rows, `SELECT model, COUNT(*) AS requests, SUM(cost_microusd IS NULL) AS unpriced,
			SUM(input_tokens) AS input_tokens, SUM(output_tokens) AS output_tokens, SUM(cache_read_tokens) AS cache_read_tokens,
			SUM(cache_write_tokens) AS cache_write_tokens, COALESCE(SUM(cost_microusd), 0) AS cost_microusd
		FROM usage_events WHERE execution_id = ? AND at_ms >= ? AND at_ms < ? GROUP BY model ORDER BY model`, executionID, fromMS, toMS)
	return rows, err
}

// UsageRollupsOfAttempt is the daily rollups of an execution's spans of a
// step attempt (usage past the event retention), by model. An attempt whose
// reviewer was briefed again has spans of several executions; each reads
// only its own.
func (s *Store) UsageRollupsOfAttempt(ctx context.Context, attemptID, executionID string) ([]ModelUsage, error) {
	var rows []ModelUsage
	err := s.db.SelectContext(ctx, &rows, `SELECT r.model, SUM(r.requests) AS requests, SUM(r.unpriced) AS unpriced,
			SUM(r.input_tokens) AS input_tokens, SUM(r.output_tokens) AS output_tokens, SUM(r.cache_read_tokens) AS cache_read_tokens,
			SUM(r.cache_write_tokens) AS cache_write_tokens, SUM(r.cost_microusd) AS cost_microusd
		FROM usage_rollups r JOIN usage_spans sp ON sp.id = r.span_id WHERE sp.attempt_id = ? AND sp.execution_id = ? GROUP BY r.model ORDER BY r.model`, attemptID, executionID)
	return rows, err
}

// UsageReported says whether anything ever reported an execution's model
// requests: an event, a rollup of one of its spans, or a transcript noted
// for it.
func (s *Store) UsageReported(ctx context.Context, executionID string) (bool, error) {
	var reported bool
	err := s.db.GetContext(ctx, &reported, `SELECT EXISTS (SELECT 1 FROM usage_events WHERE execution_id = ?1)
		OR EXISTS (SELECT 1 FROM usage_rollups r JOIN usage_spans sp ON sp.id = r.span_id WHERE sp.execution_id = ?1)
		OR EXISTS (SELECT 1 FROM usage_transcript_runs WHERE execution_id = ?1)`, executionID)
	return reported, err
}

// CountApprovalsIn counts an execution's approval requests of a source made
// inside [fromMS, toMS).
func (s *Store) CountApprovalsIn(ctx context.Context, executionID, source string, fromMS, toMS int64) (int64, error) {
	return s.countIn(ctx, `SELECT COUNT(*) FROM approval_requests WHERE execution_id = ? AND source = ? AND `+msOf("created_at")+` >= ? AND `+msOf("created_at")+` < ?`,
		executionID, source, fromMS, toMS)
}

// CountCredentialAuditIn counts an execution's audit rows of an event inside
// [fromMS, toMS).
func (s *Store) CountCredentialAuditIn(ctx context.Context, executionID, event string, fromMS, toMS int64) (int64, error) {
	return s.countIn(ctx, `SELECT COUNT(*) FROM credential_audit WHERE execution_id = ? AND event = ? AND `+msOf("at")+` >= ? AND `+msOf("at")+` < ?`,
		executionID, event, fromMS, toMS)
}

// ManagedHookRunsIn counts an execution's managed hook runs with an outcome
// inside [fromMS, toMS); reported says whether any run of it was ever
// recorded (its runner reported, the canary at least).
func (s *Store) ManagedHookRunsIn(ctx context.Context, executionID, outcome string, fromMS, toMS int64) (count int64, reported bool, err error) {
	if err := s.db.GetContext(ctx, &reported, `SELECT EXISTS (SELECT 1 FROM managed_hook_runs WHERE execution_id = ?)
		OR EXISTS (SELECT 1 FROM managed_hook_reports WHERE execution_id = ?)`, executionID, executionID); err != nil {
		return 0, false, err
	}
	count, err = s.countIn(ctx, `SELECT COUNT(*) FROM managed_hook_runs WHERE execution_id = ? AND outcome = ? AND `+msOf("recorded_at")+` >= ? AND `+msOf("recorded_at")+` < ?`,
		executionID, outcome, fromMS, toMS)
	return count, reported, err
}

// CountPlanRevisionsIn counts the plan revisions an execution's agent
// submitted inside [fromMS, toMS).
func (s *Store) CountPlanRevisionsIn(ctx context.Context, executionID string, fromMS, toMS int64) (int64, error) {
	return s.countIn(ctx, `SELECT COUNT(*) FROM plan_revisions WHERE execution_id = ? AND `+msOf("created_at")+` >= ? AND `+msOf("created_at")+` < ?`,
		executionID, fromMS, toMS)
}

// WorkFollowed says whether the state engine ever worked out a card's state:
// it has a work item, or a line in the log of states.
func (s *Store) WorkFollowed(ctx context.Context, taskID string) (bool, error) {
	var followed bool
	err := s.db.GetContext(ctx, &followed, `SELECT EXISTS (SELECT 1 FROM work_items WHERE task_id = ?1) OR EXISTS (SELECT 1 FROM work_state_log WHERE task_id = ?1)`, taskID)
	return followed, err
}

// CountWorkEntriesIn counts the times a card's work item went into one of
// states from a state not among them, inside [fromMS, toMS).
func (s *Store) CountWorkEntriesIn(ctx context.Context, taskID string, states []string, fromMS, toMS int64) (int64, error) {
	if len(states) == 0 {
		return 0, nil
	}
	query, args, err := sqlx.In(`SELECT COUNT(*) FROM work_state_log WHERE task_id = ? AND decision = '' AND to_state IN (?) AND from_state NOT IN (?)
		AND `+msOf("at")+` >= ? AND `+msOf("at")+` < ?`, taskID, states, states, fromMS, toMS)
	if err != nil {
		return 0, err
	}
	return s.countIn(ctx, s.db.Rebind(query), args...)
}

// CountWorkStallActsIn counts a card's acts of a kind about its stalls
// (WorkStallTry, WorkStallNudge) inside [fromMS, toMS).
func (s *Store) CountWorkStallActsIn(ctx context.Context, taskID, kind string, fromMS, toMS int64) (int64, error) {
	return s.countIn(ctx, `SELECT COUNT(*) FROM work_stall_acts WHERE task_id = ? AND kind = ? AND `+msOf("at")+` >= ? AND `+msOf("at")+` < ?`,
		taskID, kind, fromMS, toMS)
}

func (s *Store) countIn(ctx context.Context, query string, args ...any) (int64, error) {
	var n int64
	err := s.db.GetContext(ctx, &n, query, args...)
	return n, err
}

// AttemptReviewer is a review pass's reviewer counted to a step attempt
// (LEG-1089): its execution, and when its first usage span of the attempt
// began.
type AttemptReviewer struct {
	ExecutionID string `db:"execution_id"`
	StartedMS   int64  `db:"started_ms"`
}

// ReviewersOfAttempt are the executions whose reviewer usage spans (role
// reviewer) a run's step attempt holds, the first begun first: a pass
// step's reviewer, which the review engine starts and the step does not.
func (s *Store) ReviewersOfAttempt(ctx context.Context, runID, attemptID string) ([]AttemptReviewer, error) {
	var out []AttemptReviewer
	err := s.db.SelectContext(ctx, &out, `SELECT execution_id, MIN(started_ms) AS started_ms FROM usage_spans
		WHERE run_id = ? AND attempt_id = ? AND role = ? AND execution_id <> ''
		GROUP BY execution_id ORDER BY started_ms, execution_id`, runID, attemptID, UsageRoleReviewer)
	return out, err
}

// TokensOfExecutionsIn are the tokens of the executions' usage events
// inside [fromMS, toMS), and whether any event was there: a reviewer's
// tokens for one review pass (LEG-1094). Usage past the event retention is
// not counted.
func (s *Store) TokensOfExecutionsIn(ctx context.Context, executionIDs []string, fromMS, toMS int64) (tokens int64, reported bool, err error) {
	if len(executionIDs) == 0 {
		return 0, false, nil
	}
	query, args, err := sqlx.In(`SELECT COUNT(*) AS n, COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), 0) AS tokens
		FROM usage_events WHERE execution_id IN (?) AND at_ms >= ? AND at_ms < ?`, executionIDs, fromMS, toMS)
	if err != nil {
		return 0, false, err
	}
	var row struct {
		N      int64 `db:"n"`
		Tokens int64 `db:"tokens"`
	}
	if err := s.db.GetContext(ctx, &row, s.db.Rebind(query), args...); err != nil {
		return 0, false, err
	}
	return row.Tokens, row.N > 0, nil
}
