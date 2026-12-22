-- What the human told the Chief of Staff about running the workspace, handed
-- to the librarian it appoints (staff op=appoint grants_answer= needed_now=).
-- It rides on the code, then stays with the librarian, word for word, so the
-- librarian records it as a Convention instead of asking a Chief of Staff
-- who may be gone.
ALTER TABLE v_codes ADD COLUMN told_json TEXT NOT NULL DEFAULT '{}';

CREATE TABLE v_handoffs (
    principal_id  TEXT PRIMARY KEY REFERENCES v_principals (id), -- the librarian told
    grants_answer TEXT NOT NULL DEFAULT '',  -- how the human wants Grants handled, verbatim
    needed_now    TEXT NOT NULL DEFAULT '',  -- what is needed straight away, verbatim
    told_by       TEXT REFERENCES v_principals (id),
    told_at       TEXT NOT NULL
) WITHOUT ROWID;
