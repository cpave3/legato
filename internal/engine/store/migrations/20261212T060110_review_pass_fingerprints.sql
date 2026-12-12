-- LEG-1096: each review pass's per-file fingerprints, per pull request:
-- the patch ID of every file the pull request's pinned head changes from
-- its base (the merge-base of its base branch and that head). Written once
-- a pass is pinned; nothing reads them under the legato-v1 preset. A pass
-- pinned again under its number (after a discard) replaces them.
CREATE TABLE IF NOT EXISTS review_pass_fingerprints (
    loop_id TEXT NOT NULL REFERENCES review_loops(id) ON DELETE CASCADE,
    pass INTEGER NOT NULL,
    pr INTEGER NOT NULL,
    path TEXT NOT NULL,
    old_path TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    binary INTEGER NOT NULL DEFAULT 0,
    patch_id TEXT NOT NULL,
    base_sha TEXT NOT NULL,
    head_sha TEXT NOT NULL,
    PRIMARY KEY (loop_id, pass, pr, path)
);
