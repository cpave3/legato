-- LEG-1033: a command.run step runs in one host's process. Its claim says
-- which, and until when the command may still be running (its timeout and
-- a grace): a host that finds the step still waiting past that knows the
-- process that ran it stopped, fails the step and removes its clone
-- (clone_id, a job_clones row). Needs workflow_step_attempts.
CREATE TABLE IF NOT EXISTS workflow_command_claims (
    attempt_id  TEXT PRIMARY KEY,
    holder      TEXT NOT NULL,
    claimed_ms  INTEGER NOT NULL,
    expires_ms  INTEGER NOT NULL,
    clone_id    INTEGER NOT NULL DEFAULT 0
);
