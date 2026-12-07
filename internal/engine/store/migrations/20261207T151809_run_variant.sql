-- The variant an eval bound to a run (LEG-918, spec LEG-905 § Variants):
-- JSON of the eval's name, the variant (name, and agent and tier (and
-- account) or profile) and the step paths it applies to, '' for a run no
-- variant is bound to. Applied at spawn of those steps, ahead of the step,
-- its macro and the usage profile; the definition and its digest are not
-- changed. Needs workflow_runs (a legacy database built in part without it
-- skips this: withoutMissingWorkflowTables).
ALTER TABLE workflow_runs ADD COLUMN variant_json TEXT NOT NULL DEFAULT '';
