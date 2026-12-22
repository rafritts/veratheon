-- Work is a source too: a note can be made from an issue (#issues/14), a
-- queue or a queue item (#queues/outreach/14), the references find prints.
-- SQLite cannot widen a CHECK in place, so v_links is rebuilt. The search
-- triggers on v_notes and v_docs read v_links; legacy_alter_table lets the
-- rename leave them as written, naming v_links, which is again the table.
-- The two triggers on v_links itself go with the old table and are made
-- again as 0120 made them.
PRAGMA legacy_alter_table = ON;
CREATE TABLE v_links_new (
    id           INTEGER PRIMARY KEY,
    from_kind    TEXT NOT NULL CHECK (from_kind IN ('note', 'doc', 'table')),
    from_key     TEXT NOT NULL,                -- note id, doc id, table name
    from_version INTEGER NOT NULL DEFAULT 0,   -- the item's version when declared; 0 when it has none
    to_kind      TEXT NOT NULL CHECK (to_kind IN ('note', 'doc', 'table', 'row', 'issue', 'queue', 'item', 'pointer', 'text')),
    to_key       TEXT NOT NULL,                -- note, doc, issue, item or pointer id, table or queue name, "table/row", or the text
    declared_by  TEXT,
    declared_at  TEXT NOT NULL
);
INSERT INTO v_links_new SELECT id, from_kind, from_key, from_version, to_kind, to_key, declared_by, declared_at FROM v_links;
DROP TABLE v_links;
ALTER TABLE v_links_new RENAME TO v_links;
CREATE UNIQUE INDEX v_links_once ON v_links (from_kind, from_key, to_kind, to_key);
CREATE INDEX v_links_to ON v_links (to_kind, to_key);
PRAGMA legacy_alter_table = OFF;

CREATE TRIGGER v_links_search_insert AFTER INSERT ON v_links WHEN new.from_kind IN ('note', 'doc') AND new.to_kind IN ('text', 'pointer') BEGIN
    UPDATE v_notes SET removed = removed WHERE new.from_kind = 'note' AND id = CAST(new.from_key AS INTEGER);
    UPDATE v_docs SET removed = removed WHERE new.from_kind = 'doc' AND id = CAST(new.from_key AS INTEGER);
END;

CREATE TRIGGER v_links_search_delete AFTER DELETE ON v_links WHEN old.from_kind IN ('note', 'doc') AND old.to_kind IN ('text', 'pointer') BEGIN
    UPDATE v_notes SET removed = removed WHERE old.from_kind = 'note' AND id = CAST(old.from_key AS INTEGER);
    UPDATE v_docs SET removed = removed WHERE old.from_kind = 'doc' AND id = CAST(old.from_key AS INTEGER);
END;
