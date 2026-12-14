-- Operator-controlled eval budgets: a pure cell made by `legato eval run
-- --over-budget`, or released with `legato eval release`, starts whatever
-- its eval's own trial and token caps say (over_budget 1). evals.budgets,
-- the global caps and the meter ceiling still apply. Needs eval_trials
-- (20261207T163815_eval_trials).
ALTER TABLE eval_trials ADD COLUMN over_budget INTEGER NOT NULL DEFAULT 0;
