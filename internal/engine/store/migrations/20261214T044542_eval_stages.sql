-- Staged pure evals: a pure cell's stage (stage, '' for an eval without
-- stages), and each later stage's gate, decided once per eval, due time
-- and stage when the stage before it ended: which variants went on and
-- why (decisions_json: a list of {variant, passed, baseline, reason,
-- means, n}). The cell's unique index takes the stage, since a later
-- stage's cells share the due time, case, variant and repeat with the
-- first's. Needs eval_trials (20261207T163815_eval_trials) and its cell
-- index (20261207T192504_eval_trials_pure). Tables and indexes are IF
-- NOT EXISTS: tests replay the newest migrations.
ALTER TABLE eval_trials ADD COLUMN stage TEXT NOT NULL DEFAULT '';

DROP INDEX IF EXISTS eval_trials_pure_cell;
CREATE UNIQUE INDEX IF NOT EXISTS eval_trials_pure_stage_cell
    ON eval_trials (eval_name, due_at, stage, case_name, variant_name, repeat_n) WHERE mode = 'pure' AND repeat_n > 0;

CREATE TABLE IF NOT EXISTS eval_stage_gates (
    eval_name      TEXT NOT NULL,
    due_at         TEXT NOT NULL,
    stage          TEXT NOT NULL,
    after_stage    TEXT NOT NULL,
    decisions_json TEXT NOT NULL,
    decided_ms     INTEGER NOT NULL,
    PRIMARY KEY (eval_name, due_at, stage)
);
