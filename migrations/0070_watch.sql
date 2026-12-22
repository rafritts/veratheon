-- What watch needs from the audit trail: the size of each answer, daily
-- totals that keep every figure watch op=stats shows after the detail is
-- folded, and the indexes that keep every watch op fast on a workspace
-- with a hundred thousand rows of trail.

ALTER TABLE v_log ADD COLUMN answer_bytes INTEGER NOT NULL DEFAULT 0; -- the answer's text as the service built it
-- What allowed the call: "grant:12", "custody", "home folder", "rank",
-- "human"…, space-separated, so a Grant's use is counted exactly.
ALTER TABLE v_log ADD COLUMN via TEXT NOT NULL DEFAULT '';

-- Folded days count the same things v_log rows do, so totals across the
-- fold are identical (store.FoldLog).
ALTER TABLE v_log_daily ADD COLUMN dry_runs      INTEGER NOT NULL DEFAULT 0;
ALTER TABLE v_log_daily ADD COLUMN invalid       INTEGER NOT NULL DEFAULT 0;
ALTER TABLE v_log_daily ADD COLUMN retries       INTEGER NOT NULL DEFAULT 0;
ALTER TABLE v_log_daily ADD COLUMN overrides     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE v_log_daily ADD COLUMN rows_returned INTEGER NOT NULL DEFAULT 0;
ALTER TABLE v_log_daily ADD COLUMN answer_bytes  INTEGER NOT NULL DEFAULT 0;

CREATE INDEX v_log_outcome ON v_log (outcome, at);
CREATE INDEX v_log_target ON v_log (target, at);
CREATE INDEX v_log_verb ON v_log (verb, op, at);
CREATE INDEX v_log_override ON v_log (at) WHERE override = 1;
CREATE INDEX v_log_answer ON v_log (at) WHERE answer IS NOT NULL;

CREATE INDEX v_declarations_rule ON v_declarations (rule_id, at);
CREATE INDEX v_declarations_principal ON v_declarations (principal_id, at);
CREATE INDEX v_note_versions_at ON v_note_versions (created_at);

-- Every change to how the workspace is organised, with the value before
-- and after: Grants, groups, membership, custody, Rules and areas. Written
-- through store.RecordStructureChange by the code that makes the change,
-- in the same transaction; watch op=structure and op=digest read it.
CREATE TABLE v_structure_changes (
    id           INTEGER PRIMARY KEY,
    at           TEXT NOT NULL,
    principal_id TEXT,                         -- who made it; not a foreign key, so history never blocks an eviction
    kind         TEXT NOT NULL CHECK (kind IN ('grant', 'group', 'membership', 'custody', 'rule', 'area')),
    target       TEXT NOT NULL,                -- what changed, as a bot writes it: "group crew on area ops", "folder ops/"
    before       TEXT NOT NULL DEFAULT '',     -- '' when it did not exist
    after        TEXT NOT NULL DEFAULT '',     -- '' when it was removed
    request_id   TEXT
);

CREATE INDEX v_structure_changes_at ON v_structure_changes (at);
