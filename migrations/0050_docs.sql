-- Docs: formal products (a PDF, a docx) whose bytes are a blob in object
-- storage, named <workspace id>/<sha256>. The file holds what a doc is and
-- which blob each version points at; every version stays fetchable.

CREATE TABLE v_docs (
    id          INTEGER PRIMARY KEY,
    path        TEXT NOT NULL CHECK (path NOT LIKE '%/' AND path NOT LIKE '/%' AND path <> ''),
    type        TEXT NOT NULL,                       -- media type, e.g. application/pdf
    size        INTEGER NOT NULL CHECK (size >= 0),  -- bytes of the blob
    sha256      TEXT NOT NULL CHECK (length(sha256) = 64),
    description TEXT NOT NULL DEFAULT '',
    text        TEXT,                                -- extracted text; NULL when none was extracted
    text_note   TEXT NOT NULL DEFAULT '',            -- why there is no text, or that it was cut
    version     INTEGER NOT NULL DEFAULT 1,
    author      TEXT NOT NULL REFERENCES v_principals (id), -- of the current version
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL,
    removed     INTEGER NOT NULL DEFAULT 0 CHECK (removed IN (0, 1))
);

-- A removed doc keeps its row and history; its path is free again.
CREATE UNIQUE INDEX v_docs_path ON v_docs (path) WHERE removed = 0;
-- "An identical doc already filed elsewhere" is a lookup by hash.
CREATE INDEX v_docs_sha256 ON v_docs (sha256);

-- Every version, the current one included. A version's blob is never
-- deleted while the row exists: the orphan sweep keeps every hash here.
CREATE TABLE v_doc_versions (
    doc_id      INTEGER NOT NULL REFERENCES v_docs (id),
    version     INTEGER NOT NULL,
    path        TEXT NOT NULL,
    type        TEXT NOT NULL,
    size        INTEGER NOT NULL,
    sha256      TEXT NOT NULL,
    description TEXT NOT NULL,
    text        TEXT,
    text_note   TEXT NOT NULL DEFAULT '',
    author      TEXT NOT NULL REFERENCES v_principals (id),
    created_at  TEXT NOT NULL,
    event       TEXT NOT NULL CHECK (event IN ('create', 'revise', 'describe', 'restore', 'remove', 'undo')),
    why         TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (doc_id, version)
) WITHOUT ROWID;

CREATE INDEX v_doc_versions_sha256 ON v_doc_versions (sha256);

-- Docs in find's index (0041_search.sql): the path, the description as
-- the title and the extracted text as the body. A removed doc leaves it.
CREATE TRIGGER v_docs_search_insert AFTER INSERT ON v_docs WHEN new.removed = 0 BEGIN
    INSERT INTO v_search_entries (kind, key, name, who, at) VALUES ('doc', new.id, new.path, new.author, new.updated_at);
    INSERT INTO v_search (rowid, name, title, body)
        VALUES ((SELECT id FROM v_search_entries WHERE kind = 'doc' AND key = CAST(new.id AS TEXT)),
                new.path, new.description, coalesce(new.text, ''));
END;

CREATE TRIGGER v_docs_search_update AFTER UPDATE ON v_docs BEGIN
    DELETE FROM v_search WHERE rowid = (SELECT id FROM v_search_entries WHERE kind = 'doc' AND key = CAST(old.id AS TEXT));
    DELETE FROM v_search_entries WHERE kind = 'doc' AND key = CAST(old.id AS TEXT);
    INSERT INTO v_search_entries (kind, key, name, who, at)
        SELECT 'doc', new.id, new.path, new.author, new.updated_at WHERE new.removed = 0;
    INSERT INTO v_search (rowid, name, title, body)
        SELECT id, new.path, new.description, coalesce(new.text, '')
        FROM v_search_entries WHERE kind = 'doc' AND key = CAST(new.id AS TEXT);
END;
