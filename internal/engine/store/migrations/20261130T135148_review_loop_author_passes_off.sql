-- A handoff's loop with its review passes off never reviews, so it does not
-- hold its author (openReviewLoopTx counts the same loops). Turning passes
-- back on while another open loop has the author would break the index;
-- nothing does: passes are set once, as a handoff is accepted.
DROP INDEX IF EXISTS idx_review_loops_open_author;
CREATE UNIQUE INDEX IF NOT EXISTS idx_review_loops_open_author ON review_loops(author_task)
    WHERE state = 'open' AND agent_author = 1 AND passes_off = 0;
