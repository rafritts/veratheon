-- Work tables: comments (human and Tyrant threads), issues, and work queues.

CREATE TABLE v_comment_threads (
    id            INTEGER PRIMARY KEY,
    anchor_kind   TEXT NOT NULL CHECK (anchor_kind IN ('board', 'note', 'doc', 'folder', 'area', 'table', 'row', 'principal')),
    anchor        TEXT NOT NULL DEFAULT '',
    line_from     INTEGER,
    line_to       INTEGER,
    version       INTEGER,
    quoted        TEXT,
    state         TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'done')),
    assignee      TEXT REFERENCES v_principals (id),
    opened_by     TEXT NOT NULL REFERENCES v_principals (id),
    opened_at     TEXT NOT NULL,
    changed_at    TEXT NOT NULL,
    CHECK ((line_from IS NULL) = (line_to IS NULL)),
    CHECK (anchor_kind = 'board' OR anchor <> '')
);

CREATE INDEX v_comment_threads_state ON v_comment_threads (state, opened_at);
CREATE INDEX v_comment_threads_anchor ON v_comment_threads (anchor_kind, anchor);

CREATE TABLE v_comments (
    id         INTEGER PRIMARY KEY,
    thread     INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('human_comment', 'agent_comment')),
    author     TEXT NOT NULL REFERENCES v_principals (id),
    body       TEXT NOT NULL,
    refs       TEXT NOT NULL DEFAULT '',
    mentions   TEXT NOT NULL DEFAULT '',
    event      TEXT NOT NULL DEFAULT 'comment' CHECK (event IN ('comment', 'done', 'reopen')),
    created_at TEXT NOT NULL
);

CREATE INDEX v_comments_thread ON v_comments (thread, id);

CREATE TABLE v_issues (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    title       TEXT NOT NULL CHECK (title <> ''),
    body        TEXT NOT NULL DEFAULT '',
    version     INTEGER NOT NULL DEFAULT 1,
    status      TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'in_progress', 'blocked', 'done', 'dropped')),
    status_note TEXT NOT NULL DEFAULT '',
    assignee    TEXT REFERENCES v_principals (id),
    mentions    TEXT NOT NULL DEFAULT '',
    opened_by   TEXT NOT NULL REFERENCES v_principals (id),
    opened_at   TEXT NOT NULL,
    changed_by  TEXT NOT NULL REFERENCES v_principals (id),
    changed_at  TEXT NOT NULL,
    closed_by   TEXT REFERENCES v_principals (id),
    closed_at   TEXT,
    CHECK ((status IN ('done', 'dropped')) = (closed_at IS NOT NULL)),
    CHECK ((closed_at IS NULL) = (closed_by IS NULL))
);

CREATE INDEX v_issues_assignee ON v_issues (assignee, status);
CREATE INDEX v_issues_status ON v_issues (status, id);
CREATE INDEX v_issues_opened_by ON v_issues (opened_by);

CREATE TABLE v_issue_labels (
    issue_id INTEGER NOT NULL REFERENCES v_issues (id),
    label    TEXT NOT NULL,
    PRIMARY KEY (issue_id, label)
) WITHOUT ROWID;

CREATE INDEX v_issue_labels_label ON v_issue_labels (label);

CREATE TABLE v_issue_events (
    id           INTEGER PRIMARY KEY,
    issue_id     INTEGER NOT NULL REFERENCES v_issues (id),
    at           TEXT NOT NULL,
    principal_id TEXT NOT NULL REFERENCES v_principals (id),
    kind         TEXT NOT NULL CHECK (kind IN ('opened', 'comment', 'title', 'body', 'status', 'assignee', 'labels', 'closed', 'reopened')),
    before       TEXT NOT NULL DEFAULT '',
    after        TEXT NOT NULL DEFAULT '',
    text         TEXT NOT NULL DEFAULT '',
    mentions     TEXT NOT NULL DEFAULT '',
    version      INTEGER NOT NULL DEFAULT 0,
    why          TEXT NOT NULL DEFAULT '',
    request_id   TEXT,
    likely       TEXT NOT NULL DEFAULT ''
);

CREATE INDEX v_issue_events_issue ON v_issue_events (issue_id, id);
CREATE INDEX v_issue_events_at ON v_issue_events (at);

