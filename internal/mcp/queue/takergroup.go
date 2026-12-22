package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// groupFor finds the group whose members the bots named as takers are,
// exactly or mostly: a Chief of Staff gave a queue to two
// vetters by name while a group of exactly those two existed, so a third
// vetter added to the group later would not have taken from it. It
// returns "" when no group fits, or when a group was named.
func groupFor(ctx context.Context, tx *workspace.Tx, takers []holder) (group string, exact bool, err error) {
	bots := map[string]bool{}
	for _, h := range takers {
		if h.group != "" {
			return "", false, nil
		}
		bots[h.botID] = true
	}
	if len(bots) < 2 {
		return "", false, nil
	}
	gs, err := store.Groups(ctx, tx.Conn)
	if err != nil {
		return "", false, err
	}
	best := 0
	for _, g := range gs {
		if g.Name == store.GroupEveryone {
			continue
		}
		ids, err := store.GroupMembers(ctx, tx.Conn, g.Name)
		if err != nil {
			return "", false, err
		}
		both := 0
		for _, id := range ids {
			if bots[id] {
				both++
			}
		}
		// Mostly: at least two in common, and three in four of the larger side.
		if both < 2 || 4*both < 3*max(len(ids), len(bots)) || both <= best {
			continue
		}
		best, group, exact = both, g.Name, both == len(ids) && both == len(bots)
	}
	return group, exact, nil
}

// groupNote is the create receipt's word on a group that fits the takers,
// with the calls that hand the queue to the group instead.
func groupNote(group string, exact bool, takers []holder, on string) (string, []answer.Call) {
	var names []string
	for _, h := range takers {
		names = append(names, h.Ref())
	}
	how := "mostly"
	if exact {
		how = "exactly"
	}
	calls := []answer.Call{answer.C("library", "grant", "who", "@"+group, "level", "write", "on", on)}
	for _, h := range takers {
		calls = append(calls, answer.C("library", "revoke", "who", h.Ref(), "level", "write", "on", on))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nThe takers, %s, are %s the members of group @%s, but take by name: a bot added to @%s later will not take from this queue. To make the group the taker:", strings.Join(names, ", "), how, group, group)
	for _, c := range calls {
		fmt.Fprintf(&b, "\n  %s", c.String())
	}
	return b.String(), calls[:1]
}
