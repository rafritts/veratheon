-- Facts about the file itself, one row per key: schema_version,
-- workspace_id, the cached plan and caps, retention.* times.
CREATE TABLE v_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;
