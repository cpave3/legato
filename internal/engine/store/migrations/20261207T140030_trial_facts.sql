-- The facts a trial is scored on (LEG-908, spec LEG-905). Each is NULL on
-- a row from before it was recorded, which reads as not captured, never as
-- an empty value.

-- Each attempt's own outputs: a retry resets its step's, so the step keeps
-- only the latest attempt's.
ALTER TABLE workflow_step_attempts ADD COLUMN outputs_json TEXT;

-- The tier an execution's agent was launched at ('' for the base launch
-- arguments) and its agent tool's version at spawn ('' is never written:
-- a version Legato could not read stays NULL).
ALTER TABLE executions ADD COLUMN launch_tier TEXT;
ALTER TABLE executions ADD COLUMN tool_version TEXT;

-- The execution whose agent proposed a plan: the plan's latest proposer,
-- and each revision's own.
ALTER TABLE plans ADD COLUMN execution_id TEXT;
ALTER TABLE plan_revisions ADD COLUMN execution_id TEXT;
