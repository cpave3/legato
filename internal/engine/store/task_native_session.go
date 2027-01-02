package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// SlotMain is a task's main agent slot: the author's, and any session the
// person starts. Named slots (a reviewer's) are started by Legato only.
const SlotMain = "main"

// TaskNativeSession is the latest observed provider conversation of a task's
// agent slot. Ownership survives removal of the owning agent session and its
// live bindings. A Chimera record holds its selector only.
type TaskNativeSession struct {
	TaskID            string    `db:"task_id"`
	Slot              string    `db:"slot"`
	AgentKind         string    `db:"agent_kind"`
	ProviderSessionID string    `db:"provider_session_id"`
	CWD               string    `db:"cwd"`
	StorageDir        string    `db:"storage_dir"`
	AgentSessionID    int       `db:"agent_session_id"`
	ExecutionID       string    `db:"execution_id"`
	UpdatedAt         time.Time `db:"updated_at"`
}

// GetTaskNativeSession returns the main slot's conversation, nil, nil when
// none has been recorded.
func (s *Store) GetTaskNativeSession(ctx context.Context, taskID, agentKind string) (*TaskNativeSession, error) {
	return s.GetTaskNativeSessionInSlot(ctx, taskID, SlotMain, agentKind)
}

// GetTaskNativeSessionInSlot returns a slot's conversation, nil, nil when
// none has been recorded.
func (s *Store) GetTaskNativeSessionInSlot(ctx context.Context, taskID, slot, agentKind string) (*TaskNativeSession, error) {
	var session TaskNativeSession
	if err := s.db.GetContext(ctx, &session, `SELECT * FROM task_native_sessions WHERE task_id = ? AND slot = ? AND agent_kind = ?`, taskID, slotOrMain(slot), agentKind); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &session, nil
}

// NewestTaskNativeSessionInSlot returns the slot's newest saved conversation.
// Equal timestamps are ordered by owning session, then provider kind.
func (s *Store) NewestTaskNativeSessionInSlot(ctx context.Context, taskID, slot string) (*TaskNativeSession, error) {
	var session TaskNativeSession
	err := s.db.GetContext(ctx, &session, `SELECT * FROM task_native_sessions WHERE task_id = ? AND slot = ? ORDER BY updated_at DESC, agent_session_id DESC, agent_kind ASC LIMIT 1`, taskID, slotOrMain(slot))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &session, nil
}

// ListTaskNativeSessions returns the main slot's saved conversations, the
// ones the task resumes, ordered by provider kind.
func (s *Store) ListTaskNativeSessions(ctx context.Context, taskID string) ([]TaskNativeSession, error) {
	sessions := make([]TaskNativeSession, 0)
	err := s.db.SelectContext(ctx, &sessions, `SELECT * FROM task_native_sessions WHERE task_id = ? AND slot = 'main' ORDER BY agent_kind`, taskID)
	return sessions, err
}

// TaskChimeraSessionID is the main slot's Chimera session, "" when none.
func (s *Store) TaskChimeraSessionID(ctx context.Context, taskID string) (string, error) {
	saved, err := s.GetTaskNativeSession(ctx, taskID, "chimera")
	if err != nil || saved == nil {
		return "", err
	}
	return saved.ProviderSessionID, nil
}

