package note

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/refcheck"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// RewriteTableReferences keeps references right when a table is renamed,
// as a note's move does: each live note whose current version refers to
// the table, or to one of its rows, gets a new version with the new name,
// attributed to the caller with a why that says so. It is part of the
// change that renamed the table, so it needs no Grant on those notes. Call
// it after store.RenameTable, in the same transaction, once the table is
// called to. finding is for the status block's checked: line.
func RewriteTableReferences(ctx context.Context, tx *workspace.Tx, from, to string) (finding string, err error) {
	list, err := store.ReferrersOfTable(ctx, tx.Conn, to)
	if err != nil {
		return "", err
	}
	gate := grantcheck.NewGate(tx)
	why := fmt.Sprintf("table %s renamed to %s; references rewritten by Veratheon", from, to)
	var out referrers
	for _, r := range list {
		cur, err := store.NoteByPath(ctx, tx.Conn, r.Path)
		if err != nil {
			return "", err
		}
		body, n := cur.Body, 0
		seen := map[string]bool{}
		for _, w := range r.Written {
			ref, ok := refs.ParseOne(w)
			if !ok || seen[ref.Name] {
				continue
			}
			seen[ref.Name] = true
			rest, isOld := strings.CutPrefix(ref.Name, from)
			if !isOld || (rest != "" && rest[0] != '/') {
				continue // through a handle, which follows by itself
			}
			var k int
			body, k = refs.Rewrite(body, ref.Name, to+rest)
			n += k
		}
		if n == 0 {
			continue
		}
		next := cur
		next.Body, next.Author, next.Event, next.Why = body, tx.Caller.ID, store.EventEdit, why
		saved, err := store.UpdateNote(ctx, tx.Conn, next, cur.Version, tx.Now)
		if err != nil {
			return "", err
		}
		found, _, err := refcheck.References(ctx, tx, gate, saved.Body)
		if err != nil {
			return "", err
		}
		if err := store.SaveRefs(ctx, tx.Conn, storedRefs(saved.ID, saved.Version, found)); err != nil {
			return "", err
		}
		out.notes++
		ok, err := gate.Readable(saved.Path)
		if err != nil {
			return "", err
		}
		if ok {
			out.readable = append(out.readable, saved.Path)
		}
	}
	if out.notes == 0 {
		return "no note refers to #" + from, nil
	}
	return answer.Count(out.notes, "note") + " rewritten to #" + to + out.shown(), nil
}
