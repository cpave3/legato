-- LEG-1038: how many times the steward marked a layer ready again after a
-- counted check failed, at which head. A check that fails again at that
-- head after each re-mark would make the steward flip the pull request
-- between draft and ready for ever; past a budget it stops and the loop is
-- stuck. A new head starts the count again.
ALTER TABLE review_loop_prs ADD COLUMN ready_again_head TEXT NOT NULL DEFAULT '';
ALTER TABLE review_loop_prs ADD COLUMN ready_again_count INTEGER NOT NULL DEFAULT 0;
