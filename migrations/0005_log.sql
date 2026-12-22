-- The audit trail. Never note bodies or row values, with one exception the
-- design asks for: the answer to a call that carried a request id, kept so
-- that a retry gets the same answer.

CREATE TABLE v_log (
    id            TEXT PRIMARY KEY,            -- made on the machine: a buffered read row is inserted once however often it is carried
    at            TEXT NOT NULL,
    principal_id  TEXT,                        -- NULL when no caller was established; not a foreign key, so the trail never blocks a write
    caller_kind   TEXT NOT NULL DEFAULT '',
    rank          TEXT NOT NULL DEFAULT '',
    verb          TEXT NOT NULL,
    op            TEXT NOT NULL DEFAULT '',
    target        TEXT NOT NULL DEFAULT '',    -- a path or a table name
    mode          TEXT NOT NULL CHECK (mode IN ('read', 'write', 'dry_run')),
    outcome       TEXT NOT NULL CHECK (outcome IN ('ok', 'refused', 'invalid', 'retry', 'failed')),
    code          TEXT NOT NULL,
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    rows_changed  INTEGER NOT NULL DEFAULT 0,
    rows_returned INTEGER NOT NULL DEFAULT 0,
    override      INTEGER NOT NULL DEFAULT 0 CHECK (override IN (0, 1)), -- allowed by rank where no Grant would have
    request_id    TEXT,
    why           TEXT NOT NULL DEFAULT '',
    missing       TEXT NOT NULL DEFAULT '',    -- the missing Grant or the broken Rule
    answer        TEXT                         -- JSON of the answer, only with a request id
);

CREATE INDEX v_log_at ON v_log (at);
CREATE INDEX v_log_principal ON v_log (principal_id, at);
CREATE INDEX v_log_request ON v_log (principal_id, request_id) WHERE request_id IS NOT NULL;

-- Totals per principal per day, kept after rows older than 90 days are
-- folded in and removed. principal_id '' is calls with no caller.
CREATE TABLE v_log_daily (
    day               TEXT NOT NULL,           -- 2006-01-02
    principal_id      TEXT NOT NULL DEFAULT '',
    calls             INTEGER NOT NULL DEFAULT 0,
    reads             INTEGER NOT NULL DEFAULT 0,
    writes            INTEGER NOT NULL DEFAULT 0,
    refusals          INTEGER NOT NULL DEFAULT 0,
    failures          INTEGER NOT NULL DEFAULT 0,
    rows_changed      INTEGER NOT NULL DEFAULT 0,
    duration_ms_total INTEGER NOT NULL DEFAULT 0,
    duration_ms_max   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, principal_id)
) WITHOUT ROWID;
