-- An execution's eval mark (LEG-921, spec LEG-905): 'shadow' for the agent
-- of a shadow run, 'eval' for a pure trial's, '' for any other. It is set
-- once at spawn, beside read_only, and the broker, the host broker and
-- Legato's MCP server read it to refuse what a trial may not do.
ALTER TABLE executions ADD COLUMN eval_mark TEXT NOT NULL DEFAULT '' CHECK (eval_mark IN ('', 'shadow', 'eval'));
