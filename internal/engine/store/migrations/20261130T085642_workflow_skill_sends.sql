-- A managed skill an agent.message step runs on its agent (LEG-752): kept
-- until the agent's turn ends, so a restart neither loses nor repeats it.
-- claimed_at is the host sending it; sent_at, once it and the step's
-- contract are delivered. contract is empty for a step that waits for nothing.
CREATE TABLE IF NOT EXISTS workflow_skill_sends (
    attempt_id TEXT PRIMARY KEY,
    run_id     TEXT NOT NULL,
    path       TEXT NOT NULL,
    skill      TEXT NOT NULL,
    args       TEXT NOT NULL DEFAULT '',
    contract   TEXT NOT NULL DEFAULT '',
    claimed_at TEXT NOT NULL DEFAULT '',
    sent_at    TEXT NOT NULL DEFAULT ''
);
