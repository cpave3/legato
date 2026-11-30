-- What started an agent (LEG-738): service.StartKind, recorded on its
-- execution by the one place agents start. '' is an execution from before
-- this; a start that named no kind is 'unknown'.
ALTER TABLE executions ADD COLUMN start_kind TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_executions_started ON executions(started_at);
