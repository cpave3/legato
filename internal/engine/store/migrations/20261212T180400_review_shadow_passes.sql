-- LEG-1091 (spec LEG-1055 phase 3): shadow reviews. A live eval of
-- review-loop in mode shadow rides along with each real review loop: one
-- eval_trials row per variant per real loop (mode review_shadow, keyed by
-- review_loop_id, its primary_run_id the loop's run), and one
-- review_shadow_passes row per real pass for each, which never posts.
-- Needs eval_trials (20261207T163815_eval_trials). Tables and indexes are
-- IF NOT EXISTS: tests replay the newest migrations.
ALTER TABLE eval_trials ADD COLUMN review_loop_id TEXT NOT NULL DEFAULT '';

-- One shadow review per eval, real loop and variant, whatever restarts.
CREATE UNIQUE INDEX IF NOT EXISTS eval_trials_review_shadow
    ON eval_trials (eval_name, review_loop_id, variant_name) WHERE mode = 'review_shadow';

CREATE TABLE IF NOT EXISTS review_shadow_passes (
    id                TEXT PRIMARY KEY,
    -- trial_id is the shadow review (eval_trials, mode review_shadow);
    -- loop_id and pass the real loop and the real pass it rides along.
    trial_id          TEXT NOT NULL,
    loop_id           TEXT NOT NULL,
    pass              INTEGER NOT NULL,
    variant_name      TEXT NOT NULL,
    -- state: skipped, starting, reviewing, captured or failed; reason
    -- why it was skipped or failed.
    state             TEXT NOT NULL,
    reason            TEXT NOT NULL DEFAULT '',
    -- baseline_pass is the pass it reviews the changes since: the real
    -- pass's, or 0 (a full review) when this variant's shadow pass there
    -- captured no review.
    baseline_pass     INTEGER NOT NULL DEFAULT 0,
    -- pins are the real pass's pinned pull requests (JSON), the same.
    pins              TEXT NOT NULL DEFAULT '[]',
    reviewer_settings TEXT NOT NULL DEFAULT '',
    -- manifest and prompt under the variant's preset; submission and
    -- review are the reviewer's submission and the review captured from
    -- it (LEG-1092). NULL until written.
    manifest          TEXT,
    prompt            TEXT,
    submission        TEXT,
    review            TEXT,
    execution_id      TEXT NOT NULL DEFAULT '',
    created_ms        INTEGER NOT NULL,
    updated_ms        INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS review_shadow_passes_trial_pass ON review_shadow_passes (trial_id, pass);
CREATE INDEX IF NOT EXISTS review_shadow_passes_loop ON review_shadow_passes (loop_id, pass);
CREATE INDEX IF NOT EXISTS review_shadow_passes_state ON review_shadow_passes (state);
