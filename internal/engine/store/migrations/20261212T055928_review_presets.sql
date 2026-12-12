-- Review presets (LEG-1066, decided in LEG-1056): a review loop freezes the
-- review preset it runs when it opens (its name, the sha256 digest of its
-- canonical form, and the canonical form itself), and each pass records the
-- digest it ran under and the pass it was reviewed against (baseline_pass,
-- decided when the pass starts). Needs review_loops and review_loop_passes
-- (146). Every column is NULL on a row from before: a loop or pass with
-- NULL reads as the built-in legato-v1, and a pass with no baseline_pass
-- has none recorded.
ALTER TABLE review_loops ADD COLUMN preset TEXT;
ALTER TABLE review_loops ADD COLUMN preset_digest TEXT;
ALTER TABLE review_loops ADD COLUMN preset_resolved TEXT;
ALTER TABLE review_loop_passes ADD COLUMN preset_digest TEXT;
ALTER TABLE review_loop_passes ADD COLUMN baseline_pass INTEGER;
