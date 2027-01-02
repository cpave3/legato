package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// Sources of an agent's tool calls (agent_tool_calls.source, and a capture
// record's source).
const (
	ToolCallSourceNative     = "native"
	ToolCallSourceTranscript = "transcript"
)

// Outcomes of a tool call.
const (
	ToolCallOK      = "ok"
	ToolCallError   = "error"
	ToolCallRunning = "running"
	ToolCallUnknown = "unknown"
)

// States of an execution's tool-call capture, and the reasons that go with
// them.
const (
	ToolCaptureCaptured    = "captured"
	ToolCapturePartial     = "partial"
	ToolCaptureNotCaptured = "not_captured"

	// ToolCaptureNoCapability: the execution's adapter does not report the
	// ToolCallStream capability.
	ToolCaptureNoCapability = "no_capability"
	// ToolCaptureNotAttached: the adapter reports it, but no stream of the
	// execution has been followed yet.
	ToolCaptureNotAttached = "not_attached"
	// ToolCaptureRingOverflow: events were lost between two the capture
	// read, as the stream's replay ring had let them go.
	ToolCaptureRingOverflow = "ring_overflow"
	// ToolCaptureUnreadableLines: a transcript the calls were imported from
	// held lines that could not be read (LEG-907).
	ToolCaptureUnreadableLines = "unreadable_lines"
)

// ErrNativeToolCapture: the execution's calls are captured from its native
// stream, which an import never replaces.
var ErrNativeToolCapture = errors.New("the execution's tool calls are captured from its native stream")

// AgentToolCall is one tool call of an execution (LEG-906). Its arguments
// are never kept: only their hash and size.
type AgentToolCall struct {
	ExecutionID string `db:"execution_id"`
	CallID      string `db:"call_id"`
	// RawName is the name as the agent tool gave it; Name the normalized
	// one; MCPServer the MCP server of an MCP tool.
	RawName   string `db:"raw_name"`
	Name      string `db:"name"`
	MCPServer string `db:"mcp_server"`
	// Subagent is the sub-agent that made the call, "" for the agent.
	Subagent  string  `db:"subagent"`
	StartedMs *int64  `db:"started_ms"`
	EndedMs   *int64  `db:"ended_ms"`
	Outcome   string  `db:"outcome"`
	ArgsHash  *string `db:"args_hash"`
	ArgsSize  *int64  `db:"args_size"`
	// Path is the file of a file tool, nil for any other tool.
	Path       *string `db:"path"`
	Source     string  `db:"source"`
	RecordedMs int64   `db:"recorded_ms"`
}

// ToolCapture is an execution's tool-call capture record: whether its calls
// are captured, from which source and since when, or why not.
type ToolCapture struct {
	ExecutionID  string `db:"execution_id"`
	State        string `db:"state"`
	Reason       string `db:"reason"`
	Source       string `db:"source"`
	BeganMs      *int64 `db:"began_ms"`
	FirstEventID string `db:"first_event_id"`
	LastEventID  string `db:"last_event_id"`
	// PrunedMs is set once calls started before it were pruned.
	PrunedMs  *int64 `db:"pruned_ms"`
	UpdatedMs int64  `db:"updated_ms"`
}

// RecordToolCapture writes an execution's capture record as it starts:
// not_captured until a stream of it is followed (not_attached), or for
// good when its adapter cannot report tool calls (no_capability). A record
// that exists is left alone.
func (s *Store) RecordToolCapture(ctx context.Context, executionID string, capable bool) error {
	reason := ToolCaptureNoCapability
	if capable {
		reason = ToolCaptureNotAttached
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_tool_captures (execution_id, state, reason, updated_ms)
		VALUES (?, ?, ?, ?) ON CONFLICT (execution_id) DO NOTHING`,
		executionID, ToolCaptureNotCaptured, reason, time.Now().UnixMilli())
	return err
}

// GetToolCapture returns an execution's capture record, ErrNotFound for an
// execution that has none (one from before capture, or not an agent's).
func (s *Store) GetToolCapture(ctx context.Context, executionID string) (*ToolCapture, error) {
	var capture ToolCapture
	err := s.db.GetContext(ctx, &capture, `SELECT * FROM agent_tool_captures WHERE execution_id = ?`, executionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &capture, nil
}

// BeginToolCapture marks a capture begun from source at began, unless it
// began already. Only an execution recorded as capable (not_attached) can
// begin; it reports whether the capture is on (begun now or before).
func (s *Store) BeginToolCapture(ctx context.Context, executionID, source string, began time.Time) (bool, error) {
	_, err := s.db.ExecContext(ctx, `UPDATE agent_tool_captures
		SET state = ?, reason = '', source = ?, began_ms = ?, updated_ms = ?
		WHERE execution_id = ? AND state = ? AND reason = ?`,
		ToolCaptureCaptured, source, began.UnixMilli(), time.Now().UnixMilli(),
		executionID, ToolCaptureNotCaptured, ToolCaptureNotAttached)
	if err != nil {
		return false, err
	}
	capture, err := s.GetToolCapture(ctx, executionID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return capture.BeganMs != nil, nil
}

// MarkToolCapturePartial marks a begun capture partial for reason. A capture
// once partial stays so: what it missed is not read again.
func (s *Store) MarkToolCapturePartial(ctx context.Context, executionID, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agent_tool_captures SET state = ?, reason = ?, updated_ms = ?
		WHERE execution_id = ? AND state = ?`,
		ToolCapturePartial, reason, time.Now().UnixMilli(), executionID, ToolCaptureCaptured)
	return err
}

