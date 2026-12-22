-- Issues (VERATHEON_APP.md, "Issues"): numbered tickets any bot on the team
-- opens, assigns and closes, kept in the built-in area issues, folder
-- issues/. The built-in area queues, folder queues/, is kept for work
-- queues, which are not built yet; its name and folder are reserved now so
-- that no team builds on them first.
--
-- A new file is given both areas by store.Seed, which runs after every
-- migration. An existing file is given them here, unless it already has an
-- area of that name or one using that folder: then that area is kept and
-- stands in for the built-in one, with its own Grants and custodian, and no
-- Grant is added to it.

INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at)
    SELECT 'issues', 'The team''s issues: tickets any bot opens, assigns and closes, #issues/<n>.', 'issues/', NULL,
           strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    WHERE EXISTS (SELECT 1 FROM v_groups WHERE name = 'everyone')
      AND NOT EXISTS (SELECT 1 FROM v_areas WHERE name = 'issues' OR folder = 'issues/');

INSERT INTO v_grants (group_name, level, on_kind, target, made_at)
    SELECT 'everyone', 'write', 'area', 'issues', strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    WHERE EXISTS (SELECT 1 FROM v_areas WHERE name = 'issues' AND folder = 'issues/' AND created_by IS NULL
                  AND purpose LIKE 'The team''s issues:%')
      AND NOT EXISTS (SELECT 1 FROM v_grants WHERE group_name = 'everyone' AND on_kind = 'area' AND target = 'issues');

INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at)
    SELECT 'queues', 'Kept for work queues, which are not built yet.', 'queues/', NULL,
           strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    WHERE EXISTS (SELECT 1 FROM v_groups WHERE name = 'everyone')
      AND NOT EXISTS (SELECT 1 FROM v_areas WHERE name = 'queues' OR folder = 'queues/');

INSERT INTO v_custody (kind, target, custodian, since)
    SELECT 'folder', f, NULL, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    FROM (SELECT 'issues/' AS f UNION ALL SELECT 'queues/')
    WHERE EXISTS (SELECT 1 FROM v_groups WHERE name = 'everyone')
      AND NOT EXISTS (SELECT 1 FROM v_custody c WHERE c.kind = 'folder' AND c.target = f);

-- An issue. Its number is its id and is never used again. version counts
-- changes of its text (title or body), which based_on= is checked against.
CREATE TABLE v_issues (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    title         TEXT NOT NULL CHECK (title <> ''),
    body          TEXT NOT NULL DEFAULT '',
    version       INTEGER NOT NULL DEFAULT 1,
    status        TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'in_progress', 'blocked', 'done', 'dropped')),
    status_note   TEXT NOT NULL DEFAULT '',        -- why it is blocked, or how it was closed
    assignee_kind TEXT CHECK (assignee_kind IN ('principal', 'group')),
    assignee      TEXT,                            -- a principal id or a group name
    mentions      TEXT NOT NULL DEFAULT '',        -- " p:<id> g:<group> " named in the text
    opened_by     TEXT NOT NULL REFERENCES v_principals (id),
    opened_at     TEXT NOT NULL,
    changed_by    TEXT NOT NULL REFERENCES v_principals (id), -- the last to act on it, a comment included
    changed_at    TEXT NOT NULL,
    closed_by     TEXT REFERENCES v_principals (id),
    closed_at     TEXT,
    CHECK ((assignee_kind IS NULL) = (assignee IS NULL)),
    CHECK ((status IN ('done', 'dropped')) = (closed_at IS NOT NULL)),
    CHECK ((closed_at IS NULL) = (closed_by IS NULL))
);
CREATE INDEX v_issues_assignee ON v_issues (assignee_kind, assignee, status);
CREATE INDEX v_issues_status ON v_issues (status, id);
CREATE INDEX v_issues_opened_by ON v_issues (opened_by);

CREATE TABLE v_issue_labels (
    issue_id INTEGER NOT NULL REFERENCES v_issues (id),
    label    TEXT NOT NULL,
    PRIMARY KEY (issue_id, label)
) WITHOUT ROWID;
CREATE INDEX v_issue_labels_label ON v_issue_labels (label);

