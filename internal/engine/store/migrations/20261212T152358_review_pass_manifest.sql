-- LEG-1075: each review pass records its manifest (JSON: what its review
-- stages decided when it started, added to by its submission's rule
-- refusals and the findings post-processing dropped) and the full prompt
-- its reviewer was given, which a re-brief of a reviewer that died sends
-- again byte for byte. Needs review_loop_passes (146). NULL on a pass from
-- before, and on a pass whose prompt was not written.
ALTER TABLE review_loop_passes ADD COLUMN manifest TEXT;
ALTER TABLE review_loop_passes ADD COLUMN prompt TEXT;
