-- Knowledge rooms (LEG-1048): a page of the knowledge base edited live in
-- the web UI by the operator and an agent. A room is the page's text and an
-- ordered log of CodeMirror change sets (room_updates); every process may
-- add to the log, and an add counts only at the room's head version, so the
-- version column is the authority. base_text is the page's body as the file
-- at base_file_version holds it, and pending the change set (JSON, '' for
-- none) from base_text to head: what the room has not saved. saving_version
-- and saving_text are a save under way, so a save whose record failed is
-- known again. selection is the operator's last selection (JSON, '' for
-- none). At most one room per page: closing deletes it with its log.
CREATE TABLE IF NOT EXISTS knowledge_rooms (
    id                TEXT PRIMARY KEY,
    root              TEXT NOT NULL,
    path              TEXT NOT NULL,
    path_key          TEXT NOT NULL,
    version           INTEGER NOT NULL DEFAULT 0,
    head              TEXT NOT NULL,
    base_text         TEXT NOT NULL,
    base_file_version TEXT NOT NULL,
    pending           TEXT NOT NULL DEFAULT '',
    dirty_since       TEXT NOT NULL DEFAULT '',
    saved_version     INTEGER NOT NULL DEFAULT 0,
    saved_at          TEXT NOT NULL DEFAULT '',
    saving_version    INTEGER NOT NULL DEFAULT -1,
    saving_text       TEXT NOT NULL DEFAULT '',
    save_error        TEXT NOT NULL DEFAULT '',
    outside_at        TEXT NOT NULL DEFAULT '',
    closing           INTEGER NOT NULL DEFAULT 0,
    paired_task       TEXT NOT NULL DEFAULT '',
    paired_execution  TEXT NOT NULL DEFAULT '',
    selection         TEXT NOT NULL DEFAULT '',
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    last_seen_at      TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_knowledge_rooms_page ON knowledge_rooms(root, path_key);
CREATE TABLE IF NOT EXISTS knowledge_room_updates (
    room_id     TEXT NOT NULL REFERENCES knowledge_rooms(id) ON DELETE CASCADE,
    version     INTEGER NOT NULL,
    client_id   TEXT NOT NULL,
    author_kind TEXT NOT NULL,
    author      TEXT NOT NULL DEFAULT '',
    changes     TEXT NOT NULL,
    at          TEXT NOT NULL,
    PRIMARY KEY (room_id, version)
);
