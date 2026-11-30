-- The state engine's disagreement log (LEG-739): where a surface (the board
-- card, Shipping, a run, Attention) says otherwise than a work item's state.
-- One open row (resolved_at '') for an item and surface at a time; a row is
-- written once for each pair of answers, and dropped 30 days after it was
-- recorded once it is resolved. No foreign keys: the log outlives the card.
CREATE TABLE IF NOT EXISTS work_disagreements (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id      TEXT NOT NULL,
    surface      TEXT NOT NULL,
    item_says    TEXT NOT NULL,
    surface_says TEXT NOT NULL,
    rule         TEXT NOT NULL DEFAULT '',
    revision     INTEGER NOT NULL,
    at           TEXT NOT NULL,
    resolved_at  TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_work_disagreements_open ON work_disagreements (task_id, surface) WHERE resolved_at = '';
CREATE INDEX IF NOT EXISTS idx_work_disagreements_at ON work_disagreements (at);
