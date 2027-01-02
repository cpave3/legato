-- Workspace names are unique ignoring case (and surrounding
-- whitespace): a board-only "Harbour" and a Settings "harbour" are the
-- same workspace. name_key is the normalized form (trimmed, case-folded,
-- final sigma folded to sigma) that every writer computes in Go; the
-- unique index makes that uniqueness atomic in SQLite. SQLite's
-- lower() folds ASCII only, so the backfill and the triggers fold
-- sigma explicitly; the Go writers fold all of Unicode.
ALTER TABLE workspaces ADD COLUMN name_key TEXT NOT NULL DEFAULT '';
UPDATE workspaces SET name_key = lower(replace(replace(trim(name), 'Σ', 'σ'), 'ς', 'σ')) WHERE name_key = '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_workspaces_name_key ON workspaces(name_key);
-- Keep name_key right for writers that insert without it.
CREATE TRIGGER IF NOT EXISTS trg_workspaces_name_key_insert AFTER INSERT ON workspaces BEGIN
    UPDATE workspaces SET name_key = lower(replace(replace(trim(NEW.name), 'Σ', 'σ'), 'ς', 'σ')) WHERE id = NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS trg_workspaces_name_key_update AFTER UPDATE OF name ON workspaces BEGIN
    UPDATE workspaces SET name_key = lower(replace(replace(trim(NEW.name), 'Σ', 'σ'), 'ς', 'σ')) WHERE id = NEW.id;
END;
