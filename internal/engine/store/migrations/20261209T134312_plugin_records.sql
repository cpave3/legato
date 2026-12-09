-- Plugin records (LEG-1042): what a plugin's store tools keep for a task,
-- one row per call, and the files those calls named, copied out of the
-- agent's work tree (the bytes are files under <data_dir>/plugin-files,
-- named by the row's id). Both go with the task. plugin_states and
-- plugin_values are 20261202T090729_plugins's.
CREATE TABLE IF NOT EXISTS plugin_records (
    seq          INTEGER PRIMARY KEY AUTOINCREMENT,
    id           TEXT NOT NULL UNIQUE,
    plugin       TEXT NOT NULL,
    task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    tool         TEXT NOT NULL,
    input        TEXT NOT NULL,
    agent_id     TEXT NOT NULL,
    execution_id TEXT NOT NULL DEFAULT '',
    branch       TEXT NOT NULL DEFAULT '',
    head         TEXT NOT NULL DEFAULT '',
    truncated    TEXT NOT NULL DEFAULT '[]',
    created_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_plugin_records_plugin_task ON plugin_records(plugin, task_id, seq);
CREATE INDEX IF NOT EXISTS idx_plugin_records_task ON plugin_records(task_id);
CREATE TABLE IF NOT EXISTS plugin_files (
    id         TEXT PRIMARY KEY,
    record_id  TEXT NOT NULL REFERENCES plugin_records(id) ON DELETE CASCADE,
    plugin     TEXT NOT NULL,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    size       INTEGER NOT NULL,
    media_type TEXT NOT NULL,
    sha256     TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_plugin_files_plugin_task ON plugin_files(plugin, task_id);
CREATE INDEX IF NOT EXISTS idx_plugin_files_record ON plugin_files(record_id);
CREATE INDEX IF NOT EXISTS idx_plugin_files_task ON plugin_files(task_id);
