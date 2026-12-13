-- LEG-1098: the review parts of a pass whose Partition split it among
-- several reviewers, one row per part. A pass of one part (legato-v1's)
-- has none: its reviewer, prompt and submission stay on review_loop_passes.
-- group_json is the part's ReviewGroup; submission is its accepted
-- submission, as JSON, until every part has submitted and the pass's
-- merged result is written to review_loop_passes. A pass pinned again
-- under its number (after a discard) replaces them.
CREATE TABLE IF NOT EXISTS review_pass_parts (
    loop_id TEXT NOT NULL REFERENCES review_loops(id) ON DELETE CASCADE,
    pass INTEGER NOT NULL,
    part INTEGER NOT NULL,
    slot TEXT NOT NULL,
    group_json TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'reviewing',
    execution_id TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL DEFAULT '',
    deaths INTEGER NOT NULL DEFAULT 0,
    prompt TEXT NOT NULL DEFAULT '',
    submission TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (loop_id, pass, part)
);

CREATE INDEX IF NOT EXISTS idx_review_pass_parts_execution ON review_pass_parts(execution_id) WHERE execution_id != '';
