-- LEG-835: the knowledge base's index. Every table the knowledge base needs,
-- so later tickets add none (a gap found later is a migration of its own).
-- The pages themselves are Markdown files under the knowledge root; these
-- rows are what Legato knows of them. See docs/ai/knowledge.md.

-- One row per page under a root. root is the root's absolute path with
-- links resolved; path the real path relative to it, /-separated, with .md;
-- path_key and base_key are folded (NFC, then lower case).
CREATE TABLE IF NOT EXISTS knowledge_pages (
    id INTEGER PRIMARY KEY,
    root TEXT NOT NULL,
    path TEXT NOT NULL,
    path_key TEXT NOT NULL,
    base_key TEXT NOT NULL,
    title TEXT NOT NULL,
    h1 TEXT,
    aliases TEXT NOT NULL DEFAULT '[]',
    frontmatter TEXT,
    frontmatter_error TEXT,
    size INTEGER,
    mtime_ns INTEGER,
    ctime_ns INTEGER,
    inode INTEGER,
    change_key TEXT NOT NULL,
    version TEXT NOT NULL,
    -- The original's path, for an Obsidian Sync conflicted copy (LEG-842).
    conflict_of TEXT,
    first_seen_at TEXT NOT NULL,
    changed_at TEXT NOT NULL,
    indexed_at TEXT NOT NULL,
    UNIQUE (root, path_key)
);
CREATE INDEX IF NOT EXISTS idx_knowledge_pages_base ON knowledge_pages(root, base_key);

CREATE TABLE IF NOT EXISTS knowledge_tags (
    page_id INTEGER NOT NULL REFERENCES knowledge_pages(id) ON DELETE CASCADE,
    tag_key TEXT NOT NULL,
    tag TEXT NOT NULL,
    PRIMARY KEY (page_id, tag_key)
);
CREATE INDEX IF NOT EXISTS idx_knowledge_tags_key ON knowledge_tags(tag_key);

-- Links from a page to other pages (LEG-839).
CREATE TABLE IF NOT EXISTS knowledge_links (
    id INTEGER PRIMARY KEY,
    page_id INTEGER NOT NULL REFERENCES knowledge_pages(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('wikilink', 'embed', 'markdown', 'frontmatter')),
    raw TEXT NOT NULL,
    link_path TEXT NOT NULL,
    subpath TEXT NOT NULL DEFAULT '',
    display TEXT NOT NULL DEFAULT '',
    line INTEGER,
    base_key TEXT NOT NULL,
    target_page_id INTEGER NULL REFERENCES knowledge_pages(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_knowledge_links_target ON knowledge_links(target_page_id);
CREATE INDEX IF NOT EXISTS idx_knowledge_links_base ON knowledge_links(base_key);

-- Every write Legato made to a page, with who made it. Versions are
-- sha256:<hex>; hash_before is empty for a create.
CREATE TABLE IF NOT EXISTS knowledge_writes (
    id INTEGER PRIMARY KEY,
    root TEXT NOT NULL,
    path TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('create', 'edit', 'append', 'replace')),
    hash_before TEXT NOT NULL DEFAULT '',
    hash_after TEXT NOT NULL,
    instance_id TEXT NOT NULL DEFAULT '',
    task_id TEXT NOT NULL DEFAULT '',
    execution_id TEXT NOT NULL DEFAULT '',
    agent_tool TEXT NOT NULL DEFAULT '',
    run_id TEXT NOT NULL DEFAULT '',
    step_id TEXT NOT NULL DEFAULT '',
    repo TEXT NOT NULL DEFAULT '',
    written_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_knowledge_writes_task ON knowledge_writes(task_id);
CREATE INDEX IF NOT EXISTS idx_knowledge_writes_run ON knowledge_writes(run_id, step_id);

-- Search. rowid is the page's id, written in Go in the page's transaction
-- (no triggers). The column order is fixed: bm25 weights are positional
-- (LEG-838). aliases, tags and headings are joined with newlines; body is
-- the file without its frontmatter.
CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_fts USING fts5(
    title, aliases, tags, headings, path, body,
    tokenize = 'porter unicode61 remove_diacritics 2',
    prefix = '2 3'
);

-- The rescan's record of each root (LEG-842).
CREATE TABLE IF NOT EXISTS knowledge_scans (
    root TEXT PRIMARY KEY,
    last_scan_at TEXT,
    page_count INTEGER,
    conflicted INTEGER,
    unavailable_since TEXT,
    error TEXT
);

-- Obsidian Sync's state (LEG-848, LEG-849): one row.
CREATE TABLE IF NOT EXISTS knowledge_sync (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    state TEXT,
    detail TEXT,
    since TEXT,
    pid INTEGER,
    duplicate TEXT,
    auth_failing_since TEXT,
    last_synced_at TEXT,
    retry_requested_at TEXT
);
