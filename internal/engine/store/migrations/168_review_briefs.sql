-- Review briefs (LEG review brief 1/3): after a review loop approves, a
-- read-only briefer lists only what needs the operator. One row per brief,
-- revisioned per loop, so a later brief is compared with the one before it
-- (previous_id) and its items carry their outcomes over by key.
CREATE TABLE IF NOT EXISTS review_briefs (
    id               TEXT PRIMARY KEY,
    loop_id          TEXT NOT NULL,
    run_id           TEXT NOT NULL DEFAULT '',
    attempt_id       TEXT NOT NULL DEFAULT '',
    step_path        TEXT NOT NULL DEFAULT '',
    -- host_task: the loop's run task, which holds the briefer slot;
    -- task_id: the board card the brief is about ('' when none).
    host_task        TEXT NOT NULL DEFAULT '',
    task_id          TEXT NOT NULL DEFAULT '',
    revision         INTEGER NOT NULL,
    previous_id      TEXT NOT NULL DEFAULT '',
    -- collecting, briefing, ready or failed.
    state            TEXT NOT NULL,
    -- heads: {"<pr>": "<sha>"}, the approved head of each layer; signals:
    -- what the collector found, as given to the briefer.
    heads            TEXT NOT NULL DEFAULT '{}',
    signals          TEXT NOT NULL DEFAULT '{}',
    nothing_needed   INTEGER NOT NULL DEFAULT 0,
    reason           TEXT NOT NULL DEFAULT '',
    execution_id     TEXT NOT NULL DEFAULT '',
    briefer_settings TEXT NOT NULL DEFAULT '',
    deaths           INTEGER NOT NULL DEFAULT 0,
    started_at       TEXT NOT NULL DEFAULT '',
    ended_at         TEXT NOT NULL DEFAULT '',
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE (loop_id, revision)
);
CREATE INDEX IF NOT EXISTS idx_review_briefs_task ON review_briefs (task_id);
CREATE INDEX IF NOT EXISTS idx_review_briefs_attempt ON review_briefs (run_id, attempt_id);

-- The items of a brief, in order (seq). key is an item's identity across
-- revisions; change says how it stands against the previous brief (new,
-- changed, unchanged, or resolved: an item of the previous brief this one
-- no longer has). outcome is what the operator did with it.
CREATE TABLE IF NOT EXISTS review_brief_items (
    brief_id     TEXT NOT NULL REFERENCES review_briefs(id) ON DELETE CASCADE,
    id           TEXT NOT NULL,
    seq          INTEGER NOT NULL,
    key          TEXT NOT NULL,
    kind         TEXT NOT NULL,
    severity     TEXT NOT NULL,
    title        TEXT NOT NULL DEFAULT '',
    why_human    TEXT NOT NULL DEFAULT '',
    check_text   TEXT NOT NULL DEFAULT '',
    source       TEXT NOT NULL DEFAULT '{}',
    anchors      TEXT NOT NULL DEFAULT '[]',
    change       TEXT NOT NULL DEFAULT 'new',
    outcome      TEXT NOT NULL DEFAULT '',
    outcome_note TEXT NOT NULL DEFAULT '',
    outcome_at   TEXT NOT NULL DEFAULT '',
    outcome_by   TEXT NOT NULL DEFAULT '',
    loop_item_id TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    PRIMARY KEY (brief_id, id)
);

-- The comment a brief was posted as on each pull request of a loop, so a
-- later post updates it instead of adding another.
CREATE TABLE IF NOT EXISTS review_brief_posts (
    loop_id    TEXT NOT NULL,
    pr         INTEGER NOT NULL,
    comment_id INTEGER NOT NULL DEFAULT 0,
    marker     TEXT NOT NULL DEFAULT '',
    brief_id   TEXT NOT NULL DEFAULT '',
    posted_at  TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (loop_id, pr)
);
