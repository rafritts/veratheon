-- Work queues: named stacks of items that bots add to, take from, finish
-- and pass on. The area queues and its folder queues/ were reserved by
-- 0130; every Grant and Rule on a queue is made on queues/<name>/ or on
-- area queues. See VERATHEON_APP.md section 5, "Queues".

UPDATE v_areas SET purpose = 'Work queues: items bots add, take, finish and pass on.'
    WHERE name = 'queues' AND purpose = 'Kept for work queues, which are not built yet.';

-- A queue. Its name is its folder's: queues/<name>/. A removed queue keeps
-- its row, so its name is never reused and old items still name it.
CREATE TABLE v_queues (
    name          TEXT PRIMARY KEY COLLATE NOCASE
                  CHECK (length(name) BETWEEN 1 AND 40 AND name NOT GLOB '*[^a-z0-9-]*'),
    description   TEXT NOT NULL DEFAULT '',      -- what an item is and what done means
    lease_minutes INTEGER NOT NULL DEFAULT 30 CHECK (lease_minutes BETWEEN 1 AND 1440),
    attempts      INTEGER NOT NULL DEFAULT 3 CHECK (attempts BETWEEN 1 AND 20),
    paused_at     TEXT,
    paused_by     TEXT,
    paused_note   TEXT NOT NULL DEFAULT '',
    created_by    TEXT NOT NULL,
    created_at    TEXT NOT NULL,
    removed_at    TEXT
);

-- An item. state is as last written; a taken item whose lease_until has
-- passed is lapsed, which reads compute and the next write on the queue
-- records. taken_by is the last bot to take it: it stays when the lease
-- lapses (so that bot may still finish it) and is cleared when the item is
-- released, failed back or requeued.
CREATE TABLE v_queue_items (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    queue       TEXT NOT NULL COLLATE NOCASE REFERENCES v_queues (name),
    title       TEXT NOT NULL DEFAULT '',
    payload     TEXT NOT NULL DEFAULT '',
    key         TEXT,
    state       TEXT NOT NULL CHECK (state IN ('waiting', 'taken', 'done', 'stuck', 'dropped')),
    ready_at    TEXT NOT NULL,                  -- order of taking; a retry or not_before moves it
    attempts    INTEGER NOT NULL DEFAULT 0,     -- takes so far
    taken_by    TEXT,
    taken_at    TEXT,
    lease_until TEXT,
    progress    TEXT NOT NULL DEFAULT '',       -- the holder's latest note, from extend
    progress_at TEXT,
    result      TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT '',       -- why it is stuck, failed back or dropped
    finished_by TEXT,
    finished_at TEXT,                           -- done, stuck or dropped
    parent_id   INTEGER,                        -- the item it was passed on from
    journey_id  INTEGER NOT NULL,               -- the first item of its line
    issue_id    INTEGER,                        -- the issue opened from it
    added_by    TEXT NOT NULL,
    added_at    TEXT NOT NULL,
    changed_at  TEXT NOT NULL
);
CREATE UNIQUE INDEX v_queue_items_key ON v_queue_items (queue, key) WHERE key IS NOT NULL;
CREATE INDEX v_queue_items_next ON v_queue_items (queue, state, ready_at, id);
CREATE INDEX v_queue_items_journey ON v_queue_items (journey_id);
CREATE INDEX v_queue_items_parent ON v_queue_items (parent_id) WHERE parent_id IS NOT NULL;
CREATE INDEX v_queue_items_holder ON v_queue_items (taken_by) WHERE state = 'taken';
CREATE INDEX v_queue_items_finished ON v_queue_items (finished_at) WHERE state IN ('done', 'dropped');

-- Every change to an item, in order: its journey. Kept with the item and
-- pruned with it.
CREATE TABLE v_queue_events (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    item_id      INTEGER NOT NULL,
    journey_id   INTEGER NOT NULL,
    queue        TEXT NOT NULL COLLATE NOCASE,
    at           TEXT NOT NULL,
    principal_id TEXT NOT NULL DEFAULT '',      -- who acted; for a lapse, whose lease it was; '' for none
    event        TEXT NOT NULL CHECK (event IN ('added', 'taken', 'extended', 'finished', 'passed', 'failed',
                                                'lapsed', 'stuck', 'gave_up', 'requeued', 'dropped', 'released', 'issue')),
    note         TEXT NOT NULL DEFAULT '',
    to_item      INTEGER,                       -- passed: the new item
    attempt      INTEGER NOT NULL DEFAULT 0,
    why          TEXT NOT NULL DEFAULT '',
    request_id   TEXT
);
CREATE INDEX v_queue_events_item ON v_queue_events (item_id, id);
CREATE INDEX v_queue_events_journey ON v_queue_events (journey_id, id);
CREATE INDEX v_queue_events_at ON v_queue_events (at);

-- How work flowed, per day: from a queue (or from a bot adding by hand) to
-- a queue, or finished in a queue (to_queue ''). It is counts only and is
-- never pruned, so the pipeline outlives its items.
CREATE TABLE v_queue_flow (
    day       TEXT NOT NULL,                    -- YYYY-MM-DD
    from_kind TEXT NOT NULL CHECK (from_kind IN ('queue', 'principal')),
    from_key  TEXT NOT NULL COLLATE NOCASE,     -- a queue name or a principal id
    to_queue  TEXT NOT NULL COLLATE NOCASE,     -- '' for finished there
    n         INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, from_kind, from_key, to_queue)
) WITHOUT ROWID;

-- Items in the search index: the title; the payload, progress and result
-- as the body; the key as extra; the queue as scope, which is what find
-- checks read on (queues/<scope>/). A pruned item leaves the index.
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
