-- A blind execution (LEG-762) sees only what it was given: a goldfish critic
-- of the refine workflow. The broker serves it only what its tool and its
-- workflow step need, and Legato's MCP server offers it only the show tools.
ALTER TABLE executions ADD COLUMN blind INTEGER NOT NULL DEFAULT 0;
