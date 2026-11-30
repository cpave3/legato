-- A workflow step whose agent gave its signal (complete, finished) while its
-- managed stop hooks may still send it back to work: the step goes on once
-- the agent's turn ends (LEG-727). outputs_json and the arguments they came
-- from are complete's.
CREATE TABLE IF NOT EXISTS workflow_step_holds (
    attempt_id     TEXT PRIMARY KEY,
    run_id         TEXT NOT NULL,
    path           TEXT NOT NULL,
    signal         TEXT NOT NULL,
    outputs_json   TEXT NOT NULL DEFAULT '{}',
    values_json    TEXT NOT NULL DEFAULT '{}',
    artifacts_json TEXT NOT NULL DEFAULT '{}',
    held_at        TEXT NOT NULL
);
