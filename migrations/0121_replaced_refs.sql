-- A reference can say a note is replaced (VERATHEON_APP.md, "References in
-- notes"): "replaced by #x" or "superseded by #x" in a note marks the note
-- itself; "replaces #x" or "supersedes #x" marks x. find ranks a replaced
-- note below current material and says what replaces it. The column is
-- filled for what is already stored by the back-fill that runs after this
-- migration (store.FillRelations).
ALTER TABLE v_refs ADD COLUMN relation TEXT NOT NULL DEFAULT ''
    CHECK (relation IN ('', 'replaced_by', 'replaces'));

CREATE INDEX v_refs_relation ON v_refs (relation) WHERE relation <> '';
