-- The card the operator chose for a thread that nothing ties to one (LEG-743):
-- a run, a review loop or an agent (its execution). A rule that finds a card
-- wins (internal/service/work_links.go).
CREATE TABLE IF NOT EXISTS work_link_choices (
    kind      TEXT NOT NULL,
    thread_id TEXT NOT NULL,
    task_id   TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    chosen_by TEXT NOT NULL DEFAULT '',
    chosen_at TEXT NOT NULL,
    PRIMARY KEY (kind, thread_id)
) WITHOUT ROWID;
