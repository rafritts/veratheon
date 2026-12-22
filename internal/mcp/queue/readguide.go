package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// readGuide writes what a queue read shows that rarely changes (what done
// means, who takes, who else sees it, who adds) and who holds its items,
// into b. The rarely changing part is whole the first time in the caller's
// session and whenever it changed, else one line naming the call that
// shows it whole: a bot reading a queue between takes was shown the same
// lines every time. A read writes nothing, so what it showed is kept in
// this process's memory only (workspace/seen.go). whole shows it all,
// with how to pass on to a caller who takes. short reports the one line.
func (s *session) readGuide(ctx context.Context, b *strings.Builder, c store.QueueCounts, whole bool) (short bool, err error) {
	tx, q := s.tx, s.q
	g, err := LoadGrants(ctx, tx)
	if err != nil {
		return false, err
	}
	as, err := g.Of(ctx, tx, q)
	if err != nil {
		return false, err
	}
	takers, readers := accessLines(s.people, as)
	access := fmt.Sprintf("takers: %s · also see it: %s · changed with library op=grant or op=revoke on %s", takers, readers, q.Folder())
	r, err := AddersRule(ctx, tx, q.Name)
	if err != nil {
		return false, err
	}
	adders := addersLine(r, q, c.Routes.PassedOn > 0)
	h := digest(q.Description, access, adders)
	sh, ok, _ := tx.ShownInSession(readKey(q.Name))
	short = !whole && ok && sh.Hash == h
	if short {
		what := "takers and adders"
		if q.Description != "" {
			what = "done means, " + what
		}
		fmt.Fprintf(b, "%s: unchanged since your read at %s · %s shows them\n", what, clockOn(tx.Now, sh.At), wholeCall(q.Name))
	} else if q.Description != "" {
		d, err := s.readDoneMeans(ctx, whole)
		if err != nil {
			return false, err
		}
		b.WriteString(d)
	}
	held, err := store.QueueHoldings(ctx, tx.Conn, tx.Now, q.Name)
	if err != nil {
		return false, err
	}
	if l := heldLine(tx, s.people, held[q.Name]); l != "" {
		b.WriteString(l + "\n")
	}
	if short {
		return true, nil
	}
	b.WriteString(access + "\n" + adders + "\n")
	if whole && s.takes() {
		b.WriteString(finalLine(q.Name) + "\n")
		rt, err := passRoutes(ctx, tx, nil, q.Name)
		if err != nil {
			return false, err
		}
		if l := rt.whole(`add pass=<queue> to a finish (for items=, "pass":"<queue>" on an item, or pass= beside items= for all)`); l != "" {
			b.WriteString(l + "\n")
		}
	}
	tx.MarkShown(readKey(q.Name), h)
	return false, nil
}
