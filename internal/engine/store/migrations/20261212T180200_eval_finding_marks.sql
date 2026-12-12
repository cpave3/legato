-- LEG-1090 (spec LEG-1055 phase 3, review precision by the operator): the
-- operator's mark of one captured review finding of a trial's run, real or
-- false. A finding is the index-th of its captured review effect
-- (workflow_step_effects' run_id, path, effect, from
-- 20261207T135830_workflow_trials); digest is the finding as it was marked,
-- so a mark of a finding captured again differently is no mark of it. One
-- current mark per finding; each earlier one is kept, superseded, as human
-- scores are (eval_scores, 20261207T170548_eval_human_scores).
CREATE TABLE IF NOT EXISTS eval_finding_marks (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id           TEXT NOT NULL,
    step_path        TEXT NOT NULL,
    effect           TEXT NOT NULL,
    finding          INTEGER NOT NULL,
    digest           TEXT NOT NULL,
    mark             TEXT NOT NULL CHECK (mark IN ('real', 'false')),
    marked_ms        INTEGER NOT NULL,
    superseded_at_ms INTEGER
);

CREATE UNIQUE INDEX IF NOT EXISTS eval_finding_marks_current
    ON eval_finding_marks (run_id, step_path, effect, finding)
    WHERE superseded_at_ms IS NULL;