// SetChimeraResumeInSlot records the Chimera session a slot resumes, and an
// empty one forgets it. Legacy hooks have no directory/owner to check; they
// cannot replace a selector while the slot's current session is mod-owned.
func (s *Store) SetChimeraResumeInSlot(ctx context.Context, taskID, slot, sessionID string) error {
	const legacyOwnsSelector = `COALESCE((SELECT hook_source FROM agent_sessions
		WHERE task_id = ? AND slot = ? AND status = 'running' ORDER BY id DESC LIMIT 1), '') <> 'mod'`
	var exists int
	if err := s.db.GetContext(ctx, &exists, `SELECT COUNT(*) FROM tasks WHERE id = ?`, taskID); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	if strings.TrimSpace(sessionID) == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM task_native_sessions WHERE task_id = ? AND slot = ? AND agent_kind = 'chimera' AND `+legacyOwnsSelector,
			taskID, slotOrMain(slot), taskID, slotOrMain(slot))
		return err
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO task_native_sessions (task_id, slot, agent_kind, provider_session_id, updated_at)
		SELECT ?, ?, 'chimera', ?, ? WHERE `+legacyOwnsSelector+`
		ON CONFLICT(task_id, slot, agent_kind) DO UPDATE SET
			provider_session_id = excluded.provider_session_id, updated_at = excluded.updated_at`,
		taskID, slotOrMain(slot), sessionID, formatExecutionTime(time.Now()), taskID, slotOrMain(slot))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	// The run is the slot's live execution, when it has one.
	var executionID string
	if err := tx.GetContext(ctx, &executionID, `SELECT COALESCE((SELECT e.id FROM agent_sessions a
		JOIN executions e ON e.agent_session_id = a.id
		WHERE a.task_id = ? AND a.slot = ? AND a.status = 'running' AND e.status = 'running'
		ORDER BY a.id DESC LIMIT 1), '')`, taskID, slotOrMain(slot)); err != nil {
		return err
	}
	if err := recordConversation(ctx, tx, conversationIdentity{
		agentKind: "chimera", providerSessionID: sessionID,
		taskID: taskID, slot: slot, executionID: executionID,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

func slotOrMain(slot string) string {
	if slot == "" {
		return SlotMain
	}
	return slot
}

// OwnsTaskConversation reports whether RecordTaskNativeSession would accept
// this agent session and execution as the owner of the task's conversation
// now. A native bridge asks it before it saves an identity, so an agent
// whose conversation is not its task's (a child, a swarm worker, one
// attributed to another task or to none, one with no execution) is never
// refused for saving one, which would end its native panel (LEG-539).
func (s *Store) OwnsTaskConversation(ctx context.Context, taskID string, agentSessionID int, executionID, agentKind string) (bool, error) {
	return ownsTaskConversation(ctx, s.db, taskID, agentSessionID, executionID, agentKind)
}

// ownsTaskConversation is the one ownership rule of a task's conversation:
// the newest session row of its slot (started_at, then ID), still running,
// top level (or the conductor of its own task), with its exact running
// execution attributed to and run for the task.
func ownsTaskConversation(ctx context.Context, q sqlx.QueryerContext, taskID string, agentSessionID int, executionID, agentKind string) (bool, error) {
	var owns bool
	err := sqlx.GetContext(ctx, q, &owns, `SELECT EXISTS (
		SELECT 1 FROM agent_sessions a
		JOIN tasks t ON t.id = a.task_id
		JOIN executions e ON e.agent_session_id = a.id
		WHERE t.id = ?
			AND a.id = ? AND a.status = 'running' AND a.agent_kind = ?
			AND a.id = (SELECT id FROM agent_sessions WHERE task_id = t.id AND slot = a.slot ORDER BY started_at DESC, id DESC LIMIT 1)
			AND (COALESCE(a.parent_task_id, '') = '' OR (a.role = 'conductor' AND a.parent_task_id = t.id))
			AND COALESCE(a.subtask_id, '') = ''
			AND a.role != 'worker'
			AND e.id = ? AND e.status = 'running' AND e.agent_kind = a.agent_kind
			AND e.task_id = t.id AND e.execution_task_id = t.id
			AND e.kind != 'swarm_worker' AND e.role != 'worker'
			AND COALESCE(e.swarm_subtask_id, '') = ''
	)`, taskID, agentSessionID, agentKind, executionID)
	return owns, err
}

// RecordTaskNativeSession atomically checks ownership and records a conversation.
// The owner must be the newest session row (started_at, then ID), still running
// with its exact running execution. A newer stopped row also invalidates it.
// ErrConflict identifies a stale, mismatched, or child owner. An ephemeral
// task keeps its conversation too, so reloading its agent can resume it. Invalid
// input returns a descriptive error. An identical record returns false, nil and
// leaves UpdatedAt unchanged; ownership changes count as record changes.
func (s *Store) RecordTaskNativeSession(ctx context.Context, taskID string, agentSessionID int, executionID, agentKind, providerSessionID, cwd, storageDir string) (bool, error) {
	if agentKind != "claude-code" && agentKind != "codex" && agentKind != "chimera" && agentKind != "antigravity" && agentKind != "pi" && agentKind != "quaver" {
		return false, fmt.Errorf("unsupported native session agent kind %q", agentKind)
	}
	if strings.TrimSpace(taskID) == "" || agentSessionID <= 0 || strings.TrimSpace(executionID) == "" || strings.TrimSpace(providerSessionID) == "" || strings.TrimSpace(cwd) == "" {
		return false, fmt.Errorf("native session requires task ID, agent session ID, execution ID, provider session ID, and cwd")
	}
	// Chimera accepts a caller-chosen conversation ID; its fresh launches use
	// the task ID. Claude Code and Codex bindings use it only as a proxy ID.
	if providerSessionID == taskID && agentKind != "chimera" {
		return false, fmt.Errorf("native provider session ID must be the actual conversation ID, not task ID %q", taskID)
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	// The record belongs to the slot of the session that saves it.
	var slot string
	if err := tx.GetContext(ctx, &slot, `SELECT slot FROM agent_sessions WHERE id = ?`, agentSessionID); err != nil && err != sql.ErrNoRows {
		return false, err
	}
	owns, err := ownsTaskConversation(ctx, tx, taskID, agentSessionID, executionID, agentKind)
	if err != nil {
		return false, err
	}
	if !owns {
		return false, fmt.Errorf("record native session for task %q: session %d / execution %q / kind %q is not the latest running top-level owner of a persistent task: %w", taskID, agentSessionID, executionID, agentKind, ErrConflict)
	}
	identity, err := executionAccount(ctx, tx, executionID)
	if err != nil {
		return false, err
	}
	if identity != nil && (agentKind != "claude-code" || filepath.Clean(storageDir) != identity.ConfigDir) {
		return false, fmt.Errorf("native session storage conflicts with the execution's selected account: %w", ErrConflict)
	}

	result, err := tx.ExecContext(ctx, `
		INSERT INTO task_native_sessions (task_id, slot, agent_kind, provider_session_id, cwd, storage_dir, agent_session_id, execution_id, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id, slot, agent_kind) DO UPDATE SET
			provider_session_id = excluded.provider_session_id, cwd = excluded.cwd,
			storage_dir = excluded.storage_dir,
			agent_session_id = excluded.agent_session_id, execution_id = excluded.execution_id,
			updated_at = excluded.updated_at
		WHERE task_native_sessions.provider_session_id != excluded.provider_session_id
			OR task_native_sessions.cwd != excluded.cwd
			OR task_native_sessions.storage_dir != excluded.storage_dir
			OR task_native_sessions.agent_session_id != excluded.agent_session_id
			OR task_native_sessions.execution_id != excluded.execution_id`,
		taskID, slotOrMain(slot), agentKind, providerSessionID, cwd, storageDir, agentSessionID, executionID, formatExecutionTime(time.Now()))
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if err := recordConversation(ctx, tx, conversationIdentity{
		agentKind: agentKind, providerSessionID: providerSessionID, storageDir: storageDir,
		taskID: taskID, slot: slot, cwd: cwd, executionID: executionID,
	}); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return rows != 0, nil
}
