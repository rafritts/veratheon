package note

import (
	"context"
	"strconv"

	"github.com/rafritts/veratheon/internal/lineage"
	"github.com/rafritts/veratheon/internal/refs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// keep stores what follows from a version just saved, in the same
// transaction: its references, the sources the change declared, and, when
// the note's path changed, the references to the old path in other notes,
// rewritten to the new one.
func (s *session) keep(ctx context.Context, c *change, p proposal, saved store.Note) error {
	if !saved.Removed {
		if err := store.SaveRefs(ctx, s.tx.Conn, storedRefs(saved.ID, saved.Version, p.found)); err != nil {
			return err
		}
	}
	if len(p.sources.Sources) > 0 {
		from := lineage.Thing{Kind: "note", Key: strconv.FormatInt(saved.ID, 10)}
		added, err := lineage.Apply(ctx, s.tx.Conn, p.sources, from, saved.Version, s.tx.Caller.ID, s.tx.Now)
		if err != nil {
			return err
		}
		c.added = added
	}
	if c.before != nil && !c.before.Removed && !saved.Removed && c.before.Path != saved.Path {
		rw, err := s.rewriteReferrers(ctx, c.before.Path, saved.Path, saved.ID)
		if err != nil {
			return err
		}
		c.extra.Add("references to the old path", rw.finding(c.before.Path, saved.Path))
	}
	return nil
}

// storedRefs is the v_refs rows for the references of one version.
func storedRefs(noteID int64, version int, found []refs.Target) []store.StoredRef {
	out := make([]store.StoredRef, 0, len(found))
	for _, t := range found {
		r := store.StoredRef{NoteID: noteID, Version: version, Written: t.Ref.String(), Line: t.Ref.Line,
			Sigil: string(t.Ref.Sigil), Name: t.Ref.Name, Resolved: t.What != refs.Missing, Relation: t.Ref.Relation}
		if t.Handle != nil {
			r.Handle = t.Handle.Name
		}
		switch t.What {
		case refs.Principal:
			r.ToKind, r.ToKey = "principal", t.Principal.ID
		case refs.Note:
			r.ToKind, r.ToKey = "note", strconv.FormatInt(t.Note.ID, 10)
		case refs.Doc:
			r.ToKind, r.ToKey = "doc", strconv.FormatInt(t.Doc.ID, 10)
		case refs.Table:
			r.ToKind, r.ToKey = "table", t.Table
		case refs.Row:
			r.ToKind, r.ToKey = "row", t.Table+"/"+t.RowID
		case refs.Issue:
			r.ToKind, r.ToKey = "issue", strconv.FormatInt(t.Issue.ID, 10)
		case refs.Queue:
			r.ToKind, r.ToKey = "queue", t.Queue.Name
		case refs.Item:
			r.ToKind, r.ToKey = "item", strconv.FormatInt(t.Item.ID, 10)
		default:
			r.ToKind = "missing"
		}
		out = append(out, r)
	}
	return out
}

// storedRefsFinding is the references part of the checked: line, read
// back from what was just stored for the version, with the nearest names
// found while resolving.
func storedRefsFinding(ctx context.Context, s *session, saved store.Note, found []refs.Target, skipped int) (string, error) {
	rows, err := store.RefsOf(ctx, s.tx.Conn, saved.ID, saved.Version)
	if err != nil {
		return "", err
	}
	nearest := map[string]string{}
	var absent []string
	for _, t := range found {
		if h := t.Hint(); h != "" {
			nearest[t.Ref.String()] = h
		}
		// A row reference is checked like look op=resolve checks it: a
		// warning, never a refusal, as the row may come later.
		if t.What == refs.Row {
			there, err := rowExists(ctx, s.tx, t.Table, t.RowID)
			if err != nil {
				return "", err
			}
			if !there {
				absent = append(absent, t.Ref.String())
			}
		}
	}
	return refsFinding(rows, nearest, absent, skipped), nil
}

// rowExists reports whether table currently holds a row with id.
func rowExists(ctx context.Context, tx *workspace.Tx, table, rowID string) (bool, error) {
	key, err := refs.RowKey(ctx, tx.Conn, table)
	if err != nil {
		return false, err
	}
	if key == "rowid" {
		has, err := refs.HasRowid(ctx, tx.Conn, table)
		if err != nil || !has {
			return false, err
		}
	}
	return refs.RowExists(ctx, tx.Conn, table, key, rowID)
}
