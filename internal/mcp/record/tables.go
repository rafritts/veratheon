package record

import (
	"context"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// tablesShown is the most tables one listing shows.
const tablesShown = 30

var tablesOp = verb.Op{
	Name:    "tables",
	Summary: "The tables you can read: area, custodian, rows, columns, description. area= narrows it to one area.",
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
	var readable []string
	hidden := 0
	for _, t := range all {
		if area != "" {
			if a, ok := s.access.AreaOf(t); !ok || a.Name != area {
				continue
			}
		}
		if s.readable(t) {
			readable = append(readable, t)
		} else {
			hidden++
		}
	}
	var lines []string
	head := plural(len(readable), "table") + " you can read"
	if area != "" {
		head += " in area " + area
	}
	if len(readable) > tablesShown {
		head = "first " + itoa(tablesShown) + " of " + head
	}
	lines = append(lines, head)
	for i, t := range readable {
		if i == tablesShown {
			break
		}
		line, err := s.tableLine(ctx, t)
		if err != nil {
			return answer.Answer{}, err
		}
		lines = append(lines, line)
	}
	var ask *answer.Call
	switch {
	case hidden > 0 && area != "":
		c := askFor("read on area " + area)
		ask = c
		lines = append(lines, "you hold no Grant to read "+plural(hidden, "table")+" in area "+area+" · "+c.String())
	case hidden > 0:
		lines = append(lines, plural(hidden, "more table")+" exist that you hold no Grant to read; the librarian makes Grants")
	}
	if p := s.access.CreatablePrefixes(); len(p) > 0 {
		lines = append(lines, "new tables: a table belongs to the area whose prefix starts its name; you can create "+
			strings.Join(withEllipsis(p), ", ")+" (CREATE TABLE "+p[0]+"leads …); an area is not a schema")
	} else {
		lines = append(lines, "new tables: you can create none; a table belongs to the area whose prefix starts its name, and you hold write on no area")
	}
	tx.Count(obs.Counts{RowsReturned: int64(min(len(readable), tablesShown))})
	a := answer.Answer{Body: strings.Join(lines, "\n")}
	if ask != nil {
		a.Next = append(a.Next, *ask)
	}
	for i, t := range readable {
		if i == 3 {
			break
		}
		a.Next = append(a.Next, answer.C("record", "describe", "table", t))
	}
	if len(readable) > 0 {
		a.Next = append(a.Next, sqlCall("SELECT * FROM "+sqlquote.Name(readable[0])))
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
	where, err := s.where(ctx, t)
	if err != nil {
		return "", err
	}
	line := "  " + t + " · " + plural(int(n), "row") + " · " + plural(len(cols), "column") + " · " + where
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
