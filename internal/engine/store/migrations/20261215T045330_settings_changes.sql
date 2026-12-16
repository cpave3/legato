-- One row for each settings change Legato applied (LEG-1106): a save in
-- Settings or through the API, or an edit of config.yaml, with how it
-- applied (now, new_sessions, restart) and why. Never the value: a value
-- may name or hold a secret. Needs no other table.
CREATE TABLE IF NOT EXISTS settings_changes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    setting    TEXT NOT NULL,
    name       TEXT NOT NULL DEFAULT '',
    change     TEXT NOT NULL,
    fields     TEXT NOT NULL DEFAULT '',
    applies    TEXT NOT NULL,
    detail     TEXT NOT NULL DEFAULT '',
    changed_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS settings_changes_at ON settings_changes (at);
