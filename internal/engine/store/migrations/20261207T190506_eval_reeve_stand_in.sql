-- LEG-928: the Reeve stand-in of pure eval trials. eval_reeve_scripts holds
-- each trial's scripted answers (its case's fixture reeve list), written
-- when the trial's world is made and removed when it is torn down, so the
-- broker process can answer from it; eval_reeve_questions records every
-- question a trial's agent asked through message_reeve, with the answer it
-- was given, and outlives the world (LEG-929 keeps them as an artifact).
-- See docs/ai/evals.md § The eval MCP policy layer.
CREATE TABLE IF NOT EXISTS eval_reeve_scripts (
    trial_id TEXT PRIMARY KEY,
    answers_json TEXT NOT NULL DEFAULT '[]'
);

CREATE TABLE IF NOT EXISTS eval_reeve_questions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    trial_id TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    task_id TEXT NOT NULL,
    question TEXT NOT NULL,
    -- The answer given, '' for none.
    answer TEXT NOT NULL DEFAULT '',
    -- How it was chosen: match (a scripted match), default, or none.
    matched TEXT NOT NULL CHECK (matched IN ('match', 'default', 'none')),
    -- Whether the answer reached the agent, and why not when it did not.
    delivered INTEGER NOT NULL DEFAULT 0,
    delivery_error TEXT NOT NULL DEFAULT '',
    asked_ms INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_eval_reeve_questions_trial ON eval_reeve_questions(trial_id, id);
