-- Core workspace tables: metadata, principals (Tyrant and human), areas,
-- Rules, audit trail, and structural change history.
--
-- Times throughout are UTC text, 2006-01-02T15:04:05.000Z, so they sort and
-- compare as text and read plainly in an exported SQLite file.

CREATE TABLE v_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE v_principals (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
    kind       TEXT NOT NULL CHECK (kind IN ('agent', 'human')),
    created_at TEXT NOT NULL
);

CREATE TABLE v_areas (
    name         TEXT PRIMARY KEY,
    purpose      TEXT NOT NULL,
    folder       TEXT NOT NULL UNIQUE CHECK (folder LIKE '%/'),
    table_prefix TEXT UNIQUE,                  -- NULL: the area holds no tables
    state        TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'archived')),
    created_by   TEXT REFERENCES v_principals (id),
    created_at   TEXT NOT NULL
);

-- Rules: what must be true of what is stored in a folder, a table or an
-- area, checked by the service on every write there. A Rule is never
-- deleted: removing one stamps it, so a declaration always names a Rule
-- that can still be read.
CREATE TABLE v_rules (
    id         INTEGER PRIMARY KEY,
    on_kind    TEXT NOT NULL CHECK (on_kind IN ('folder', 'table', 'area')),
    target     TEXT NOT NULL,
    kind       TEXT NOT NULL,
    params     TEXT NOT NULL DEFAULT '{}',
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
    item_kind    TEXT NOT NULL CHECK (item_kind IN ('note', 'doc', 'table', 'issue', 'item')),
    item_id      INTEGER,
    item         TEXT NOT NULL,
    version      INTEGER,
    verb         TEXT NOT NULL,
    op           TEXT NOT NULL,
    wrong        TEXT NOT NULL
);

CREATE INDEX v_declarations_at ON v_declarations (at);
CREATE INDEX v_declarations_rule ON v_declarations (rule_id, at);
CREATE INDEX v_declarations_principal ON v_declarations (principal_id, at);

-- The audit trail. Never stores note bodies or row values, except the
-- answer kept for request-id replay.
CREATE TABLE v_log (
    id            TEXT PRIMARY KEY,
    at            TEXT NOT NULL,
    principal_id  TEXT,
    caller_kind   TEXT NOT NULL DEFAULT '',
    verb          TEXT NOT NULL,
    op            TEXT NOT NULL DEFAULT '',
    target        TEXT NOT NULL DEFAULT '',
    mode          TEXT NOT NULL CHECK (mode IN ('read', 'write', 'dry_run')),
    outcome       TEXT NOT NULL CHECK (outcome IN ('ok', 'refused', 'invalid', 'retry', 'failed')),
    code          TEXT NOT NULL,
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    rows_changed  INTEGER NOT NULL DEFAULT 0,
    rows_returned INTEGER NOT NULL DEFAULT 0,
    request_id    TEXT,
    why           TEXT NOT NULL DEFAULT '',
    missing       TEXT NOT NULL DEFAULT '',    -- the broken Rule or condition
    answer        TEXT,                        -- JSON of the answer, only with a request id
    answer_bytes  INTEGER NOT NULL DEFAULT 0,
    via           TEXT NOT NULL DEFAULT '',
    call_digest   TEXT
);

CREATE INDEX v_log_at ON v_log (at);
CREATE INDEX v_log_principal ON v_log (principal_id, at);
CREATE INDEX v_log_request ON v_log (principal_id, request_id) WHERE request_id IS NOT NULL;
CREATE INDEX v_log_outcome ON v_log (outcome, at);
CREATE INDEX v_log_target ON v_log (target, at);
CREATE INDEX v_log_verb ON v_log (verb, op, at);
CREATE INDEX v_log_answer ON v_log (at) WHERE answer IS NOT NULL;

-- Daily totals kept after log rows older than 90 days are folded in.
CREATE TABLE v_log_daily (
    day               TEXT NOT NULL,           -- 2006-01-02
    principal_id      TEXT NOT NULL DEFAULT '',
    calls             INTEGER NOT NULL DEFAULT 0,
    reads             INTEGER NOT NULL DEFAULT 0,
    writes            INTEGER NOT NULL DEFAULT 0,
    dry_runs          INTEGER NOT NULL DEFAULT 0,
    refusals          INTEGER NOT NULL DEFAULT 0,
    failures          INTEGER NOT NULL DEFAULT 0,
    invalid           INTEGER NOT NULL DEFAULT 0,
    retries           INTEGER NOT NULL DEFAULT 0,
    rows_changed      INTEGER NOT NULL DEFAULT 0,
    rows_returned     INTEGER NOT NULL DEFAULT 0,
    answer_bytes      INTEGER NOT NULL DEFAULT 0,
    duration_ms_total INTEGER NOT NULL DEFAULT 0,
    duration_ms_max   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, principal_id)
) WITHOUT ROWID;

-- Changes to how the workspace is organised: areas, Rules, Conventions,
-- workspace settings, and queues.
CREATE TABLE v_structure_changes (
    id           INTEGER PRIMARY KEY,
    at           TEXT NOT NULL,
    principal_id TEXT,
    kind         TEXT NOT NULL CHECK (kind IN ('rule', 'area', 'convention', 'workspace', 'queue')),
    target       TEXT NOT NULL,
    before       TEXT NOT NULL DEFAULT '',
    after        TEXT NOT NULL DEFAULT '',
    request_id   TEXT,
    why          TEXT NOT NULL DEFAULT ''
);

CREATE INDEX v_structure_changes_at ON v_structure_changes (at);
