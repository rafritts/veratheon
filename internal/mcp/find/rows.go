package find

import (
	"context"
	"fmt"
	"math/bits"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/search"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// rowsShown is how many rows of one table a hit shows.
const rowsShown = 3

// rowGroup is the rows of one table that matched.
type rowGroup struct {
	table string
	tno   int64
	n     int64 // rows matching; a floor when more
	more  bool
	// pick is the rare words that make a row of the table a match, rarest
	// first: a row holding any of them, or, when every word of the query
	// is common among rows (all), a row holding every one.
	pick  []search.Term
	all   bool
	named uint32        // the words the table's name or columns hold
	terms []search.Term // the words the rows shown hold, marked in them
	ids   []int64       // the best rows, best first
	// rows and columns are read for a hit shown: the rows, and the columns
	// that held a match, in table order.
	rows    []shownRow
	columns []string
	// byTerm is, for each word (by its expression), the columns of the rows
	// shown that hold it, so the next: call looks for a word only where it
	// was found.
	byTerm map[string][]string
}

type shownRow struct {
	key   string // as a bot writes it after #table/
	cells []cell
}

type cell struct {
	col, val string
	match    bool
}

// rows is the tables whose rows match, one hit per table, picked as items
// are: a row holding any rare word of the query is a match, and the rows
// holding the rarest come first, so a customer named in one row is found
// beside words that thousands of notes hold. When every word is common
// among rows, a row must hold them all. A word that is the table's name or
// one of its columns ("plan" for a plan column) counts as matched by the
// table. A hit ranks as its best row does.
func (s *searcher) rows(ctx context.Context, ms []match, also string) ([]hit, hidden, []string, error) {
	closed := newHidden()
	if !s.rowsAsked() || len(ms) == 0 {
		return nil, closed, nil, nil
	}
	var rare, held []int
	for i, m := range ms {
		if m.inRows() {
			held = append(held, i)
			if m.rowRare() {
				rare = append(rare, i)
			}
		}
	}
	rarest := func(list []int) {
		sort.SliceStable(list, func(a, b int) bool { return ms[list[a]].rowsDF < ms[list[b]].rowsDF })
	}
	rarest(rare)
	rarest(held)
	conn := s.tx.Conn
	var out []hit
	var tooBig []string
	for _, t := range s.indexed {
		entry := s.tables[t.Name]
		if (s.r.area != "" && entry.Area != s.r.area) || (s.r.table != "" && t.Name != s.r.table) {
			continue
		}
		if t.State == store.RowsTooBig {
			if s.tableReadable(t.Name) {
				tooBig = append(tooBig, t.Name)
			}
			continue
		}
		if len(held) == 0 {
			continue
		}
		g := &rowGroup{table: t.Name, tno: t.TNo}
		shape := search.Words(t.Name + " " + entry.Extra)
		for i, m := range ms {
			if matchesAny(m.term, shape) {
				g.named |= 1 << i
			}
		}
		var pick []int
		for _, i := range rare {
			if ms[i].rowTables[t.TNo] > 0 {
				pick = append(pick, i)
			}
		}
		if len(rare) == 0 {
			// Every word is common among rows: a row holds them all, but
			// for those the table's name or columns already hold.
			g.all = true
			for _, i := range held {
				if g.named&(1<<i) == 0 {
					pick = append(pick, i)
				}
			}
			if len(pick) == 0 {
				pick = held
			}
		}
		if len(pick) == 0 {
			continue
		}
		var pickExprs []string
		var pickMask uint32
		for _, i := range pick {
			g.pick = append(g.pick, ms[i].term)
			pickExprs = append(pickExprs, ms[i].term.Expr())
			pickMask |= 1 << i
		}
		matchExpr := search.Or(pickExprs)
		if g.all {
			matchExpr = search.And(pickExprs)
		}
		var err error
		if len(pick) == 1 && also == "" {
			// Counted by table when the word was matched.
			g.n, g.more = ms[pick[0]].rowTables[t.TNo], ms[pick[0]].rowsMore
		} else if g.n, g.more, err = store.CountTableRows(ctx, conn, matchExpr+also, t.TNo, limits.SearchRowsCounted); err != nil {
			return nil, closed, nil, err
		}
		if g.n == 0 {
			continue
		}
		area := entry.Area
		h := hit{kind: kindRow, area: area, rows: g}
		if s.archived(area) {
			if s.r.current {
				continue
			}
			h.stale.area = area
		}
		if !s.tableReadable(t.Name) {
			// Ranked as the best a row of it could be, for whether a
			// Grant is worth asking for; counted, never read.
			h.mask = g.named | pickMask
			h.rank = s.rank(ms, &h)
			closed.addRows(area, ms, pick, t.TNo, g.n, h.rank)
			continue
		}
		// The rows holding every rare word first, then those holding the
		// rarest, each pool ordered by how many of the rare words a row
		// holds. Common words only order the rows found (below): an OR of
		// one held by half the table made every search of it slow.
		var order []string
		if !g.all && len(pick) > 1 {
			order = append(order, search.And(pickExprs)+also)
			for _, e := range pickExprs {
				order = append(order, search.And([]string{e, matchExpr})+also)
			}
		} else {
			order = append(order, matchExpr+also)
		}
		if g.ids, err = store.TopRowIDs(ctx, conn, order, t.TNo, rowsShown); err != nil {
			return nil, closed, nil, err
		}
		// Every row found holds the picking words when one or all must be
		// held; only the others are asked of each row. (Asking a row of
		// "invoic*" again was most of that search.)
		var sure uint32
		if g.all || len(pick) == 1 {
			sure = pickMask
		}
		masks := make([]uint32, len(g.ids))
		var found uint32
		for k, id := range g.ids {
			masks[k] = g.named | sure
			for _, i := range held {
				if sure&(1<<i) != 0 {
					continue
				}
				ok, err := store.RowHolds(ctx, conn, ms[i].term.Expr(), id)
				if err != nil {
					return nil, closed, nil, err
				}
				if ok {
					masks[k] |= 1 << i
				}
			}
			found |= masks[k]
		}
		weights := make([]float64, len(g.ids))
		for k := range g.ids {
			weights[k] = s.rank(ms, &hit{mask: masks[k], rows: g})
		}
		idx := make([]int, len(g.ids))
		for k := range idx {
			idx[k] = k
		}
		sort.SliceStable(idx, func(a, b int) bool { return weights[idx[a]] > weights[idx[b]] })
		ids := make([]int64, len(idx))
		for k, x := range idx {
			ids[k] = g.ids[x]
		}
		g.ids = ids
		if len(idx) > 0 {
			h.mask = masks[idx[0]]
		}
		for _, i := range held {
			if found&(1<<i) != 0 {
				g.terms = append(g.terms, ms[i].term)
			}
		}
		// A word the table's rows hold counts as found there, whether or
		// not one of the rows shown holds it.
		h.found = found | pickMask
		h.covered = bits.OnesCount32(h.mask)
		h.rank = s.rank(ms, &h)
		out = append(out, h)
	}
	return out, closed, tooBig, nil
}

// rowsAsked says whether the request reaches rows at all. Rows have no
// folder, author, or time of their own that find keeps, so under=,
// author=, since=, before=, changed= and versions= leave them out, and
// the answer says so.
func (s *searcher) rowsAsked() bool {
	r := s.r
	return r.inRows() && r.wants(kindRow) && len(r.under) == 0 && r.author == "" && r.since.IsZero() && r.before.IsZero() &&
		r.changed == "" && r.versions.op == ""
}

func matchesAny(t search.Term, words []string) bool {
	if t.Phrase() {
		return false
	}
	for _, w := range words {
		if t.Matches(w) {
			return true
		}
	}
	return false
}

// fillRows reads the best rows of a table, for a hit shown, and marks the
// columns that hold a match.
func (s *searcher) fillRows(ctx context.Context, g *rowGroup) error {
	matched := map[string]bool{}
	held := map[string]map[string]bool{}
	var order []string
	for _, id := range g.ids {
		row, ok, err := store.ReadIndexedRow(ctx, s.tx.Conn, g.table, id)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if len(order) == 0 {
			order = row.Columns
		}
		sr := shownRow{key: rowKey(row)}
		for i, col := range row.Columns {
			v := valueText(row.Values[i])
			c := cell{col: col, val: v}
			for k, ok := range search.Covered(v, g.terms) {
				c.match = c.match || ok
				if ok {
					e := g.terms[k].Expr()
					if held[e] == nil {
						held[e] = map[string]bool{}
					}
					held[e][col] = true
				}
			}
			if c.match {
				matched[col] = true
			}
			sr.cells = append(sr.cells, c)
		}
		g.rows = append(g.rows, sr)
	}
	// A picking word no row shown holds: the columns of one row that does.
	for _, t := range g.pick {
		e := t.Expr()
		if held[e] != nil {
			continue
		}
		ids, err := store.TopRowIDs(ctx, s.tx.Conn, []string{e}, g.tno, 1)
		if err != nil || len(ids) == 0 {
			if err != nil {
				return err
			}
			continue
		}
		row, ok, err := store.ReadIndexedRow(ctx, s.tx.Conn, g.table, ids[0])
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		for i, col := range row.Columns {
			if search.Covered(valueText(row.Values[i]), []search.Term{t})[0] {
				if held[e] == nil {
					held[e] = map[string]bool{}
				}
				held[e][col] = true
			}
		}
	}
	g.byTerm = map[string][]string{}
	for _, c := range order {
		if matched[c] {
			g.columns = append(g.columns, c)
		}
		for e, cols := range held {
			if cols[c] {
				g.byTerm[e] = append(g.byTerm[e], c)
			}
		}
	}
	return nil
}

// rowKey is how a bot names the row after #table/: its primary key, or
// its rowid.
func rowKey(r store.IndexedRow) string {
	if len(r.KeyCols) == 0 {
		return fmt.Sprint(r.RowID)
	}
	parts := make([]string, len(r.KeyCols))
	for i, c := range r.KeyCols {
		parts[i] = valueText(r.Values[c])
	}
	return strings.Join(parts, ",")
}

func valueText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case []byte:
		return fmt.Sprintf("(%d bytes)", len(x))
	case string:
		return x
	}
	return fmt.Sprint(v)
}

