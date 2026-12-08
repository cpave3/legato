-- LEG-912 (spec LEG-905 § Scoring engine): the scores evals give runs, when
-- each eval's scorer digest was first loaded, and when the token usage
-- capture last began a pass.

-- eval_scorer_loads: the first time a scorer, at one digest, was loaded as
-- part of a valid live eval. A live eval scores the runs of its subject that
-- end after it; an edited scorer has a new digest and so a new load.
CREATE TABLE IF NOT EXISTS eval_scorer_loads (
    eval_name       TEXT NOT NULL,
    scorer_name     TEXT NOT NULL,
    scorer_digest   TEXT NOT NULL,
    -- eval_digest is the eval's digest when the scorer was first loaded.
    eval_digest     TEXT NOT NULL,
    first_loaded_ms INTEGER NOT NULL,
    PRIMARY KEY (eval_name, scorer_name, scorer_digest)
);

-- eval_scores: one score of a run (step_path '' and attempt 0 for a run
-- scorer; else the step instance's path and its final attempt) by one
-- scorer at one digest. One live row per key (superseded_at NULL); a
-- replaced human score is kept, superseded. Scores of older digests stay.
CREATE TABLE IF NOT EXISTS eval_scores (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id                TEXT NOT NULL,
    step_path             TEXT NOT NULL DEFAULT '',
    attempt               INTEGER NOT NULL DEFAULT 0,
    scorer_name           TEXT NOT NULL,
    scorer_digest         TEXT NOT NULL,
    scorer_kind           TEXT NOT NULL,
    eval_name             TEXT NOT NULL,
    eval_digest           TEXT NOT NULL,
    -- subject_digest is the run's definition_digest.
    subject_digest        TEXT NOT NULL DEFAULT '',
    -- status: pending, scored, unknown, error or skipped.
    status                TEXT NOT NULL,
    -- score_type: pass, ratio, label or amount; unit an amount's.
    score_type            TEXT NOT NULL,
    unit                  TEXT NOT NULL DEFAULT '',
    value                 REAL,
    label                 TEXT NOT NULL DEFAULT '',
    -- pass is derived (1 or 0), NULL unless scored and derivable.
    pass                  INTEGER,
    -- error_code: bad_path, bad_score, reference_unreadable, judge_failed or
    -- timeout, for status error.
    error_code            TEXT NOT NULL DEFAULT '',
    reason                TEXT NOT NULL DEFAULT '',
    evidence_json         TEXT NOT NULL DEFAULT '{}',
    coverage_json         TEXT NOT NULL DEFAULT '{}',
    observed_variant_json TEXT NOT NULL DEFAULT '{}',
    -- scored_by: auto, rescore or human.
    scored_by             TEXT NOT NULL DEFAULT 'auto',
    judge_execution       TEXT NOT NULL DEFAULT '',
    -- tries is how many times the score was computed: the sweep retries a
    -- transient error once.
    tries                 INTEGER NOT NULL DEFAULT 0,
    pending_since_ms      INTEGER,
    scored_ms             INTEGER,
    superseded_at_ms      INTEGER,
    created_ms            INTEGER NOT NULL,
    updated_ms            INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS eval_scores_live
    ON eval_scores (run_id, step_path, attempt, scorer_name, scorer_digest) WHERE superseded_at_ms IS NULL;
CREATE INDEX IF NOT EXISTS eval_scores_eval ON eval_scores (eval_name, scorer_name, scorer_digest);
CREATE INDEX IF NOT EXISTS eval_scores_status ON eval_scores (status) WHERE superseded_at_ms IS NULL;

-- token_usage_passes: when the token usage capture last began a pass. A
-- threshold score of a run waits for a pass that began after the run ended.
CREATE TABLE IF NOT EXISTS token_usage_passes (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    began_ms   INTEGER NOT NULL
);
