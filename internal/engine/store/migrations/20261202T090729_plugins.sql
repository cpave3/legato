-- Plugins (LEG-759). plugin_states is whether each plugin of the plugins
-- folder (plugins.dir) is on, by folder name; one with no row is on. The
-- plugins themselves are files on disk, never in the database.
-- plugin_values is what each plugin's page keeps for a task; it goes with
-- the task.
CREATE TABLE IF NOT EXISTS plugin_states (
    name       TEXT PRIMARY KEY,
    enabled    INTEGER NOT NULL,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE TABLE IF NOT EXISTS plugin_values (
    plugin     TEXT NOT NULL,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    key        TEXT NOT NULL,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (plugin, task_id, key)
);
CREATE INDEX IF NOT EXISTS idx_plugin_values_task ON plugin_values(task_id);
