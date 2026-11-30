-- When a running agent's turn last ended for good (working or waiting to
-- anything else), which a Stop its managed hooks blocked does not (LEG-727).
ALTER TABLE agent_sessions ADD COLUMN turn_ended_at TEXT NOT NULL DEFAULT '';
