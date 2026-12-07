-- LEG-906: an agent's tool calls, one row per call, captured from its native
-- stream (source native) or imported from a transcript (source transcript,
-- LEG-907), and the capture record of each execution: whether its tool calls
-- are captured, from which source and since when, or why not. Coverage is
-- read from the record, never from a date. Arguments are never stored as
-- text: only their hash and size. Rows follow usage.retention.event_days.
CREATE TABLE IF NOT EXISTS agent_tool_calls (
    execution_id TEXT NOT NULL,
    call_id      TEXT NOT NULL,
    -- raw_name is the name as the agent tool gave it; name is normalized
    -- (lower case, mcp__<server>__<tool> as <server>/<tool>), mcp_server the
    -- MCP server of such a tool.
    raw_name     TEXT NOT NULL DEFAULT '',
    name         TEXT NOT NULL DEFAULT '',
    mcp_server   TEXT NOT NULL DEFAULT '',
    -- subagent is the sub-agent that made the call, '' for the agent itself.
    subagent     TEXT NOT NULL DEFAULT '',
    started_ms   INTEGER,
    ended_ms     INTEGER,
    -- outcome: ok, error, running (no end seen yet) or unknown.
    outcome      TEXT NOT NULL DEFAULT 'running',
    args_hash    TEXT,
    args_size    INTEGER,
    -- path is the file of a file tool (read, write, edit), NULL otherwise.
    path         TEXT,
    source       TEXT NOT NULL DEFAULT 'native',
    recorded_ms  INTEGER NOT NULL,
    PRIMARY KEY (execution_id, call_id)
);
CREATE INDEX IF NOT EXISTS agent_tool_calls_started ON agent_tool_calls (started_ms);

CREATE TABLE IF NOT EXISTS agent_tool_captures (
    execution_id   TEXT PRIMARY KEY,
    -- state: captured, partial or not_captured; reason says why it is not
    -- captured or only partly (no_capability, not_attached, ring_overflow).
    state          TEXT NOT NULL,
    reason         TEXT NOT NULL DEFAULT '',
    -- source of the capture once it began: native.
    source         TEXT NOT NULL DEFAULT '',
    began_ms       INTEGER,
    -- first_event_id is the first event the capture read; last_event_id the
    -- newest one it wrote a call from, where a reattach replays from.
    first_event_id TEXT NOT NULL DEFAULT '',
    last_event_id  TEXT NOT NULL DEFAULT '',
    -- pruned_ms: calls started before it were pruned with the usage events.
    pruned_ms      INTEGER,
    updated_ms     INTEGER NOT NULL
);
