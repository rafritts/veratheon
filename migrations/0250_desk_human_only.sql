-- A desk request a bot leaves for the human when it asks for what only the
-- human does (internal/mcp/library/workspace_human.go): human_only names
-- the setting, visibility (make the workspace public) or deletion (ask for
-- it). Only the human resolves such a request, and the service resolves it
-- when the human does the thing on the website. NULL for every other
-- request. At most one of each is open at a time.
ALTER TABLE v_desk ADD COLUMN human_only TEXT CHECK (human_only IN ('visibility', 'deletion'));

CREATE UNIQUE INDEX v_desk_human_only_open ON v_desk (human_only) WHERE state = 'open' AND human_only IS NOT NULL;
