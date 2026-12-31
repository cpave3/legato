-- An operator's switch of the agent a workflow step attempt waits on
-- (LEG-1134): from the tool that ran out (its execution, kept in the
-- executions table, and the session that has gone) to the tool asked for.
-- The open row (state 'switching') is the half-done switch a crash or a
-- failed spawn left: an operator re-issues it, and the attempt is recovered
-- on its suspended step with its checkout. Closed rows are provenance the
-- run page lists. Needs workflow_steps/workflow_step_attempts
-- (135_workflow_steps.sql); no column of another migration.
CREATE TABLE IF NOT EXISTS workflow_agent_switches (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id         TEXT NOT NULL,
    path           TEXT NOT NULL,
    attempt_id     TEXT NOT NULL,
    from_agent     TEXT NOT NULL DEFAULT '',
    from_execution TEXT NOT NULL DEFAULT '',
    from_session   INTEGER,
    to_agent       TEXT NOT NULL,
    model          TEXT NOT NULL DEFAULT '',
    tier           TEXT NOT NULL DEFAULT '',
    requested_by   TEXT NOT NULL DEFAULT '',
    state          TEXT NOT NULL DEFAULT 'switching',
    error          TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL DEFAULT (datetime('now')),
    ended_at       TEXT
);

CREATE INDEX IF NOT EXISTS idx_workflow_agent_switches_attempt
    ON workflow_agent_switches (attempt_id);
CREATE INDEX IF NOT EXISTS idx_workflow_agent_switches_run
    ON workflow_agent_switches (run_id);