-- An issue's timeline, oldest first: its opening, every comment and every
-- change. before and after are what a change replaced and what it made;
-- text is a comment, or the note given with a status or a close.
CREATE TABLE v_issue_events (
    id           INTEGER PRIMARY KEY,
    issue_id     INTEGER NOT NULL REFERENCES v_issues (id),
    at           TEXT NOT NULL,
    principal_id TEXT NOT NULL REFERENCES v_principals (id),
    kind         TEXT NOT NULL CHECK (kind IN ('opened', 'comment', 'title', 'body', 'status', 'assignee', 'labels', 'closed', 'reopened')),
    before       TEXT NOT NULL DEFAULT '',
    after        TEXT NOT NULL DEFAULT '',
    text         TEXT NOT NULL DEFAULT '',
    mentions     TEXT NOT NULL DEFAULT '',        -- " p:<id> g:<group> " named in text
    version      INTEGER NOT NULL DEFAULT 0,      -- the issue's text version after the event
    why          TEXT NOT NULL DEFAULT '',
    request_id   TEXT
);
CREATE INDEX v_issue_events_issue ON v_issue_events (issue_id, id);
CREATE INDEX v_issue_events_at ON v_issue_events (at);

-- What an issue's text and comments refer to, for "referred to by": every
-- reference ever written there, kept by what it reached (a note by its id,
-- so a move keeps it). Queue items will use from_kind 'item'.
CREATE TABLE v_work_refs (
    from_kind TEXT NOT NULL CHECK (from_kind IN ('issue', 'item')),
    from_id   INTEGER NOT NULL,
    written   TEXT NOT NULL,
    to_kind   TEXT NOT NULL CHECK (to_kind IN ('principal', 'group', 'note', 'doc', 'table', 'row', 'issue', 'queue', 'item')),
    to_key    TEXT NOT NULL,
    at        TEXT NOT NULL,
    PRIMARY KEY (from_kind, from_id, to_kind, to_key)
) WITHOUT ROWID;
CREATE INDEX v_work_refs_to ON v_work_refs (to_kind, to_key);

-- SQLite cannot widen a CHECK in place. The kinds work queues will need are
-- added in the same rebuild, so queues need none of their own.

