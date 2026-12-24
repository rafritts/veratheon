package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon/internal/store"
)

// readGuide writes what a queue read shows that rarely changes (what done
// means) and who holds its items, into b. The rarely changing part is
// whole the first time in the caller's session and whenever it changed,
// else one line naming the call that shows it whole. A read writes
// nothing, so what it showed is kept in this process's memory only
// (workspace/seen.go). whole shows it all, with how to pass on. short
// reports the one line.
func (s *session) readGuide(ctx context.Context, b *strings.Builder, _ store.QueueCounts, whole bool) (short bool, err error) {
	tx, q := s.tx, s.q
	h := digest(q.Description)
	sh, ok, _ := tx.ShownInSession(readKey(q.Name))
	short = !whole && ok && sh.Hash == h
	if short && q.Description != "" {
		fmt.Fprintf(b, "done means: unchanged since your read at %s · %s shows it\n", clockOn(tx.Now, sh.At), wholeCall(q.Name))
	} else if !short && q.Description != "" {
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
	if whole {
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
