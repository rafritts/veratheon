-- What record op=sql changed, kept so that history and undo can be built
-- on it: every changed row of a bot table, every change of shape, the text
-- of every statement that changed something, and the confirmation codes
-- already spent. Principal ids are not foreign keys: the history never
-- blocks a write or an eviction.

-- One row per changed row, written in the same transaction as the change.
CREATE TABLE v_row_changes (
    id           INTEGER PRIMARY KEY,
    tbl          TEXT NOT NULL,
    op           TEXT NOT NULL CHECK (op IN ('insert', 'update', 'delete')),
    row_key      TEXT NOT NULL,                -- JSON: the primary key columns, or {"rowid": n}
    old_values   TEXT,                         -- JSON object by column; NULL for an insert
    new_values   TEXT,                         -- JSON object by column; NULL for a delete
    principal_id TEXT,
    request_id   TEXT,                         -- the call; every write through record op=sql carries one
    stmt         INTEGER NOT NULL DEFAULT 1,   -- which statement of the call, from 1
    at           TEXT NOT NULL
);

CREATE INDEX v_row_changes_tbl ON v_row_changes (tbl, at);
CREATE INDEX v_row_changes_call ON v_row_changes (principal_id, request_id);

-- One row per table (or view) whose shape a statement changed.
CREATE TABLE v_schema_changes (
    id           INTEGER PRIMARY KEY,
    tbl          TEXT NOT NULL,
    kind         TEXT NOT NULL,                -- create_table, alter_table, rename_table, drop_table, create_index, drop_index, create_view, drop_view
    renamed_to   TEXT NOT NULL DEFAULT '',
    shape_before TEXT,                         -- the CREATE statements of the table and its indexes; NULL when created
    shape_after  TEXT,                         -- NULL when dropped
    marked_copy  INTEGER NOT NULL DEFAULT 0 CHECK (marked_copy IN (0, 1)),
    principal_id TEXT,
    request_id   TEXT,
    at           TEXT NOT NULL
);

CREATE INDEX v_schema_changes_tbl ON v_schema_changes (tbl, at);

-- The statement text of every call that changed something. It can hold
-- literals, so it stays in the file and never goes to operational events.
CREATE TABLE v_sql_writes (
    id           INTEGER PRIMARY KEY,
    principal_id TEXT,
    request_id   TEXT,
    at           TEXT NOT NULL,
    statement    TEXT NOT NULL,
    reads        TEXT NOT NULL DEFAULT '[]',   -- JSON list of tables
    writes       TEXT NOT NULL DEFAULT '[]',
    shapes       TEXT NOT NULL DEFAULT '[]',   -- JSON list of "kind table"
    rows_changed INTEGER NOT NULL DEFAULT 0,
    duration_ms  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX v_sql_writes_call ON v_sql_writes (principal_id, request_id);

-- Confirmation codes for risky statements are stateless (an HMAC); this
-- only remembers the ones already used, so each works once.
CREATE TABLE v_confirmations (
    code_hash    TEXT PRIMARY KEY,
    principal_id TEXT NOT NULL,
    used_at      TEXT NOT NULL
) WITHOUT ROWID;
