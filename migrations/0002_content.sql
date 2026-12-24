-- Content tables: notes, docs, SQLite records & history, references,
-- pointers, lineage links, and handles.

CREATE TABLE v_notes (
    id         INTEGER PRIMARY KEY,
    path       TEXT NOT NULL CHECK (path NOT LIKE '%/' AND path NOT LIKE '/%' AND path <> ''),
    title      TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL,
    version    INTEGER NOT NULL DEFAULT 1,
    author     TEXT NOT NULL REFERENCES v_principals (id),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    removed    INTEGER NOT NULL DEFAULT 0 CHECK (removed IN (0, 1))
);

CREATE UNIQUE INDEX v_notes_path ON v_notes (path) WHERE removed = 0;

CREATE TABLE v_note_versions (
    note_id    INTEGER NOT NULL REFERENCES v_notes (id),
    version    INTEGER NOT NULL,
    path       TEXT NOT NULL,
    title      TEXT NOT NULL,
    body       TEXT NOT NULL,
    author     TEXT NOT NULL REFERENCES v_principals (id),
    created_at TEXT NOT NULL,
    event      TEXT NOT NULL DEFAULT 'write'
               CHECK (event IN ('create', 'write', 'edit', 'restore', 'move', 'remove', 'undo')),
    why        TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (note_id, version)
) WITHOUT ROWID;

CREATE INDEX v_note_versions_at ON v_note_versions (created_at);

CREATE TABLE v_note_loads (
    id           INTEGER PRIMARY KEY,
    principal_id TEXT NOT NULL REFERENCES v_principals (id),
    at           TEXT NOT NULL,
    request_id   TEXT NOT NULL DEFAULT '',
    why          TEXT NOT NULL DEFAULT '',
    file         TEXT NOT NULL,
    notes        INTEGER NOT NULL,
    undone_at    TEXT,
    undone_by    TEXT
);

CREATE TABLE v_note_load_notes (
    load_id INTEGER NOT NULL REFERENCES v_note_loads (id),
    note_id INTEGER NOT NULL REFERENCES v_notes (id),
    PRIMARY KEY (load_id, note_id)
) WITHOUT ROWID;

CREATE TABLE v_docs (
    id          INTEGER PRIMARY KEY,
    path        TEXT NOT NULL CHECK (path NOT LIKE '%/' AND path NOT LIKE '/%' AND path <> ''),
    type        TEXT NOT NULL,
    size        INTEGER NOT NULL CHECK (size >= 0),
    sha256      TEXT NOT NULL CHECK (length(sha256) = 64),
    description TEXT NOT NULL DEFAULT '',
    text        TEXT,
    text_note   TEXT NOT NULL DEFAULT '',
    version     INTEGER NOT NULL DEFAULT 1,
    author      TEXT NOT NULL REFERENCES v_principals (id),
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL,
    removed     INTEGER NOT NULL DEFAULT 0 CHECK (removed IN (0, 1))
);

CREATE UNIQUE INDEX v_docs_path ON v_docs (path) WHERE removed = 0;
CREATE INDEX v_docs_sha256 ON v_docs (sha256);

CREATE TABLE v_doc_versions (
    doc_id      INTEGER NOT NULL REFERENCES v_docs (id),
    version     INTEGER NOT NULL,
    path        TEXT NOT NULL,
    type        TEXT NOT NULL,
    size        INTEGER NOT NULL,
    sha256      TEXT NOT NULL,
    description TEXT NOT NULL,
    text        TEXT,
    text_note   TEXT NOT NULL DEFAULT '',
    author      TEXT NOT NULL REFERENCES v_principals (id),
    created_at  TEXT NOT NULL,
    event       TEXT NOT NULL CHECK (event IN ('create', 'revise', 'describe', 'restore', 'remove', 'undo')),
    why         TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (doc_id, version)
) WITHOUT ROWID;

CREATE INDEX v_doc_versions_sha256 ON v_doc_versions (sha256);

-- User/agent-made SQLite tables and their change history.
CREATE TABLE v_tables (
    name        TEXT PRIMARY KEY,
    area        TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    created_by  TEXT,
    created_at  TEXT NOT NULL,
    history     INTEGER NOT NULL DEFAULT 1 CHECK (history IN (0, 1))
) WITHOUT ROWID;

CREATE TABLE v_row_changes (
    id           INTEGER PRIMARY KEY,
    tbl          TEXT NOT NULL,
    op           TEXT NOT NULL CHECK (op IN ('insert', 'update', 'delete')),
    row_key      TEXT NOT NULL,
    old_values   TEXT,
    new_values   TEXT,
    principal_id TEXT,
    request_id   TEXT,
    stmt         INTEGER NOT NULL DEFAULT 1,
    at           TEXT NOT NULL,
    change_id    INTEGER
);

CREATE INDEX v_row_changes_tbl ON v_row_changes (tbl, at);
CREATE INDEX v_row_changes_call ON v_row_changes (principal_id, request_id);
CREATE INDEX v_row_changes_change ON v_row_changes (change_id);
CREATE INDEX v_row_changes_key ON v_row_changes (tbl, row_key);