-- A note may refer to an issue (#issues/14), a queue or a queue item.
CREATE TABLE v_refs_new (
    note_id  INTEGER NOT NULL REFERENCES v_notes (id),
    version  INTEGER NOT NULL,
    written  TEXT NOT NULL,
    line     INTEGER NOT NULL,
    sigil    TEXT NOT NULL CHECK (sigil IN ('@', '#')),
    name     TEXT NOT NULL,
    to_kind  TEXT NOT NULL CHECK (to_kind IN ('principal', 'group', 'note', 'doc', 'table', 'row', 'issue', 'queue', 'item', 'missing')),
    to_key   TEXT NOT NULL DEFAULT '',
    handle   TEXT NOT NULL DEFAULT '',
    resolved INTEGER NOT NULL CHECK (resolved IN (0, 1)),
    relation TEXT NOT NULL DEFAULT '' CHECK (relation IN ('', 'replaced_by', 'replaces')),
    PRIMARY KEY (note_id, version, written)
) WITHOUT ROWID;
INSERT INTO v_refs_new SELECT note_id, version, written, line, sigil, name, to_kind, to_key, handle, resolved, relation FROM v_refs;
DROP TABLE v_refs;
ALTER TABLE v_refs_new RENAME TO v_refs;
CREATE INDEX v_refs_name ON v_refs (name);
CREATE INDEX v_refs_to ON v_refs (to_kind, to_key);
CREATE INDEX v_refs_relation ON v_refs (relation) WHERE relation <> '';

-- A Rule may be broken on purpose by an issue's text, or a queue item's.
CREATE TABLE v_declarations_new (
    id           INTEGER PRIMARY KEY,
    rule_id      INTEGER NOT NULL REFERENCES v_rules (id),
    principal_id TEXT NOT NULL REFERENCES v_principals (id),
    at           TEXT NOT NULL,
    reason       TEXT NOT NULL CHECK (reason <> ''),
    item_kind    TEXT NOT NULL CHECK (item_kind IN ('note', 'doc', 'table', 'issue', 'item')),
    item_id      INTEGER,                     -- v_notes.id for a note, v_issues.id for an issue
    item         TEXT NOT NULL,
    version      INTEGER,
    verb         TEXT NOT NULL,
    op           TEXT NOT NULL,
    wrong        TEXT NOT NULL
);
INSERT INTO v_declarations_new SELECT id, rule_id, principal_id, at, reason, item_kind, item_id, item, version, verb, op, wrong FROM v_declarations;
DROP TABLE v_declarations;
ALTER TABLE v_declarations_new RENAME TO v_declarations;
CREATE INDEX v_declarations_at ON v_declarations (at);
CREATE INDEX v_declarations_rule ON v_declarations (rule_id, at);
CREATE INDEX v_declarations_principal ON v_declarations (principal_id, at);

-- Pausing and resuming a queue will be a change to how the workspace is run.
CREATE TABLE v_structure_changes_new (
    id           INTEGER PRIMARY KEY,
    at           TEXT NOT NULL,
    principal_id TEXT,
    kind         TEXT NOT NULL CHECK (kind IN ('grant', 'group', 'membership', 'custody', 'rule', 'area', 'convention', 'rank', 'workspace', 'queue')),
    target       TEXT NOT NULL,
    before       TEXT NOT NULL DEFAULT '',
    after        TEXT NOT NULL DEFAULT '',
    request_id   TEXT,
    why          TEXT NOT NULL DEFAULT ''
);
INSERT INTO v_structure_changes_new SELECT id, at, principal_id, kind, target, before, after, request_id, why FROM v_structure_changes;
DROP TABLE v_structure_changes;
ALTER TABLE v_structure_changes_new RENAME TO v_structure_changes;
CREATE INDEX v_structure_changes_at ON v_structure_changes (at);

-- The search index holds issues, and will hold queue items. Its triggers
-- name v_search_entries, so the rebuilt table is renamed the legacy way,
-- which leaves them as written; ids are kept, as the index's rowids.
CREATE TABLE v_search_entries_new (
    id       INTEGER PRIMARY KEY,
    kind     TEXT NOT NULL CHECK (kind IN ('note', 'doc', 'table', 'pointer', 'bot', 'group', 'comment', 'desk', 'issue', 'item')),
    key      TEXT NOT NULL,                -- note, doc, pointer, comment, desk or issue id; table, group or principal name or id
    name     TEXT NOT NULL,                -- what a bot passes back: a path, a table, a pointer, a bot, c41, d3, #issues/14
    title    TEXT NOT NULL DEFAULT '',
    area     TEXT NOT NULL DEFAULT '',     -- a table's, a pointer's or an issue's; a note's or doc's follows from its path
    who      TEXT NOT NULL DEFAULT '',     -- principal id of who changed it last
    at       TEXT NOT NULL DEFAULT '',     -- when
    created  TEXT NOT NULL DEFAULT '',
    version  INTEGER NOT NULL DEFAULT 1,
    extra    TEXT NOT NULL DEFAULT '',     -- indexed: sources and old paths, a table's columns, a pointer's address, an issue's labels
    scope    TEXT NOT NULL DEFAULT '',     -- not indexed: a comment's thread, a desk request's filer, an issue's status
    size     INTEGER NOT NULL DEFAULT 0,
    textlen  INTEGER NOT NULL DEFAULT -1,
    UNIQUE (kind, key)
);
INSERT INTO v_search_entries_new SELECT id, kind, key, name, title, area, who, at, created, version, extra, scope, size, textlen FROM v_search_entries;
DROP TABLE v_search_entries;
PRAGMA legacy_alter_table = ON;
ALTER TABLE v_search_entries_new RENAME TO v_search_entries;
PRAGMA legacy_alter_table = OFF;
CREATE INDEX v_search_entries_name ON v_search_entries (name);

-- Issues in the index: the title; the text and every comment as the body;
-- the labels as extra; the status as scope. A comment or a label touches
-- the issue, which indexes it again.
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
