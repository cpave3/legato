-- LEG-925 (spec LEG-905 § Variants and rotate): a rotate trial is the real
-- run it picked a variant for (run_id), at most one per eval and run. A
-- variant the availability preflight skipped for that run is a row of its
-- own with no run, naming the run in primary_run_id.
CREATE UNIQUE INDEX IF NOT EXISTS eval_trials_rotate_run
    ON eval_trials (eval_name, run_id) WHERE mode = 'rotate' AND run_id IS NOT NULL;
