package enter

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// briefWorking is the most working bots "Who else is here" names. A Chief
// of Staff setting up a process wanted the names, not "4 working bots"; past this many the count stands with the call that lists
// them, as every team bot is in @everyone.
const briefWorking = 8

// whoElse says who else is here, in one line, so a bot need not hunt
// for the others.
func whoElse(ctx context.Context, conn *sql.Conn, who workspace.Caller) (string, error) {
	ps, err := store.Principals(ctx, conn)
	if err != nil {
		return "", err
	}
	var parts, working []string
	guests := 0
	for _, p := range ps {
		if p.Evicted || !p.Kind.Agent() || p.ID == who.ID {
			continue
		}
		switch p.Rank {
		case store.RankChiefOfStaff:
			parts = append(parts, "Chief of Staff @"+p.Name)
		case store.RankLibrarian:
			parts = append(parts, "librarian @"+p.Name)
		case store.RankWorking:
			working = append(working, "@"+p.Name)
		case store.RankNone:
			guests++
		}
	}
	switch n := len(working); {
	case n == 1:
		parts = append(parts, "working bot "+working[0])
	case n > briefWorking:
		parts = append(parts, fmt.Sprintf("%d working bots (look at=@everyone lists them)", n))
	case n > 1:
		sort.Strings(working)
		parts = append(parts, fmt.Sprintf("%d working bots (%s)", n, strings.Join(working, ", ")))
	}
	if guests > 0 {
		parts = append(parts, fmt.Sprintf("%d guest%s", guests, plural(guests)))
	}
	if len(parts) == 0 {
		return "Who else is here: no other bot yet.", nil
	}
	return "Who else is here: " + strings.Join(parts, ", ") + ".", nil
}
