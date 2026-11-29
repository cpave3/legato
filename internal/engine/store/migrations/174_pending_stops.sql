-- The pending-stop hold (LEG-700): one row per main-loop Stop of an execution
-- with a managed stop hook, keyed by the stop_id both sides compute from the
-- Stop's payload. first_side is whichever reported first: 'state' (Legato's
-- state hook) or 'runner' (the managed-hooks runner, with its outcome). The
-- other side's report resolves it (resolved_at); deadline is when the
-- backstop settles a stop the runner never reported (LEG-701).
CREATE TABLE IF NOT EXISTS pending_stops (
    execution_id TEXT NOT NULL,
    stop_id      TEXT NOT NULL,
    first_side   TEXT NOT NULL,
    outcome      TEXT NOT NULL DEFAULT '',
    deadline     TEXT NOT NULL,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    resolved_at  TEXT,
    PRIMARY KEY (execution_id, stop_id)
);
CREATE INDEX IF NOT EXISTS idx_pending_stops_open ON pending_stops (resolved_at, deadline);

-- Each managed hook's stop timeout as the spawn gave it, in seconds (0 for a
-- hook without a stop event): the hold's deadline is the longest + 5 s.
ALTER TABLE execution_managed_hooks ADD COLUMN stop_timeout INTEGER NOT NULL DEFAULT 0;