CREATE TABLE v_work_refs (
    from_kind TEXT NOT NULL CHECK (from_kind IN ('issue', 'item')),
    from_id   INTEGER NOT NULL,
    written   TEXT NOT NULL,
    to_kind   TEXT NOT NULL CHECK (to_kind IN ('principal', 'note', 'doc', 'table', 'row', 'issue', 'queue', 'item')),
    to_key    TEXT NOT NULL,
    at        TEXT NOT NULL,
    text      TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (from_kind, from_id, to_kind, to_key)
) WITHOUT ROWID;

CREATE INDEX v_work_refs_to ON v_work_refs (to_kind, to_key);

-- Work queues: named stacks of leased items.
CREATE TABLE v_queues (
    name              TEXT PRIMARY KEY COLLATE NOCASE
                      CHECK (length(name) BETWEEN 1 AND 40 AND name NOT GLOB '*[^a-z0-9-]*'),
    description       TEXT NOT NULL DEFAULT '',
    lease_minutes     INTEGER NOT NULL DEFAULT 30 CHECK (lease_minutes BETWEEN 1 AND 1440),
    lease_max_minutes INTEGER NOT NULL DEFAULT 0 CHECK (lease_max_minutes BETWEEN 0 AND 1440),
    attempts          INTEGER NOT NULL DEFAULT 3 CHECK (attempts BETWEEN 1 AND 20),
    paused_at         TEXT,
    paused_by         TEXT,
    paused_note       TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL,
    created_at        TEXT NOT NULL,
    removed_at        TEXT,
    described_at      TEXT,
    ended_at          TEXT,
    ended_by          TEXT
);

CREATE TABLE v_queue_items (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    queue       TEXT NOT NULL COLLATE NOCASE REFERENCES v_queues (name),
    title       TEXT NOT NULL DEFAULT '',
    payload     TEXT NOT NULL DEFAULT '',
    key         TEXT,
    state       TEXT NOT NULL CHECK (state IN ('waiting', 'taken', 'done', 'stuck', 'dropped')),
    ready_at    TEXT NOT NULL,
    attempts    INTEGER NOT NULL DEFAULT 0,
    taken_by    TEXT,
    taken_at    TEXT,
    lease_until TEXT,
    progress    TEXT NOT NULL DEFAULT '',
    progress_at TEXT,
    result      TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT '',
    finished_by TEXT,
    finished_at TEXT,
    parent_id   INTEGER,
    journey_id  INTEGER NOT NULL,
    issue_id    INTEGER,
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

CREATE TABLE v_queue_events (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    item_id      INTEGER NOT NULL,
    journey_id   INTEGER NOT NULL,
    queue        TEXT NOT NULL COLLATE NOCASE,
    at           TEXT NOT NULL,
    principal_id TEXT NOT NULL DEFAULT '',
    event        TEXT NOT NULL CHECK (event IN ('added', 'taken', 'extended', 'finished', 'passed', 'failed',
                                                'lapsed', 'stuck', 'gave_up', 'requeued', 'dropped', 'released', 'issue')),
    note         TEXT NOT NULL DEFAULT '',
    to_item      INTEGER,
    attempt      INTEGER NOT NULL DEFAULT 0,
    why          TEXT NOT NULL DEFAULT '',
    request_id   TEXT,
    holder       TEXT NOT NULL DEFAULT ''
);

CREATE INDEX v_queue_events_item ON v_queue_events (item_id, id);
CREATE INDEX v_queue_events_journey ON v_queue_events (journey_id, id);
CREATE INDEX v_queue_events_at ON v_queue_events (at);

CREATE TABLE v_queue_flow (
    day       TEXT NOT NULL,
    from_kind TEXT NOT NULL CHECK (from_kind IN ('queue', 'principal')),
    from_key  TEXT NOT NULL COLLATE NOCASE,
    to_queue  TEXT NOT NULL COLLATE NOCASE,
    n         INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, from_kind, from_key, to_queue)
) WITHOUT ROWID;

CREATE TABLE v_queue_seen (
    queue        TEXT NOT NULL COLLATE NOCASE,
    principal_id TEXT NOT NULL,
    seen_at      TEXT NOT NULL,
    take_hash    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (queue, principal_id)
) WITHOUT ROWID;
