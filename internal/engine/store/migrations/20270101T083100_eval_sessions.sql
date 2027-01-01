-- Only pure trials that request session controls have a row.
CREATE TABLE IF NOT EXISTS eval_sessions (
    execution_id TEXT PRIMARY KEY REFERENCES executions(id) ON DELETE CASCADE,
    plan TEXT NOT NULL,
    first_verified_ms INTEGER,
    report TEXT
);
