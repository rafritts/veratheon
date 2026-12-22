-- watch op=structure also keeps changes to the Conventions (notes under
-- library/) and to ranks (a Chief of Staff or librarian arriving or
-- leaving). SQLite cannot widen a CHECK in place, so the table is rebuilt.
CREATE TABLE v_structure_changes_new (
    id           INTEGER PRIMARY KEY,
    at           TEXT NOT NULL,
    principal_id TEXT,
    kind         TEXT NOT NULL CHECK (kind IN ('grant', 'group', 'membership', 'custody', 'rule', 'area', 'convention', 'rank')),
    target       TEXT NOT NULL,
    before       TEXT NOT NULL DEFAULT '',
    after        TEXT NOT NULL DEFAULT '',
    request_id   TEXT
);
INSERT INTO v_structure_changes_new SELECT id, at, principal_id, kind, target, before, after, request_id FROM v_structure_changes;
DROP TABLE v_structure_changes;
ALTER TABLE v_structure_changes_new RENAME TO v_structure_changes;
CREATE INDEX v_structure_changes_at ON v_structure_changes (at);
