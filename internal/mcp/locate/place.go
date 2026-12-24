// Package locate says where a path or a table lies: the area that holds it,
// as the where: line of an answer reads.
package locate

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Place is the area a path or table lies in.
type Place struct {
	Area string // "" when no area's folder or prefix holds it
}

// String is the where: line: "area general" or "no area".
func (pl Place) String() string {
	if pl.Area == "" {
		return "no area"
	}
	return "area " + pl.Area
}

// Path finds the area of a note path or a folder (ending in "/").
func Path(ctx context.Context, tx *workspace.Tx, path string) (Place, error) {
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
	return pl, nil
}

// Table finds the area of a table.
func Table(ctx context.Context, tx *workspace.Tx, table string) (Place, error) {
	var pl Place
	rec, _, err := store.TableRecordByName(ctx, tx.Conn, table)
	if err != nil {
		return pl, err
	}
	pl.Area = rec.Area
	return pl, nil
}
