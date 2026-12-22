-- Who can call: humans, team bots and guests, the PATs that identify them,
-- and what each unused one-time code will make.
--
-- Times throughout are UTC text, 2006-01-02T15:04:05.000Z, so they sort and
-- compare as text and read plainly in a downloaded file.

CREATE TABLE v_principals (
    id         TEXT PRIMARY KEY,               -- random; for a human, their Supabase user id
    name       TEXT NOT NULL UNIQUE COLLATE NOCASE, -- also the home folder's name
    kind       TEXT NOT NULL CHECK (kind IN ('bot', 'guest', 'human')),
    rank       TEXT NOT NULL CHECK (rank IN ('none', 'working', 'librarian', 'chief_of_staff', 'human')),
    describes  TEXT NOT NULL DEFAULT '',       -- what it says it is: "Claude Fable 5.2"
    purpose    TEXT NOT NULL DEFAULT '',
    state      TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'evicted')),
    created_at TEXT NOT NULL,
    evicted_at TEXT,
    CHECK ((kind = 'bot') = (rank IN ('working', 'librarian', 'chief_of_staff'))),
    CHECK ((kind = 'human') = (rank = 'human'))
);

CREATE TABLE v_credentials (
    hash         TEXT PRIMARY KEY,             -- identity.HashPAT; the PAT itself is never stored
    principal_id TEXT NOT NULL REFERENCES v_principals (id),
    created_at   TEXT NOT NULL,
    lapses_at    TEXT,                         -- NULL: lasts until its holder is evicted
    state        TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'replaced'))
) WITHOUT ROWID;

CREATE INDEX v_credentials_principal ON v_credentials (principal_id);

-- The code's hash and workspace id live in Supabase; this is what it makes.
-- A row is removed when its code is redeemed.
CREATE TABLE v_codes (
    hash        TEXT PRIMARY KEY,              -- identity.HashCode
    makes       TEXT NOT NULL CHECK (makes IN ('chief_of_staff', 'librarian', 'working', 'guest')),
    groups_json TEXT NOT NULL DEFAULT '[]',    -- group names the new bot joins
    grants_json TEXT NOT NULL DEFAULT '[]',    -- Grants made to the new bot by name
    purpose     TEXT NOT NULL DEFAULT '',
    replaces    TEXT REFERENCES v_principals (id), -- library op=code for=<bot>: the new PAT replaces this bot's
    made_by     TEXT REFERENCES v_principals (id),
    created_at  TEXT NOT NULL,
    lapses_at   TEXT NOT NULL
) WITHOUT ROWID;
