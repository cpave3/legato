-- The Legato processes that deliver launch messages (launch_messages.owner,
-- from 096_launch_messages), each with when it last said it was alive. A
-- short-lived process, such as `legato workflow run` from a shell, can launch
-- an agent and exit before the agent tool is ready; a running Legato adopts
-- the messages of an owner that stopped beating (LEG-871).
CREATE TABLE IF NOT EXISTS launch_owners (
    owner        TEXT PRIMARY KEY,
    seen_unix_ms INTEGER NOT NULL
);

-- The file the pane's shell writes when the setup of the agent's fresh clone
-- ends ('' for none), so a process that adopts the messages waits for the
-- setup as their launcher would have before its wait for the agent's bridge.
ALTER TABLE launch_messages ADD COLUMN setup_status TEXT NOT NULL DEFAULT '';
