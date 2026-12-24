-- Full-text search indexes and triggers for find.

CREATE TABLE v_search_entries (
    id       INTEGER PRIMARY KEY,
    kind     TEXT NOT NULL CHECK (kind IN ('note', 'doc', 'table', 'pointer', 'comment', 'issue', 'item')),
    key      TEXT NOT NULL,
    name     TEXT NOT NULL,
    title    TEXT NOT NULL DEFAULT '',
    area     TEXT NOT NULL DEFAULT '',
    who      TEXT NOT NULL DEFAULT '',
    at       TEXT NOT NULL DEFAULT '',
    created  TEXT NOT NULL DEFAULT '',
    version  INTEGER NOT NULL DEFAULT 1,
    extra    TEXT NOT NULL DEFAULT '',
    scope    TEXT NOT NULL DEFAULT '',
    size     INTEGER NOT NULL DEFAULT 0,
    textlen  INTEGER NOT NULL DEFAULT -1,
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
    rows  INTEGER NOT NULL DEFAULT 0,
    state TEXT NOT NULL DEFAULT 'indexed' CHECK (state IN ('indexed', 'too_big'))
);

CREATE TABLE v_search_rowkeys (
    id      INTEGER PRIMARY KEY,
    tno     INTEGER NOT NULL,
    row_key TEXT NOT NULL,
    UNIQUE (tno, row_key)
);

CREATE VIRTUAL TABLE v_search_rows USING fts5 (
    text,
    content = '', contentless_delete = 1,
    tokenize = 'unicode61 remove_diacritics 2'
);

CREATE VIRTUAL TABLE v_search_rows_vocab USING fts5vocab (v_search_rows, row);

-- Notes.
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

-- Docs.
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

CREATE TRIGGER v_links_search_insert AFTER INSERT ON v_links WHEN new.from_kind IN ('note', 'doc') AND new.to_kind IN ('text', 'pointer') BEGIN
    UPDATE v_notes SET removed = removed WHERE new.from_kind = 'note' AND id = CAST(new.from_key AS INTEGER);
    UPDATE v_docs SET removed = removed WHERE new.from_kind = 'doc' AND id = CAST(new.from_key AS INTEGER);
END;

CREATE TRIGGER v_links_search_delete AFTER DELETE ON v_links WHEN old.from_kind IN ('note', 'doc') AND old.to_kind IN ('text', 'pointer') BEGIN
    UPDATE v_notes SET removed = removed WHERE old.from_kind = 'note' AND id = CAST(old.from_key AS INTEGER);
    UPDATE v_docs SET removed = removed WHERE old.from_kind = 'doc' AND id = CAST(old.from_key AS INTEGER);
END;

-- Tables.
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

-- Pointers.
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

-- Comments.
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

-- Issues.
CREATE TRIGGER v_issues_search_insert AFTER INSERT ON v_issues BEGIN
    INSERT INTO v_search_entries (kind, key, name, title, area, who, at, created, version, extra, scope)
        VALUES ('issue', new.id, '#issues/' || new.id, new.title, 'issues', new.changed_by, new.changed_at, new.opened_at, new.version, '', new.status);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, name, new.title, new.body, '' FROM v_search_entries WHERE kind = 'issue' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, name, new.title, '' FROM v_search_entries WHERE kind = 'issue' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_issues_search_update AFTER UPDATE ON v_issues BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'issue' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'issue' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'issue' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, title, area, who, at, created, version, extra, scope)
        VALUES ('issue', new.id, '#issues/' || new.id, new.title, 'issues', new.changed_by, new.changed_at, new.opened_at, new.version,
                coalesce((SELECT group_concat(label, ' ') FROM (SELECT label FROM v_issue_labels WHERE issue_id = new.id ORDER BY label)), ''),
                new.status);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, name, new.title,
               new.body || coalesce(char(10) || (SELECT group_concat(text, char(10)) FROM (
                   SELECT text FROM v_issue_events WHERE issue_id = new.id AND kind = 'comment' ORDER BY id)), ''),
               extra
        FROM v_search_entries WHERE kind = 'issue' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, name, new.title, extra FROM v_search_entries WHERE kind = 'issue' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_issue_events_search AFTER INSERT ON v_issue_events WHEN new.kind = 'comment' BEGIN
    UPDATE v_issues SET title = title WHERE id = new.issue_id;
END;

CREATE TRIGGER v_issue_labels_search_insert AFTER INSERT ON v_issue_labels BEGIN
    UPDATE v_issues SET title = title WHERE id = new.issue_id;
END;

CREATE TRIGGER v_issue_labels_search_delete AFTER DELETE ON v_issue_labels BEGIN
    UPDATE v_issues SET title = title WHERE id = old.issue_id;
END;

-- Queue items.
CREATE TRIGGER v_queue_items_search_insert AFTER INSERT ON v_queue_items BEGIN
    INSERT INTO v_search_entries (kind, key, name, title, area, who, at, created, version, extra, scope)
        VALUES ('item', new.id, '#queues/' || new.queue || '/' || new.id, new.title, 'queues', new.added_by, new.changed_at, new.added_at, 1,
                coalesce(new.key, ''), new.queue);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, name, new.title, new.payload || char(10) || new.progress || char(10) || new.result, extra
        FROM v_search_entries WHERE kind = 'item' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, name, new.title, extra FROM v_search_entries WHERE kind = 'item' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_queue_items_search_update AFTER UPDATE OF title, payload, progress, result ON v_queue_items BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'item' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'item' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'item' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, title, area, who, at, created, version, extra, scope)
        VALUES ('item', new.id, '#queues/' || new.queue || '/' || new.id, new.title, 'queues', coalesce(new.finished_by, new.taken_by, new.added_by),
                new.changed_at, new.added_at, 1, coalesce(new.key, ''), new.queue);
    INSERT INTO v_search (rowid, name, title, body, extra)
        SELECT id, name, new.title, new.payload || char(10) || new.progress || char(10) || new.result, extra
        FROM v_search_entries WHERE kind = 'item' AND key = CAST(new.id AS TEXT);
    INSERT INTO v_search_names (rowid, name, title, extra)
        SELECT id, name, new.title, extra FROM v_search_entries WHERE kind = 'item' AND key = CAST(new.id AS TEXT);
END;

CREATE TRIGGER v_queue_items_search_delete AFTER DELETE ON v_queue_items BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'item' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_names WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'item' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'item' AND key = CAST(old.id AS TEXT);
END;
