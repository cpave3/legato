-- How the operator's clone hook last ran on a job clone (LEG-796): JSON
-- (service.CloneHookRecord) with its state, exit code, time and the names of
-- the files it gave the clone, never what they hold or what the hook wrote
-- to its output. NULL: no hook ran.
ALTER TABLE job_clones ADD COLUMN hook TEXT;
