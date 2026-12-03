-- Designs (LEG-768): canvases of live HTML frames that agents submit to a
-- task, separate from plans. A design is named per task; each submission is
-- an immutable revision. A revision's files are kept on disk by content hash
-- (<data_dir>/design-files/); design_files names them. Comments are pins on
-- a frame (frame_id, x, y as fractions of the frame) or general (no frame),
-- made on one revision and shown on later ones as from it. Needs tasks.
CREATE TABLE IF NOT EXISTS designs (
    id                 TEXT PRIMARY KEY,
    task_id            TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    name               TEXT NOT NULL DEFAULT '',
    title              TEXT NOT NULL,
    summary            TEXT NOT NULL DEFAULT '',
    status             TEXT NOT NULL DEFAULT 'proposed',
    latest_revision    INTEGER NOT NULL DEFAULT 0,
    author_task_id     TEXT NOT NULL DEFAULT '',
    author_slot        TEXT NOT NULL DEFAULT '',
    source_bundle_path TEXT NOT NULL DEFAULT '',
    approved_at        DATETIME,
    rejected_at        DATETIME,
    completed_at       DATETIME,
    created_at         DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at         DATETIME NOT NULL DEFAULT (datetime('now')),
    UNIQUE (task_id, name)
);
CREATE INDEX IF NOT EXISTS idx_designs_status ON designs(status, updated_at DESC);

CREATE TABLE IF NOT EXISTS design_revisions (
    id            TEXT PRIMARY KEY,
    design_id     TEXT NOT NULL REFERENCES designs(id) ON DELETE CASCADE,
    revision      INTEGER NOT NULL,
    manifest_json TEXT NOT NULL,
    bytes         INTEGER NOT NULL DEFAULT 0,
    created_at    DATETIME NOT NULL DEFAULT (datetime('now')),
    UNIQUE (design_id, revision)
);

CREATE TABLE IF NOT EXISTS design_files (
    revision_id  TEXT NOT NULL REFERENCES design_revisions(id) ON DELETE CASCADE,
    path         TEXT NOT NULL,
    sha256       TEXT NOT NULL,
    size         INTEGER NOT NULL,
    content_type TEXT NOT NULL,
    PRIMARY KEY (revision_id, path)
);
CREATE INDEX IF NOT EXISTS idx_design_files_sha ON design_files(sha256);

CREATE TABLE IF NOT EXISTS design_comments (
    id            TEXT PRIMARY KEY,
    design_id     TEXT NOT NULL REFERENCES designs(id) ON DELETE CASCADE,
    revision_id   TEXT NOT NULL REFERENCES design_revisions(id) ON DELETE CASCADE,
    revision      INTEGER NOT NULL,
    frame_id      TEXT NOT NULL DEFAULT '',
    x             REAL,
    y             REAL,
    viewport_w    INTEGER NOT NULL DEFAULT 0,
    viewport_h    INTEGER NOT NULL DEFAULT 0,
    hint_selector TEXT NOT NULL DEFAULT '',
    hint_text     TEXT NOT NULL DEFAULT '',
    body          TEXT NOT NULL,
    submitted_at  DATETIME,
    resolved_at   DATETIME,
    created_at    DATETIME NOT NULL DEFAULT (datetime('now')),
    updated_at    DATETIME NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_design_comments_design ON design_comments(design_id, created_at);
