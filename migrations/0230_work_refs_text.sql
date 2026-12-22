-- A reference an issue or a queue item makes, as written: "#14 in
-- sales_leads" beside its slash form in written (#sales_leads/14), as a
-- note's reference has both.
ALTER TABLE v_work_refs ADD COLUMN text TEXT NOT NULL DEFAULT '';
