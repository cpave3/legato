-- A workflow subscription has its own cursor, independent of agent watches.
CREATE TABLE IF NOT EXISTS reeve_run_watches (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
 event TEXT NOT NULL,
 path TEXT NOT NULL,
 seen TEXT NOT NULL,
 UNIQUE(run_id,event,path)
);
