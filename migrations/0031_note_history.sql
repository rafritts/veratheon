-- What each version of a note was: the kind of change that made it and the
-- caller's why. A removal and a move are versions too, so history reads one
-- table in order.

ALTER TABLE v_note_versions ADD COLUMN event TEXT NOT NULL DEFAULT 'write'
    CHECK (event IN ('create', 'write', 'edit', 'restore', 'move', 'remove', 'undo'));
ALTER TABLE v_note_versions ADD COLUMN why TEXT NOT NULL DEFAULT '';
