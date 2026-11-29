-- The tier a Reeve session launched with (from the usage profile), so a
-- resume launches with it again. Empty for none.
ALTER TABLE reeve_sessions ADD COLUMN tier TEXT NOT NULL DEFAULT '';