CREATE TABLE v_schema_changes (
    id           INTEGER PRIMARY KEY,
    tbl          TEXT NOT NULL,
    kind         TEXT NOT NULL,
    renamed_to   TEXT NOT NULL DEFAULT '',
    shape_before TEXT,
    shape_after  TEXT,
    marked_copy  INTEGER NOT NULL DEFAULT 0 CHECK (marked_copy IN (0, 1)),
    principal_id TEXT,
    request_id   TEXT,
    at           TEXT NOT NULL,
    change_id    INTEGER,
    why          TEXT NOT NULL DEFAULT ''
);

CREATE INDEX v_schema_changes_tbl ON v_schema_changes (tbl, at);

CREATE TABLE v_sql_writes (
    id           INTEGER PRIMARY KEY,
    principal_id TEXT,
    request_id   TEXT,
    at           TEXT NOT NULL,
    statement    TEXT NOT NULL,
    reads        TEXT NOT NULL DEFAULT '[]',
    writes       TEXT NOT NULL DEFAULT '[]',
    shapes       TEXT NOT NULL DEFAULT '[]',
    rows_changed INTEGER NOT NULL DEFAULT 0,
    duration_ms  INTEGER NOT NULL DEFAULT 0,
    kind         TEXT NOT NULL DEFAULT 'sql' CHECK (kind IN ('sql', 'file', 'load', 'undo', 'recover')),
    undoes       INTEGER,
    why          TEXT NOT NULL DEFAULT ''
);

CREATE INDEX v_sql_writes_call ON v_sql_writes (principal_id, request_id);
CREATE INDEX v_sql_writes_at ON v_sql_writes (at);

CREATE TABLE v_confirmations (
    code_hash    TEXT PRIMARY KEY,
    principal_id TEXT NOT NULL,
    used_at      TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE v_exports (
    id           INTEGER PRIMARY KEY,
    principal_id TEXT,
    request_id   TEXT,
    at           TEXT NOT NULL,
    statement    TEXT NOT NULL,
    reads        TEXT NOT NULL DEFAULT '[]',
    format       TEXT NOT NULL CHECK (format IN ('csv', 'json')),
    rows         INTEGER NOT NULL,
    bytes        INTEGER NOT NULL,
    blob_key     TEXT NOT NULL
);

CREATE INDEX v_exports_at ON v_exports (at);

-- References, external pointers, lineage links, and handles.
CREATE TABLE v_refs (
    note_id  INTEGER NOT NULL REFERENCES v_notes (id),
    version  INTEGER NOT NULL,
    written  TEXT NOT NULL,
    line     INTEGER NOT NULL,
    sigil    TEXT NOT NULL CHECK (sigil IN ('@', '#')),
    name     TEXT NOT NULL,
    to_kind  TEXT NOT NULL CHECK (to_kind IN ('principal', 'note', 'doc', 'table', 'row', 'issue', 'queue', 'item', 'missing')),
    to_key   TEXT NOT NULL DEFAULT '',
    handle   TEXT NOT NULL DEFAULT '',
    resolved INTEGER NOT NULL CHECK (resolved IN (0, 1)),
    relation TEXT NOT NULL DEFAULT '' CHECK (relation IN ('', 'replaced_by', 'replaces')),
    PRIMARY KEY (note_id, version, written)
) WITHOUT ROWID;

CREATE INDEX v_refs_name ON v_refs (name);
CREATE INDEX v_refs_to ON v_refs (to_kind, to_key);
CREATE INDEX v_refs_relation ON v_refs (relation) WHERE relation <> '';

CREATE TABLE v_pointers (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL COLLATE NOCASE,
    system      TEXT NOT NULL,
    address     TEXT NOT NULL,
    area        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    made_by     TEXT,
    made_at     TEXT NOT NULL,
    removed     INTEGER NOT NULL DEFAULT 0 CHECK (removed IN (0, 1))
);

CREATE UNIQUE INDEX v_pointers_name ON v_pointers (name) WHERE removed = 0;

CREATE TABLE v_links (
    id           INTEGER PRIMARY KEY,
    from_kind    TEXT NOT NULL CHECK (from_kind IN ('note', 'doc', 'table')),
    from_key     TEXT NOT NULL,
    from_version INTEGER NOT NULL DEFAULT 0,
    to_kind      TEXT NOT NULL CHECK (to_kind IN ('note', 'doc', 'table', 'row', 'issue', 'queue', 'item', 'pointer', 'text')),
    to_key       TEXT NOT NULL,
    declared_by  TEXT,
    declared_at  TEXT NOT NULL
);

CREATE UNIQUE INDEX v_links_once ON v_links (from_kind, from_key, to_kind, to_key);
CREATE INDEX v_links_to ON v_links (to_kind, to_key);

CREATE TABLE v_handles (
    name      TEXT PRIMARY KEY COLLATE NOCASE,
    kind      TEXT NOT NULL CHECK (kind IN ('note', 'doc', 'table', 'row')),
    target    TEXT NOT NULL,
    row_id    TEXT NOT NULL DEFAULT '',
    line_from INTEGER NOT NULL DEFAULT 0,
    line_to   INTEGER NOT NULL DEFAULT 0,
    version   INTEGER NOT NULL DEFAULT 0,
    made_by   TEXT NOT NULL,
    made_at   TEXT NOT NULL
) WITHOUT ROWID;
