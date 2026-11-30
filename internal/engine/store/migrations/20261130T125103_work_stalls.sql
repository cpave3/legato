-- The progress clock (LEG-741).
-- What a loop waits on before its next pass, and since when; and when its
-- agent author was first seen stopped, its activity mark then, and whether
-- the loop said so. Kept, so that a restart resets no clock.
ALTER TABLE review_loops ADD COLUMN waiting_on TEXT NOT NULL DEFAULT '';
ALTER TABLE review_loops ADD COLUMN waiting_since TEXT NOT NULL DEFAULT '';
ALTER TABLE review_loops ADD COLUMN author_stopped_at TEXT NOT NULL DEFAULT '';
ALTER TABLE review_loops ADD COLUMN author_stopped_mark INTEGER NOT NULL DEFAULT 0;
ALTER TABLE review_loops ADD COLUMN author_stopped_told INTEGER NOT NULL DEFAULT 0;
-- When the author was told of an item's version ('' before it was).
ALTER TABLE review_loop_items ADD COLUMN told_at TEXT NOT NULL DEFAULT '';
-- What was done about a stall of a work item: Legato's own tries to heal it
-- (kind try) and nudges (kind nudge, by operator, reeve). stall_key names the
-- stall (its rule, thread and what would be progress), so progress starts the
-- count again; moved_at is when its thread had last moved. Kept 90 days.
CREATE TABLE IF NOT EXISTS work_stall_acts (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id   TEXT NOT NULL,
    stall_key TEXT NOT NULL,
    kind      TEXT NOT NULL,
    act       TEXT NOT NULL,
    done_by   TEXT NOT NULL DEFAULT '',
    detail    TEXT NOT NULL DEFAULT '',
    moved_at  TEXT NOT NULL DEFAULT '',
    at        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_work_stall_acts_task ON work_stall_acts (task_id, stall_key, id);
-- How long the last runs of each check took, for what is usual of it: the
-- newest 20 of a repository's check.
CREATE TABLE IF NOT EXISTS check_runs (
    repo         TEXT NOT NULL,
    name         TEXT NOT NULL,
    run_id       INTEGER NOT NULL,
    seconds      INTEGER NOT NULL,
    completed_at TEXT NOT NULL,
    PRIMARY KEY (repo, name, run_id)
) WITHOUT ROWID;
