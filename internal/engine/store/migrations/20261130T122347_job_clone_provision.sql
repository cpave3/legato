-- What provisioning gave a job clone (LEG-755): JSON (service.CloneProvision)
-- naming the files copied and linked, never what they hold. NULL: never
-- provisioned.
ALTER TABLE job_clones ADD COLUMN provision TEXT;
