-- LEG-795: the operator's favourite workflows on each kind of page the
-- browser extension's sidebar reads (github.pr, jira.issue, site:<host>,
-- ...), in the order the sidebar lists them. A kind is a name of Legato's
-- page registry, not a row anywhere, so a site Legato learns to read needs
-- no change here.
CREATE TABLE IF NOT EXISTS workflow_favorites (
    kind TEXT NOT NULL,
    workflow TEXT NOT NULL,
    position INTEGER NOT NULL,
    PRIMARY KEY (kind, workflow)
);
