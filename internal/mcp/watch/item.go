package watch

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var itemOp = verb.Op{
	Name:    "item",
	Summary: "Everything about one note, doc, folder or table: history rolled up, who read it, who changed it, who was refused, what refers to it, Rules, declarations, who can touch it.",
	Args:    []verb.Arg{{Name: "at", Type: verb.String, Required: true, Summary: argAt.Summary}},
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		at, err := args.Need("at")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: strings.TrimSpace(at), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			people, err := roster.Load(ctx, tx)
			if err != nil {
				return answer.Answer{}, err
			}
			pl, ref, err := placeOf(ctx, tx, at)
			if err != nil || ref != nil {
				return answer.Answer{Refusal: ref}, err
			}
			return item(ctx, tx, people, pl)
		}}, nil
	},
}

func item(ctx context.Context, tx *workspace.Tx, people *roster.People, pl place) (answer.Answer, error) {
	var b strings.Builder
	var next []answer.Call
	var c cond
	switch pl.target.Kind {
	case grants.KindItem:
		found, err := noteHistory(ctx, tx, people, &b, pl.target.Name)
		if err != nil {
			return answer.Answer{}, err
		}
		c.add("target = ?", pl.target.Name)
		if found {
			next = append(next, answer.C("note", "history", "path", pl.target.Name))
		} else if _, err := store.DocInfoByPath(ctx, tx.Conn, pl.target.Name); err == nil {
			next = append(next, answer.C("doc", "history", "path", pl.target.Name))
		}
	case grants.KindTable:
		if err := tableHistory(ctx, tx, people, &b, pl.target.Name); err != nil {
			return answer.Answer{}, err
		}
		c.add("target = ?", pl.target.Name)
		next = append(next, answer.C("record", "describe", "table", pl.target.Name))
	default:
		folder, err := folderOfPlace(ctx, tx, pl)
		if err != nil {
			return answer.Answer{}, err
		}
		if err := folderHistory(ctx, tx, people, &b, pl, folder); err != nil {
			return answer.Answer{}, err
		}
		c.prefix("target", folder)
		next = append(next, answer.C("watch", "tree", "at", folder))
	}
	if where, err := whereOfPlace(ctx, tx, people, pl); err != nil {
		return answer.Answer{}, err
	} else if where != "" {
		b.WriteString("\n  where: " + where)
	}
	if err := trailOf(ctx, tx, people, &b, c); err != nil {
		return answer.Answer{}, err
	}
	if err := reachSummary(ctx, tx, &b, pl); err != nil {
		return answer.Answer{}, err
	}
	if err := rulesAndDeclarations(ctx, tx, people, &b, pl); err != nil {
		return answer.Answer{}, err
	}
	if pl.target.Kind == grants.KindItem || pl.target.Kind == grants.KindTable {
		kind := "note"
		if pl.target.Kind == grants.KindTable {
			kind = "table"
		}
		if err := referrersOf(ctx, tx, &b, pl.target.Name); err != nil {
			return answer.Answer{}, err
		}
		if err := lineageOf(ctx, tx, &b, kind, pl.target.Name); err != nil {
			return answer.Answer{}, err
		}
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	next = append(next, answer.C("watch", "log", "target", logTarget(pl)), answer.C("watch", "grants", "at", pl.arg))
	switch pl.target.Kind {
	case grants.KindItem:
		next = append(next, answer.C("source", "trace", "item", pl.target.Name))
	case grants.KindTable:
	default:
		next = append(next, answer.C("look", "", "at", pl.arg))
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// logTarget is how the trail names a place: a path, a folder, a table.
func logTarget(pl place) string {
	if pl.target.Kind == grants.KindArea {
		return pl.arg
	}
	return pl.target.Name
}

// trailOf writes who read, changed and was refused on what c matches.
func trailOf(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, c cond) error {
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT coalesce(principal_id, ''),
		        coalesce(sum(mode = 'read' AND outcome = 'ok'), 0), coalesce(sum(mode = 'write' AND outcome = 'ok'), 0),
		        coalesce(sum(outcome = 'refused'), 0), max(at)
		 FROM v_log`+c.where()+` GROUP BY 1 ORDER BY 1`, c.args...)
	if err != nil {
		return obs.E(obs.Internal, "count calls on an item", err)
	}
	defer rows.Close()
	type caller struct {
		name string
		n    int64
	}
	var rs, ws, xs []caller
	var reads, writes, refusals int64
	for rows.Next() {
		var who, last string
		var r, w, x int64
		if err := rows.Scan(&who, &r, &w, &x, &last); err != nil {
			return obs.E(obs.Internal, "read calls on an item", err)
		}
		name := nameOf(people, who)
		if r > 0 {
			rs, reads = append(rs, caller{name, r}), reads+r
		}
		if w > 0 {
			ws, writes = append(ws, caller{name, w}), writes+w
		}
		if x > 0 {
			xs, refusals = append(xs, caller{name, x}), refusals+x
		}
	}
	if err := rows.Err(); err != nil {
		return obs.E(obs.Internal, "count calls on an item", err)
	}
	busiest := func(list []caller) []string {
		sort.SliceStable(list, func(i, j int) bool { return list[i].n > list[j].n })
		out := make([]string, len(list))
		for i, x := range list {
			out[i] = x.name + " " + num(x.n)
		}
		return out
	}
	readers, writers, refused := busiest(rs), busiest(ws), busiest(xs)
	b.WriteString("\n  from the trail (90 days of detail):")
	fmt.Fprintf(b, "\n    read %s by %d: %s", count(reads, "time"), len(readers), orNone(capJoin(readers, 6)))
	fmt.Fprintf(b, "\n    changed %s by %d: %s", count(writes, "time"), len(writers), orNone(capJoin(writers, 6)))
	fmt.Fprintf(b, "\n    refused %s to %d: %s", count(refusals, "time"), len(refused), orNone(capJoin(refused, 6)))
	return nil
}

// reachSummary says how many bots can read, write and manage the place.
func reachSummary(ctx context.Context, tx *workspace.Tx, b *strings.Builder, pl place) error {
	covering, err := coveringGrants(ctx, tx, pl.target)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  Grants that cover it: %d · who can touch it and through what: watch op=grants at=%s", len(covering), pl.arg)
	return nil
}
