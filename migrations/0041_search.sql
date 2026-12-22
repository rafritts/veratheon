-- Full-text search for find: note paths, titles and bodies, bot-made
-- tables' names and descriptions, pointers, and principals' names. Triggers
-- keep it current inside the same transaction as every write, so the index
-- can never lag what it indexes.
--
-- v_search_entries says what each indexed row is; its id is the rowid of
-- the row in v_search. A later kind (a doc) is added by inserting an entry
-- and its text the same way, from triggers on its own table.

CREATE TABLE v_search_entries (
    id    INTEGER PRIMARY KEY,
    kind  TEXT NOT NULL CHECK (kind IN ('note', 'doc', 'table', 'pointer', 'bot')),
    key   TEXT NOT NULL,                       -- note id, doc id, table name, pointer id, principal id
    name  TEXT NOT NULL,                       -- what a bot passes back: a path, a table, a pointer or a principal name
    area  TEXT NOT NULL DEFAULT '',            -- for a table or a pointer; a note's area follows from its path
    who   TEXT NOT NULL DEFAULT '',            -- principal id of who changed it last
    at    TEXT NOT NULL DEFAULT '',            -- when
    UNIQUE (kind, key)
);

CREATE VIRTUAL TABLE v_search USING fts5 (
    name, title, body,
    tokenize = 'porter unicode61 remove_diacritics 2'
);

-- Notes. A removed note leaves the index.
CREATE TRIGGER v_notes_search_insert AFTER INSERT ON v_notes WHEN new.removed = 0 BEGIN
    INSERT INTO v_search_entries (kind, key, name, who, at) VALUES ('note', new.id, new.path, new.author, new.updated_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'note' AND key = CAST(new.id AS TEXT)), new.path, new.title, new.body);
END;

CREATE TRIGGER v_notes_search_update AFTER UPDATE ON v_notes BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'note' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'note' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, who, at)
        SELECT 'note', new.id, new.path, new.author, new.updated_at WHERE new.removed = 0;
    INSERT INTO v_search (rowid, name, title, body)
        SELECT id, new.path, new.title, new.body FROM v_search_entries WHERE kind = 'note' AND key = CAST(new.id AS TEXT);
END;

-- Bot-made tables.
CREATE TRIGGER v_tables_search_insert AFTER INSERT ON v_tables BEGIN
    INSERT INTO v_search_entries (kind, key, name, area, who, at)
        VALUES ('table', new.name, new.name, new.area, coalesce(new.created_by, ''), new.created_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'table' AND key = new.name), new.name, '', new.description);
END;

CREATE TRIGGER v_tables_search_update AFTER UPDATE ON v_tables BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'table' AND key = old.name);
    DELETE FROM v_search_entries WHERE kind = 'table' AND key = old.name;
    INSERT INTO v_search_entries (kind, key, name, area, who, at)
        VALUES ('table', new.name, new.name, new.area, coalesce(new.created_by, ''), new.created_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'table' AND key = new.name), new.name, '', new.description);
END;

CREATE TRIGGER v_tables_search_delete AFTER DELETE ON v_tables BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'table' AND key = old.name);
    DELETE FROM v_search_entries WHERE kind = 'table' AND key = old.name;
END;

-- Pointers. An unpointed one leaves the index.
CREATE TRIGGER v_pointers_search_insert AFTER INSERT ON v_pointers WHEN new.removed = 0 BEGIN
    INSERT INTO v_search_entries (kind, key, name, area, who, at)
        VALUES ('pointer', new.id, new.name, new.area, coalesce(new.made_by, ''), new.made_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(new.id AS TEXT)),
                new.name, new.system, new.description || ' ' || new.address);
END;

CREATE TRIGGER v_pointers_search_update AFTER UPDATE ON v_pointers BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, area, who, at)
        SELECT 'pointer', new.id, new.name, new.area, coalesce(new.made_by, ''), new.made_at WHERE new.removed = 0;
    INSERT INTO v_search (rowid, name, title, body)
        SELECT id, new.name, new.system, new.description || ' ' || new.address
        FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(new.id AS TEXT);
END;

-- Principals: bots and guests by name, what they say they are and their
-- purpose. The human is not a search result.
CREATE TRIGGER v_principals_search_insert AFTER INSERT ON v_principals WHEN new.kind <> 'human' BEGIN
    INSERT INTO v_search_entries (kind, key, name, who, at) VALUES ('bot', new.id, new.name, new.id, new.created_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'bot' AND key = new.id), new.name, new.describes, new.purpose);
END;

CREATE TRIGGER v_principals_search_update AFTER UPDATE OF name, describes, purpose ON v_principals WHEN new.kind <> 'human' BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'bot' AND key = old.id);
    DELETE FROM v_search_entries WHERE kind = 'bot' AND key = old.id;
    INSERT INTO v_search_entries (kind, key, name, who, at) VALUES ('bot', new.id, new.name, new.id, new.created_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'bot' AND key = new.id), new.name, new.describes, new.purpose);
END;
