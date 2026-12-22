-- Workspace settings changes (name, slug, description, archived, deletion)
-- are kept with the other changes to how the workspace is run, with the
-- reason the caller gave. SQLite cannot widen a CHECK in place, so the table
-- is rebuilt. The archived mark itself is in v_meta (internal/store
-- settings.go).
CREATE TABLE v_structure_changes_new (
    id           INTEGER PRIMARY KEY,
    at           TEXT NOT NULL,
    principal_id TEXT,
    kind         TEXT NOT NULL CHECK (kind IN ('grant', 'group', 'membership', 'custody', 'rule', 'area', 'convention', 'rank', 'workspace')),
    target       TEXT NOT NULL,
    before       TEXT NOT NULL DEFAULT '',
    after        TEXT NOT NULL DEFAULT '',
    request_id   TEXT,
    why          TEXT NOT NULL DEFAULT ''
);
INSERT INTO v_structure_changes_new (id, at, principal_id, kind, target, before, after, request_id)
    SELECT id, at, principal_id, kind, target, before, after, request_id FROM v_structure_changes;
DROP TABLE v_structure_changes;
ALTER TABLE v_structure_changes_new RENAME TO v_structure_changes;
CREATE INDEX v_structure_changes_at ON v_structure_changes (at);
