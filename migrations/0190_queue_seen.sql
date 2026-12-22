-- A take shows a queue's description (what done means) whole the first
-- time a bot takes from the queue and whenever it changed since; else one
-- line. described_at is when the description last changed (NULL: never
-- set); v_queue_seen is when each principal was last shown it whole.
ALTER TABLE v_queues ADD COLUMN described_at TEXT;
CREATE TABLE v_queue_seen (
    queue        TEXT NOT NULL COLLATE NOCASE,
    principal_id TEXT NOT NULL,
    seen_at      TEXT NOT NULL,
    PRIMARY KEY (queue, principal_id)
) WITHOUT ROWID;
