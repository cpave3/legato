-- The workflow a handed-off task runs on a worker (LEG-722): '' for the
-- built-in process, else the name of a workflow with a handoff trigger;
-- workflow_run_id is its run once started ('' before).
ALTER TABLE handoffs ADD COLUMN workflow TEXT NOT NULL DEFAULT '';
ALTER TABLE handoffs ADD COLUMN workflow_run_id TEXT NOT NULL DEFAULT '';
