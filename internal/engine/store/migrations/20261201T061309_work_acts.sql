-- What the operator pressed and the truth has not caught up with (LEG-745): a
-- decision of a work item that was acted on, until it ends, or ten minutes
-- passed.
CREATE TABLE IF NOT EXISTS work_acts (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    decision   TEXT NOT NULL,            -- the decision's ID
    kind       TEXT NOT NULL,            -- and its kind
    choice     TEXT NOT NULL DEFAULT '', -- the choice that was sent, of one that has choices
    label      TEXT NOT NULL DEFAULT '', -- as it was offered
    acted_by   TEXT NOT NULL DEFAULT '',
    acted_at   TEXT NOT NULL,
    UNIQUE (task_id, decision)
);
