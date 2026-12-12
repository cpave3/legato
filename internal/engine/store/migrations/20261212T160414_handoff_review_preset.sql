-- The review preset a main named for a handed-off task's loop (LEG-1077),
-- as the worker spells it; '' for the worker's default. Kept with the
-- handoff so a loop that failed to open at accept opens with it on retry.
ALTER TABLE handoffs ADD COLUMN review_preset TEXT NOT NULL DEFAULT '';
