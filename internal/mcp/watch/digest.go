package watch

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var digestOp = verb.Op{
	Name:    "digest",
	Summary: "What happened since your last digest (or since=): counts first, by area and by bot, then the notable: new and evicted bots, Grant and Rule changes, declarations, refusal clusters, large changes.",
	Args:    []verb.Arg{argSince, argUntil},
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		spec, err := readFilter(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "watch", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return digest(ctx, tx, spec)
		}}, nil
	},
}

func digest(ctx context.Context, tx *workspace.Tx, spec filterSpec) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	f, ref, err := spec.resolve(ctx, tx, people, sinceLast)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	c := f.cond()
	t, err := tallyOf(ctx, tx.Conn, c)
	if err != nil {
		return answer.Answer{}, err
	}
	bots, err := tallyByBot(ctx, tx.Conn, c)
	if err != nil {
		return answer.Answer{}, err
	}
	areas, err := areaChanges(ctx, tx, people, f)
	if err != nil {
		return answer.Answer{}, err
	}
	decl, err := scalar(ctx, tx.Conn, "count declarations", `SELECT count(*) FROM v_declarations`+windowCond(f, "at").where(), windowCond(f, "at").args...)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "watch op=digest: %s · %s by %s · %s changed (%d new) · %s refused · %s",
		f.window(tx.Now), count(t.Calls, "call"), count(int64(len(bots)), "caller"), count(areas.changed, "note"), areas.created,
		num(t.Refusals), count(decl, "declaration"))
	fmt.Fprintf(&b, "\n  by area (%s):", ofTotal(min(len(areas.lines), MaxList), len(areas.lines)))
	if len(areas.lines) == 0 {
		b.WriteString(" no note was written, edited, moved or removed")
	}
	for i, l := range areas.lines {
		if i == MaxList {
			b.WriteString("\n    … watch op=tree for the rest")
			break
		}
		b.WriteString("\n    " + l)
	}
	fmt.Fprintf(&b, "\n  by caller (%s), busiest first:", ofTotal(min(len(bots), 8), len(bots)))
	if len(bots) == 0 {
		b.WriteString(" no recorded calls")
	}
	for i, bt := range bots {
		if i == 8 {
			b.WriteString("\n    … watch op=stats for the rest")
			break
		}
		b.WriteString("\n    " + answer.Pad(nameOf(people, bt.ID), 14) + bt.short())
	}
	if q, err := queueDigest(ctx, tx, f); err != nil {
		return answer.Answer{}, err
	} else if q != "" {
		b.WriteString("\n  " + q)
	}
	notable, next, err := notableSince(ctx, tx, people, f)
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "\n  notable (%d):", len(notable))
	if len(notable) == 0 {
		b.WriteString(" nothing: no new or evicted bots, no Grant or Rule changes, no declarations, no refusal clusters, no large changes")
	}
	for _, n := range notable {
		b.WriteString("\n    - " + n)
	}
	b.WriteString("\n  " + readRowsNote + "; your next digest without since= starts where this one ends")
	tx.Count(obs.Counts{RowsReturned: int64(min(len(areas.lines), MaxList) + min(len(bots), 8))})
	next = append(next, answer.C("desk", "list"), answer.C("watch", "stale"))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// windowCond is the filter's window over another table's time column.
func windowCond(f filter, col string) cond {
	var c cond
	if !f.from.IsZero() {
		c.add(col+" >= ?", store.FormatTime(f.from))
	}
	if !f.to.IsZero() {
		c.add(col+" < ?", store.FormatTime(f.to))
	}
	return c
}

// areaSum is what changed among notes in the window, by area.
type areaSum struct {
	changed, created int64
	lines            []string
}

func areaChanges(ctx context.Context, tx *workspace.Tx, people *roster.People, f filter) (areaSum, error) {
	var out areaSum
	all, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return out, err
	}
	w := windowCond(f, "created_at")
	rows, err := tx.Conn.QueryContext(ctx, `SELECT note_id, path, author, event FROM v_note_versions`+w.where()+` ORDER BY path, note_id, version`, w.args...)
	if err != nil {
		return out, obs.E(obs.Internal, "list note versions in a window", err)
	}
	defer rows.Close()
	type acc struct {
		notes   map[int64]bool
		created int64
		removed int64
		by      map[string]int64
	}
	byArea := map[string]*acc{}
	var order []string
	seen := map[int64]bool{}
	for rows.Next() {
		var id int64
		var path, author, event string
		if err := rows.Scan(&id, &path, &author, &event); err != nil {
			return out, obs.E(obs.Internal, "read note version", err)
		}
		folder, best := "outside every area", -1
		for _, a := range all {
			if strings.HasPrefix(path, a.Folder) && len(a.Folder) > best {
				folder, best = a.Folder, len(a.Folder)
			}
		}
		x, ok := byArea[folder]
		if !ok {
			x = &acc{notes: map[int64]bool{}, by: map[string]int64{}}
			byArea[folder] = x
			order = append(order, folder)
		}
		x.notes[id] = true
		x.by[people.Name(author)]++
		switch event {
		case "create":
			x.created++
			out.created++
		case "remove":
			x.removed++
		}
		seen[id] = true
	}
	if err := rows.Err(); err != nil {
		return out, obs.E(obs.Internal, "list note versions in a window", err)
	}
	out.changed = int64(len(seen))
	sortStrings(order)
	for _, folder := range order {
		x := byArea[folder]
		var who []string
		for name, n := range x.by {
			who = append(who, fmt.Sprintf("%s %d", name, n))
		}
		sortStrings(who)
		line := fmt.Sprintf("%s · %s changed", answer.Pad(folder, 14), count(int64(len(x.notes)), "note"))
		if x.created > 0 {
			line += fmt.Sprintf(", %d new", x.created)
		}
		if x.removed > 0 {
			line += fmt.Sprintf(", %d removed", x.removed)
		}
		out.lines = append(out.lines, line+" · versions by "+capJoin(who, 4))
	}
	return out, nil
}
