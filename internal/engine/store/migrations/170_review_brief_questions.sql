-- Review brief 3/3: a question the operator asked about a review brief's
-- item, through the tour's Q&A, names the item ('' for a step's question).
ALTER TABLE review_transcript ADD COLUMN brief_item_id TEXT NOT NULL DEFAULT '';

-- A brief item the operator flags goes back to the review loop as an item
-- of kind brief, which the author answers as a blocking finding. SQLite
-- cannot alter a CHECK, so review_loop_items is rebuilt with the same rows.
CREATE TABLE review_loop_items_v170 (
    loop_id TEXT NOT NULL REFERENCES review_loops(id) ON DELETE CASCADE,
    id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('blocking', 'nit', 'comment', 'check', 'mergeability', 'merged', 'brief')),
    pass INTEGER NOT NULL,
    repo TEXT NOT NULL DEFAULT '',
    pr INTEGER NOT NULL DEFAULT 0,
    path TEXT NOT NULL DEFAULT '',
    line INTEGER NOT NULL DEFAULT 0,
    url TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1,
    outdated INTEGER NOT NULL DEFAULT 0,
    author TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL DEFAULT '',
    thread_comment_id INTEGER NOT NULL DEFAULT 0,
    source_id TEXT NOT NULL DEFAULT '',
    answer TEXT NOT NULL DEFAULT '',
    answer_note TEXT NOT NULL DEFAULT '',
    answered_at TEXT NOT NULL DEFAULT '',
    answer_marker TEXT NOT NULL DEFAULT '',
    posted INTEGER NOT NULL DEFAULT 0,
    closed INTEGER NOT NULL DEFAULT 0,
    delivered INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    PRIMARY KEY (loop_id, id)
);
INSERT INTO review_loop_items_v170 (loop_id, id, kind, pass, repo, pr, path, line, url, version, outdated, author, title, body,
    thread_comment_id, source_id, answer, answer_note, answered_at, answer_marker, posted, closed, delivered, created_at)
SELECT loop_id, id, kind, pass, repo, pr, path, line, url, version, outdated, author, title, body,
    thread_comment_id, source_id, answer, answer_note, answered_at, answer_marker, posted, closed, delivered, created_at FROM review_loop_items;
DROP TABLE review_loop_items;
ALTER TABLE review_loop_items_v170 RENAME TO review_loop_items;
CREATE INDEX IF NOT EXISTS idx_review_loop_items_pass ON review_loop_items(loop_id, pass);
