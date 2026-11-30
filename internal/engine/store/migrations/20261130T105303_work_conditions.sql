-- Declared conditions (LEG-740): what an agent, the steward, the Reeve or the
-- operator said a work item (task_id, a card) waits for, as a predicate over
-- a target (merged owner/name#12, closed a ticket or card, running a card at
-- an instance). cleared_at is '' while it stands; cleared_by is who cleared
-- it, or 'met'. Conditions worked out from facts are never kept here.
CREATE TABLE IF NOT EXISTS work_conditions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    predicate   TEXT NOT NULL,
    target      TEXT NOT NULL,
    source      TEXT NOT NULL,
    declared_by TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL,
    created_at  TEXT NOT NULL,
    cleared_at  TEXT NOT NULL DEFAULT '',
    cleared_by  TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_work_conditions_standing ON work_conditions (task_id, predicate, target) WHERE cleared_at = '';
