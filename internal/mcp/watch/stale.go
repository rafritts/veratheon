package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/desk"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// deskWait is how long an open desk request may wait before stale names it.
const deskWait = 3 * 24 * time.Hour

var staleOp = verb.Op{
	Name:    "stale",
	Summary: "What is neglected: notes and tables nobody changed or read in days= (default 30), areas nobody writes to, silent bots, desk requests waiting, lapsed PATs and codes.",
	Args:    []verb.Arg{argDays},
	Rank:    rank,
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
	if err := staleTables(ctx, tx, &b, cutText, n); err != nil {
		return answer.Answer{}, err
	}
	if err := quietAreas(ctx, tx, &b, cutText, n); err != nil {
		return answer.Answer{}, err
	}
	if err := silentBots(ctx, tx, people, &b, cut, n); err != nil {
		return answer.Answer{}, err
	}
	waiting, err := waitingDesk(ctx, tx, people, &b)
	if err != nil {
		return answer.Answer{}, err
	}
	if waiting > 0 {
		next = append(next, answer.C("desk", "list"))
	}
	if err := lapsed(ctx, tx, &b); err != nil {
		return answer.Answer{}, err
	}
	next = append(next, answer.C("watch", "tree"), answer.C("watch", "grants"))
	return answer.Answer{Body: b.String(), Next: next}, nil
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
		if a.Archived || a.Name == store.AreaHome || a.Name == store.AreaGuests || store.WorkArea(a.Name) {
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

func silentBots(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder, cut time.Time, n int) error {
	last, err := lastCalls(ctx, tx.Conn)
	if err != nil {
		return err
	}
	var silent []string
	for _, p := range people.All() {
		if p.Evicted || !p.Kind.Agent() || !p.CreatedAt.Before(cut) {
			continue
		}
		if t, ok := last[p.ID]; !ok || t.Before(cut) {
			silent = append(silent, fmt.Sprintf("%s (last call %s)", p.Name, ago(tx.Now, t)))
		}
	}
	fmt.Fprintf(b, "\n  bots with no recorded call in %s: %s", count(int64(n), "day"), orNone(capJoin(silent, 6)))
	return nil
}

// waitingDesk names the desk requests open longer than deskWait.
func waitingDesk(ctx context.Context, tx *workspace.Tx, people *roster.People, b *strings.Builder) (int, error) {
	open, total, err := store.DeskList(ctx, tx.Conn, store.DeskFilter{OpenOnly: true, Limit: 50})
	if err != nil {
		return 0, err
	}
	var long []string
	for _, d := range open {
		if tx.Now.Sub(d.FiledAt) >= deskWait {
			long = append(long, fmt.Sprintf("%s by %s, filed %s", desk.Ref(d.ID), people.Name(d.FiledBy), ago(tx.Now, d.FiledAt)))
		}
	}
	fmt.Fprintf(b, "\n  desk requests open over 3 days: %d of %d open", len(long), total)
	if len(long) > 0 {
		b.WriteString(": " + capJoin(long, 4))
	}
	return len(long), nil
}

// lapsed names principals whose PAT ran out but who were never evicted,
// and one-time codes that lapsed unused.
func lapsed(ctx context.Context, tx *workspace.Tx, b *strings.Builder) error {
	now := store.FormatTime(tx.Now)
	names, err := strList(ctx, tx,
		`SELECT p.name FROM v_principals p JOIN v_credentials c ON c.principal_id = p.id AND c.state = 'active'
		 WHERE p.state = 'active' AND c.lapses_at IS NOT NULL AND c.lapses_at <= ? ORDER BY p.name`, now)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  PATs lapsed, holder not evicted: %s", orNone(capJoin(names, 6)))
	if len(names) > 0 {
		b.WriteString(" · library op=evict who=@<name>")
	}
	gone, err := scalar(ctx, tx.Conn, "count lapsed codes", `SELECT count(*) FROM v_codes WHERE lapses_at <= ?`, now)
	if err != nil {
		return err
	}
	live, err := scalar(ctx, tx.Conn, "count live codes", `SELECT count(*) FROM v_codes WHERE lapses_at > ?`, now)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  one-time codes: %d lapsed unused, %d still live", gone, live)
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
