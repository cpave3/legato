-- LEG-927 (spec LEG-905 § Pure evals): a pure eval's cells. Each case ×
-- variant × repeat of one start (a `legato eval run`, Run eval, or a
-- schedule's due time) is a trial of mode pure: its case and repeat, the
-- subject's definition as it was when the cell was made, and the world its
-- run works in once made (the folder its agent works in and its fixture
-- task).
ALTER TABLE eval_trials ADD COLUMN case_name TEXT NOT NULL DEFAULT '';
ALTER TABLE eval_trials ADD COLUMN repeat_n INTEGER NOT NULL DEFAULT 0;
ALTER TABLE eval_trials ADD COLUMN definition_json TEXT NOT NULL DEFAULT '';
ALTER TABLE eval_trials ADD COLUMN world_dir TEXT NOT NULL DEFAULT '';
ALTER TABLE eval_trials ADD COLUMN world_task_id TEXT NOT NULL DEFAULT '';

-- One cell per eval, due time, case, variant and repeat, whatever retries.
-- A cell's repeat counts from 1; a pure row without one is no cell.
CREATE UNIQUE INDEX IF NOT EXISTS eval_trials_pure_cell
    ON eval_trials (eval_name, due_at, case_name, variant_name, repeat_n) WHERE mode = 'pure' AND repeat_n > 0;
