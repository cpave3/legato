-- Plans as a general document surface (LEG-766).
--
-- A plan has a kind (plan, spec, triage, design) and an approval: required
-- (the plan waits for the operator, as every plan did) or none, whose plan
-- has the status published and never enters the queue, Attention or Needs
-- you. source says who delivers its verdicts: an agent's own plan (agent)
-- is told of them by Legato's plan messages; a workflow's (workflow) by the
-- plan.publish step that published it.
ALTER TABLE plans ADD COLUMN kind TEXT NOT NULL DEFAULT 'plan';
ALTER TABLE plans ADD COLUMN approval TEXT NOT NULL DEFAULT 'required';
ALTER TABLE plans ADD COLUMN source TEXT NOT NULL DEFAULT 'agent';

-- A comment's author: the operator (every comment until now), an agent, or
-- a critic, whose comment is a finding of a refinement: its severity,
-- title, detail, the finding's ID in its round, the refinement it came from
-- (origin) and how the author resolved it, kept as text so that new
-- resolutions need no migration.
ALTER TABLE plan_comments ADD COLUMN author_kind TEXT NOT NULL DEFAULT 'operator';
ALTER TABLE plan_comments ADD COLUMN severity TEXT NOT NULL DEFAULT '';
ALTER TABLE plan_comments ADD COLUMN title TEXT NOT NULL DEFAULT '';
ALTER TABLE plan_comments ADD COLUMN detail TEXT NOT NULL DEFAULT '';
ALTER TABLE plan_comments ADD COLUMN finding_id TEXT NOT NULL DEFAULT '';
ALTER TABLE plan_comments ADD COLUMN origin TEXT NOT NULL DEFAULT '';
ALTER TABLE plan_comments ADD COLUMN round INTEGER NOT NULL DEFAULT 0;
ALTER TABLE plan_comments ADD COLUMN resolution TEXT NOT NULL DEFAULT '';
ALTER TABLE plan_comments ADD COLUMN resolution_quote TEXT NOT NULL DEFAULT '';

-- A finding is one comment, however often its round is read.
CREATE UNIQUE INDEX IF NOT EXISTS idx_plan_comments_finding ON plan_comments(plan_id, origin, round, finding_id)
    WHERE author_kind = 'critic';
