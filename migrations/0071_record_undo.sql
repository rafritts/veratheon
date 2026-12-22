-- What undo, export, load and recovery need on top of the record history
-- of 0011: every change through record is one row of v_sql_writes, named by
-- its id ("change c14"), and each changed row and change of shape points at
-- it; a table can have its row history turned off; exports are recorded.

-- What kind of change: sql (record op=sql), file (record op=sql file=),
-- load (record op=load), undo (record op=undo), recover (library op=recover).
ALTER TABLE v_sql_writes ADD COLUMN kind TEXT NOT NULL DEFAULT 'sql'
    CHECK (kind IN ('sql', 'file', 'load', 'undo', 'recover'));
-- For an undo: the change it took back.
ALTER TABLE v_sql_writes ADD COLUMN undoes INTEGER;
CREATE INDEX v_sql_writes_at ON v_sql_writes (at);

ALTER TABLE v_row_changes ADD COLUMN change_id INTEGER;   -- v_sql_writes.id
CREATE INDEX v_row_changes_change ON v_row_changes (change_id);
CREATE INDEX v_row_changes_key ON v_row_changes (tbl, row_key);

ALTER TABLE v_schema_changes ADD COLUMN change_id INTEGER;

-- Row history is on for every table unless the librarian turns it off
-- (library op=describe table=… history=off).
ALTER TABLE v_tables ADD COLUMN history INTEGER NOT NULL DEFAULT 1 CHECK (history IN (0, 1));

-- Every record op=export: who, the statement, the tables it read, and the
-- file it made. The file itself is a blob, swept like an orphan.
CREATE TABLE v_exports (
    id           INTEGER PRIMARY KEY,
    principal_id TEXT,
    request_id   TEXT,
    at           TEXT NOT NULL,
    statement    TEXT NOT NULL,
    reads        TEXT NOT NULL DEFAULT '[]',   -- JSON list of tables
    format       TEXT NOT NULL CHECK (format IN ('csv', 'json')),
    rows         INTEGER NOT NULL,
    bytes        INTEGER NOT NULL,
    blob_key     TEXT NOT NULL
);

CREATE INDEX v_exports_at ON v_exports (at);
