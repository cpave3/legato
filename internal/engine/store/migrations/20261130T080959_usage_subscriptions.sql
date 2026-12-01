-- The subscription that served each request (LEG-751): a usage reader's ID
-- (claude, claude:work, codex, opencode), manticore:<upstream> for one no
-- meter is read of, or '' while it is not known. Requests through Manticore
-- get theirs once Manticore says which upstream served them.
ALTER TABLE usage_events ADD COLUMN subscription TEXT NOT NULL DEFAULT '';
UPDATE usage_events SET subscription = CASE WHEN tool = 'codex' OR model LIKE 'codex/%' THEN 'codex'
    WHEN model LIKE 'opencode/%' OR model LIKE 'opencode-go/%' THEN 'opencode' ELSE '' END WHERE tool <> 'claude-code';
UPDATE usage_events SET subscription = COALESCE((SELECT CASE WHEN s.account IN ('', 'default') THEN 'claude' ELSE 'claude:' || s.account END
    FROM usage_spans s WHERE s.id = usage_events.span_id), 'claude') WHERE tool = 'claude-code';
CREATE INDEX IF NOT EXISTS idx_usage_events_unattributed ON usage_events(at_ms) WHERE subscription = '';

-- Rollups keep it in their key, so the table is made again.
CREATE TABLE usage_rollups_new (
    day                TEXT NOT NULL,
    span_id            INTEGER NOT NULL,
    tool               TEXT NOT NULL,
    model              TEXT NOT NULL,
    subscription       TEXT NOT NULL,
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
    PRIMARY KEY (day, span_id, tool, model, subscription, subagent, compaction, estimated)
) WITHOUT ROWID;
INSERT INTO usage_rollups_new SELECT r.day, r.span_id, r.tool, r.model,
    CASE WHEN r.tool = 'codex' OR (r.tool <> 'claude-code' AND r.model LIKE 'codex/%') THEN 'codex'
        WHEN r.tool <> 'claude-code' AND (r.model LIKE 'opencode/%' OR r.model LIKE 'opencode-go/%') THEN 'opencode'
        WHEN r.tool <> 'claude-code' THEN '' ELSE COALESCE((SELECT CASE WHEN s.account IN ('', 'default') THEN 'claude' ELSE 'claude:' || s.account END
        FROM usage_spans s WHERE s.id = r.span_id), 'claude') END,
    r.subagent, r.compaction, r.estimated, r.requests, r.unpriced, r.input_tokens, r.output_tokens, r.cache_read_tokens, r.cache_write_tokens, r.cost_microusd
    FROM usage_rollups r;
DROP TABLE usage_rollups;
ALTER TABLE usage_rollups_new RENAME TO usage_rollups;

-- What each meter last read, and when it last changed.
CREATE TABLE IF NOT EXISTS usage_meters (
    provider  TEXT NOT NULL,
    meter     TEXT NOT NULL,
    percent   REAL NOT NULL,
    resets_ms INTEGER NOT NULL DEFAULT 0,
    read_ms   INTEGER NOT NULL,
    since_ms  INTEGER NOT NULL,
    PRIMARY KEY (provider, meter)
);

-- Each rise of a meter, in points of its window: it is shared among the
-- subscription's requests of (from_ms, to_ms].
CREATE TABLE IF NOT EXISTS usage_meter_moves (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    provider TEXT NOT NULL,
    meter    TEXT NOT NULL,
    from_ms  INTEGER NOT NULL,
    to_ms    INTEGER NOT NULL,
    points   REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_usage_meter_moves_to ON usage_meter_moves(to_ms);
