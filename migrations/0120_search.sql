-- Search over everything a bot may read (VERATHEON_APP.md section 5,
-- "find"). Replaces the index of 0041.
--
-- v_search_entries says what each indexed item is. Its id is the rowid of
-- the item's text in two full-text indexes: v_search, by word, and
-- v_search_names, by trigram over names, titles, sources and old paths,
-- for partial strings. Both are contentless (the text lives in the
-- item's own table) with deletion allowed, so they cost the index alone.
-- Triggers keep them current inside the same transaction as every write.
--
-- The rows of bot tables are indexed in v_search_rows, by word. No trigger
-- is added to a bot table: record writes the index in the step that writes
-- row history (internal/store/searchrows.go), and after a change of shape
-- it indexes the table again. A row's rowid in v_search_rows is the
-- table's number in v_search_tables shifted 40 bits, plus the row's own
-- rowid, or for a row that has none (WITHOUT ROWID) or one out of range,
-- a number from v_search_rowkeys.
--
-- The items and rows already in a file are indexed by the service after
-- this file runs (store.RebuildSearch), since the bot tables are not known
-- here.

DROP TRIGGER IF EXISTS v_notes_search_insert;
DROP TRIGGER IF EXISTS v_notes_search_update;
DROP TRIGGER IF EXISTS v_docs_search_insert;
DROP TRIGGER IF EXISTS v_docs_search_update;
DROP TRIGGER IF EXISTS v_tables_search_insert;
DROP TRIGGER IF EXISTS v_tables_search_update;
DROP TRIGGER IF EXISTS v_tables_search_delete;
DROP TRIGGER IF EXISTS v_pointers_search_insert;
DROP TRIGGER IF EXISTS v_pointers_search_update;
DROP TRIGGER IF EXISTS v_principals_search_insert;
DROP TRIGGER IF EXISTS v_principals_search_update;
DROP TABLE v_search;
DROP TABLE v_search_entries;

CREATE TABLE v_search_entries (
    id       INTEGER PRIMARY KEY,
    kind     TEXT NOT NULL CHECK (kind IN ('note', 'doc', 'table', 'pointer', 'bot', 'group', 'comment', 'desk')),
    key      TEXT NOT NULL,                -- note, doc, pointer, comment or desk id; table, group or principal name or id
    name     TEXT NOT NULL,                -- what a bot passes back: a path, a table, a pointer, a bot, c41, d3
    title    TEXT NOT NULL DEFAULT '',
    area     TEXT NOT NULL DEFAULT '',     -- a table's or a pointer's; a note's or doc's follows from its path
    who      TEXT NOT NULL DEFAULT '',     -- principal id of who changed it last
    at       TEXT NOT NULL DEFAULT '',     -- when
    created  TEXT NOT NULL DEFAULT '',
    version  INTEGER NOT NULL DEFAULT 1,
    extra    TEXT NOT NULL DEFAULT '',     -- indexed: sources and old paths, a table's columns, a pointer's address
    scope    TEXT NOT NULL DEFAULT '',     -- not indexed: a comment's thread, a desk request's filer
    size     INTEGER NOT NULL DEFAULT 0,   -- a doc's bytes
    textlen  INTEGER NOT NULL DEFAULT -1,  -- bytes of a doc's extracted text; -1 when it has none
    UNIQUE (kind, key)
);

CREATE INDEX v_search_entries_name ON v_search_entries (name);

CREATE VIRTUAL TABLE v_search USING fts5 (
    name, title, body, extra,
    content = '', contentless_delete = 1,
    tokenize = 'unicode61 remove_diacritics 2'
);

CREATE VIRTUAL TABLE v_search_names USING fts5 (
    name, title, extra,
    content = '', contentless_delete = 1,
    tokenize = 'trigram remove_diacritics 1'
);

CREATE VIRTUAL TABLE v_search_vocab USING fts5vocab (v_search, row);

CREATE TABLE v_search_tables (
    tno   INTEGER PRIMARY KEY,
    name  TEXT NOT NULL UNIQUE,
    rows  INTEGER NOT NULL DEFAULT 0,          -- rows indexed
    state TEXT NOT NULL DEFAULT 'indexed' CHECK (state IN ('indexed', 'too_big'))
);

CREATE TABLE v_search_rowkeys (
    id      INTEGER PRIMARY KEY,
    tno     INTEGER NOT NULL,
    row_key TEXT NOT NULL,                      -- JSON, as in v_row_changes
    UNIQUE (tno, row_key)
);

CREATE VIRTUAL TABLE v_search_rows USING fts5 (
    text,
    content = '', contentless_delete = 1,
    tokenize = 'unicode61 remove_diacritics 2'
);

CREATE VIRTUAL TABLE v_search_rows_vocab USING fts5vocab (v_search_rows, row);

-- Notes: the path, the title, the body, and as extra its sources (text and
-- pointers) and the paths it had before a move. A removed note leaves.
CREATE TRIGGER v_notes_search_insert AFTER INSERT ON v_notes WHEN new.removed = 0 BEGIN
    INSERT INTO v_search_entries (kind, key, name, title, who, at, created, version, extra)
        VALUES ('note', new.id, new.path, new.title, new.author, new.updated_at, new.created_at, new.version, '');
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.path, new.title, new.body, '' FROM v_search_entries WHERE kind = 'note' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.path, new.title, '' FROM v_search_entries WHERE kind = 'note' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_notes_search_update AFTER UPDATE ON v_notes BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'note' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'note' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'note' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, title, who, at, created, version, extra)
        SELECT 'note', new.id, new.path, new.title, new.author, new.updated_at, new.created_at, new.version,
            coalesce((SELECT group_concat(t, ' · ') FROM (
                SELECT CASE l.to_kind WHEN 'text' THEN l.to_key
                       ELSE (SELECT p.name FROM v_pointers p WHERE p.id = CAST(l.to_key AS INTEGER)) END AS t
                FROM v_links l WHERE l.from_kind = 'note' AND l.from_key = CAST(new.id AS TEXT) AND l.to_kind IN ('text', 'pointer')
                UNION
                SELECT v.path FROM v_note_versions v WHERE v.note_id = new.id AND v.path <> new.path)), '')
        WHERE new.removed = 0;
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.path, new.title, new.body, extra FROM v_search_entries WHERE kind = 'note' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.path, new.title, extra FROM v_search_entries WHERE kind = 'note' AND key = CAST(new.id AS TEXT);
END;

