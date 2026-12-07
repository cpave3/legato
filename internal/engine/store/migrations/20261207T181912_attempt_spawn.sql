-- Whether an attempt started a fresh agent, and under its run's variant
-- (LEG-924, spec LEG-905 § Variants and rotate): '' for none (or a row from
-- before it was recorded), 'variant' when the run's bound variant governed
-- the spawn (a step it lists, or a reuse step respawning the variant's dead
-- kept agent), 'outside' when it did not. spawn_task_id is the task the
-- agent was started on. A step that reuses a card's agent finds the
-- variant's by it; an 'outside' spawn makes a non-baseline trial mixed.
-- Needs workflow_step_attempts (135_workflow_steps); a legacy database
-- built in part without it skips this (migration_legacy.go).
ALTER TABLE workflow_step_attempts ADD COLUMN spawn TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_step_attempts ADD COLUMN spawn_task_id TEXT NOT NULL DEFAULT '';
