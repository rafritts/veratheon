package queue

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// mayTake is the list header's word on taking. When the caller may take from
// a queue it is not a named taker of, by custody, a Grant of manage or its
// rank, the header first says who takes by Grant and then that the caller's
// own taking is outside them: a Chief of Staff read "you may take from 2"
// and took the vetters' work as its own.
func mayTake(ctx context.Context, tx *workspace.Tx, people *roster.People, gs Grants, seen []Seen) (string, error) {
	named, outside := 0, 0
	var takers []string
	for _, s := range seen {
		if s.Level == grants.Read {
			continue
		}
		as, err := gs.Of(ctx, tx, s.Queue)
		if err != nil {
			return "", err
		}
		var who []string
		mine := false
		for _, a := range as {
			if a.Custody() || a.Level != grants.Write {
				continue
			}
			w := "@" + a.Group
			if a.Group == "" {
				w = "@" + people.Name(a.PrincipalID)
			}
			who = append(who, w)
			if a.PrincipalID == tx.Caller.ID || (a.Group != "" && (a.Group == store.GroupEveryone || slices.Contains(tx.Caller.Groups, a.Group))) {
				mine = true
			}
		}
		if mine {
			named++
			continue
		}
		outside++
		t := "nobody"
		if len(who) > 0 {
			t = strings.Join(who, ", ")
		}
		takers = append(takers, s.Queue.Name+" "+t)
	}
	if outside == 0 {
		return fmt.Sprintf("you may take from %d", named), nil
	}
	how := "as custodian, by a Grant of manage or by your rank"
	if tx.Caller.Rank == store.RankChiefOfStaff {
		how = "by your rank, as an override"
	}
	s := "takers by Grant: " + clipList(takers) + " · you may take from these too, " + how + ", outside those takers"
	if named > 0 {
		s += fmt.Sprintf(" · and from %d as a named taker", named)
	}
	return s, nil
}

// addersRules is the adders Rule in force on each queue, by queue name.
func addersRules(ctx context.Context, tx *workspace.Tx) (map[string]*rules.Rule, error) {
	all, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	out := map[string]*rules.Rule{}
	for k := range all {
		r := &all[k]
		if r.Kind != rules.Adders || r.On.Kind != rules.OnFolder {
			continue
		}
		if name, ok := strings.CutPrefix(r.On.Name, store.FolderQueue); ok {
			out[strings.TrimSuffix(name, "/")] = r
		}
	}
	return out, nil
}
