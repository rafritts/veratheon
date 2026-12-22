-- What refers to what, what was made from what, things that live
-- elsewhere, and names bots give to what they found. See VERATHEON_APP.md
-- section 5, "References in notes" and "Handles", and ARCHITECTURE.md
-- section 3, "Pointers", "References" and "Lineage".

-- Each distinct @ and # reference in a version of a note, as resolved when
-- that version was written. A note's current references are the rows of
-- its current version.
CREATE TABLE v_refs (
    note_id  INTEGER NOT NULL REFERENCES v_notes (id),
    version  INTEGER NOT NULL,
    written  TEXT NOT NULL,                    -- canonical: "#finance/q3 L2-4", "@sales-bot"
    line     INTEGER NOT NULL,                 -- where it first appears
    sigil    TEXT NOT NULL CHECK (sigil IN ('@', '#')),
    name     TEXT NOT NULL,                    -- the name without sigil or suffix: "finance/q3"
    to_kind  TEXT NOT NULL CHECK (to_kind IN ('principal', 'group', 'note', 'doc', 'table', 'row', 'missing')),
    to_key   TEXT NOT NULL DEFAULT '',         -- principal id, group name, note or doc id, table name, "table/row"
    handle   TEXT NOT NULL DEFAULT '',         -- the handle it went through, if any
    resolved INTEGER NOT NULL CHECK (resolved IN (0, 1)),
    PRIMARY KEY (note_id, version, written)
) WITHOUT ROWID;

CREATE INDEX v_refs_name ON v_refs (name);
CREATE INDEX v_refs_to ON v_refs (to_kind, to_key);

-- Things that live elsewhere: a pull request, a sent email. Veratheon
-- never fetches them. An unpointed row is kept so lineage that names it
-- still says what it was; its name is free again.
CREATE TABLE v_pointers (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL COLLATE NOCASE,
    system      TEXT NOT NULL,                 -- "github", "gmail"
    address     TEXT NOT NULL,                 -- where it is: a URL, a mailbox and subject
    area        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    made_by     TEXT,                          -- a principal id; not a foreign key, so history never blocks an eviction
    made_at     TEXT NOT NULL,
    removed     INTEGER NOT NULL DEFAULT 0 CHECK (removed IN (0, 1))
);

CREATE UNIQUE INDEX v_pointers_name ON v_pointers (name) WHERE removed = 0;

-- Lineage: an item was made from an item, a pointer or a line of text.
-- Best-effort and additive; declaring the same source twice stores it once.
CREATE TABLE v_links (
    id           INTEGER PRIMARY KEY,
    from_kind    TEXT NOT NULL CHECK (from_kind IN ('note', 'doc', 'table')),
    from_key     TEXT NOT NULL,                -- note id, doc id, table name
    from_version INTEGER NOT NULL DEFAULT 0,   -- the item's version when declared; 0 when it has none
    to_kind      TEXT NOT NULL CHECK (to_kind IN ('note', 'doc', 'table', 'row', 'pointer', 'text')),
    to_key       TEXT NOT NULL,                -- note id, doc id, table name, "table/row", pointer id, or the text
    declared_by  TEXT,
    declared_at  TEXT NOT NULL
);

CREATE UNIQUE INDEX v_links_once ON v_links (from_kind, from_key, to_kind, to_key);
CREATE INDEX v_links_to ON v_links (to_kind, to_key);

-- A name a bot gave to something it found, used as #name. It names a note
-- or a doc (optionally a range of its lines or a version) by id, so it
-- survives a move, or a table or a row by name. The maker is its custodian.
CREATE TABLE v_handles (
    name      TEXT PRIMARY KEY COLLATE NOCASE,
    kind      TEXT NOT NULL CHECK (kind IN ('note', 'doc', 'table', 'row')),
    target    TEXT NOT NULL,                   -- note or doc id, or table name
    row_id    TEXT NOT NULL DEFAULT '',
    line_from INTEGER NOT NULL DEFAULT 0,
    line_to   INTEGER NOT NULL DEFAULT 0,
    version   INTEGER NOT NULL DEFAULT 0,
    made_by   TEXT NOT NULL,
    made_at   TEXT NOT NULL
) WITHOUT ROWID;