// NoteToolCaptureEvent records the first event a begun capture read; a
// later one leaves it be.
func (s *Store) NoteToolCaptureEvent(ctx context.Context, executionID, eventID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agent_tool_captures SET first_event_id = ?, updated_ms = ?
		WHERE execution_id = ? AND began_ms IS NOT NULL AND first_event_id = ''`,
		eventID, time.Now().UnixMilli(), executionID)
	return err
}

// RecordToolCallEvent writes the call one event of a begun capture told of
// and, in the same transaction, makes that event the capture's cursor (where
// a reattach replays from), so the two never disagree.
func (s *Store) RecordToolCallEvent(ctx context.Context, call AgentToolCall, eventID string) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertToolCall(ctx, tx, call, time.Now().UnixMilli()); err != nil {
		return err
	}
	if eventID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE agent_tool_captures
			SET first_event_id = CASE WHEN first_event_id = '' THEN ? ELSE first_event_id END,
				last_event_id = ?, updated_ms = ?
			WHERE execution_id = ? AND began_ms IS NOT NULL`,
			eventID, eventID, time.Now().UnixMilli(), call.ExecutionID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpsertToolCalls writes calls, each unique on its execution and call ID.
// Writing a call again only fills in what is not known yet: its names, its
// start, its arguments, its end and outcome once it ended. A settled outcome
// (ok, error) is never undone, and a row's source never changes.
func (s *Store) UpsertToolCalls(ctx context.Context, calls []AgentToolCall) error {
	if len(calls) == 0 {
		return nil
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	for _, call := range calls {
		if err := upsertToolCall(ctx, tx, call, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func upsertToolCall(ctx context.Context, tx *sqlx.Tx, call AgentToolCall, now int64) error {
	if call.Outcome == "" {
		call.Outcome = ToolCallRunning
	}
	if call.Source == "" {
		call.Source = ToolCallSourceNative
	}
	call.RecordedMs = now
	_, err := tx.NamedExecContext(ctx, `INSERT INTO agent_tool_calls
		(execution_id, call_id, raw_name, name, mcp_server, subagent, started_ms, ended_ms, outcome, args_hash, args_size, path, source, recorded_ms)
		VALUES (:execution_id, :call_id, :raw_name, :name, :mcp_server, :subagent, :started_ms, :ended_ms, :outcome, :args_hash, :args_size, :path, :source, :recorded_ms)
		ON CONFLICT (execution_id, call_id) DO UPDATE SET
			raw_name = CASE WHEN agent_tool_calls.raw_name = '' THEN excluded.raw_name ELSE agent_tool_calls.raw_name END,
			name = CASE WHEN agent_tool_calls.name = '' THEN excluded.name ELSE agent_tool_calls.name END,
			mcp_server = CASE WHEN agent_tool_calls.name = '' THEN excluded.mcp_server ELSE agent_tool_calls.mcp_server END,
			subagent = CASE WHEN agent_tool_calls.subagent = '' THEN excluded.subagent ELSE agent_tool_calls.subagent END,
			started_ms = COALESCE(agent_tool_calls.started_ms, excluded.started_ms),
			ended_ms = COALESCE(agent_tool_calls.ended_ms, excluded.ended_ms),
			outcome = CASE WHEN agent_tool_calls.outcome IN ('ok', 'error') OR excluded.outcome = 'running'
				THEN agent_tool_calls.outcome ELSE excluded.outcome END,
			args_hash = COALESCE(agent_tool_calls.args_hash, excluded.args_hash),
			args_size = COALESCE(agent_tool_calls.args_size, excluded.args_size),
			path = COALESCE(agent_tool_calls.path, excluded.path)`, call)
	return err
}

// ImportTranscriptToolCalls writes the calls of an execution read from its
// transcripts (source transcript, LEG-907) and its capture record (captured,
// or partial for reason; began when the transcript does), in one
// transaction. An execution whose capture began from any other source is
// refused with ErrNativeToolCapture, and none of its rows is touched. Calls
// written before only have what is not known yet filled in, and a record
// that says the same is not written again, so importing twice changes
// nothing. added is how many calls are new.
func (s *Store) ImportTranscriptToolCalls(ctx context.Context, executionID string, calls []AgentToolCall, began time.Time, reason string) (added int, err error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var source sql.NullString
	err = tx.GetContext(ctx, &source, `SELECT source FROM agent_tool_captures WHERE execution_id = ? AND began_ms IS NOT NULL`, executionID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err == nil && source.String != ToolCallSourceTranscript {
		return 0, ErrNativeToolCapture
	}
	var native int
	if err := tx.GetContext(ctx, &native, `SELECT COUNT(*) FROM agent_tool_calls WHERE execution_id = ? AND source <> ?`, executionID, ToolCallSourceTranscript); err != nil {
		return 0, err
	}
	if native > 0 {
		return 0, ErrNativeToolCapture
	}
	var before int
	if err := tx.GetContext(ctx, &before, `SELECT COUNT(*) FROM agent_tool_calls WHERE execution_id = ?`, executionID); err != nil {
		return 0, err
	}
	now := time.Now().UnixMilli()
	for _, call := range calls {
		call.ExecutionID, call.Source = executionID, ToolCallSourceTranscript
		if err := upsertToolCall(ctx, tx, call, now); err != nil {
			return 0, err
		}
	}
	var after int
	if err := tx.GetContext(ctx, &after, `SELECT COUNT(*) FROM agent_tool_calls WHERE execution_id = ?`, executionID); err != nil {
		return 0, err
	}
	state := ToolCaptureCaptured
	if reason != "" {
		state = ToolCapturePartial
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO agent_tool_captures (execution_id, state, reason, source, began_ms, updated_ms)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (execution_id) DO UPDATE SET state = excluded.state, reason = excluded.reason, source = excluded.source,
			began_ms = excluded.began_ms, updated_ms = excluded.updated_ms
		WHERE agent_tool_captures.state IS NOT excluded.state OR agent_tool_captures.reason IS NOT excluded.reason
			OR agent_tool_captures.source IS NOT excluded.source OR agent_tool_captures.began_ms IS NOT excluded.began_ms`,
		executionID, state, reason, ToolCallSourceTranscript, began.UnixMilli(), now); err != nil {
		return 0, err
	}
	return after - before, tx.Commit()
}

// ErrAmbiguousToolCall means a call ID was recorded for more than one
// execution of the same task and slot, so it names no one execution.
var ErrAmbiguousToolCall = errors.New("tool call recorded for more than one execution")

// GetToolCallExecution returns the execution and sandboxed flag of the
// session a recorded tool call belongs to, for one task and slot. found
// is false when the call was not captured (no native stream reported it,
// or none was followed); ErrAmbiguousToolCall when one call ID names
// more than one execution. It reads only what was captured: execution,
// slot and sandbox flag, never the call's arguments.
func (s *Store) GetToolCallExecution(ctx context.Context, taskID, slot, callID string) (executionID string, sandboxed bool, found bool, err error) {
	var rows []struct {
		ExecutionID string `db:"execution_id"`
		Sandboxed   bool   `db:"sandboxed"`
	}
	err = s.db.SelectContext(ctx, &rows, `SELECT DISTINCT e.id AS execution_id, a.sandboxed
		FROM agent_tool_calls c
		JOIN executions e ON e.id = c.execution_id
		JOIN agent_sessions a ON a.id = e.agent_session_id
		WHERE c.call_id = ? AND a.task_id = ? AND a.slot = ?`, callID, taskID, slotOrMain(slot))
	if err != nil {
		return "", false, false, err
	}
	if len(rows) == 0 {
		return "", false, false, nil
	}
	if len(rows) > 1 {
		return "", false, false, ErrAmbiguousToolCall
	}
	return rows[0].ExecutionID, rows[0].Sandboxed, true, nil
}

// ListToolCalls returns an execution's tool calls, in the order they started.
func (s *Store) ListToolCalls(ctx context.Context, executionID string) ([]AgentToolCall, error) {
	var calls []AgentToolCall
	err := s.db.SelectContext(ctx, &calls, `SELECT * FROM agent_tool_calls WHERE execution_id = ?
		ORDER BY COALESCE(started_ms, recorded_ms), recorded_ms, call_id`, executionID)
	return calls, err
}

// pruneToolCalls deletes the tool calls that started before cutoff (in
// milliseconds) and marks their executions' capture records pruned. It runs
// in PruneUsage's transaction: tool calls follow usage.retention.event_days.
func pruneToolCalls(ctx context.Context, tx *sqlx.Tx, cutoff int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE agent_tool_captures SET pruned_ms = ?, updated_ms = ?
		WHERE execution_id IN (SELECT DISTINCT execution_id FROM agent_tool_calls WHERE COALESCE(started_ms, recorded_ms) < ?)`,
		cutoff, time.Now().UnixMilli(), cutoff); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM agent_tool_calls WHERE COALESCE(started_ms, recorded_ms) < ?`, cutoff)
	return err
}
