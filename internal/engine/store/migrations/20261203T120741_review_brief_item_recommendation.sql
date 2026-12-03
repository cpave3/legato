-- LEG-778: what the briefer recommends the operator do about a brief item,
-- in plain text apart from why_human (review_brief_items is migration
-- 168's). '' for an item written before, or with no recommendation.
ALTER TABLE review_brief_items ADD COLUMN recommendation TEXT NOT NULL DEFAULT '';
