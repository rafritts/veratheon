package watch

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// logPage is how many calls one page of the trail shows.
const logPage = 20

var logOp = verb.Op{
	Name:    "log",
	Summary: "The audit trail, newest first, 20 calls a page with the exact total. Filters: bot, group, verb, target, outcome, since, until.",
	Args:    append(append([]verb.Arg{}, filterArgs...), argPage),
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		spec, err := readFilter(args)
		if err != nil {
			return verb.Work{}, err
		}
		pg, err := page(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "watch", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return trail(ctx, tx, spec, pg)
		}}, nil
	},
}

func trail(ctx context.Context, tx *workspace.Tx, spec filterSpec, pg int) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	f, ref, err := spec.resolve(ctx, tx, people, "")
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	c := f.cond()
	total, err := scalar(ctx, tx.Conn, "count log rows", `SELECT count(*) FROM v_log`+c.where(), c.args...)
	if err != nil {
		return answer.Answer{}, err
	}
	pages := max(1, int((total+logPage-1)/logPage))
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT at, coalesce(principal_id, ''), verb, op, target, mode, outcome, code, duration_ms, rows_changed, override, missing
		 FROM v_log`+c.where()+` ORDER BY at DESC, rowid DESC LIMIT ? OFFSET ?`,
		append(c.args, logPage, (pg-1)*logPage)...)
	if err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "page log rows", err)
	}
	defer rows.Close()
	var lines []string
	firstBot := ""
	for rows.Next() {
		var at, who, vb, op, target, mode, outcome, code, missing string
		var dur, changed int64
		var override int
		if err := rows.Scan(&at, &who, &vb, &op, &target, &mode, &outcome, &code, &dur, &changed, &override, &missing); err != nil {
			return answer.Answer{}, obs.E(obs.Internal, "read log row", err)
		}
		t, err := store.ParseTime(at)
		if err != nil {
			return answer.Answer{}, err
		}
		if firstBot == "" && who != "" {
			firstBot = people.Name(who)
		}
		lines = append(lines, logLine(t.UTC().Format("01-02 15:04:05"), nameOf(people, who), vb, op, target, mode, outcome, code, dur, changed, override == 1, missing))
	}
	if err := rows.Err(); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "page log rows", err)
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(lines))})

	var b strings.Builder
	fmt.Fprintf(&b, "watch op=log: %s · %s · newest first · page %d of %d", count(total, "call"), f.window(tx.Now), pg, pages)
	if n := f.narrowed(); n != "" {
		b.WriteString("\n  filtered to: " + n)
	}
	if len(lines) == 0 {
		if pg > 1 && total > 0 {
			fmt.Fprintf(&b, "\n  page %d is past the last page", pg)
		} else {
			b.WriteString("\n  no recorded call matches")
		}
	} else {
		fmt.Fprintf(&b, "\n  calls %d–%d of %s (UTC):", (pg-1)*logPage+1, (pg-1)*logPage+len(lines), num(total))
		for _, l := range lines {
			b.WriteString("\n    " + l)
		}
	}
	if f.spec.outcome == "refused" {
		invalid, err := invalidLine(ctx, tx, f)
		if err != nil {
			return answer.Answer{}, err
		}
		if invalid != "" {
			b.WriteString("\n  " + invalid)
		}
	}
	b.WriteString("\n  " + readRowsNote)

	var next []answer.Call
	if pg < pages {
		next = append(next, answer.C("watch", "log", append(f.pairs(), "page", strconv.Itoa(pg+1))...))
	}
	if f.spec.outcome != "refused" {
		next = append(next, answer.C("watch", "refusals", f.pairs()...))
	}
	if f.bot == nil && firstBot != "" {
		next = append(next, answer.C("watch", "bot", "bot", "@"+firstBot))
	}
	if f.spec.target != "" {
		next = append(next, answer.C("watch", "item", "at", f.spec.target))
	}
	next = append(next, answer.C("watch", "stats", f.pairs()...))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

// logLine is one call of the trail on one line.
func logLine(at, who, vb, op, target, mode, outcome, code string, dur, changed int64, override bool, missing string) string {
	call := vb
	if op != "" {
		call += " " + op
	}
	s := fmt.Sprintf("%s  %s  %s", at, answer.Pad(who, 14), answer.Pad(call, 16))
	if target != "" {
		s += answer.Clip(target, 48) + "  "
	}
	switch {
	case outcome == "ok" && mode == store.ModeDryRun:
		s += "dry run"
	case outcome == "ok":
		s += "ok"
	default:
		s += outcome + " (" + code + ")"
	}
	if override {
		s += " · override"
	}
	if changed > 0 {
		s += " · " + count(changed, "row") + " changed"
	}
	s += " · " + ms(dur)
	if missing != "" {
		s += " · missing " + answer.Clip(missing, 60)
	}
	return s
}