-- Docs: the path, the description as the title, the extracted text, and
-- its sources. A removed doc leaves.
CREATE TRIGGER v_docs_search_insert AFTER INSERT ON v_docs WHEN new.removed = 0 BEGIN
    INSERT INTO v_search_entries (kind, key, name, title, who, at, created, version, extra, size, textlen)
        VALUES ('doc', new.id, new.path, new.description, new.author, new.updated_at, new.created_at, new.version, '', new.size,
                CASE WHEN new.text IS NULL THEN -1 ELSE length(CAST(new.text AS BLOB)) END);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.path, new.description, coalesce(new.text, ''), '' FROM v_search_entries WHERE kind = 'doc' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.path, new.description, '' FROM v_search_entries WHERE kind = 'doc' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_docs_search_update AFTER UPDATE ON v_docs BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'doc' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'doc' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'doc' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, title, who, at, created, version, extra, size, textlen)
        SELECT 'doc', new.id, new.path, new.description, new.author, new.updated_at, new.created_at, new.version,
            coalesce((SELECT group_concat(t, ' · ') FROM (
                SELECT CASE l.to_kind WHEN 'text' THEN l.to_key
                       ELSE (SELECT p.name FROM v_pointers p WHERE p.id = CAST(l.to_key AS INTEGER)) END AS t
                FROM v_links l WHERE l.from_kind = 'doc' AND l.from_key = CAST(new.id AS TEXT) AND l.to_kind IN ('text', 'pointer'))), ''),
            new.size, CASE WHEN new.text IS NULL THEN -1 ELSE length(CAST(new.text AS BLOB)) END
        WHERE new.removed = 0;
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.path, new.description, coalesce(new.text, ''), extra FROM v_search_entries WHERE kind = 'doc' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.path, new.description, extra FROM v_search_entries WHERE kind = 'doc' AND key = CAST(new.id AS TEXT);
END;

-- A source declared or withdrawn indexes its note or doc again, by
-- touching it: the update trigger above recomputes the extra.
CREATE TRIGGER v_links_search_insert AFTER INSERT ON v_links WHEN new.from_kind IN ('note', 'doc') AND new.to_kind IN ('text', 'pointer') BEGIN
    UPDATE v_notes SET removed = removed WHERE new.from_kind = 'note' AND id = CAST(new.from_key AS INTEGER);
    UPDATE v_docs SET removed = removed WHERE new.from_kind = 'doc' AND id = CAST(new.from_key AS INTEGER);
