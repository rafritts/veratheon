-- The human whose code let a bot or guest in (internal/store/connected.go):
-- the human's principal id, which is their Supabase user id, when a human
-- made the code; when a bot made it, the human that bot was connected by.
-- A code that gives an existing bot a new PAT sets it again, since the
-- PAT is now in the hands of whoever made that code. NULL for humans,
-- Veratheon's own two, a bot whose maker had none, and every bot let in
-- before it was recorded. An owner removing someone from a team is shown
-- the bots they connected, to evict or keep. Not a foreign key, as made_by
-- is not in 0040: history never blocks anything.
ALTER TABLE v_principals ADD COLUMN connected_by TEXT;
