-- Where each pull request stands (LEG-725): one row per pull request, as
-- Legato last read it from GitHub at its head, whichever surface asked.
-- repo is in lower case. status is the read (service.PRStatus, JSON) and
-- read_at when it began; changed_at when a read last differed. stale_at is
-- when a push to its branch was seen, '' when a read has followed it;
-- unsettled says the next read is likely to differ.
CREATE TABLE IF NOT EXISTS pr_status (
    repo       TEXT NOT NULL,
    number     INTEGER NOT NULL,
    branch     TEXT NOT NULL DEFAULT '',
    head       TEXT NOT NULL DEFAULT '',
    state      TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL,
    unsettled  INTEGER NOT NULL DEFAULT 0,
    read_at    TEXT NOT NULL,
    changed_at TEXT NOT NULL,
    stale_at   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (repo, number)
);
CREATE INDEX IF NOT EXISTS idx_pr_status_branch ON pr_status (repo, branch);
