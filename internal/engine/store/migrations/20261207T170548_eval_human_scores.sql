-- LEG-915 (spec LEG-905 § Scorers, human scores): the operator's score of a
-- run or step is one current row per run, step path, eval and scorer name,
-- whatever the scorer's digest; each earlier one is kept, superseded.
CREATE UNIQUE INDEX IF NOT EXISTS eval_scores_human_current
    ON eval_scores (run_id, step_path, eval_name, scorer_name)
    WHERE superseded_at_ms IS NULL AND scored_by = 'human';
