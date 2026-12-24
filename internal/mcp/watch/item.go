package watch

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/itempath"
	"github.com/rafritts/veratheon/internal/mcp/locate"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

type placeKind int

const (
	placeItem placeKind = iota
	placeFolder
	placeTable
	placeArea
)

// place is a target named by at=, with how calls and answers name it.
type place struct {
	kind  placeKind
	name  string
	label string // "ops/runbook", "folder ops/", "table ops_log", "area ops"
	arg   string // as at= takes it
}

var itemOp = verb.Op{
	Name:    "item",
	Summary: "Everything about one note, doc, folder or table: history rolled up, who read it, who changed it, what was refused, what refers to it, Rules and declarations.",
	Args:    []verb.Arg{{Name: "at", Type: verb.String, Required: true, Summary: argAt.Summary}},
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

// placeOf reads at=: "table x", "area x", a folder ending in "/", a note or
// doc path, or a bare name that is an area or a table.
func placeOf(ctx context.Context, tx *workspace.Tx, at string) (place, *answer.Refusal, error) {
	at = strings.TrimPrefix(strings.TrimSpace(at), "#")
	notFound := func() (place, *answer.Refusal, error) {
		fix := answer.C("watch", "tree")
		return place{}, &answer.Refusal{
			Code: obs.NotFound,
			Fix:  &fix,
			Why:  "at= names nothing here: give a note path, a folder ending in /, table <name> or area <name>.",
		}, nil
	}
	if at == "" {
		return notFound()
	}
	if strings.HasSuffix(at, "/") {
		f, err := itempath.CleanFolder("at", at)
		if err != nil || f == "" {
			return notFound()
		}
		return place{kind: placeFolder, name: f, label: "folder " + f, arg: f}, nil, nil
	}
	lower := strings.ToLower(at)
	if rest, ok := cutPrefixAny(lower, at, "table ", "table:"); ok {
		name := strings.TrimSpace(rest)
		if name == "" {
			return notFound()
		}
		ok, err := tableKnown(ctx, tx, name)
		if err != nil {
			return place{}, nil, err
		}
		if !ok {
			return notFound()
		}
		return place{kind: placeTable, name: name, label: "table " + name, arg: "table " + name}, nil, nil
	}
	if rest, ok := cutPrefixAny(lower, at, "area ", "area:"); ok {
		name := strings.TrimSpace(rest)
		if name == "" {
			return notFound()
		}
		a, err := store.AreaByName(ctx, tx.Conn, name)
		if obs.CodeOf(err) == obs.NotFound {
			return notFound()
		}
		if err != nil {
			return place{}, nil, err
		}
		return place{kind: placeArea, name: a.Name, label: "area " + a.Name, arg: "area " + a.Name}, nil, nil
	}
	if strings.Contains(at, "/") {
		p := strings.TrimLeft(at, "/")
		return place{kind: placeItem, name: p, label: p, arg: p}, nil, nil
	}
	if a, err := store.AreaByName(ctx, tx.Conn, at); err == nil {
		return place{kind: placeArea, name: a.Name, label: "area " + a.Name, arg: "area " + a.Name}, nil, nil
	} else if obs.CodeOf(err) != obs.NotFound {
		return place{}, nil, err
	}
	if ok, err := tableKnown(ctx, tx, at); err != nil {
		return place{}, nil, err
	} else if ok {
		return place{kind: placeTable, name: at, label: "table " + at, arg: "table " + at}, nil, nil
	}
	return notFound()
}

func cutPrefixAny(lower, orig string, prefixes ...string) (string, bool) {
	for _, p := range prefixes {
		if strings.HasPrefix(lower, p) {
			return orig[len(p):], true
		}
	}
	return "", false
}

func tableKnown(ctx context.Context, tx *workspace.Tx, name string) (bool, error) {
	if exists, err := store.TableExists(ctx, tx.Conn, name); err != nil {
		return false, err
	} else if exists {
		return true, nil
	}
	_, found, err := store.TableRecordByName(ctx, tx.Conn, name)
	return found, err
}

func whereOfPlace(ctx context.Context, tx *workspace.Tx, pl place) (string, error) {
	switch pl.kind {
	case placeItem, placeFolder:
		loc, err := locate.Path(ctx, tx, pl.name)
		return loc.String(), err
	case placeArea:
		a, err := store.AreaByName(ctx, tx.Conn, pl.name)
		if err != nil {
			return "", err
		}
		return "folder " + a.Folder + " · area " + a.Name, nil
	default:
		loc, err := locate.Table(ctx, tx, pl.name)
		return loc.String(), err
	}
}

func item(ctx context.Context, tx *workspace.Tx, people *roster.People, pl place) (answer.Answer, error) {
	var b strings.Builder
	var next []answer.Call
	var c cond
	switch pl.kind {
	case placeItem:
		found, err := noteHistory(ctx, tx, people, &b, pl.name)
		if err != nil {
			return answer.Answer{}, err
		}
		c.add("target = ?", pl.name)
		if found {
			next = append(next, answer.C("note", "history", "path", pl.name))
		} else if _, err := store.DocInfoByPath(ctx, tx.Conn, pl.name); err == nil {
			next = append(next, answer.C("doc", "history", "path", pl.name))
		}
	case placeTable:
		if err := tableHistory(ctx, tx, people, &b, pl.name); err != nil {
			return answer.Answer{}, err
		}
		c.add("target = ?", pl.name)
		next = append(next, answer.C("record", "describe", "table", pl.name))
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
	if where, err := whereOfPlace(ctx, tx, pl); err != nil {
		return answer.Answer{}, err
	} else if where != "" {
		b.WriteString("\n  where: " + where)
	}
	if err := trailOf(ctx, tx, people, &b, c); err != nil {
		return answer.Answer{}, err
	}
	if err := rulesAndDeclarations(ctx, tx, people, &b, pl); err != nil {
		return answer.Answer{}, err
	}
	if pl.kind == placeItem || pl.kind == placeTable {
		kind := "note"
		if pl.kind == placeTable {
			kind = "table"
		}
		if err := referrersOf(ctx, tx, &b, pl.name); err != nil {
			return answer.Answer{}, err
		}
		if err := lineageOf(ctx, tx, &b, kind, pl.name); err != nil {
			return answer.Answer{}, err
		}
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	next = append(next, answer.C("watch", "log", "target", logTarget(pl)))
	switch pl.kind {
	case placeItem:
		next = append(next, answer.C("source", "trace", "item", pl.name))
	case placeTable:
	default:
		next = append(next, answer.C("look", "", "at", pl.arg))
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// logTarget is how the trail names a place: a path, a folder, a table.
func logTarget(pl place) string {
	if pl.kind == placeArea {
		return pl.arg
	}
	return pl.name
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
