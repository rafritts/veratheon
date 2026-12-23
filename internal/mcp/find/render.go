package find

import (
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// rowWidth is the most of one row a row hit shows.
const rowWidth = 170

// label is what a bot passes back for a hit: a path, #table, a pointer,
// @bot, c41, d3.
func label(h hit) string {
	switch {
	case h.rows != nil:
		return "#" + h.rows.table
	case h.e.Kind == kindTable:
		return "#" + h.e.Name
	case h.e.Kind == kindBot || h.e.Kind == kindGroup:
		return "@" + h.e.Name
	}
	return h.e.Name
}

// open is the one call that shows a hit.
func (h shown) open() answer.Call {
	if h.rows != nil {
		return answer.C("record", "sql", "sql", h.rows.sqlCall())
	}
	switch h.e.Kind {
	case kindPointer:
		return answer.C("source", "trace", "item", h.e.Name)
	case kindComment:
		return answer.C("comment", "read", "id", h.e.Name)
	case kindDesk:
		return answer.C("desk", "list")
	case kindIssue:
		return answer.C("issue", "read", "id", strings.TrimPrefix(h.e.Name, "#issues/"))
	case kindItem:
		return answer.C("queue", "read", "id", h.e.Key)
	}
	return answer.LookAt(label(h.hit))
}

// render writes one hit as show= asks: its line; for lines, its best
// passage; for full, its passages and its call. A hit opened by anything
// other than look at=<its ref> carries its call in every mode.
func (res *result) render(b *strings.Builder, n int, h shown) {
	fmt.Fprintf(b, "\n%2d. %s", n, res.headline(h))
	if res.show == showPaths || h.brief {
		if h.rows != nil || res.offbeat(h) {
			b.WriteString("\n    next: " + h.open().String())
		}
		return
	}
	if h.rows != nil {
		for _, row := range h.rows.rows {
			b.WriteString("\n    #" + h.rows.table + "/" + row.key + "  " + rowText(row, h.rows.terms))
		}
	}
	for _, p := range h.passages {
		fmt.Fprintf(b, "\n    L%d: %s", p.Line, p.Marked())
	}
	if h.said != nil {
		fmt.Fprintf(b, "\n    %s (open thread): %s", h.said.thread, h.said.line.Marked())
	}
	if h.extra != "" {
		b.WriteString("\n    " + extraName(h.e.Kind) + ": " + h.extra)
	}
	if h.purpose != "" {
		b.WriteString("\n    purpose: " + h.purpose)
	}
	if res.show == showFull || h.rows != nil || res.offbeat(h) {
		b.WriteString("\n    next: " + h.open().String())
	}
}

// whoDid is what the bot a hit names did: an issue's or a note's bot
// is whoever changed it last, not its opener or creator, and the line says
// so, as a bare name was read as the opener; a table's or pointer's is who
// made it.
func whoDid(kind string) string {
	switch kind {
	case kindTable, kindPointer:
		return "made by"
	case kindComment:
		return "written by"
	case kindDesk:
		return "filed by"
	}
	return "changed by"
}

// offbeat says whether a hit is opened by something other than look.
func (res *result) offbeat(h shown) bool {
	switch h.e.Kind {
	case kindPointer, kindComment, kindDesk, kindIssue, kindItem:
		return true
	}
	return false
}

// headline is a hit's first line: its ref, what it is, and marks; in full
// also who changed it and when.
func (res *result) headline(h shown) string {
	s := res.s
	parts := []string{label(h.hit)}
	if g := h.rows; g != nil {
		n := plural(int(g.n), "row matches", "rows match")
		if g.more {
			n = fmt.Sprintf("%d or more rows match", g.n)
		}
		what := n
		if len(g.columns) > 0 {
			what += " in " + strings.Join(g.columns, ", ")
		}
		if int64(len(g.rows)) < g.n {
			what += fmt.Sprintf(", %d shown; its next: reads the rest", len(g.rows))
		}
		parts = append(parts, what)
	} else {
		if w := res.what(h); w != "" {
			parts = append(parts, w)
		}
		if res.show == showFull && h.e.Who != "" && h.e.Kind != kindBot {
			parts = append(parts, whoDid(h.e.Kind)+" "+s.people.Who(s.tx, h.e.Who)+" "+answer.Ago(s.tx.Now, h.e.At))
		}
		if h.e.Version > 1 {
			parts = append(parts, fmt.Sprintf("v%d", h.e.Version))
		}
	}
	if m := h.stale.mark(); m != "" {
		parts = append(parts, m)
	}
	if h.alike > 0 {
		parts = append(parts, plural(h.alike, "more titled alike", "more titled alike"))
	}
	if h.threads > 0 {
		parts = append(parts, plural(h.threads, "open thread", "open threads"))
	}
	if h.little {
		if h.e.TextLen < 0 {
			parts = append(parts, "no text to search")
		} else {
			parts = append(parts, "little text ("+formatBytes(h.e.TextLen)+" of "+formatBytes(h.e.Size)+"): its words may not be searchable")
		}
	}
	if total := len(res.matches); res.show == showFull && total > 1 && h.covered < total {
		parts = append(parts, fmt.Sprintf("%d of %d words, not %s", h.covered, total, strings.Join(res.missing(h.mask), ", ")))
	}
	return strings.Join(parts, " · ")
}

// what is a hit's kind and title; a note's title alone, as most hits are
// notes.
func (res *result) what(h shown) string {
	e := h.e
	width := titleWidth
	if res.show == showFull {
		width = 80
	}
	quoted := func(kind, title string) string {
		title = strings.TrimSpace(title)
		if res.show != showFull && saidBy(title, e.Name) {
			title = "" // the path already says it
		}
		switch {
		case title == "":
			return kind
		case kind == "":
			return fmt.Sprintf("%q", search.Clip(title, width))
		}
		return kind + " " + fmt.Sprintf("%q", search.Clip(title, width))
	}
	switch h.kind {
	case kindConvention:
		return quoted("Convention", e.Title)
	case kindDoc:
		return quoted("doc", e.Title) + " · " + formatBytes(e.Size)
	case kindPointer: // its title is the system it points into
		return "pointer into " + search.Clip(e.Title, 40)
	case kindBot:
		return quoted(res.botKind(e), e.Title)
	case kindComment:
		if h.on != "" {
			return "comment on " + h.on
		}
		return "comment"
	case kindDesk:
		return quoted("desk request", e.Title)
	case kindIssue:
		return quoted("issue, "+strings.ReplaceAll(e.Scope, "_", " "), e.Title)
	case kindItem:
		return quoted("item in queue "+e.Scope, e.Title)
	case kindNote:
		return quoted("", e.Title)
	}
	return quoted(h.kind, e.Title)
}

// titleWidth is the most of a title a hit's line shows, unless full.
const titleWidth = 60

// saidBy says whether every word of a title is a word of the path shown
// beside it ("route-api request throttling" at
// ops/runbooks/route-api/request-throttling): the title would say it twice.
func saidBy(title, path string) bool {
	words := search.Words(title)
	if len(words) == 0 {
		return false
	}
	in := map[string]bool{}
	for _, w := range search.Words(path) {
		in[search.Key(w)] = true
	}
	for _, w := range words {
		if !in[search.Key(w)] {
			return false
		}
	}
	return true
}

func (res *result) botKind(e store.SearchEntry) string {
	p, ok := res.s.people.ByName(e.Name)
	if !ok {
		return "bot"
	}
	what := "bot"
	switch {
	case p.Kind == store.KindGuest:
		what = "guest"
	case p.Rank == store.RankLibrarian:
		what = "librarian"
	case p.Rank == store.RankChiefOfStaff:
		what = "Chief of Staff"
	}
	if p.Evicted {
		what = "evicted " + what
	}
	return what
}

// missing is the words of the query a mask lacks.
func (res *result) missing(mask uint32) []string {
	var out []string
	for i, m := range res.matches {
		if mask&(1<<i) == 0 {
			out = append(out, m.term.Text)
		}
	}
	return out
}

func extraName(kind string) string {
	switch kind {
	case kindTable:
		return "columns"
	case kindPointer:
		return "address"
	}
	return "sources and old paths"
}

// rowText is a row on one line: the columns holding a match first, the
// matched words between [ and ], then the rest, cut to rowWidth.
func rowText(r shownRow, terms []search.Term) string {
	var first, rest []string
	for _, c := range r.cells {
		if c.val == "" {
			continue
		}
		v := strings.Join(strings.Fields(c.val), " ")
		if c.match {
			if ps := search.Passages(v, terms, 1, 80); len(ps) > 0 {
				v = ps[0].Marked()
			}
			first = append(first, c.col+"="+v)
			continue
		}
		rest = append(rest, c.col+"="+search.Clip(v, 40))
	}
	line := strings.Join(append(first, rest...), " · ")
	if c := search.Clip(line, rowWidth); c != line {
		return c + "…"
	}
	return line
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
