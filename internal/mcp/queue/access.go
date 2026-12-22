package queue

import (
	"context"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Who takes from and adds to a queue is not a setting of the queue: it is
// the Grants that cover its folder (write takes, read adds) and its
// custody, changed with library op=grant and op=revoke like any other.
// Access reads them back so a queue's page and queue op=read can say so.

// Access is one way a group or a principal may act on a queue.
type Access struct {
	Group       string // set for a Grant to a group
	PrincipalID string // set for a Grant to one bot, or the custodian
	Level       grants.Level
	GrantID     int64  // 0 for custody
	On          string // what the Grant is made on ("queues/research/", "queues/", "area queues"), or the custody folder
}

// Custody says the access is the custodian's manage.
func (a Access) Custody() bool { return a.GrantID == 0 }

// Takes says the access lets its holder take (write or more).
func (a Access) Takes() bool { return a.Level >= grants.Write }

// Grants is every Grant and area of a file, loaded once for reading the
// access to many queues.
type Grants struct {
	all   []store.Grant
	areas map[string]store.Area
}

// LoadGrants reads every Grant and area: a workspace has dozens.
func LoadGrants(ctx context.Context, tx *workspace.Tx) (Grants, error) {
	all, err := store.AllGrants(ctx, tx.Conn)
	if err != nil {
		return Grants{}, err
	}
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return Grants{}, err
	}
	g := Grants{all: all, areas: map[string]store.Area{}}
	for _, a := range areas {
		g.areas[a.Name] = a
	}
	return g, nil
}

// Of is every access to q: its custodian first, then each Grant covering
// its folder, highest level first. The ranks that manage every queue (the
// human, the librarian, the Chief of Staff) are not listed.
func (g Grants) Of(ctx context.Context, tx *workspace.Tx, q store.Queue) ([]Access, error) {
	var out []Access
	c, ok, err := store.CustodyOfPath(ctx, tx.Conn, q.Folder())
	if err != nil {
		return nil, err
	}
	if ok && c.Custodian != "" {
		out = append(out, Access{PrincipalID: c.Custodian, Level: grants.Manage, On: c.Target})
	}
	t := grants.Folder(q.Folder())
	var gs []Access
	for _, gr := range g.all {
		lvl, ok := grants.ParseLevel(gr.Level)
		if !ok || !grants.Covers(gr, t, g.areas) {
			continue
		}
		gs = append(gs, Access{Group: gr.Group, PrincipalID: gr.PrincipalID, Level: lvl, GrantID: gr.ID, On: grants.FromGrant(gr).String()})
	}
	sort.SliceStable(gs, func(i, j int) bool { return gs[i].Level > gs[j].Level })
	return append(out, gs...), nil
}

// accessLines is who takes and who only sees the queue, as queue op=read
// says it. Who adds is the adders Rule's, not a Grant's: addersLine.
func accessLines(people *roster.People, as []Access) (takers, readers string) {
	var t, a []string
	for _, x := range as {
		who := "@" + x.Group
		if x.Group == "" {
			who = "@" + people.Name(x.PrincipalID)
		}
		via := x.Level.String() + " on " + x.On
		if x.Custody() {
			via = "custodian"
		}
		if x.Takes() {
			t = append(t, who+" ("+via+")")
		} else {
			a = append(a, who+" ("+via+")")
		}
	}
	none := "nobody but the ranks that manage every queue"
	takers, readers = none, "nobody else"
	if len(t) > 0 {
		takers = strings.Join(t, ", ")
	}
	if len(a) > 0 {
		readers = strings.Join(a, ", ")
	}
	return takers, readers
}
