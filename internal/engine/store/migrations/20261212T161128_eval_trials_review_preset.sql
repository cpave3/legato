-- LEG-1086: the review preset an eval trial's review loop opened with, and
-- its digest, so a trial says which preset it measured even after the
-- preset is edited or deleted. Empty for a trial whose run opened no
-- review loop. Needs eval_trials (20261207T163815_eval_trials).
ALTER TABLE eval_trials ADD COLUMN review_preset TEXT NOT NULL DEFAULT '';
ALTER TABLE eval_trials ADD COLUMN review_preset_digest TEXT NOT NULL DEFAULT '';
