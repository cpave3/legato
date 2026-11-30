-- Token usage (LEG-734): what each model request of an agent used.
--
-- A usage span is what an execution's requests are for, from started_ms
-- until its next span: its task, slot and role, and its workflow step and
-- review loop when it has them. An execution has one from its start, and
-- another when it goes on to other work (a step that messages a running
-- agent, a review loop waiting for its author). Attribution is written
-- here once; an event only names its span. The root_* columns are the
-- outermost run a nested run was called from, and the step that called it,
-- so a nested run can be read either way; chain (JSON) is every run between
-- them, so a run in the middle can be read with the runs it called.
CREATE TABLE IF NOT EXISTS usage_spans (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    execution_id     TEXT NOT NULL,
    started_ms       INTEGER NOT NULL,
    task_id          TEXT NOT NULL DEFAULT '',
    task_key         TEXT NOT NULL DEFAULT '',
    task_title       TEXT NOT NULL DEFAULT '',
    agent_task_id    TEXT NOT NULL DEFAULT '',
    slot             TEXT NOT NULL DEFAULT 'main',
    role             TEXT NOT NULL DEFAULT '',
    tool             TEXT NOT NULL DEFAULT '',
    repo             TEXT NOT NULL DEFAULT '',
    account          TEXT NOT NULL DEFAULT '',
    profile          TEXT NOT NULL DEFAULT '',
    run_id           TEXT NOT NULL DEFAULT '',
    attempt_id       TEXT NOT NULL DEFAULT '',
    workflow         TEXT NOT NULL DEFAULT '',
    digest           TEXT NOT NULL DEFAULT '',
    step_path        TEXT NOT NULL DEFAULT '',
    root_run_id      TEXT NOT NULL DEFAULT '',
    root_workflow    TEXT NOT NULL DEFAULT '',
    root_digest      TEXT NOT NULL DEFAULT '',
    root_step_path   TEXT NOT NULL DEFAULT '',
    chain            TEXT NOT NULL DEFAULT '',
    loop_id          TEXT NOT NULL DEFAULT '',
    pass             INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_usage_spans_execution ON usage_spans(execution_id, started_ms);
CREATE INDEX IF NOT EXISTS idx_usage_spans_task ON usage_spans(task_id);
CREATE INDEX IF NOT EXISTS idx_usage_spans_run ON usage_spans(run_id);
CREATE INDEX IF NOT EXISTS idx_usage_spans_root_run ON usage_spans(root_run_id);
CREATE INDEX IF NOT EXISTS idx_usage_spans_loop ON usage_spans(loop_id);

-- One model request. request_id is the tool's own ID of it, so reading it
-- again never counts it twice. cost_microusd is NULL when no price is known
-- for its model. estimated says the tokens themselves are an estimate (a
-- compaction, whose request no tool records).
CREATE TABLE IF NOT EXISTS usage_events (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    execution_id       TEXT NOT NULL,
    span_id            INTEGER NOT NULL,
    at_ms              INTEGER NOT NULL,
    tool               TEXT NOT NULL,
    model              TEXT NOT NULL,
    request_id         TEXT NOT NULL,
    input_tokens       INTEGER NOT NULL DEFAULT 0,
    output_tokens      INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    cost_microusd      INTEGER,
    subagent           INTEGER NOT NULL DEFAULT 0,
    compaction         INTEGER NOT NULL DEFAULT 0,
    estimated          INTEGER NOT NULL DEFAULT 0,
    UNIQUE (tool, request_id)
);
CREATE INDEX IF NOT EXISTS idx_usage_events_time ON usage_events(at_ms);
CREATE INDEX IF NOT EXISTS idx_usage_events_span ON usage_events(span_id, at_ms);
CREATE INDEX IF NOT EXISTS idx_usage_events_execution ON usage_events(execution_id, at_ms);
CREATE INDEX IF NOT EXISTS idx_usage_events_unpriced ON usage_events(model) WHERE cost_microusd IS NULL;

-- Events past their retention, summed by local day, span and model.
CREATE TABLE IF NOT EXISTS usage_rollups (
    day                TEXT NOT NULL,
    span_id            INTEGER NOT NULL,
    tool               TEXT NOT NULL,
    model              TEXT NOT NULL,
    subagent           INTEGER NOT NULL,
    compaction         INTEGER NOT NULL,
    estimated          INTEGER NOT NULL,
    requests           INTEGER NOT NULL,
    unpriced           INTEGER NOT NULL,
    input_tokens       INTEGER NOT NULL,
    output_tokens      INTEGER NOT NULL,
    cache_read_tokens  INTEGER NOT NULL,
    cache_write_tokens INTEGER NOT NULL,
    cost_microusd      INTEGER NOT NULL,
    PRIMARY KEY (day, span_id, tool, model, subagent, compaction, estimated)
) WITHOUT ROWID;

-- The transcripts Claude Code's hooks named, how far each was read, and the
-- executions each was live in. state is the reader's own (JSON).
CREATE TABLE IF NOT EXISTS usage_transcripts (
    path       TEXT PRIMARY KEY,
    read_to    INTEGER NOT NULL DEFAULT 0,
    state      TEXT NOT NULL DEFAULT '',
    updated_ms INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS usage_transcript_runs (
    path         TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    seen_ms      INTEGER NOT NULL,
    hook         TEXT NOT NULL DEFAULT '', -- the managed hook whose own session it is
    PRIMARY KEY (path, execution_id)
);
CREATE INDEX IF NOT EXISTS idx_usage_transcript_runs_execution ON usage_transcript_runs(execution_id);

-- What was pruned: an event before it, read again from a transcript, is
-- not counted again.
CREATE TABLE IF NOT EXISTS usage_pruned (
    id        INTEGER PRIMARY KEY CHECK (id = 1),
    before_ms INTEGER NOT NULL
);
