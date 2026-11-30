-- The managed hooks a main turned off for a handed-off task's agent (LEG-727),
-- a JSON list of names; '' for none.
ALTER TABLE handoffs ADD COLUMN hooks_off TEXT NOT NULL DEFAULT '';
