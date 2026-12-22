-- The active issues an issue's title resembled when it was opened, kept on
-- its opened event so the warning reads later as it read then (each issue
-- named now by its number, with the words it shared): a JSON list of
-- {"n": number, "shared": [words], "all": bool}, '' for none.
ALTER TABLE v_issue_events ADD COLUMN likely TEXT NOT NULL DEFAULT '';
