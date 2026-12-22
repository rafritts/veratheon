-- The why a change to a table carried, kept with the change itself, as a
-- note's and a doc's versions keep theirs: the human sees a support
-- change's reason in a table's history, and v_log, which also holds it, is
-- folded after 90 days while changes of shape are kept for good.
ALTER TABLE v_sql_writes ADD COLUMN why TEXT NOT NULL DEFAULT '';
ALTER TABLE v_schema_changes ADD COLUMN why TEXT NOT NULL DEFAULT '';
