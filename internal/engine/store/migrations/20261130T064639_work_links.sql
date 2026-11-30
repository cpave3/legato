-- Links (LEG-737): the one work item (a card) each thread of work belongs
-- to. A thread is a run, loop, pr, agent, brief, attention item, approval,
-- operator item, handoff, clone or plan; task_id is NULL for one tied to no
-- work, via is the rule of internal/service/work_links.go that decided.
CREATE TABLE IF NOT EXISTS work_links (
    kind       TEXT NOT NULL,
    thread_id  TEXT NOT NULL,
    task_id    TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    via        TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL,
    PRIMARY KEY (kind, thread_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_work_links_task ON work_links (task_id);
-- Which runs name a task: its own run, and those whose steps worked on it
-- (a finished step's agent is remembered by its execution alone).
CREATE INDEX IF NOT EXISTS idx_workflow_runs_task ON workflow_runs (task_id);
CREATE INDEX IF NOT EXISTS idx_workflow_attempts_task ON workflow_step_attempts (task_id);
CREATE INDEX IF NOT EXISTS idx_executions_execution_task ON executions (execution_task_id);
