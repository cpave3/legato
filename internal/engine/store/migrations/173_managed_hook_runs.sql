-- One row per managed hook run, as the runner reported it through the broker
-- op agent.managed_hooks (or the host recorded it: unreported). hook is ''
-- for the canary. report_id and seq are the runner's report and the run's
-- place in it, so a report sent again from the runner's outbox is recorded
-- once; '' for a run the host records itself. Bounded per execution:
-- RecordManagedHookRuns keeps the newest ManagedHookRunsPerExecution rows
-- and drops the rest.
CREATE TABLE IF NOT EXISTS managed_hook_runs (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    execution_id TEXT NOT NULL,
    task_id      TEXT NOT NULL,
    hook         TEXT NOT NULL DEFAULT '',
    event        TEXT NOT NULL,
    outcome      TEXT NOT NULL,
    duration_ms  INTEGER NOT NULL DEFAULT 0,
    turn         INTEGER NOT NULL DEFAULT 0,
    stop_id      TEXT NOT NULL DEFAULT '',
    feedback     TEXT NOT NULL DEFAULT '',
    report_id    TEXT NOT NULL DEFAULT '',
    seq          INTEGER NOT NULL DEFAULT 0,
    recorded_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_managed_hook_runs_execution ON managed_hook_runs (execution_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_managed_hook_runs_report ON managed_hook_runs (execution_id, report_id, seq) WHERE report_id <> '';

-- The runner reports each execution has delivered, by report_id, kept apart
-- from the runs so a report replayed from the outbox is recognised even
-- after retention dropped its runs. Bounded per execution to the newest
-- ManagedHookReportsPerExecution, far more than an outbox can replay.
CREATE TABLE IF NOT EXISTS managed_hook_reports (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    execution_id TEXT NOT NULL,
    report_id    TEXT NOT NULL,
    UNIQUE (execution_id, report_id)
);
