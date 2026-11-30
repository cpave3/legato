-- The review loop reconciler (LEG-732): while a loop waits for an author it
-- could not tell, since when and why; a loop stuck on that, the phase it was
-- in; and what the reconciler did about a loop, newest last.
ALTER TABLE review_loops ADD COLUMN away_since TEXT NOT NULL DEFAULT '';
ALTER TABLE review_loops ADD COLUMN away_why TEXT NOT NULL DEFAULT '';
ALTER TABLE review_loops ADD COLUMN stuck_from TEXT NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS review_loop_fixes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    loop_id TEXT NOT NULL REFERENCES review_loops(id) ON DELETE CASCADE,
    at TEXT NOT NULL,
    text TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS review_loop_fixes_loop ON review_loop_fixes (loop_id, id);
