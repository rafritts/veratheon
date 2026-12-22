-- note op=load: each load of many notes from one uploaded file, and the
-- notes it made, so note op=undo load=<id> takes the whole load back in
-- one change.

CREATE TABLE v_note_loads (
    id           INTEGER PRIMARY KEY,
    principal_id TEXT NOT NULL REFERENCES v_principals (id),
    at           TEXT NOT NULL,
    request_id   TEXT NOT NULL DEFAULT '',
    why          TEXT NOT NULL DEFAULT '',
    file         TEXT NOT NULL,              -- the upload id
    notes        INTEGER NOT NULL,
    undone_at    TEXT,
    undone_by    TEXT
);

CREATE TABLE v_note_load_notes (
    load_id INTEGER NOT NULL REFERENCES v_note_loads (id),
    note_id INTEGER NOT NULL REFERENCES v_notes (id),
    PRIMARY KEY (load_id, note_id)
) WITHOUT ROWID;
