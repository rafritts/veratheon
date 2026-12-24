package record

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlquote"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// tablesShown is the most tables one listing shows.
const tablesShown = 30

var tablesOp = verb.Op{
	Name:    "tables",
	Summary: "All workspace tables: area, rows, columns, description. area= narrows it to one area.",
	Args: []verb.Arg{
		{Name: "area", Type: verb.String, Summary: "Only tables in this area."},
	},
	Build: func(args verb.Args) (verb.Work, error) {
		area, err := args.String("area")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: area, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return runTables(ctx, tx, area)
		}}, nil
	},
}

func runTables(ctx context.Context, tx *workspace.Tx, area string) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	all, err := store.BotTables(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	var tables []string
	for _, t := range all {
		if area != "" {
			if a, ok := s.areaOf(t); !ok || a.Name != area {
				continue
			}
		}
		tables = append(tables, t)
	}
	var lines []string
	head := plural(len(tables), "table")
	if area != "" {
		head += " in area " + area
	}
	if len(tables) > tablesShown {
		head = "first " + itoa(tablesShown) + " of " + head
	}
	lines = append(lines, head)
	for i, t := range tables {
		if i == tablesShown {
			break
		}
		line, err := s.tableLine(ctx, t)
		if err != nil {
			return answer.Answer{}, err
		}
		lines = append(lines, line)
	}
	if p := s.tablePrefixes(); len(p) > 0 {
		lines = append(lines, "new tables: a table belongs to the area whose prefix starts its name ("+
			strings.Join(withEllipsis(p), ", ")+", e.g. CREATE TABLE "+p[0]+"leads …); an area is not a schema")
	} else {
		lines = append(lines, "new tables: a table belongs to the area whose prefix starts its name; no area has a table prefix yet")
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(len(tables), tablesShown))})
	a := answer.Answer{Body: strings.Join(lines, "\n")}
	for i, t := range tables {
		if i == 3 {
			break
		}
		a.Next = append(a.Next, answer.C("record", "describe", "table", t))
	}
	if len(tables) > 0 {
		a.Next = append(a.Next, sqlCall("SELECT * FROM "+sqlquote.Name(tables[0])))
	}
	return a, nil
}

// tableLine is one table in a listing.
func (s *session) tableLine(ctx context.Context, t string) (string, error) {
	n, err := rowCount(ctx, s.tx.Conn, t)
	if err != nil {
		return "", err
	}
	cols, err := readColumns(ctx, s.tx.Conn, t)
	if err != nil {
		return "", err
	}
	line := "  " + t + " · " + plural(int(n), "row") + " · " + plural(len(cols), "column") + " · " + s.where(t)
	rec, found, err := store.TableRecordByName(ctx, s.tx.Conn, t)
	if err != nil {
		return "", err
	}
	if found && rec.Description != "" {
		d, _ := shorten(oneLine(rec.Description), 80)
		line += " · " + d
	}
	return line, nil
}

func withEllipsis(prefixes []string) []string {
	out := make([]string, len(prefixes))
	for i, p := range prefixes {
		out[i] = p + "…"
	}
	return out
}
