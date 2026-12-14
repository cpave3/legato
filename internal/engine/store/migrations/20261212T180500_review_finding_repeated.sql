-- LEG-1101 (spec LEG-1055 phase 4): repeated nits. The repeat-nit Finding
-- post-processor keeps a nit it leaves out of a pass's review on the pass,
-- in status 'repeated', with the earlier finding of the loop it repeats
-- (repeats, '' for any other finding). SQLite cannot change a CHECK, so
-- review_loop_findings is made again with every row. Nothing references
-- it, so dropping it cascades nowhere.
CREATE TABLE IF NOT EXISTS review_loop_findings_repeated (
    loop_id TEXT NOT NULL REFERENCES review_loops(id) ON DELETE CASCADE,
    id TEXT NOT NULL,
    pass INTEGER NOT NULL,
    pr INTEGER NOT NULL,
    severity TEXT NOT NULL CHECK (severity IN ('blocking', 'nit')),
    critical INTEGER NOT NULL DEFAULT 0,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    path TEXT NOT NULL DEFAULT '',
    line INTEGER NOT NULL DEFAULT 0,
    start_line INTEGER NOT NULL DEFAULT 0,
    side TEXT NOT NULL DEFAULT '',
    comment_id INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved', 'repeated')),
    ruled_pass INTEGER NOT NULL DEFAULT 0,
    ruling TEXT NOT NULL DEFAULT '',
    repeats TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (loop_id, id)
);
INSERT INTO review_loop_findings_repeated (loop_id, id, pass, pr, severity, critical, title, body, path, line, start_line, side,
        comment_id, status, ruled_pass, ruling)
    SELECT loop_id, id, pass, pr, severity, critical, title, body, path, line, start_line, side,
        comment_id, status, ruled_pass, ruling
    FROM review_loop_findings;
DROP TABLE review_loop_findings;
ALTER TABLE review_loop_findings_repeated RENAME TO review_loop_findings;
CREATE INDEX IF NOT EXISTS idx_review_loop_findings_pass ON review_loop_findings(loop_id, pass);
