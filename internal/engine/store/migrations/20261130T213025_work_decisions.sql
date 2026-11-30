-- Decisions (LEG-742). A line of the log of states may be of a decision: its
-- ID, what became of it (event: entered, decided, left, parked, unknown) and
-- since when it could be decided.
ALTER TABLE work_state_log ADD COLUMN decision TEXT NOT NULL DEFAULT '';
ALTER TABLE work_state_log ADD COLUMN event TEXT NOT NULL DEFAULT '';
ALTER TABLE work_state_log ADD COLUMN since TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_work_state_log_decision ON work_state_log (decision, event) WHERE decision <> '';
-- The work items the operator parked, why, and when, until work on one
-- begins again.
CREATE TABLE IF NOT EXISTS work_parks (
    task_id   TEXT PRIMARY KEY,
    reason    TEXT NOT NULL,
    parked_by TEXT NOT NULL DEFAULT '',
    parked_at TEXT NOT NULL,
    prs       TEXT NOT NULL DEFAULT '', -- its open pull requests then, each at its head
    decisions TEXT NOT NULL DEFAULT '', -- the decisions it had
    complete  INTEGER NOT NULL DEFAULT 0 -- everything listed was stopped
) WITHOUT ROWID;
