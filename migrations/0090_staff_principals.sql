-- Two principals of Veratheon's own: veratheon-support, recorded in a
-- workspace the first time a maintainer changes it with a checked-out
-- support token, and veratheon-service, the service itself writing its
-- support records into Veratheon's own workspace. Each has the human's
-- reach (rank human) under a kind of its own, so it is never taken for a
-- bot or for the human.
--
-- SQLite cannot widen a CHECK in place, so the table is rebuilt. Other
-- tables refer to it, and foreign keys stay on inside the checkout's
-- transaction, so the check is deferred to the commit: dropping the table
-- leaves those rows briefly without a parent, and copying the principals
-- back into the new table under the same name gives them one again.
PRAGMA defer_foreign_keys = ON;

CREATE TEMP TABLE v_principals_copy AS SELECT * FROM v_principals;
DROP TABLE v_principals;

CREATE TABLE v_principals (
    id         TEXT PRIMARY KEY,               -- random; for a human, their Supabase user id; veratheon-support and veratheon-service for Veratheon's own
    name       TEXT NOT NULL UNIQUE COLLATE NOCASE, -- also the home folder's name
    kind       TEXT NOT NULL CHECK (kind IN ('bot', 'guest', 'human', 'support', 'service')),
    rank       TEXT NOT NULL CHECK (rank IN ('none', 'working', 'librarian', 'chief_of_staff', 'human')),
    describes  TEXT NOT NULL DEFAULT '',       -- what it says it is: "Claude Fable 5.2"
    purpose    TEXT NOT NULL DEFAULT '',
    state      TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'evicted')),
    created_at TEXT NOT NULL,
    evicted_at TEXT,
    CHECK ((kind = 'bot') = (rank IN ('working', 'librarian', 'chief_of_staff'))),
    CHECK ((kind IN ('human', 'support', 'service')) = (rank = 'human')),
    CHECK (kind IN ('bot', 'guest') OR state = 'active')
);

INSERT INTO v_principals (id, name, kind, rank, describes, purpose, state, created_at, evicted_at)
    SELECT id, name, kind, rank, describes, purpose, state, created_at, evicted_at FROM v_principals_copy;
DROP TABLE temp.v_principals_copy;

-- Principals: bots and guests by name, what they say they are and their
-- purpose. The human and Veratheon's own principals are not search results.
CREATE TRIGGER v_principals_search_insert AFTER INSERT ON v_principals WHEN new.kind IN ('bot', 'guest') BEGIN
    INSERT INTO v_search_entries (kind, key, name, who, at) VALUES ('bot', new.id, new.name, new.id, new.created_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'bot' AND key = new.id), new.name, new.describes, new.purpose);
END;

CREATE TRIGGER v_principals_search_update AFTER UPDATE OF name, describes, purpose ON v_principals WHEN new.kind IN ('bot', 'guest') BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'bot' AND key = old.id);
    DELETE FROM v_search_entries WHERE kind = 'bot' AND key = old.id;
    INSERT INTO v_search_entries (kind, key, name, who, at) VALUES ('bot', new.id, new.name, new.id, new.created_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'bot' AND key = new.id), new.name, new.describes, new.purpose);
END;

PRAGMA defer_foreign_keys = OFF;