END;

CREATE TRIGGER v_links_search_delete AFTER DELETE ON v_links WHEN old.from_kind IN ('note', 'doc') AND old.to_kind IN ('text', 'pointer') BEGIN
    UPDATE v_notes SET removed = removed WHERE old.from_kind = 'note' AND id = CAST(old.from_key AS INTEGER);
    UPDATE v_docs SET removed = removed WHERE old.from_kind = 'doc' AND id = CAST(old.from_key AS INTEGER);
END;

-- Bot-made tables: the name, the description, and as extra the column
-- names, which the service sets after every change of shape and which a
-- change of the record keeps. No OR IGNORE or upsert here: in a trigger,
-- the outer statement's conflict handling overrides them.
CREATE TRIGGER v_tables_search_insert AFTER INSERT ON v_tables BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'table' AND key = new.name);
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'table' AND key = new.name);
    DELETE FROM v_search_entries WHERE kind = 'table' AND key = new.name;
    INSERT INTO v_search_entries (kind, key, name, area, who, at, created)
        VALUES ('table', new.name, new.name, new.area, coalesce(new.created_by, ''), new.created_at, new.created_at);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.name, '', new.description, extra FROM v_search_entries WHERE kind = 'table' AND key = new.name;
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.name, '', extra FROM v_search_entries WHERE kind = 'table' AND key = new.name;
END;

CREATE TRIGGER v_tables_search_update AFTER UPDATE ON v_tables BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'table' AND key = old.name);
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'table' AND key = old.name);
    DELETE FROM v_search_entries WHERE kind = 'table' AND key = new.name AND new.name <> old.name;
    UPDATE v_search_entries SET key = new.name, name = new.name, area = new.area, who = coalesce(new.created_by, ''),
        at = new.created_at, created = new.created_at
        WHERE kind = 'table' AND key = old.name;
    INSERT INTO v_search_entries (kind, key, name, area, who, at, created)
        SELECT 'table', new.name, new.name, new.area, coalesce(new.created_by, ''), new.created_at, new.created_at
        WHERE NOT EXISTS (SELECT 1 FROM v_search_entries WHERE kind = 'table' AND key = new.name);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.name, '', new.description, extra FROM v_search_entries WHERE kind = 'table' AND key = new.name;
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.name, '', extra FROM v_search_entries WHERE kind = 'table' AND key = new.name;
END;

CREATE TRIGGER v_tables_search_delete AFTER DELETE ON v_tables BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'table' AND key = old.name);
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'table' AND key = old.name);
    DELETE FROM v_search_entries WHERE kind = 'table' AND key = old.name;
END;

-- Pointers: the name, the system as the title, the description, and the
-- address as extra. An unpointed one leaves.
CREATE TRIGGER v_pointers_search_insert AFTER INSERT ON v_pointers WHEN new.removed = 0 BEGIN
    INSERT INTO v_search_entries (kind, key, name, title, area, who, at, created, extra)
        VALUES ('pointer', new.id, new.name, new.system, new.area, coalesce(new.made_by, ''), new.made_at, new.made_at, new.address);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.name, new.system, new.description, new.address FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.name, new.system, new.address FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_pointers_search_update AFTER UPDATE ON v_pointers BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, title, area, who, at, created, extra)
        SELECT 'pointer', new.id, new.name, new.system, new.area, coalesce(new.made_by, ''), new.made_at, new.made_at, new.address
        WHERE new.removed = 0;
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.name, new.system, new.description, new.address FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.name, new.system, new.address FROM v_search_entries WHERE kind = 'pointer' AND key = CAST(new.id AS TEXT);
END;

-- Bots and guests: the name, what they say they are, and their purpose.
-- The human and Veratheon's own principals are not search results.
CREATE TRIGGER v_principals_search_insert AFTER INSERT ON v_principals WHEN new.kind IN ('bot', 'guest') BEGIN
    INSERT INTO v_search_entries (kind, key, name, title, who, at, created)
        VALUES ('bot', new.id, new.name, new.describes, new.id, new.created_at, new.created_at);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.name, new.describes, new.purpose, '' FROM v_search_entries WHERE kind = 'bot' AND key = new.id;
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.name, new.describes, '' FROM v_search_entries WHERE kind = 'bot' AND key = new.id;
END;

