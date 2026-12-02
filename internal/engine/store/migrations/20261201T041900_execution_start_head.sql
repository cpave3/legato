-- The commit checked out where an agent started (LEG-758), recorded on its
-- execution by the one place agents start, so what the agent changed can be
-- compared with it. '' is an execution from before this, or one started
-- outside a git checkout.
ALTER TABLE executions ADD COLUMN start_head TEXT NOT NULL DEFAULT '';
