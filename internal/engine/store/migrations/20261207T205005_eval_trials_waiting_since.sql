-- LEG-920/LEG-930 (spec LEG-905 § Budgets): when a pending trial began
-- waiting on a budget, so its 7-day expiry counts from the hold, not from
-- when it was made (a cell queued for days, then held, would expire early).
-- Null for a trial never held; a trial held before this column expires
-- from its created_ms, as before. Needs eval_trials
-- (20261207T163815_eval_trials).
ALTER TABLE eval_trials ADD COLUMN waiting_since_ms INTEGER;
