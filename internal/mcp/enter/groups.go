package enter

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// A Chief of Staff made a queue for two bots by name when a group of
// exactly those two existed: the briefing names each group with its
// members. Working bots read a Convention for
// @ops and issues assigned to its one member @keeper as a contradiction,
// so every team bot is shown them, not only the ranks that make Grants.
const (
	briefGroups  = 10
	briefMembers = 6
)

// groupsLine is "Groups: @crew (2: vetter-1, vetter-2) · …", or "" when
// there are none beyond everyone. forGrants is the head of the ranks that
// make Grants and queues.
func groupsLine(ctx context.Context, conn *sql.Conn, forGrants bool) (string, error) {
	gs, err := store.Groups(ctx, conn)
	if err != nil {
		return "", err
	}
	ps, err := store.Principals(ctx, conn)
	if err != nil {
		return "", err
	}
	names := map[string]string{}
	for _, p := range ps {
		if !p.Evicted {
			names[p.ID] = p.Name
		}
	}
	var parts []string
	for _, g := range gs {
		if g.Name == store.GroupEveryone {
			continue
		}
		ids, err := store.GroupMembers(ctx, conn, g.Name)
		if err != nil {
			return "", err
		}
		var members []string
		for _, id := range ids {
			if n, ok := names[id]; ok {
				members = append(members, n)
			}
		}
		sort.Strings(members)
		part := fmt.Sprintf("@%s (%d", g.Name, len(members))
		if len(members) > 0 {
			shown := members[:min(len(members), briefMembers)]
			part += ": " + strings.Join(shown, ", ")
			if len(members) > len(shown) {
				part += fmt.Sprintf(", and %d more", len(members)-len(shown))
			}
		}
		parts = append(parts, part+")")
	}
	if len(parts) == 0 {
		return "", nil
	}
	head := "Groups: "
	if forGrants {
		head = "Groups, for Grants and queue takers: "
	}
	s := head + strings.Join(parts[:min(len(parts), briefGroups)], " · ")
	if len(parts) > briefGroups {
		more := "library op=view"
		if !forGrants {
			more = "look at=@<group> shows one" // library op=view is the librarian's
		}
		s += fmt.Sprintf(" · and %d more: %s", len(parts)-briefGroups, more)
	}
	if !forGrants {
		return s + ".", nil
	}
	return s + ". @everyone is every team bot.", nil
}
