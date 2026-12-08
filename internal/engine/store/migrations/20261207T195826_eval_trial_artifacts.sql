-- LEG-929 (spec LEG-905 § Pure evals, After the run): what is kept of an
-- eval-started trial before its world is torn down, so a later re-score
-- reads what the trial left. One set per trial: the commit its world
-- started at (recorded when the world is made), when it was kept, whether
-- every changed file was kept (2 MiB in all at most) and, when the
-- changes could not be read, why. Its files: the diff against the base
-- (kind diff), each changed file (kind file; a deleted one has no
-- content, one over the cap is listed with kept = 0) and each knowledge
-- page the trial wrote (kind knowledge_page). The Reeve questions stay in
-- eval_reeve_questions, their owner.
CREATE TABLE IF NOT EXISTS eval_trial_artifacts (
    trial_id       TEXT PRIMARY KEY,
    base           TEXT NOT NULL DEFAULT '',
    kept_ms        INTEGER NOT NULL DEFAULT 0,
    files_complete INTEGER NOT NULL DEFAULT 0,
    files_bytes    INTEGER NOT NULL DEFAULT 0,
    reason         TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS eval_trial_artifact_files (
    trial_id  TEXT NOT NULL REFERENCES eval_trial_artifacts(trial_id) ON DELETE CASCADE,
    kind      TEXT NOT NULL,
    path      TEXT NOT NULL,
    status    TEXT NOT NULL DEFAULT '',
    kept      INTEGER NOT NULL DEFAULT 1,
    truncated INTEGER NOT NULL DEFAULT 0,
    size      INTEGER NOT NULL DEFAULT 0,
    digest    TEXT NOT NULL DEFAULT '',
    content   BLOB,
    PRIMARY KEY (trial_id, kind, path)
);
