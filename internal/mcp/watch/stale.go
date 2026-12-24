package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/roster"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var staleOp = verb.Op{
	Name:    "stale",
	Summary: "What is neglected: notes, docs and tables nobody changed or read in days= (default 30), and areas nobody writes to.",
	Args:    []verb.Arg{argDays},
	Build: func(args verb.Args) (verb.Work, error) {
		n, err := days(args, 30)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "watch", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return stale(ctx, tx, n)
		}}, nil
	},
}

func stale(ctx context.Context, tx *workspace.Tx, n int) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	cut := tx.Now.Add(-time.Duration(n) * 24 * time.Hour)
	cutText := store.FormatTime(cut)
	var b strings.Builder
	var next []answer.Call

	untouched := `FROM v_notes n WHERE n.removed = 0 AND n.updated_at < ?
		AND NOT EXISTS (SELECT 1 FROM v_log l WHERE l.target = n.path AND l.at >= ? AND l.outcome = 'ok')`
	total, err := scalar(ctx, tx.Conn, "count untouched notes", `SELECT count(*) `+untouched, cutText, cutText)
	if err != nil {
		return answer.Answer{}, err
	}
	all, err := scalar(ctx, tx.Conn, "count notes", `SELECT count(*) FROM v_notes WHERE removed = 0`)
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "watch op=stale: %s of %s not changed or read in %s · threshold %s", num(total), count(all, "note"), count(int64(n), "day"), stamp(cut, tx.Now))
	if n > 90 {
		b.WriteString("\n  reads older than 90 days are folded into daily totals, so \"not read\" looks back 90 days at most")
	}
	rows, err := tx.Conn.QueryContext(ctx, `SELECT n.path, n.updated_at, n.author `+untouched+` ORDER BY n.updated_at, n.path LIMIT ?`, cutText, cutText, MaxList)
	if err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "list untouched notes", err)
	}
	var lines []string
	for rows.Next() {
		var path, at, author string
		if err := rows.Scan(&path, &at, &author); err != nil {
			rows.Close()
			return answer.Answer{}, obs.E(obs.Internal, "read untouched note", err)
		}
		t, _ := store.ParseTime(at)
		lines = append(lines, fmt.Sprintf("%s · last changed %s by %s", path, ago(tx.Now, t), people.Name(author)))
		if len(next) < 2 {
			next = append(next, answer.C("watch", "item", "at", path))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "list untouched notes", err)
	}
	if len(lines) > 0 {
		fmt.Fprintf(&b, "\n  notes, oldest first (%s):", ofTotal(len(lines), int(total)))
		for _, l := range lines {
			b.WriteString("\n    " + l)
		}
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(lines))})
	if err := staleDocs(ctx, tx, &b, cutText, n); err != nil {
		return answer.Answer{}, err
	}
	if err := staleTables(ctx, tx, &b, cutText, n); err != nil {
		return answer.Answer{}, err
	}
	if err := quietAreas(ctx, tx, &b, cutText, n); err != nil {
		return answer.Answer{}, err
	}
	next = append(next, answer.C("watch", "tree"), answer.C("watch", "health"))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

func staleDocs(ctx context.Context, tx *workspace.Tx, b *strings.Builder, cut string, n int) error {
	q := `FROM v_docs d WHERE d.removed = 0 AND d.updated_at < ?
		AND NOT EXISTS (SELECT 1 FROM v_log l WHERE l.target = d.path AND l.at >= ? AND l.outcome = 'ok')`
	total, err := scalar(ctx, tx.Conn, "count untouched docs", `SELECT count(*) `+q, cut, cut)
	if err != nil {
		return err
	}
	all, err := scalar(ctx, tx.Conn, "count docs", `SELECT count(*) FROM v_docs WHERE removed = 0`)
	if err != nil {
		return err
	}
	names, err := strList(ctx, tx, `SELECT d.path `+q+` ORDER BY d.updated_at, d.path LIMIT 6`, cut, cut)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  docs untouched in %s: %s of %s", count(int64(n), "day"), num(total), num(all))
	if len(names) > 0 {
		b.WriteString(": " + capJoin(names, 6))
	}
	return nil
}

func staleTables(ctx context.Context, tx *workspace.Tx, b *strings.Builder, cut string, n int) error {
	q := `FROM v_tables t WHERE t.created_at < ?
		AND NOT EXISTS (SELECT 1 FROM v_row_changes r WHERE r.tbl = t.name AND r.at >= ?)
		AND NOT EXISTS (SELECT 1 FROM v_log l WHERE l.target = t.name AND l.at >= ? AND l.outcome = 'ok')`
	total, err := scalar(ctx, tx.Conn, "count untouched tables", `SELECT count(*) `+q, cut, cut, cut)
	if err != nil {
		return err
	}
	all, err := scalar(ctx, tx.Conn, "count tables", `SELECT count(*) FROM v_tables`)
	if err != nil {
		return err
	}
	names, err := strList(ctx, tx, `SELECT t.name `+q+` ORDER BY t.name LIMIT 6`, cut, cut, cut)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  tables untouched in %s: %s of %s", count(int64(n), "day"), num(total), num(all))
	if len(names) > 0 {
		b.WriteString(": " + capJoin(names, 6))
	}
	return nil
}

// quietAreas names the areas nobody wrote to in the window.
func quietAreas(ctx context.Context, tx *workspace.Tx, b *strings.Builder, cut string, n int) error {
	areas, err := store.Areas(ctx, tx.Conn)
	if err != nil {
		return err
	}
	var quiet []string
	live := 0
	for _, a := range areas {
		if a.Archived || store.WorkArea(a.Name) {
			continue
		}
		live++
		var c cond
		c.prefix("target", a.Folder)
		c.add("at >= ?", cut)
		c.add("mode = 'write' AND outcome = 'ok'")
		k, err := scalar(ctx, tx.Conn, "count writes to an area", `SELECT count(*) FROM (SELECT 1 FROM v_log`+c.where()+` LIMIT 1)`, c.args...)
		if err != nil {
			return err
		}
		if k == 0 {
			quiet = append(quiet, a.Folder)
		}
	}
	fmt.Fprintf(b, "\n  areas nobody wrote to in %s: %d of %d", count(int64(n), "day"), len(quiet), live)
	if len(quiet) > 0 {
		b.WriteString(": " + capJoin(quiet, 6))
	}
	return nil
}

func strList(ctx context.Context, tx *workspace.Tx, q string, args ...any) ([]string, error) {
	rows, err := tx.Conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list names", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, obs.E(obs.Internal, "read names", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