// sqlCall is the record op=sql that lists every matching row: each word
// that picks rows as text in the columns the rows shown hold it in, or in
// every column that held a match for a word no row shown holds. LIKE finds
// a little more than the index (parts of words).
func (g *rowGroup) sqlCall() string {
	cols := g.columns
	if len(cols) == 0 && len(g.rows) > 0 {
		for _, c := range g.rows[0].cells {
			cols = append(cols, c.col)
		}
	}
	var where []string
	seen := map[string]bool{} // customers and customer make one clause
	for _, t := range g.pick {
		pat := likePattern(t)
		var either []string
		in := g.byTerm[t.Expr()]
		if len(in) == 0 {
			in = cols
		}
		for _, c := range in {
			either = append(either, fmt.Sprintf(`%s LIKE '%%%s%%'`, sqlquote.Name(c), pat))
		}
		sort.Strings(either)
		if clause := "(" + strings.Join(either, " OR ") + ")"; !seen[clause] {
			seen[clause] = true
			where = append(where, clause)
		}
	}
	if g.all || len(where) == 1 {
		return fmt.Sprintf(`SELECT * FROM %s WHERE %s LIMIT 50`, sqlquote.Name(g.table), strings.Join(where, " AND "))
	}
	// Any of the rare words; the rows holding the rarest first.
	return fmt.Sprintf(`SELECT * FROM %s WHERE %s ORDER BY %s DESC LIMIT 50`, sqlquote.Name(g.table), strings.Join(where, " OR "), where[0])
}

// likePattern is a term as LIKE text: the start its forms share for a
// word that has others, its words joined by % for a phrase. Terms hold
// only letters and digits.
func likePattern(t search.Term) string {
	if t.Phrase() {
		return strings.Join(t.Words, "%")
	}
	if t.Exact || t.Prefix || len(t.Forms) < 2 {
		return t.Words[0]
	}
	return search.Root(t.Words[0])
}
