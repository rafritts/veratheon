-- A bot that adds to a queue may say that is all for now: queue op=end.
-- It is a statement, not a lock: the next item added or passed in clears
-- it. A take that finds nothing while it stands answers at once instead of
-- waiting. ended_at is NULL while nobody has said so.
ALTER TABLE v_queues ADD COLUMN ended_at TEXT;
ALTER TABLE v_queues ADD COLUMN ended_by TEXT;
