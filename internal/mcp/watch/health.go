package watch

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/plans"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var healthOp = verb.Op{
	Name:    "health",
	Summary: "The file itself: its size, what takes the space, growth by area, the trail's volume, the schema version, retained copies; and what cannot be known from inside the file.",
	Rank:    rank,
	Build: func(verb.Args) (verb.Work, error) {
		return verb.Work{Target: "watch", Run: health}, nil
	},
}

func health(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
	pages, err := scalar(ctx, tx.Conn, "read page count", `SELECT page_count FROM pragma_page_count()`)
	if err != nil {
		return answer.Answer{}, err
	}
	pageSize, err := scalar(ctx, tx.Conn, "read page size", `SELECT page_size FROM pragma_page_size()`)
	if err != nil {
		return answer.Answer{}, err
	}
	free, err := scalar(ctx, tx.Conn, "read free pages", `SELECT freelist_count FROM pragma_freelist_count()`)
	if err != nil {
		return answer.Answer{}, err
	}
	version, err := store.Version(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "watch op=health: the file is %s (%s of %s) · %s free inside it · schema version %d of %d this service knows",
		size(pages*pageSize), count(pages, "page"), size(pageSize), size(free*pageSize), version, store.Latest())
	plan, err := plans.FromFile(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	switch limit, _, known := plan.FileCap(); {
	case !known:
		b.WriteString("\n  cap: " + plan.InFile())
	case limit <= 0:
		b.WriteString("\n  cap: none on the file · " + plan.InFile())
	default:
		fmt.Fprintf(&b, "\n  cap: %s, %d%% used · %s", size(limit), pages*pageSize*100/limit, plan.InFile())
	}
	if err := largest(ctx, tx, &b); err != nil {
		return answer.Answer{}, err
	}
	if err := growth(ctx, tx, &b); err != nil {
		return answer.Answer{}, err
	}
	if err := trailVolume(ctx, tx, &b); err != nil {
		return answer.Answer{}, err
	}
	b.WriteString("\n  retained copies:")
	for _, kind := range []string{"hourly", "daily"} {
		v, ok, err := store.MetaGet(ctx, tx.Conn, "retention."+kind+"_asked_at")
		if err != nil {
			return answer.Answer{}, err
		}
		t, perr := time.Parse(time.RFC3339Nano, v)
		switch {
		case !ok || perr != nil:
			fmt.Fprintf(&b, " %s: none asked for yet;", kind)
		default:
			fmt.Fprintf(&b, " %s last asked for %s;", kind, ago(tx.Now, t))
		}
	}
	b.WriteString(" a copy is made once the write that asked for it is stored, which the file cannot see")
	b.WriteString("\n  not knowable from inside the file: the time of the last push, the copies actually kept, a change to the plan since the file last heard of it")
	tx.Count(obs.Counts{RowsReturned: 1})
	return answer.Answer{Body: b.String(), Next: []answer.Call{answer.C("watch", "stale"), answer.C("watch", "tree"), answer.C("watch", "stats")}}, nil
}

// largest names what takes the most space: tables by pages when SQLite can
// say, and the largest notes.
func largest(ctx context.Context, tx *workspace.Tx, b *strings.Builder) error {
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT coalesce(m.tbl_name, d.name), sum(d.pgsize) FROM dbstat d LEFT JOIN sqlite_schema m ON m.name = d.name
		 GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 6`)
	if err != nil {
		b.WriteString("\n  space by table: this SQLite build cannot measure it")
	} else {
		var parts []string
		for rows.Next() {
			var name string
			var n int64
			if err := rows.Scan(&name, &n); err != nil {
				rows.Close()
				return obs.E(obs.Internal, "read space by table", err)
			}
			parts = append(parts, fmt.Sprintf("%s %s", name, size(n)))
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return obs.E(obs.Internal, "read space by table", err)
		}
		b.WriteString("\n  space by table, with its indexes (6 largest): " + strings.Join(parts, " · "))
	}
	nrows, err := tx.Conn.QueryContext(ctx,
		`SELECT path, length(CAST(body AS BLOB)) FROM v_notes WHERE removed = 0 ORDER BY 2 DESC, path LIMIT 5`)
	if err != nil {
		return obs.E(obs.Internal, "list the largest notes", err)
	}
	var notes []string
	for nrows.Next() {
		var path string
		var n int64
		if err := nrows.Scan(&path, &n); err != nil {
			nrows.Close()
			return obs.E(obs.Internal, "read the largest notes", err)
		}
		notes = append(notes, path+" "+size(n))
	}
	nrows.Close()
	if err := nrows.Err(); err != nil {
		return obs.E(obs.Internal, "list the largest notes", err)
	}
	versions, err := scalar(ctx, tx.Conn, "measure note versions", `SELECT coalesce(sum(length(CAST(body AS BLOB))), 0) FROM v_note_versions`)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  largest notes: %s · every version of every note: %s", orNone(strings.Join(notes, " · ")), size(versions))
	return nil
}

// growth is the bytes of note versions written in the last 7 days, by area.
func growth(ctx context.Context, tx *workspace.Tx, b *strings.Builder) error {
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return err
	}
	rows, err := tx.Conn.QueryContext(ctx, `SELECT path, length(CAST(body AS BLOB)) FROM v_note_versions WHERE created_at >= ?`,
		store.FormatTime(tx.Now.Add(-recentDays*24*time.Hour)))
	if err != nil {
		return obs.E(obs.Internal, "measure recent versions", err)
	}
	defer rows.Close()
	by := map[string]int64{}
	for rows.Next() {
		var path string
		var n int64
		if err := rows.Scan(&path, &n); err != nil {
			return obs.E(obs.Internal, "read recent versions", err)
		}
		best, name := -1, "outside every area"
		for _, a := range areas {
			if strings.HasPrefix(path, a.Folder) && len(a.Folder) > best {
				best, name = len(a.Folder), a.Folder
			}
		}
		by[name] += n
	}
	if err := rows.Err(); err != nil {
		return obs.E(obs.Internal, "measure recent versions", err)
	}
	keys := make([]string, 0, len(by))
	for k := range by {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return by[keys[i]] > by[keys[j]] || (by[keys[i]] == by[keys[j]] && keys[i] < keys[j])
	})
	var parts []string
	for _, k := range keys {
		parts = append(parts, k+" +"+size(by[k]))
	}
	fmt.Fprintf(b, "\n  growth in the last %d days, note versions by area: %s", recentDays, orNone(capJoin(parts, 6)))
	return nil
}

func trailVolume(ctx context.Context, tx *workspace.Tx, b *strings.Builder) error {
	var rows, answers, day int64
	var oldest string
	if err := tx.Conn.QueryRowContext(ctx,
		`SELECT count(*), coalesce(sum(answer IS NOT NULL), 0), coalesce(sum(at >= ?), 0), coalesce(min(at), '') FROM v_log`,
		store.FormatTime(tx.Now.Add(-24*time.Hour))).Scan(&rows, &answers, &day, &oldest); err != nil {
		return obs.E(obs.Internal, "measure the trail", err)
	}
	daily, err := scalar(ctx, tx.Conn, "count daily totals", `SELECT count(*) FROM v_log_daily`)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  trail: %s in detail (%s in the last 24 hours)", count(rows, "row"), num(day))
	if oldest != "" {
		if t, err := store.ParseTime(oldest); err == nil {
			b.WriteString(", oldest " + stamp(t, tx.Now))
		}
	}
	fmt.Fprintf(b, " · %s of daily totals · %s kept for request-id replay", count(daily, "row"), count(answers, "answer"))
	folded, ok, err := store.MetaGet(ctx, tx.Conn, store.MetaLogFolded)
	if err != nil {
		return err
	}
	if ok {
		fmt.Fprintf(b, " · last folded on %s (detail older than 90 days goes to daily totals)", folded)
	} else {
		b.WriteString(" · never folded yet (detail older than 90 days goes to daily totals)")
	}
	return nil
}
