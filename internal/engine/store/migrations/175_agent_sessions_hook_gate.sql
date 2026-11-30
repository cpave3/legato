-- What a held Stop waits on, for display only ("checking codeeval"); '' when
-- no stop is held. Never an activity: the agent stays working (LEG-700).
ALTER TABLE agent_sessions ADD COLUMN hook_gate TEXT NOT NULL DEFAULT '';
