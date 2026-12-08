-- LEG-926: the knowledge index keeps several roots apart. Rows were already
-- keyed by root (knowledge_pages.root); this records which roots are the
-- operator's (the configured vault, now and before) and which an eval
-- trial's, so a scan of the operator's vault drops only the operator's old
-- roots and never a trial's. Every root already indexed is the operator's:
-- no row changes and nothing is indexed again. Needs knowledge_pages and
-- knowledge_scans (20261205T125047_knowledge). See docs/ai/knowledge.md.
CREATE TABLE IF NOT EXISTS knowledge_roots (
    root TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('operator', 'trial')),
    -- The eval trial whose root it is; '' for the operator's.
    trial_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

INSERT OR IGNORE INTO knowledge_roots (root, kind, created_at)
    SELECT root, 'operator', strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
    FROM (SELECT root FROM knowledge_pages UNION SELECT root FROM knowledge_scans);
