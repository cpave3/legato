-- Quaver: its conversation is resumable and kept in the session history,
-- so the two tables that name agent tools take it. SQLite cannot change a CHECK,
-- so each table is made again with every row.
--
-- agent_conversation_runs is copied aside first: with foreign keys on,
-- dropping agent_conversations would delete its runs.

-- The resume records.
CREATE TABLE IF NOT EXISTS task_native_sessions_kinds (
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    slot TEXT NOT NULL DEFAULT 'main',
    agent_kind TEXT NOT NULL CHECK (agent_kind IN ('chimera', 'claude-code', 'codex', 'antigravity', 'pi', 'quaver')),
    provider_session_id TEXT NOT NULL CHECK (provider_session_id != ''),
    cwd TEXT NOT NULL DEFAULT '',
    storage_dir TEXT NOT NULL DEFAULT '',
    -- Ownership is historical: pruning agent_sessions must not remove resume IDs.
    agent_session_id INTEGER NOT NULL DEFAULT 0,
    execution_id TEXT NOT NULL DEFAULT '',
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (task_id, slot, agent_kind)
);
INSERT INTO task_native_sessions_kinds (task_id, slot, agent_kind, provider_session_id, cwd, storage_dir, agent_session_id, execution_id, updated_at)
    SELECT task_id, slot, agent_kind, provider_session_id, cwd, storage_dir, agent_session_id, execution_id, updated_at
    FROM task_native_sessions;
DROP TABLE task_native_sessions;
ALTER TABLE task_native_sessions_kinds RENAME TO task_native_sessions;

-- The session history.
CREATE TABLE IF NOT EXISTS agent_conversation_runs_saved AS SELECT * FROM agent_conversation_runs;
DROP TABLE agent_conversation_runs;

CREATE TABLE IF NOT EXISTS agent_conversations_kinds (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    agent_kind TEXT NOT NULL CHECK (agent_kind IN ('chimera', 'claude-code', 'codex', 'antigravity', 'pi', 'quaver')),
    provider_session_id TEXT NOT NULL CHECK (provider_session_id != ''),
    storage_dir TEXT NOT NULL DEFAULT '',
    -- No foreign key: deleting a task leaves its conversations.
    task_id TEXT NOT NULL DEFAULT '',
    slot TEXT NOT NULL DEFAULT 'main',
    task_title TEXT NOT NULL DEFAULT '',
    ephemeral INTEGER NOT NULL DEFAULT 0,
    reeve INTEGER NOT NULL DEFAULT 0,
    cwd TEXT NOT NULL DEFAULT '',
    repo TEXT NOT NULL DEFAULT '',
    branch TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'recorded' CHECK (source IN ('recorded', 'recovered')),
    first_message TEXT NOT NULL DEFAULT '',
    last_message TEXT NOT NULL DEFAULT '',
    last_message_at DATETIME,
    first_seen_at DATETIME NOT NULL,
    last_seen_at DATETIME NOT NULL,
    transcript_path TEXT NOT NULL DEFAULT '',
    transcript_state TEXT NOT NULL DEFAULT 'unknown' CHECK (transcript_state IN ('present', 'missing', 'unknown')),
    transcript_checked_at DATETIME,
    workspace_id INTEGER,
    UNIQUE (agent_kind, storage_dir, provider_session_id)
);
INSERT INTO agent_conversations_kinds (id, agent_kind, provider_session_id, storage_dir, task_id, slot, task_title, ephemeral, reeve,
    cwd, repo, branch, source, first_message, last_message, last_message_at, first_seen_at, last_seen_at,
    transcript_path, transcript_state, transcript_checked_at, workspace_id)
    SELECT id, agent_kind, provider_session_id, storage_dir, task_id, slot, task_title, ephemeral, reeve,
    cwd, repo, branch, source, first_message, last_message, last_message_at, first_seen_at, last_seen_at,
    transcript_path, transcript_state, transcript_checked_at, workspace_id
    FROM agent_conversations;
DROP TABLE agent_conversations;
ALTER TABLE agent_conversations_kinds RENAME TO agent_conversations;
CREATE INDEX IF NOT EXISTS idx_agent_conversations_task ON agent_conversations(task_id, slot);
CREATE INDEX IF NOT EXISTS idx_agent_conversations_last_seen ON agent_conversations(last_seen_at);

CREATE TABLE IF NOT EXISTS agent_conversation_runs (
    conversation_id INTEGER NOT NULL REFERENCES agent_conversations(id) ON DELETE CASCADE,
    execution_id TEXT NOT NULL,
    started_at DATETIME NOT NULL,
    ended_at DATETIME,
    -- NULL while the run is live.
    end_reason TEXT CHECK (end_reason IN ('exited', 'stopped', 'lost', 'interrupted', 'dismissed', 'replaced')),
    sandboxed INTEGER,
    PRIMARY KEY (conversation_id, execution_id),
    CHECK ((end_reason IS NULL) = (ended_at IS NULL))
);
INSERT INTO agent_conversation_runs (conversation_id, execution_id, started_at, ended_at, end_reason, sandboxed)
    SELECT conversation_id, execution_id, started_at, ended_at, end_reason, sandboxed FROM agent_conversation_runs_saved;
DROP TABLE agent_conversation_runs_saved;
CREATE INDEX IF NOT EXISTS idx_agent_conversation_runs_execution ON agent_conversation_runs(execution_id);
