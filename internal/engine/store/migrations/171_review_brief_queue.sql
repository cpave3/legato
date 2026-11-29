-- A review loop's brief is a review queue entry of its own (sn1xq0e4), so
-- it shows when the task has no ready tour (agents.reviews off).
-- queue_done_at: when the operator completed or removed the entry; a later
-- revision is a new row, so it enters the queue again.
ALTER TABLE review_briefs ADD COLUMN queue_done_at TEXT NOT NULL DEFAULT '';
-- bases: {"<pr>": "<sha>"}, the commit each layer's changes are read from
-- (the layer below's head, else the merge-base with its base branch), fixed
-- when the brief is written, so a merge later never empties the diff.
ALTER TABLE review_briefs ADD COLUMN bases TEXT NOT NULL DEFAULT '{}';

-- The questions the operator asks about a brief's items, and the author's
-- answers, kept with the loop and the item's key, so they carry across the
-- loop's revisions and need no review tour. task_id is the agent asked.
CREATE TABLE IF NOT EXISTS review_brief_messages (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    loop_id      TEXT NOT NULL,
    brief_id     TEXT NOT NULL,
    item_id      TEXT NOT NULL,
    item_key     TEXT NOT NULL,
    task_id      TEXT NOT NULL DEFAULT '',
    kind         TEXT NOT NULL CHECK (kind IN ('question', 'answer')),
    author       TEXT NOT NULL,
    body         TEXT NOT NULL,
    delivered_at TEXT,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_review_brief_messages_item ON review_brief_messages (loop_id, item_key, id);
