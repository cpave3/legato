-- How many messages wait in a Claude Code session that was stopped from its
-- terminal, which takes none until a person types there (LEG-1122). For
-- display: the mod keeps the messages.
ALTER TABLE agent_sessions ADD COLUMN held_messages INTEGER NOT NULL DEFAULT 0;
