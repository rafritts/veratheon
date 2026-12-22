-- Bot-made tables: which area each falls under, what it is for, who made
-- it. The table itself lives in the file under its own name; custody is in
-- v_custody like every folder's.

CREATE TABLE v_tables (
    name        TEXT PRIMARY KEY,
    area        TEXT NOT NULL DEFAULT '',      -- the area whose table prefix the name falls under; '' when none does
    description TEXT NOT NULL DEFAULT '',
    created_by  TEXT,                          -- a principal id; not a foreign key, so history never blocks an eviction
    created_at  TEXT NOT NULL
) WITHOUT ROWID;
