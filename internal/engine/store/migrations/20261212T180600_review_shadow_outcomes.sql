-- LEG-1093 (spec LEG-1055 phase 3): shadow review outcomes, scored from
-- the real loop's history once it closes. review_shadow_pushes keeps, for
-- a real loop with shadow reviews, the lines of each pass's pinned heads
-- that the author's next push changed (read when the next pass starts,
-- while its checkout is there: the clone may go when the loop closes).
-- review_shadow_outcomes keeps one row per shadow review (an eval_trials
-- row of mode review_shadow) once scored: its counts and the evidence.
-- Tables are IF NOT EXISTS: tests replay the newest migrations.
CREATE TABLE IF NOT EXISTS review_shadow_pushes (
    loop_id    TEXT NOT NULL,
    -- pass is the earlier pass, whose heads the lines are in: the push
    -- came before pass + 1.
    pass       INTEGER NOT NULL,
    -- changed is {"<pr>": {"<path>": [[start, end], ...]}}; unread lists
    -- the pull requests whose change could not be read, with why.
    changed    TEXT NOT NULL DEFAULT '{}',
    unread     TEXT NOT NULL DEFAULT '[]',
    created_ms INTEGER NOT NULL,
    PRIMARY KEY (loop_id, pass)
);

CREATE TABLE IF NOT EXISTS review_shadow_outcomes (
    trial_id              TEXT PRIMARY KEY,
    eval_name             TEXT NOT NULL,
    variant_name          TEXT NOT NULL,
    loop_id               TEXT NOT NULL,
    -- loop_outcome is the real loop's outcome when it closed.
    loop_outcome          TEXT NOT NULL DEFAULT '',
    -- Each shadow finding's label, counted.
    confirmed_by_reviewer INTEGER NOT NULL DEFAULT 0,
    fixed_by_author       INTEGER NOT NULL DEFAULT 0,
    raised_by_person      INTEGER NOT NULL DEFAULT 0,
    unconfirmed           INTEGER NOT NULL DEFAULT 0,
    -- Each real finding, matched or missed by the shadow.
    matched               INTEGER NOT NULL DEFAULT 0,
    missed                INTEGER NOT NULL DEFAULT 0,
    -- evidence: each finding with its label and what gave it (JSON).
    evidence_json         TEXT NOT NULL DEFAULT '{}',
    scored_ms             INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS review_shadow_outcomes_eval ON review_shadow_outcomes (eval_name, scored_ms);
