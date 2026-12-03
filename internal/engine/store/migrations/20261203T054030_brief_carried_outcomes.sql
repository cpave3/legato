-- LEG-775: an operator's outcome carried over to a later brief revision
-- (review_brief_items is migration 168's).
-- carried_revision is the revision of the loop's brief where the operator
-- gave the outcome an item carries (0: given in this brief, or none).
-- prior_* is the outcome an earlier revision's item had when this one
-- starts open again, shown as context (prior_revision 0: none).
ALTER TABLE review_brief_items ADD COLUMN carried_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE review_brief_items ADD COLUMN prior_outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE review_brief_items ADD COLUMN prior_outcome_note TEXT NOT NULL DEFAULT '';
ALTER TABLE review_brief_items ADD COLUMN prior_revision INTEGER NOT NULL DEFAULT 0;
