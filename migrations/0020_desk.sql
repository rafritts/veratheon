-- The desk: requests to the librarian that can be granted or refused in
-- one call. A request may carry the exact Grant it asks for (want_level and
-- want_on), which is made to the bot that filed it when it is granted.

CREATE TABLE v_desk (
    id          INTEGER PRIMARY KEY,
    filed_by    TEXT NOT NULL REFERENCES v_principals (id),
    ask         TEXT NOT NULL,
    why         TEXT NOT NULL DEFAULT '',
    want_level  TEXT CHECK (want_level IN ('read', 'write', 'manage')),
    want_on     TEXT,                          -- "finance/", "table leads" or "area finance"
    state       TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'granted', 'declined', 'done')),
    note        TEXT NOT NULL DEFAULT '',      -- the resolution, in the resolver's words
    resolved_by TEXT REFERENCES v_principals (id),
    filed_at    TEXT NOT NULL,
    resolved_at TEXT,
    CHECK ((want_level IS NULL) = (want_on IS NULL)),
    CHECK ((state = 'open') = (resolved_at IS NULL))
);

CREATE INDEX v_desk_state ON v_desk (state, filed_at);
CREATE INDEX v_desk_filed_by ON v_desk (filed_by, filed_at);
