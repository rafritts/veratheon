package enter

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// writeGrants lists the caller's Grants, one line per level, source and
// kind, with the targets of each together: read on every queue through
// everyone is one line, not one per queue. A Grant on queues keeps its
// queue words: a bot read "write on queues/vetting/" and did not see
// that it may take.
func writeGrants(ctx context.Context, conn *sql.Conn, who workspace.Caller, line func(string, ...any)) error {
	list, err := store.GrantsFor(ctx, conn, who.ID, who.Groups)
	if err != nil {
		return err
	}
	line("\nYour Grants (%d, besides manage in your home folder):", len(list))
	if len(list) == 0 {
		line("  none")
	}
	type key struct {
		level  string
		source string
		queues bool
	}
	var order []key
	on := map[key][]string{}
	for _, g := range list {
		o := grants.FromGrant(g)
		k := key{g.Level, grantSource(g), o.OnQueues()}
		if _, ok := on[k]; !ok {
			order = append(order, k)
		}
		on[k] = append(on[k], o.String())
	}
	for _, k := range order {
		l, _ := grants.ParseLevel(k.level)
		words := ""
		if k.queues {
			words = " (" + grants.QueueWords(l) + ")"
		}
		line("  %s on %s%s, %s", l.String(), strings.Join(on[k], ", "), words, k.source)
	}
	if byRank(who.Rank) {
		line("  Your rank acts anywhere too; such calls are recorded as overrides.")
	}
	return nil
}

// grantSource is how the caller holds a Grant.
func grantSource(g store.Grant) string {
	if g.Group != "" {
		return "through group " + g.Group
	}
	return "made to you by name"
}
