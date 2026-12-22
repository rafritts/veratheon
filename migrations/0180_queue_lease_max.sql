-- The most one take or extend may ask for. 0 is none set: the queue's
-- lease is then the most. Managers are held to it as every taker is.
ALTER TABLE v_queues ADD COLUMN lease_max_minutes INTEGER NOT NULL DEFAULT 0 CHECK (lease_max_minutes BETWEEN 0 AND 1440);
