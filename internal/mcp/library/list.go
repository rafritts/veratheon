package library

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// capList joins up to MaxList names and counts the rest: "a, b and 3 more".
func capList(names []string) string {
	if len(names) <= MaxList {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:MaxList], ", ") + fmt.Sprintf(" and %d more", len(names)-MaxList)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// onText is what a stored Grant is on, as calls write it.
func onText(g store.Grant) string {
	switch g.OnKind {
	case "table", "area":
		return g.OnKind + " " + g.Target
	}
	return g.Target
}

func principalsByID(ctx context.Context, tx *workspace.Tx) (map[string]store.Principal, error) {
	ps, err := store.Principals(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	m := make(map[string]store.Principal, len(ps))
	for _, p := range ps {
		m[p.ID] = p
	}
	return m, nil
}
