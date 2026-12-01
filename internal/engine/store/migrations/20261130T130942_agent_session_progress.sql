-- The progress clock (LEG-741). A session's last tool call (written at most
-- every 30 seconds), since when a tool call of it runs ('' for none), and
-- when its activity last changed.
ALTER TABLE agent_sessions ADD COLUMN last_tool_at TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN tool_since TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN activity_at TEXT NOT NULL DEFAULT '';
