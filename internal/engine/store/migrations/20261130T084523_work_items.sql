-- The state engine (LEG-739): work_items, the last state worked out of each
-- work item (a card, tasks.id), and work_state_log, each change of state and
-- what caused it, kept 90 days. result_json is the service's whole result;
-- sources_json names the sources of its facts past their budgets; revision
-- is of the write that changed the row (instance_values work.revision counts
-- them); as_of is when that write read its facts. No foreign keys: the
-- engine drops the row of a card that goes, and says so.
CREATE TABLE IF NOT EXISTS work_items (
    task_id          TEXT PRIMARY KEY,
    state            TEXT NOT NULL,
    lane             TEXT NOT NULL DEFAULT '',
    reason           TEXT NOT NULL DEFAULT '',
    rule             TEXT NOT NULL DEFAULT '',
    result_json      TEXT NOT NULL,
    revision         INTEGER NOT NULL,
    last_progress_at TEXT NOT NULL DEFAULT '',
    as_of            TEXT NOT NULL,
    sources_json     TEXT NOT NULL DEFAULT '[]'
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS work_state_log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id    TEXT NOT NULL,
    from_state TEXT NOT NULL,
    to_state   TEXT NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    cause      TEXT NOT NULL DEFAULT '',
    at         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_work_state_log_task ON work_state_log (task_id, id);
CREATE INDEX IF NOT EXISTS idx_work_state_log_at ON work_state_log (at);
