-- LEG-913 (spec LEG-905 § Scorers, References): the reference snapshots of
-- a run, taken when a live run of a workflow a loaded live eval covers
-- starts (and, later, when a shadow or pure trial is made). A re-score
-- reuses them; a run with none scores its reference.* paths unknown.

-- eval_reference_snapshots: one reference of one eval for one run, taken
-- once. copy_path is the managed copy of what was read (normalized JSON),
-- relative to the data folder and named by its digest; error says why the
-- take failed (then digest and copy_path are empty).
CREATE TABLE IF NOT EXISTS eval_reference_snapshots (
    eval_name      TEXT NOT NULL,
    run_id         TEXT NOT NULL,
    reference_name TEXT NOT NULL,
    -- kind is file, engram or command; source is the file, the engram
    -- identity with its tags, or the command.
    kind           TEXT NOT NULL,
    source         TEXT NOT NULL DEFAULT '',
    digest         TEXT NOT NULL DEFAULT '',
    copy_path      TEXT NOT NULL DEFAULT '',
    size_bytes     INTEGER NOT NULL DEFAULT 0,
    error          TEXT NOT NULL DEFAULT '',
    taken_ms       INTEGER NOT NULL,
    PRIMARY KEY (eval_name, run_id, reference_name)
);

CREATE INDEX IF NOT EXISTS idx_eval_reference_snapshots_run ON eval_reference_snapshots (run_id);
