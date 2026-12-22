package library

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// keeper decides which rows a narrowed view shows.
type keeper struct {
	group   func(name string) bool
	grant   func(g store.Grant) bool
	custody func(c store.Custody) bool
}

func keepAll() keeper {
	return keeper{
		group:   func(string) bool { return true },
		grant:   func(store.Grant) bool { return true },
		custody: func(store.Custody) bool { return true },
	}
}

// keepWho keeps a bot's groups, the Grants that reach it, and what it is
// custodian of; or a group, its Grants, and nothing in custody.
func keepWho(ctx context.Context, tx *workspace.Tx, w who) (keeper, error) {
	if w.group != nil {
		name := w.group.Name
		return keeper{
			group:   func(g string) bool { return g == name },
			grant:   func(g store.Grant) bool { return g.Group == name },
			custody: func(store.Custody) bool { return false },
		}, nil
	}
	groups, err := store.GroupsOf(ctx, tx.Conn, *w.bot)
	if err != nil {
		return keeper{}, err
	}
	in := map[string]bool{}
	for _, g := range groups {
		in[g] = true
	}
	id := w.bot.ID
	return keeper{
		group:   func(g string) bool { return in[g] },
		grant:   func(g store.Grant) bool { return g.PrincipalID == id || in[g.Group] },
		custody: func(c store.Custody) bool { return c.Custodian == id },
	}, nil
}

// keepOn keeps the Grants that cover what o names and the custody rows
// that decide who answers for it, at it or above it.
func keepOn(o grants.On, areas []store.Area) keeper {
	path, table := "", ""
	switch o.Kind {
	case "folder":
		path = o.Name
	case "table":
		table = o.Name
	case "area":
		for _, a := range areas {
			if a.Name == o.Name {
				path = a.Folder
			}
		}
	}
	areaOf := map[string]store.Area{}
	for _, a := range areas {
		areaOf[a.Name] = a
	}
	return keeper{
		group: func(string) bool { return false },
		grant: func(g store.Grant) bool {
			switch g.OnKind {
			case "folder":
				return path != "" && strings.HasPrefix(path, g.Target)
			case "table":
				return table != "" && g.Target == table
			case "area":
				a := areaOf[g.Target]
				if o.Kind == "area" && g.Target == o.Name {
					return true
				}
				return (path != "" && strings.HasPrefix(path, a.Folder)) ||
					(table != "" && a.TablePrefix != "" && strings.HasPrefix(table, a.TablePrefix))
			}
			return false
		},
		custody: func(c store.Custody) bool {
			if c.Kind == "table" {
				return c.Target == table
			}
			return path != "" && (strings.HasPrefix(path, c.Target) || strings.HasPrefix(c.Target, path))
		},
	}
}
