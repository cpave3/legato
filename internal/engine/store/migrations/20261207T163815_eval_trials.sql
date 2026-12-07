-- LEG-919 (spec LEG-905 § Variants and rotate, § Shadow): eval_trials, one
-- row per trial an eval started or changed. A shadow trial is made when a
-- primary run of its subject is created, and starts its shadow run off the
-- schedule tick; at most one per eval and primary run.

CREATE TABLE IF NOT EXISTS eval_trials (
    id                TEXT PRIMARY KEY,
    eval_name         TEXT NOT NULL,
    -- eval_json and eval_digest snapshot the eval when the trial was made:
    -- editing the eval later never changes the trial.
    eval_json         TEXT NOT NULL,
    eval_digest       TEXT NOT NULL,
    -- mode: rotate, shadow or pure.
    mode              TEXT NOT NULL,
    -- variant_name and variant_json are the variant assigned (the service's
    -- RunVariant as JSON for its spec).
    variant_name      TEXT NOT NULL DEFAULT '',
    variant_json      TEXT NOT NULL DEFAULT '',
    -- primary_run_id is a shadow's primary; '' otherwise.
    primary_run_id    TEXT NOT NULL DEFAULT '',
    -- inputs_json is the trigger values (strings) the trial's run is
    -- normalized from; due_at the primary's schedule time, '' for none.
    inputs_json       TEXT NOT NULL DEFAULT '{}',
    due_at            TEXT NOT NULL DEFAULT '',
    -- run_id is the trial's run, NULL while pending or when skipped.
    run_id            TEXT,
    -- status: pending, applied, mixed, skipped or unscored; reason why a
    -- trial was skipped or is unscored.
    status            TEXT NOT NULL,
    reason            TEXT NOT NULL DEFAULT '',
    created_ms        INTEGER NOT NULL,
    updated_ms        INTEGER NOT NULL
);

-- At most one shadow per eval and primary run, whatever restarts.
CREATE UNIQUE INDEX IF NOT EXISTS eval_trials_shadow_primary
    ON eval_trials (eval_name, primary_run_id) WHERE mode = 'shadow';
CREATE INDEX IF NOT EXISTS eval_trials_eval ON eval_trials (eval_name, created_ms);
CREATE INDEX IF NOT EXISTS eval_trials_status ON eval_trials (status);
CREATE INDEX IF NOT EXISTS eval_trials_run ON eval_trials (run_id);
