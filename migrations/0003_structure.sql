-- How the workspace is organised: areas, groups, Grants and custody.

CREATE TABLE v_areas (
    name         TEXT PRIMARY KEY,
    purpose      TEXT NOT NULL,
    folder       TEXT NOT NULL UNIQUE CHECK (folder LIKE '%/'),
    table_prefix TEXT UNIQUE,                  -- NULL: the area holds no tables
    state        TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'archived')),
    created_by   TEXT REFERENCES v_principals (id),
    created_at   TEXT NOT NULL
);

CREATE TABLE v_groups (
    name       TEXT PRIMARY KEY,
    purpose    TEXT NOT NULL,
    builtin    INTEGER NOT NULL DEFAULT 0 CHECK (builtin IN (0, 1)),
    created_at TEXT NOT NULL
);

-- Members of everyone are implied (every team bot) and never stored, so
-- the group cannot drift from the principals.
CREATE TABLE v_group_members (
    group_name   TEXT NOT NULL REFERENCES v_groups (name) ON UPDATE CASCADE ON DELETE CASCADE,
    principal_id TEXT NOT NULL REFERENCES v_principals (id),
    added_at     TEXT NOT NULL,
    PRIMARY KEY (group_name, principal_id),
    CHECK (group_name <> 'everyone')
) WITHOUT ROWID;

CREATE INDEX v_group_members_principal ON v_group_members (principal_id);

-- Who (a group or one bot), level, on what. Grants only allow.
CREATE TABLE v_grants (
    id           INTEGER PRIMARY KEY,
    group_name   TEXT REFERENCES v_groups (name) ON UPDATE CASCADE ON DELETE CASCADE,
    principal_id TEXT REFERENCES v_principals (id),
    level        TEXT NOT NULL CHECK (level IN ('read', 'write', 'manage')),
    on_kind      TEXT NOT NULL CHECK (on_kind IN ('folder', 'table', 'area')),
    target       TEXT NOT NULL,
    made_by      TEXT REFERENCES v_principals (id),
    made_at      TEXT NOT NULL,
    CHECK ((group_name IS NULL) <> (principal_id IS NULL)),
    CHECK (on_kind <> 'folder' OR target LIKE '%/'),
    CHECK (NOT (on_kind = 'folder' AND target LIKE 'library/%'))
);

CREATE UNIQUE INDEX v_grants_once ON v_grants (
    coalesce(group_name, ''), coalesce(principal_id, ''), level, on_kind, target
);
CREATE INDEX v_grants_principal ON v_grants (principal_id) WHERE principal_id IS NOT NULL;

-- Every folder and table has one custodian. A folder's custodian answers
-- for everything under it that has no row of its own.
CREATE TABLE v_custody (
    kind      TEXT NOT NULL CHECK (kind IN ('folder', 'table')),
    target    TEXT NOT NULL,
    custodian TEXT REFERENCES v_principals (id), -- NULL: the librarian, or the Chief of Staff while there is none
    since     TEXT NOT NULL,
    PRIMARY KEY (kind, target),
    CHECK (kind <> 'folder' OR target LIKE '%/')
) WITHOUT ROWID;
