-- LEG-1051: the designs a plan revision embeds, pinned when it was
-- submitted. A JSON list of {name, design_id, revision}, one per design the
-- revision's `design` blocks name, so an older plan revision shows each
-- design as it was then. Empty for a revision that embeds none (and for
-- every revision made before this). plan_revisions is 033_plans's;
-- design_revisions 20261202T124833_designs's.
ALTER TABLE plan_revisions ADD COLUMN designs TEXT NOT NULL DEFAULT '';
