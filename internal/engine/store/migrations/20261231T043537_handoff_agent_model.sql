-- LEG-1131: store an explicit launch model accepted on a remote handoff so the
-- worker launches its agent with that model (without overriding via profile tier).
-- Needs handoffs (initial handoffs table migration).
ALTER TABLE handoffs ADD COLUMN agent_model TEXT NOT NULL DEFAULT '';
