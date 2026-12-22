package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/locate"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// grantsOn says who can touch a place and through what: by rank, by
// custody or home folder, by each Grant that covers it; and how each such
// Grant was used.
func grantsOn(ctx context.Context, tx *workspace.Tx, people *roster.People, pl place, n int) (answer.Answer, error) {
	buckets := map[grants.Level][]string{}
	var byRank []string
	for _, p := range people.All() {
		if !p.Kind.Agent() || p.Evicted {
			continue
		}
		if p.Rank == store.RankLibrarian || p.Rank == store.RankChiefOfStaff {
			byRank = append(byRank, p.Name+" ("+rankWord(p)+")")
		}
		who, err := whoOf(ctx, tx.Conn, p)
		if err != nil {
			return answer.Answer{}, err
		}
		who.Rank = store.RankWorking // what Grants, custody and home give, rank aside
		d, err := grants.Decide(ctx, tx.Conn, who, grants.Read, pl.target)
		if err != nil {
			return answer.Answer{}, err
		}
		entry := p.Name
		if d.Held > grants.None {
			entry += " (" + via(d.Via) + ")"
		} else if p.Rank == store.RankLibrarian || p.Rank == store.RankChiefOfStaff {
			continue // allowed by rank, listed above
		}
		buckets[d.Held] = append(buckets[d.Held], entry)
	}
	covering, err := coveringGrants(ctx, tx, pl.target)
	if err != nil {
		return answer.Answer{}, err
	}
	canRead := len(buckets[grants.Read]) + len(buckets[grants.Write]) + len(buckets[grants.Manage])
	canWrite := len(buckets[grants.Write]) + len(buckets[grants.Manage])

	var b strings.Builder
	cover := " cover it"
	if len(covering) == 1 {
		cover = " covers it"
	}
	fmt.Fprintf(&b, "watch op=grants: %s · %s can read, %d can write, %d can manage · %s%s",
		pl.label, count(int64(canRead), "bot"), canWrite, len(buckets[grants.Manage]), count(int64(len(covering)), "Grant"), cover)
	if where, err := whereOfPlace(ctx, tx, people, pl); err != nil {
		return answer.Answer{}, err
	} else if where != "" {
		b.WriteString("\n  where: " + where)
	}
	fmt.Fprintf(&b, "\n  by rank: %s: always allowed, logged as overrides where nothing else allows; the human: always allowed, its calls marked as the human's", orNone(strings.Join(byRank, ", ")))
	for _, l := range []grants.Level{grants.Manage, grants.Write, grants.Read} {
		fmt.Fprintf(&b, "\n  %s (%d): %s", l, len(buckets[l]), orNone(capJoin(buckets[l], 8)))
	}
	fmt.Fprintf(&b, "\n  nothing (%d): %s", len(buckets[grants.None]), orNone(capJoin(buckets[grants.None], 8)))
	tx.Count(obs.Counts{RowsReturned: int64(len(covering))})

	uses, err := usesSince(ctx, tx, nil, tx.Now.Add(-time.Duration(n)*24*time.Hour))
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "\n  Grants that cover it (%s), use in the last %d days:", ofTotal(min(len(covering), MaxList), len(covering)), n)
	if len(covering) == 0 {
		b.WriteString(" none")
	}
	var next []answer.Call
	for i, g := range covering {
		if i == MaxList {
			b.WriteString("\n    … library op=view on=" + pl.arg + " lists them all")
			break
		}
		reach, err := reachOf(ctx, tx, people, g)
		if err != nil {
			return answer.Answer{}, err
		}
		u := usedBy(g, reach, uses)
		b.WriteString("\n    " + grantLine(g, people, tx.Now, reach, u))
		if u.reads+u.writes == 0 && len(next) == 0 {
			c := revokeCall(g, people)
			next = append(next, c)
		}
	}
	next = append(next, answer.C("watch", "item", "at", pl.arg), answer.C("library", "view", "on", libraryOn(pl)))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// coveringGrants is every Grant that reaches the target.
func coveringGrants(ctx context.Context, tx *workspace.Tx, t grants.Target) ([]store.Grant, error) {
	all, err := store.AllGrants(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	areas, _, err := areaIndex(ctx, tx)
	if err != nil {
		return nil, err
	}
	var out []store.Grant
	for _, g := range all {
		if grants.Covers(g, t, areas) {
			out = append(out, g)
		}
	}
	return out, nil
}

// reachOf is the active principals a Grant reaches, by id.
func reachOf(ctx context.Context, tx *workspace.Tx, people *roster.People, g store.Grant) (map[string]bool, error) {
	active := map[string]bool{}
	for _, p := range people.All() {
		if !p.Evicted && p.Kind.Agent() {
			active[p.ID] = true
		}
	}
	out := map[string]bool{}
	switch {
	case g.PrincipalID != "":
		if active[g.PrincipalID] {
			out[g.PrincipalID] = true
		}
	case g.Group == store.GroupEveryone:
		for _, p := range people.All() {
			if active[p.ID] && p.Kind == store.KindBot {
				out[p.ID] = true
			}
		}
	default:
		ids, err := store.GroupMembers(ctx, tx.Conn, g.Group)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if active[id] {
				out[id] = true
			}
		}
	}
	return out, nil
}

// subject is "group crew" or "bot runner".
func subject(g store.Grant, people *roster.People) string {
	if g.Group != "" {
		return "group " + g.Group
	}
	return "bot " + people.Name(g.PrincipalID)
}

// grantLine is one Grant with who made it, how far it reaches and its use.
func grantLine(g store.Grant, people *roster.People, now time.Time, reach map[string]bool, u grantUse) string {
	s := fmt.Sprintf("%s %s on %s · made %s", subject(g, people), g.Level, grantOn(g), ago(now, g.MadeAt))
	if g.MadeBy != "" {
		s += " by " + people.Name(g.MadeBy)
	}
	s += " · reaches " + count(int64(len(reach)), "bot")
	if u.reads+u.writes == 0 {
		return s + " · unused"
	}
	return s + fmt.Sprintf(" · used by %d: %s, %s", len(u.by), count(u.reads, "read"), count(u.writes, "write"))
}

// revokeCall previews removing a Grant.
func revokeCall(g store.Grant, people *roster.People) answer.Call {
	who := "@" + g.Group
	if g.PrincipalID != "" {
		who = "@" + people.Name(g.PrincipalID)
	}
	return answer.C("library", "revoke", "who", who, "level", g.Level, "on", grantOn(g), "dry_run", "true")
}

// libraryOn is a place as library op=view on= takes it: an item is shown
// through its folder.
func libraryOn(pl place) string {
	if pl.target.Kind == grants.KindItem {
		return pl.target.Askable()
	}
	return pl.arg
}

// whereOfPlace is the area and custodian of a place.
func whereOfPlace(ctx context.Context, tx *workspace.Tx, people *roster.People, pl place) (string, error) {
	switch pl.target.Kind {
	case grants.KindItem, grants.KindFolder:
		loc, err := locate.Path(ctx, tx, people, pl.target.Name)
		return loc.String(), err
	case grants.KindArea:
		a, err := store.AreaByName(ctx, tx.Conn, pl.target.Name)
		if err != nil {
			return "", err
		}
		loc, err := locate.Path(ctx, tx, people, a.Folder)
		return "folder " + a.Folder + " · " + loc.String(), err
	}
	c, _, err := store.CustodyOfTable(ctx, tx.Conn, pl.target.Name)
	if err != nil {
		return "", err
	}
	return "custodian " + people.Custodian(tx, c.Custodian), nil
}
