-- The agent slot of its task an execution ran in (LEG-1052): main, or a named
-- slot such as reviewer. An agents list row is one slot's agent, so its
-- working time and activity timeline are that slot's executions'. Needs
-- executions (055) and agent_sessions.slot (089); a legacy database built in
-- part without agent_sessions gets the column and no backfill
-- (migration_legacy.go). Executions whose session row is still there take
-- its slot; older ones stay main.
ALTER TABLE executions ADD COLUMN slot TEXT NOT NULL DEFAULT 'main';
CREATE INDEX IF NOT EXISTS idx_executions_execution_task_slot ON executions(execution_task_id, slot);
-- The backfill.
UPDATE executions SET slot = (SELECT a.slot FROM agent_sessions a WHERE a.id = executions.agent_session_id)
WHERE agent_session_id IS NOT NULL
  AND EXISTS (SELECT 1 FROM agent_sessions a WHERE a.id = executions.agent_session_id AND a.slot != 'main');
