-- LEG-1100 (spec LEG-1055 phase 4): shadow reviews with parts. A shadow
-- pass whose variant's preset partitions has one row here per review part,
-- each reviewed by its own shadow reviewer (slot review-shadow-<variant>-<n>).
-- A shadow pass of one part has none: its reviewer stays on
-- review_shadow_passes.execution_id. group_json is the part's ReviewGroup;
-- state is reviewing or submitted; submission is the part's accepted
-- submission (JSON) until every part has submitted and the merged review is
-- captured on the shadow pass. Needs review_shadow_passes
-- (20261212T180400_review_shadow_passes). Tables and indexes are IF NOT
-- EXISTS: tests replay the newest migrations.
CREATE TABLE IF NOT EXISTS review_shadow_pass_parts (
    shadow_pass_id TEXT NOT NULL,
    part           INTEGER NOT NULL,
    slot           TEXT NOT NULL,
    group_json     TEXT NOT NULL,
    state          TEXT NOT NULL DEFAULT 'reviewing',
    execution_id   TEXT NOT NULL DEFAULT '',
    prompt         TEXT NOT NULL DEFAULT '',
    submission     TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (shadow_pass_id, part)
);

CREATE INDEX IF NOT EXISTS review_shadow_pass_parts_execution ON review_shadow_pass_parts (execution_id) WHERE execution_id != '';
