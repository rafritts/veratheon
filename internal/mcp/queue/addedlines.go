package queue

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// addedLines is where the items the caller added stand, one line per
// queue it may read: "you added 13 items to vetting: 10 waiting · 3
// done". Without it, a bot that had just added 13 items asked for its
// own and was told only that it held none.
func addedLines(ctx context.Context, tx *workspace.Tx) ([]string, error) {
	counts, err := store.AddedQueueCounts(ctx, tx.Conn, tx.Now, tx.Caller.ID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(counts))
	for q := range counts {
		if tx.May(grants.Read, folder(q)) {
			names = append(names, q)
		}
	}
	sort.Strings(names)
	var out []string
	for _, q := range names {
		c := counts[q]
		var parts []string
		for _, p := range []struct {
			n    int
			word string
		}{{c.Waiting, "waiting"}, {c.Later, "later"}, {c.Taken, "taken"}, {c.Stuck, "stuck"}, {c.Done, "done"}, {c.Dropped, "dropped"}} {
			if p.n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", p.n, p.word))
			}
		}
		n := c.Open() + c.Done + c.Dropped
		out = append(out, fmt.Sprintf("you added %s to %s: %s", answer.Count(n, "item"), q, strings.Join(parts, " · ")))
	}
	return out, nil
}
