-- A released event names whose hold ended: the holder, who is not the one
-- who released it when a manager releases another bot's item or an
-- eviction releases a bot's items. '' on every other event.
ALTER TABLE v_queue_events ADD COLUMN holder TEXT NOT NULL DEFAULT '';
