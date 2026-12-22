// Package locate says where a path or a table lies: the area that holds it
// and who answers for it, as the where: line of an answer reads.
package locate

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Place is the area a path lies in and who answers for it.
type Place struct {
	Area      string // "" when no area's folder holds the path
	Custodian string // a name, or a plain description of who stands in
}

// String is the where: line: "area general · custodian librarian-bot".
func (pl Place) String() string {
	area := "no area"
	if pl.Area != "" {
		area = "area " + pl.Area
	}
	return area + " · custodian " + pl.Custodian
}

// Path finds the place of a note path or a folder (ending in "/").
func Path(ctx context.Context, tx *workspace.Tx, people *roster.People, path string) (Place, error) {
	var pl Place
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return pl, err
	}
	best := -1
	for _, a := range areas {
		if !a.Archived && strings.HasPrefix(path, a.Folder) && len(a.Folder) > best {
			pl.Area, best = a.Name, len(a.Folder)
		}
	}
	c, found, err := store.CustodyOfPath(ctx, tx.Conn, path)
	if err != nil {
		return pl, err
	}
	// A principal is custodian of its own home folder (section 4), whether
	// or not a row says so, unless a deeper row names someone else.
	if owner, home := homeOwner(people, path); owner != "" && (!found || len(c.Target) < len(home)) {
		pl.Custodian = people.Custodian(tx, owner)
		return pl, nil
	}
	pl.Custodian = people.Custodian(tx, c.Custodian)
	return pl, nil
}

// Table finds the place of a table: the area its record names and
// its custodian, or who stands in.
func Table(ctx context.Context, tx *workspace.Tx, people *roster.People, table string) (Place, error) {
	var pl Place
	rec, _, err := store.TableRecordByName(ctx, tx.Conn, table)
	if err != nil {
		return pl, err
	}
	pl.Area = rec.Area
	c, _, err := store.CustodyOfTable(ctx, tx.Conn, table)
	if err != nil {
		return pl, err
	}
	pl.Custodian = people.Custodian(tx, c.Custodian)
	return pl, nil
}

func homeOwner(people *roster.People, path string) (id, home string) {
	for _, root := range []string{"home/", "guests/"} {
		rest, ok := strings.CutPrefix(path, root)
		if !ok {
			continue
		}
		seg, _, ok := strings.Cut(rest, "/")
		if !ok {
			return "", ""
		}
		if p, found := people.ByName(seg); found && !p.Evicted {
			return p.ID, root + seg + "/"
		}
	}
	return "", ""
}
