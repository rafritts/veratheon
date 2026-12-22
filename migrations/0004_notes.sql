-- Notes: Markdown working material, with every version kept.

CREATE TABLE v_notes (
    id         INTEGER PRIMARY KEY,
    path       TEXT NOT NULL CHECK (path NOT LIKE '%/' AND path NOT LIKE '/%' AND path <> ''),
    title      TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL,
    version    INTEGER NOT NULL DEFAULT 1,
    author     TEXT NOT NULL REFERENCES v_principals (id), -- of the current version
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    removed    INTEGER NOT NULL DEFAULT 0 CHECK (removed IN (0, 1))
);

-- A removed note keeps its row and history; its path is free again.
CREATE UNIQUE INDEX v_notes_path ON v_notes (path) WHERE removed = 0;

-- Every version, the current one included, so history and differences read
-- one table.
CREATE TABLE v_note_versions (
    note_id    INTEGER NOT NULL REFERENCES v_notes (id),
    version    INTEGER NOT NULL,
    path       TEXT NOT NULL,                  -- where the note was at this version
    title      TEXT NOT NULL,
    body       TEXT NOT NULL,
    author     TEXT NOT NULL REFERENCES v_principals (id),
    created_at TEXT NOT NULL,
    PRIMARY KEY (note_id, version)
) WITHOUT ROWID;
