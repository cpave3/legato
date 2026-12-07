-- Evals' trials (LEG-917, spec LEG-905).
--
-- A captured effect is a step effect in state 'captured' (workflow_step_effects,
-- from 152_workflow_step_effects): what a trial's step would have sent, kept
-- as its payload (JSON) and shown, never sent.
ALTER TABLE workflow_step_effects ADD COLUMN payload TEXT NOT NULL DEFAULT '';

-- A run an eval starts is a trial: trial_mode is 'shadow' (an extra run
-- beside a real one) or 'pure' (a run on a case's fixture), '' for every
-- other run. In a trial each step follows its executor's shadow mode: real,
-- capture or refuse. A child run of a workflow.run step inherits its
-- parent's. (A legacy database built in part without workflow_runs keeps
-- only the part above: withoutMissingWorkflowTables.)
ALTER TABLE workflow_runs ADD COLUMN trial_mode TEXT NOT NULL DEFAULT '';
