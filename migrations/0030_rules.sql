-- Rules: what must be true of what is stored in a folder, a table or an
-- area, checked by the service on every write there. A Rule is never
-- deleted: removing one stamps it, so a declaration always names a Rule
-- that can still be read.

CREATE TABLE v_rules (
    id         INTEGER PRIMARY KEY,
    on_kind    TEXT NOT NULL CHECK (on_kind IN ('folder', 'table', 'area')),
    target     TEXT NOT NULL,
    kind       TEXT NOT NULL,                 -- one of the closed set in internal/rules
    params     TEXT NOT NULL DEFAULT '{}',    -- JSON: the kind's parameters
    statement  TEXT NOT NULL CHECK (statement <> ''),
    made_by    TEXT REFERENCES v_principals (id),
    made_at    TEXT NOT NULL,
    removed_by TEXT REFERENCES v_principals (id),
    removed_at TEXT,                          -- NULL while the Rule is in force
    CHECK (on_kind <> 'folder' OR target LIKE '%/')
);

CREATE INDEX v_rules_in_force ON v_rules (on_kind, target) WHERE removed_at IS NULL;

-- Rules broken on purpose, with the reason. One row per Rule per write.
CREATE TABLE v_declarations (
    id           INTEGER PRIMARY KEY,
    rule_id      INTEGER NOT NULL REFERENCES v_rules (id),
    principal_id TEXT NOT NULL REFERENCES v_principals (id),
    at           TEXT NOT NULL,
    reason       TEXT NOT NULL CHECK (reason <> ''),
    item_kind    TEXT NOT NULL CHECK (item_kind IN ('note', 'doc', 'table')),
    item_id      INTEGER,                     -- v_notes.id for a note
    item         TEXT NOT NULL,               -- the path or table name when it was written
    version      INTEGER,                     -- the version the write made
    verb         TEXT NOT NULL,
    op           TEXT NOT NULL,
    wrong        TEXT NOT NULL                -- what the check found, as the bot was told
);

CREATE INDEX v_declarations_at ON v_declarations (at);