CREATE TRIGGER v_principals_search_update AFTER UPDATE OF name, describes, purpose ON v_principals WHEN new.kind IN ('bot', 'guest') BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'bot' AND key = old.id);
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'bot' AND key = old.id);
    DELETE FROM v_search_entries WHERE kind = 'bot' AND key = old.id;
    INSERT INTO v_search_entries (kind, key, name, title, who, at, created)
        VALUES ('bot', new.id, new.name, new.describes, new.id, new.created_at, new.created_at);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.name, new.describes, new.purpose, '' FROM v_search_entries WHERE kind = 'bot' AND key = new.id;
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.name, new.describes, '' FROM v_search_entries WHERE kind = 'bot' AND key = new.id;
END;

-- Groups: the name and the purpose.
CREATE TRIGGER v_groups_search_insert AFTER INSERT ON v_groups BEGIN
    INSERT INTO v_search_entries (kind, key, name, at, created) VALUES ('group', new.name, new.name, new.created_at, new.created_at);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.name, '', new.purpose, '' FROM v_search_entries WHERE kind = 'group' AND key = new.name;
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.name, '', '' FROM v_search_entries WHERE kind = 'group' AND key = new.name;
END;

CREATE TRIGGER v_groups_search_update AFTER UPDATE ON v_groups BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'group' AND key = old.name);
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'group' AND key = old.name);
    DELETE FROM v_search_entries WHERE kind = 'group' AND key = old.name;
    INSERT INTO v_search_entries (kind, key, name, at, created) VALUES ('group', new.name, new.name, new.created_at, new.created_at);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, new.name, '', new.purpose, '' FROM v_search_entries WHERE kind = 'group' AND key = new.name;
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, new.name, '', '' FROM v_search_entries WHERE kind = 'group' AND key = new.name;
END;

CREATE TRIGGER v_groups_search_delete AFTER DELETE ON v_groups BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'group' AND key = old.name);
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'group' AND key = old.name);
    DELETE FROM v_search_entries WHERE kind = 'group' AND key = old.name;
END;

-- Comments: each comment's body, named by its thread (c41). Whether the
-- caller may read one follows from its thread's anchor, read at search.
CREATE TRIGGER v_comments_search_insert AFTER INSERT ON v_comments BEGIN
    INSERT INTO v_search_entries (kind, key, name, who, at, created, scope)
        VALUES ('comment', new.id, 'c' || new.thread, new.author, new.created_at, new.created_at, new.thread);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, '', '', new.body, '' FROM v_search_entries WHERE kind = 'comment' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_comments_search_update AFTER UPDATE ON v_comments BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'comment' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'comment' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, who, at, created, scope)
        VALUES ('comment', new.id, 'c' || new.thread, new.author, new.created_at, new.created_at, new.thread);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, '', '', new.body, '' FROM v_search_entries WHERE kind = 'comment' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_comments_search_delete AFTER DELETE ON v_comments BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'comment' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'comment' AND key = CAST(old.id AS TEXT);
END;

-- Desk requests: what was asked, why, and how it was resolved, named d3.
-- Who may read one (its filer, the librarian and above) is decided at search.
CREATE TRIGGER v_desk_search_insert AFTER INSERT ON v_desk BEGIN
    INSERT INTO v_search_entries (kind, key, name, title, who, at, created, scope)
        VALUES ('desk', new.id, 'd' || new.id, coalesce(new.want_level || ' on ' || new.want_on, ''), new.filed_by,
                coalesce(new.resolved_at, new.filed_at), new.filed_at, new.filed_by);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, '', title, new.ask || ' ' || new.why || ' ' || new.note, '' FROM v_search_entries WHERE kind = 'desk' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_desk_search_update AFTER UPDATE ON v_desk BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'desk' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'desk' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, title, who, at, created, scope)
        VALUES ('desk', new.id, 'd' || new.id, coalesce(new.want_level || ' on ' || new.want_on, ''), new.filed_by,
                coalesce(new.resolved_at, new.filed_at), new.filed_at, new.filed_by);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, '', title, new.ask || ' ' || new.why || ' ' || new.note, '' FROM v_search_entries WHERE kind = 'desk' AND key = CAST(new.id AS TEXT);
END;
