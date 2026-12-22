-- A stored answer keeps a digest of the call it answered: verb, op, target
-- and arguments, without request_id. A request id sent again with the same
-- call is answered from the log; sent with another call, it is refused.
-- NULL wherever answer is NULL.
ALTER TABLE v_log ADD COLUMN call_digest TEXT;
