-- A take shows what does not change from one take to the next (what done
-- means, how to pass an item on, the lease) whole once, then one line
-- while it stays the same. take_hash is a digest of that text as last shown
-- whole to the principal, at seen_at; '' when never.
ALTER TABLE v_queue_seen ADD COLUMN take_hash TEXT NOT NULL DEFAULT '';
