package library

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// holdings is the level each active bot and guest holds on a target, by
// Grant, custody or home folder; rank is left out, because it is not what
// a Grant changes. Keyed by principal name.
func holdings(ctx context.Context, tx *workspace.Tx, t grants.Target) (map[string]grants.Level, error) {
	ps, err := store.Principals(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	out := map[string]grants.Level{}
	for _, p := range ps {
		if !p.Kind.Agent() || p.Evicted {
			continue
		}
		groups, err := store.GroupsOf(ctx, tx.Conn, p)
		if err != nil {
			return nil, err
		}
		d, err := grants.Decide(ctx, tx.Conn, grants.Who{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: store.RankWorking, Groups: groups}, grants.Read, t)
		if err != nil {
			return nil, err
		}
		out[p.Name] = d.Held
	}
	return out, nil
}

// atLeast counts the holders of level or more.
func atLeast(h map[string]grants.Level, level grants.Level) int {
	n := 0
	for _, l := range h {
		if l >= level {
			n++
		}
	}
	return n
}

// shift is one bot's change of level on a target.
type shift struct {
	name     string
	from, to grants.Level
}

func (s shift) String() string { return fmt.Sprintf("%s (%s → %s)", s.name, s.from, s.to) }

// shifts lists who holds a different level after than before, by name.
func shifts(before, after map[string]grants.Level) []shift {
	var out []shift
	for name, b := range before {
		if a := after[name]; a != b {
			out = append(out, shift{name, b, a})
		}
	}
	for name, a := range after {
		if _, ok := before[name]; !ok && a != grants.None {
			out = append(out, shift{name, grants.None, a})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// listShifts renders up to MaxList shifts and counts the rest.
func listShifts(s []shift) string {
	parts := make([]string, 0, len(s))
	for i, x := range s {
		if i == MaxList {
			parts = append(parts, fmt.Sprintf("and %d more", len(s)-MaxList))
			break
		}
		parts = append(parts, x.String())
	}
	return strings.Join(parts, ", ")
}

// bots is "1 bot" or "3 bots".
func bots(n int) string {
	if n == 1 {
		return "1 bot"
	}
	return fmt.Sprintf("%d bots", n)
}
