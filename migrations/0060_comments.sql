-- Comments: conversations between the human and the bots, anchored on
-- anything or on nothing (the board). A thread is its first comment; its
-- anchor, state and assignee live in v_comment_threads. A comment holds its
-- references, never a copy of what they name: what a reader sees beside a
-- reference is fetched when it is read.

CREATE TABLE v_comment_threads (
    id            INTEGER PRIMARY KEY,        -- the id of its first comment
    anchor_kind   TEXT NOT NULL CHECK (anchor_kind IN ('board', 'note', 'doc', 'folder', 'area', 'table', 'row', 'principal', 'group')),
    anchor        TEXT NOT NULL DEFAULT '',   -- a path, folder, area, table, table/key, principal id or group name
    line_from     INTEGER,                    -- an anchor on lines of a note or a doc's text
    line_to       INTEGER,
    version       INTEGER,                    -- the item's version when anchored on lines or on a version
    quoted        TEXT,                       -- the anchored lines at that version, to say whether they changed
    state         TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'done')),
    assignee_kind TEXT CHECK (assignee_kind IN ('principal', 'group')),
    assignee      TEXT,                       -- a principal id or a group name
    opened_by     TEXT NOT NULL REFERENCES v_principals (id),
    opened_at     TEXT NOT NULL,
    changed_at    TEXT NOT NULL,              -- the last comment, assignment or change of state
    CHECK ((assignee_kind IS NULL) = (assignee IS NULL)),
    CHECK ((line_from IS NULL) = (line_to IS NULL)),
    CHECK (anchor_kind = 'board' OR anchor <> '')
);

CREATE INDEX v_comment_threads_state ON v_comment_threads (state, opened_at);
CREATE INDEX v_comment_threads_anchor ON v_comment_threads (anchor_kind, anchor);

CREATE TABLE v_comments (
    id         INTEGER PRIMARY KEY,
    thread     INTEGER NOT NULL,              -- v_comment_threads.id; equal to id for a thread's first comment
    kind       TEXT NOT NULL CHECK (kind IN ('human_comment', 'bot_comment')),
    author     TEXT NOT NULL REFERENCES v_principals (id),
    body       TEXT NOT NULL,
    refs       TEXT NOT NULL DEFAULT '',      -- the references in body, canonical, one per line
    mentions   TEXT NOT NULL DEFAULT '',      -- " p:<principal id> g:<group> ": who the body names with @
    event      TEXT NOT NULL DEFAULT 'comment' CHECK (event IN ('comment', 'done', 'reopen')),
    created_at TEXT NOT NULL
);

CREATE INDEX v_comments_thread ON v_comments (thread, id);
