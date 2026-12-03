-- The card whose reviewer and briefer slots a loop's agents run in
-- (LEG-774). A run's loop on work that has a card runs them there, beside
-- the card's own agent, instead of on the run's task; host_task still keys
-- the loop record. Every loop so far ran them on its host task, so open
-- loops finish where they are.
ALTER TABLE review_loops ADD COLUMN slot_task TEXT NOT NULL DEFAULT '';
UPDATE review_loops SET slot_task = host_task;
CREATE INDEX IF NOT EXISTS idx_review_loops_slot_task ON review_loops(slot_task);
