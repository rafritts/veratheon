package record

import (
	"context"
	"fmt"
	"strings"
)

// The profile of a large result: for each column its range, how many
// distinct values it holds, how many are empty, and its most common
// values. It is computed in SQL, over the bot's own statement and under
// the same guard, and capped in cost: at most profileColumns columns, over
// at most profileSample rows, inside the call's time limit. A profile cut
// short says so.
const (
	profileColumns = 12
	profileSample  = 100000
	topValues      = 3
)

type colProfile struct {
	name             string
	nonNull, nulls   int64
	distinct         int64
	min, max         any
	top              []valueCount
	skippedTop, done bool
}

type valueCount struct {
	v any
	n int64
}

type profile struct {
	cols    []colProfile
	over    int64  // rows profiled
	sampled bool   // over is the first profileSample rows, not all
	note    string // why the profile is partial, if it is
	omitted int    // columns left out
}

// profileRows profiles sel when it shows fewer rows than the query returns.
func profileRows(ctx context.Context, g *guarded, sel *selected) {
	if int64(len(sel.rows)) >= sel.total && !sel.atLeast || len(sel.cols) == 0 {
		return
	}
	if !countable(sel.st) || sel.atLeast {
		sel.prof.note = "no profile for a PRAGMA"
		return
	}
	// The columns are renamed c0, c1, … by putting the statement under a
	// first, empty member of a compound select, whose names a compound
	// takes, so columns with the same name stay apart.
	names := make([]string, len(sel.cols))
	nulls := make([]string, len(sel.cols))
	for i := range names {
		names[i] = fmt.Sprintf("c%d", i)
		nulls[i] = "NULL AS " + names[i]
	}
	src := "(SELECT " + strings.Join(nulls, ", ") + " WHERE 0 UNION ALL SELECT * FROM (\n" + sel.st.exec() + "\n))"
	p := &sel.prof
	p.over = sel.total
	if sel.total > profileSample {
		src = fmt.Sprintf("(SELECT * FROM %s LIMIT %d)", src, profileSample)
		p.over, p.sampled = profileSample, true
	}
	n := min(len(sel.cols), profileColumns)
	p.omitted = len(sel.cols) - n
	var agg []string
	for i := 0; i < n; i++ {
		c := names[i]
		agg = append(agg, fmt.Sprintf("count(%s), count(DISTINCT %s), min(%s), max(%s)", c, c, c, c))
	}
	r := g.query(ctx, "SELECT "+strings.Join(agg, ", ")+" FROM "+src, 1)
	if r.err != nil || r.denial != nil || len(r.rows) != 1 {
		p.note = "profile not available: " + whyNot(r)
		return
	}
	row := r.rows[0]
	for i := 0; i < n; i++ {
		cp := colProfile{name: sel.cols[i]}
		cp.nonNull, _ = row[4*i].(int64)
		cp.distinct, _ = row[4*i+1].(int64)
		cp.min, cp.max = row[4*i+2], row[4*i+3]
		cp.nulls = p.over - cp.nonNull
		p.cols = append(p.cols, cp)
	}
	for i := range p.cols {
		cp := &p.cols[i]
		if cp.distinct <= 1 || cp.distinct == cp.nonNull {
			continue
		}
		q := fmt.Sprintf("SELECT %s, count(*) FROM %s WHERE %s IS NOT NULL GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT %d",
			names[i], src, names[i], topValues)
		r := g.query(ctx, q, topValues)
		if r.err != nil || r.denial != nil {
			p.note = "most common values cut short: " + whyNot(r)
			return
		}
		for _, row := range r.rows {
			k, _ := row[1].(int64)
			cp.top = append(cp.top, valueCount{row[0], k})
		}
	}
}

func whyNot(r result) string {
	switch {
	case r.stopped:
		return "the time limit ran out"
	case r.denial != nil:
		return "the check refused it"
	}
	return "SQLite could not compute it"
}

// render is the profile as lines, one per column.
func (p profile) render() string {
	if len(p.cols) == 0 && p.note == "" {
		return ""
	}
	if len(p.cols) == 0 {
		return "(" + p.note + ")"
	}
	var b strings.Builder
	// The profile is over the rows the statement selects, its where and
	// all, not the table: the head says so, since only some are shown.
	head := "profile of all " + count(p.over) + " rows this query selects, not only those shown"
	if p.sampled {
		head = "profile of the first " + count(p.over) + " rows this query selects"
	}
	b.WriteString(head + ":")
	width := 0
	for _, c := range p.cols {
		width = max(width, min(len(c.name), 24))
	}
	for _, c := range p.cols {
		name, _ := shorten(c.name, 24)
		b.WriteString("\n  " + name + strings.Repeat(" ", width-len([]rune(name))+2))
		var parts []string
		if c.nonNull == 0 {
			parts = append(parts, "all empty")
		} else {
			if _, blob := c.min.([]byte); !blob {
				lo, hi := literal(c.min, 20), literal(c.max, 20)
				if lo == hi {
					parts = append(parts, "always "+lo)
				} else {
					parts = append(parts, lo+" to "+hi)
				}
			}
			parts = append(parts, count(c.distinct)+" distinct")
			if c.nulls > 0 {
				parts = append(parts, count(c.nulls)+" empty")
			}
			if len(c.top) > 0 {
				var tops []string
				for _, t := range c.top {
					tops = append(tops, literal(t.v, 20)+" ×"+count(t.n))
				}
				parts = append(parts, "most common "+strings.Join(tops, ", "))
			}
		}
		b.WriteString(strings.Join(parts, " · "))
	}
	if p.omitted > 0 {
		b.WriteString("\n  (" + plural(p.omitted, "more column") + " not profiled)")
	}
	if p.note != "" {
		b.WriteString("\n  (" + p.note + ")")
	}
	return b.String()
}
