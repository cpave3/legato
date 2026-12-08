-- LEG-1026: a finished agent is not waiting on the Reeve. Before it, every
-- message_reeve opened a wait, a final status report too, and nothing ended
-- one when the agent finished, so Shipping showed finished authors as
-- "Waiting on the Reeve" for hours. End the open waits of executions whose
-- place is Finished (a workflow agent's own place, or one the execution
-- itself last set), with the reason Legato now records when an agent
-- reaches Finished. Needs reeve_waits (LEG-613) and agent_stages (LEG-440).
UPDATE reeve_waits
SET cleared_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), clear_reason = 'finished'
WHERE cleared_at IS NULL AND EXISTS (
    SELECT 1 FROM agent_stages s
    WHERE s.stage = 'finished'
        AND (s.place_execution_id = reeve_waits.execution_id OR s.execution_id = reeve_waits.execution_id)
);
