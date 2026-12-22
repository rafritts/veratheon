package grants

import (
	"context"
	"database/sql"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// SQLAccess answers sqlguard's questions about one caller from memory.
//
// SQLite asks the authorizer its questions while it prepares a statement,
// and the authorizer must not touch the connection then. So everything a
// decision about a table needs is read once per call, before the bot's
// first statement: rank, the tables and area folders the caller is the
// custodian of, every Grant made to it or its groups, and the areas with
// their table prefixes. The decisions follow Decide exactly: rank, then
// custody, then the highest Grant that covers the table.
type SQLAccess struct {
	who  Who
	rank bool
	// visitor reads every table of a public workspace and changes none:
	// the human API serves visitors only the tables' read routes.
	visitor     bool
	guestPrefix string
	custody     map[string]bool // tables the caller is the custodian of
	areaCustody map[string]bool // areas whose folder the caller is the custodian of
	grants      []store.Grant
	areas       map[string]store.Area
}

// ResolveSQL reads what SQLAccess needs for who.
func ResolveSQL(ctx context.Context, conn *sql.Conn, who Who) (*SQLAccess, error) {
	a := &SQLAccess{who: who, rank: byRank(who.Rank), visitor: who.Kind == store.KindVisitor,
		custody: map[string]bool{}, areaCustody: map[string]bool{}}
	if who.Kind == store.KindGuest {
		a.guestPrefix = guestTablePrefix(who)
	}
	var err error
	if a.areas, err = areaIndex(ctx, conn); err != nil {
		return nil, err
	}
	if who.ID == "" || a.visitor {
		return a, nil
	}
	held, err := store.CustodyHeldBy(ctx, conn, who.ID)
	if err != nil {
		return nil, err
	}
	for _, c := range held {
		switch c.Kind {
		case "table":
			a.custody[c.Target] = true
		case "folder":
			for _, ar := range a.areas {
				if ar.Folder == c.Target {
					a.areaCustody[ar.Name] = true
				}
			}
		}
	}
	if a.grants, err = store.GrantsFor(ctx, conn, who.ID, who.Groups); err != nil {
		return nil, err
	}
	return a, nil
}

// Held is the highest level the caller holds on a table without counting
// rank, and where it comes from, in Decide's words.
func (a *SQLAccess) Held(table string) (Level, string) {
	best, via := None, ""
	take := func(l Level, from string) {
		if l > best {
			best, via = l, from
		}
	}
	if a.guestPrefix != "" && strings.HasPrefix(table, a.guestPrefix) {
		take(Write, "guest tables")
	}
	if a.custody[table] {
		take(Manage, "custody")
	}
	t := Table(table)
	for _, g := range a.grants {
		if l, ok := ParseLevel(g.Level); ok && l > best && covers(g, t, a.areas) {
			take(l, source(g))
		}
	}
	return best, via
}

// ByRank reports whether the caller is allowed everything by rank.
func (a *SQLAccess) ByRank() bool { return a.rank }

func (a *SQLAccess) allows(table string, want Level) bool {
	if a.rank {
		return true
	}
	l, _ := a.Held(table)
	return l >= want
}

// CanRead implements sqlguard.Access.
func (a *SQLAccess) CanRead(table string) bool { return a.visitor || a.allows(table, Read) }

// CanWrite implements sqlguard.Access.
func (a *SQLAccess) CanWrite(table string) bool { return a.allows(table, Write) }

// CanManage implements sqlguard.Access.
func (a *SQLAccess) CanManage(table string) bool { return a.allows(table, Manage) }

// CanMakeViews implements sqlguard.Access: the librarian and above.
func (a *SQLAccess) CanMakeViews() bool { return a.rank }

// CanCreate implements sqlguard.Access: write on the area whose prefix the
// name falls under, or a guest's own table prefix. Rank stands in for the
// write but not for the area: a table no prefix covers belongs to no area,
// so no area Grant could ever reach it and nobody but rank could read it.
// Such a name is refused for every caller, rank included, and the refusal
// offers the same statement under a prefix.
func (a *SQLAccess) CanCreate(table string) bool {
	if a.guestPrefix != "" && strings.HasPrefix(table, a.guestPrefix) {
		return true
	}
	if a.visitor {
		return false
	}
	ar, ok := a.AreaOf(table)
	return ok && (a.rank || a.AreaLevel(ar.Name) >= Write)
}

// AreaOf is the area whose table prefix the name falls under: the longest
// matching prefix among areas that are not archived.
func (a *SQLAccess) AreaOf(table string) (store.Area, bool) {
	var best store.Area
	found := false
	for _, ar := range a.areas {
		if ar.Archived || ar.TablePrefix == "" || !strings.HasPrefix(table, ar.TablePrefix) {
			continue
		}
		if !found || len(ar.TablePrefix) > len(best.TablePrefix) {
			best, found = ar, true
		}
	}
	return best, found
}

// Placed reports whether a new table of this name would land in an area:
// a prefix covers it, or it is under a guest's own prefix.
func (a *SQLAccess) Placed(table string) bool {
	if a.guestPrefix != "" && strings.HasPrefix(table, a.guestPrefix) {
		return true
	}
	_, ok := a.AreaOf(table)
	return ok
}

// Areas are the areas that are not archived, by name.
func (a *SQLAccess) Areas() []store.Area {
	out := make([]store.Area, 0, len(a.areas))
	for _, ar := range a.areas {
		if !ar.Archived {
			out = append(out, ar)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// AreaLevel is the level the caller holds on an area, without rank:
// custody of its folder, or the highest Grant on the area.
func (a *SQLAccess) AreaLevel(area string) Level {
	best := None
	if a.areaCustody[area] {
		best = Manage
	}
	t := Area(area)
	for _, g := range a.grants {
		if l, ok := ParseLevel(g.Level); ok && l > best && covers(g, t, a.areas) {
			best = l
		}
	}
	return best
}

// CreatablePrefixes are the table prefixes under which the caller may
// create tables, by name, for a refusal or a guide to offer: a guest's own
// prefix, and every area it may write in (for rank, every area but the
// guests'). The general area's prefix comes last: it fits anything, so it
// is the fallback, not the suggestion.
func (a *SQLAccess) CreatablePrefixes() []string {
	var out []string
	if a.guestPrefix != "" {
		out = append(out, a.guestPrefix)
	}
	for _, ar := range a.areas {
		if ar.Archived || ar.TablePrefix == "" || ar.Name == store.AreaGuests {
			continue
		}
		if a.rank || a.AreaLevel(ar.Name) >= Write {
			out = append(out, ar.TablePrefix)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		gi, gj := out[i] == generalPrefix, out[j] == generalPrefix
		if gi != gj {
			return gj
		}
		return out[i] < out[j]
	})
	return out
}

// generalPrefix is the table prefix of the seeded general area.
const generalPrefix = store.AreaGeneral + "_"
