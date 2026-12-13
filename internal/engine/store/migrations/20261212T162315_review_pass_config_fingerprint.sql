-- LEG-1082: each review pass records its configuration fingerprint (JSON:
-- the review preset's digest, the reviewer's tool, model, tier and account,
-- and the reviewer skill with a hash of its folder's files), which the
-- config-fingerprint Widening module compares with its baseline pass's.
-- Each layer's base branch is already recorded with the pass, in its pins.
-- Needs review_loop_passes (146). NULL on a pass from before.
ALTER TABLE review_loop_passes ADD COLUMN config_fingerprint TEXT;
