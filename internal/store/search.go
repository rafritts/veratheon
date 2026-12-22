package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// SearchEntry is one indexed item (v_search_entries).
type SearchEntry struct {
	ID      int64
	Kind    string // note, doc, table, pointer, bot, group, comment, desk
	Key     string
	Name    string
	Title   string
	Area    string
	Who     string // principal id
	At      time.Time
	Created time.Time
	Version int
	Extra   string
	Scope   string // a comment's thread, a desk request's filer
	Size    int64
	TextLen int64 // -1 when a doc has no text
}

// Scored is an item or row that matched, with its bm25 score: lower is
// better, as SQLite gives it.
type Scored struct {
	ID    int64
	Score float64
}

// Item columns in the index, for weights and column filters.
const (
	ColName  = "name"
	ColTitle = "title"
	ColBody  = "body"
	ColExtra = "extra"
)

// MatchItems is every item matching an FTS5 expression, with its score:
// name and extra (sources, old paths, columns) count most, then title,
// then body. expr must come from package search.
func MatchItems(ctx context.Context, conn *sql.Conn, expr string) ([]Scored, error) {
	rows, err := conn.QueryContext(ctx, `SELECT rowid, bm25(v_search, 6.0, 4.0, 1.0, 3.0) FROM v_search WHERE v_search MATCH ?`, expr)
	if err != nil {
		return nil, obs.E(obs.Internal, "search items", err)
	}
	defer rows.Close()
	var out []Scored
	for rows.Next() {
		var s Scored
		if err := rows.Scan(&s.ID, &s.Score); err != nil {
			return nil, obs.E(obs.Internal, "read item match", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "search items", err)
	}
	return out, nil
}

// MatchItemIDs is the ids of the items matching expr, in the word index or,
// with names set, the trigram index of names, titles and extras, where expr
// is a quoted string of three or more characters matched anywhere.
func MatchItemIDs(ctx context.Context, conn *sql.Conn, expr string, names bool) (map[int64]bool, error) {
	q := `SELECT rowid FROM v_search WHERE v_search MATCH ?`
	if names {
		q = `SELECT rowid FROM v_search_names WHERE v_search_names MATCH ?`
	}
	rows, err := conn.QueryContext(ctx, q, expr)
	if err != nil {
		return nil, obs.E(obs.Internal, "search items", err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, obs.E(obs.Internal, "read item match", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

const entryColumns = `id, kind, key, name, title, area, who, at, created, version, extra, scope, size, textlen`

func scanEntry(rows *sql.Rows) (SearchEntry, error) {
	var e SearchEntry
	var at, created string
	if err := rows.Scan(&e.ID, &e.Kind, &e.Key, &e.Name, &e.Title, &e.Area, &e.Who, &at, &created, &e.Version, &e.Extra, &e.Scope, &e.Size, &e.TextLen); err != nil {
		return e, obs.E(obs.Internal, "read search entry", err)
	}
	var err error
	if at != "" {
		if e.At, err = entryTime(at); err != nil {
			return e, err
		}
	}
	if created == at {
		e.Created = e.At
	} else if created != "" {
		if e.Created, err = entryTime(created); err != nil {
			return e, err
		}
	}
	return e, nil
}

// entryTime parses a stored time as ParseTime does, by hand for the one
// layout stored: a search of a common word reads every entry, and
// time.Parse was a tenth of it.
func entryTime(s string) (time.Time, error) {
	if len(s) != len(timeLayout) || s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' || s[19] != '.' || s[23] != 'Z' {
		return ParseTime(s)
	}
	num := func(from, to int) (int, bool) {
		n := 0
		for i := from; i < to; i++ {
			c := s[i]
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + int(c-'0')
		}
		return n, true
	}
	var v [7]int
	for i, r := range [7][2]int{{0, 4}, {5, 7}, {8, 10}, {11, 13}, {14, 16}, {17, 19}, {20, 23}} {
		n, ok := num(r[0], r[1])
		if !ok {
			return ParseTime(s)
		}
		v[i] = n
	}
	if v[1] < 1 || v[1] > 12 || v[2] < 1 || v[2] > 31 || v[3] > 23 || v[4] > 59 || v[5] > 59 {
		return ParseTime(s)
	}
	t := time.Date(v[0], time.Month(v[1]), v[2], v[3], v[4], v[5], v[6]*int(time.Millisecond), time.UTC)
	if t.Day() != v[2] {
		return ParseTime(s) // February 30th: as ParseTime refuses it
	}
	return t, nil
}

// SearchEntries reads the entries with these ids.
func SearchEntries(ctx context.Context, conn *sql.Conn, ids []int64) (map[int64]SearchEntry, error) {
	out := make(map[int64]SearchEntry, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	// One query for any number of ids: they go in as one JSON array.
	var b strings.Builder
	b.WriteByte('[')
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(id, 10))
	}
	b.WriteByte(']')
	rows, err := conn.QueryContext(ctx, `SELECT `+entryColumns+` FROM v_search_entries WHERE id IN (SELECT value FROM json_each(?))`, b.String())
	if err != nil {
		return nil, obs.E(obs.Internal, "read search entries", err)
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out[e.ID] = e
	}
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "read search entries", err)
	}
	return out, nil
}

// AllSearchEntries is every entry of one kind, by name, or with kind ""
// every entry in no order: find sorts those itself, and sorting twenty
// thousand entries here costs a search more than reading them.
func AllSearchEntries(ctx context.Context, conn *sql.Conn, kind string) ([]SearchEntry, error) {
	q := `SELECT ` + entryColumns + ` FROM v_search_entries`
	var args []any
	if kind != "" {
		q += ` WHERE kind = ? ORDER BY name`
		args = append(args, kind)
	}
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "list search entries", err)
	}
	defer rows.Close()
	var out []SearchEntry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SearchEntryCounts is how many items of each kind the index holds.
func SearchEntryCounts(ctx context.Context, conn *sql.Conn) (map[string]int, error) {
	rows, err := conn.QueryContext(ctx, `SELECT kind, count(*) FROM v_search_entries GROUP BY kind`)
	if err != nil {
		return nil, obs.E(obs.Internal, "count search entries", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, obs.E(obs.Internal, "count search entries", err)
		}
		out[k] = n
	}
	return out, rows.Err()
}

// Vocabulary tables, for VocabTerms.
const (
	VocabItems = "v_search_vocab"
	VocabRows  = "v_search_rows_vocab"
)

// VocabTerm is a word of the index and how many items or rows hold it.
type VocabTerm struct {
	Term string
	Docs int64
}

// VocabTerms is the words of a vocabulary from from up to (not including)
// to, at most limit of them, for near spellings and the words a prefix
// begins. vocab is VocabItems or VocabRows.
func VocabTerms(ctx context.Context, conn *sql.Conn, vocab, from, to string, limit int) ([]VocabTerm, error) {
	if vocab != VocabItems && vocab != VocabRows {
		return nil, obs.E(obs.Internal, "unknown search vocabulary", nil)
	}
	rows, err := conn.QueryContext(ctx, `SELECT term, doc FROM `+vocab+` WHERE term >= ? AND term < ? LIMIT ?`, from, to, limit)
	if err != nil {
		return nil, obs.E(obs.Internal, "read search vocabulary", err)
	}
	defer rows.Close()
	var out []VocabTerm
	for rows.Next() {
		var t VocabTerm
		if err := rows.Scan(&t.Term, &t.Docs); err != nil {
			return nil, obs.E(obs.Internal, "read search vocabulary", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TableMatches is how many rows of one indexed table matched.
type TableMatches struct {
	TNo int64
	N   int64
}

// MatchRowsByTable counts the rows matching expr in each table, reading
// at most limit matches in all: past it, more is true and the counts are
// a floor.
func MatchRowsByTable(ctx context.Context, conn *sql.Conn, expr string, limit int) ([]TableMatches, bool, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT id >> 40, count(*) FROM (SELECT rowid AS id FROM v_search_rows WHERE v_search_rows MATCH ? LIMIT ?) GROUP BY 1`, expr, limit+1)
	if err != nil {
		return nil, false, obs.E(obs.Internal, "search rows", err)
	}
	defer rows.Close()
	var out []TableMatches
	total := int64(0)
	for rows.Next() {
		var m TableMatches
		if err := rows.Scan(&m.TNo, &m.N); err != nil {
			return nil, false, obs.E(obs.Internal, "read row matches", err)
		}
		total += m.N
		out = append(out, m)
	}
	return out, total > int64(limit), rows.Err()
}

// topRowsPool is how many matching rows of a table TopRowIDs scores for
// one expression. Scoring every match of a word in a large table costs
// more than the whole rest of a search, and short rows score alike; the
// caller puts the rarest words' expressions first, so the pool is cut from
// the rows that hold them.
const topRowsPool = 100

// TopRowIDs is up to n rows of one table: the best of the first
// topRowsPool matching each expression in turn, until there are n.
func TopRowIDs(ctx context.Context, conn *sql.Conn, exprs []string, tno int64, n int) ([]int64, error) {
	var out []int64
	seen := map[int64]bool{}
	for _, expr := range exprs {
		if len(out) >= n {
			break
		}
		rows, err := conn.QueryContext(ctx,
			`SELECT id FROM (SELECT rowid AS id, rank AS r FROM v_search_rows WHERE v_search_rows MATCH ? AND rowid BETWEEN ? AND ? LIMIT ?)
			 ORDER BY r, id LIMIT ?`,
			expr, tno<<tnoShift, (tno+1)<<tnoShift-1, topRowsPool, n)
		if err != nil {
			return nil, obs.E(obs.Internal, "search rows of a table", err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, obs.E(obs.Internal, "read row match", err)
			}
			if !seen[id] && len(out) < n {
				seen[id] = true
				out = append(out, id)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, obs.E(obs.Internal, "search rows of a table", err)
		}
	}
	return out, nil
}

// CountTableRows is how many rows of one table match expr, counting at
// most limit: past it, more is true and the count is a floor.
func CountTableRows(ctx context.Context, conn *sql.Conn, expr string, tno int64, limit int) (int64, bool, error) {
	var n int64
	err := conn.QueryRowContext(ctx,
		`SELECT count(*) FROM (SELECT 1 FROM v_search_rows WHERE v_search_rows MATCH ? AND rowid BETWEEN ? AND ? LIMIT ?)`,
		expr, tno<<tnoShift, (tno+1)<<tnoShift-1, limit+1).Scan(&n)
	if err != nil {
		return 0, false, obs.E(obs.Internal, "count rows of a table", err)
	}
	if n > int64(limit) {
		return int64(limit), true, nil
	}
	return n, false, nil
}

// RowHolds says whether the indexed row id matches expr.
func RowHolds(ctx context.Context, conn *sql.Conn, expr string, id int64) (bool, error) {
	var one int
	err := conn.QueryRowContext(ctx, `SELECT 1 FROM v_search_rows WHERE v_search_rows MATCH ? AND rowid = ?`, expr, id).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, obs.E(obs.Internal, "test row match", err)
	}
	return true, nil
}

// IndexedRow is a row read back for a hit.
type IndexedRow struct {
	Columns []string
	Values  []any
	RowID   int64 // 0 for a row named by its key
	KeyCols []int // positions of the primary key columns; none means rowid
}

// ReadIndexedRow reads the row an id of v_search_rows names, from table.
// ok is false when the row is gone.
func ReadIndexedRow(ctx context.Context, conn *sql.Conn, table string, id int64) (IndexedRow, bool, error) {
	var r IndexedRow
	cols, err := TableColumns(ctx, conn, table)
	if err != nil {
		return r, false, err
	}
	t := rowTable{}
	if err := t.describe(ctx, conn, table); err != nil {
		return r, false, err
	}
	keys, err := conn.QueryContext(ctx, `SELECT cid FROM pragma_table_xinfo(?) WHERE pk > 0 ORDER BY pk`, table)
	if err != nil {
		return r, false, obs.E(obs.Internal, "describe key", err)
	}
	for keys.Next() {
		var c int
		if err := keys.Scan(&c); err != nil {
			keys.Close()
			return r, false, obs.E(obs.Internal, "describe key", err)
		}
		r.KeyCols = append(r.KeyCols, c)
	}
	keys.Close()
	exprs := make([]string, len(cols))
	for i, c := range cols {
		exprs[i] = "+" + sqlquote.Ident(c)
	}
	q := `SELECT ` + strings.Join(exprs, ", ") + ` FROM ` + sqlquote.Ident(table)
	var args []any
	switch {
	case id&mappedBit == 0:
		r.RowID = id & (mappedBit - 1)
		q += ` WHERE rowid = ?`
		args = append(args, r.RowID)
	default:
		var key string
		err := conn.QueryRowContext(ctx, `SELECT row_key FROM v_search_rowkeys WHERE id = ?`, id&(mappedBit-1)).Scan(&key)
		if err == sql.ErrNoRows {
			return r, false, nil
		}
		if err != nil {
			return r, false, obs.E(obs.Internal, "read indexed row key", err)
		}
		where, kargs, ok := keyWhere(t.keyed, t.pk, cols, key)
		if !ok {
			return r, false, nil
		}
		if n, err := strconv.ParseInt(strings.TrimPrefix(key, "rowid:"), 10, 64); err == nil && !t.keyed {
			r.RowID = n
		}
		q += where
		args = kargs
	}
	r.Columns, r.Values = cols, make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range dest {
		dest[i] = &r.Values[i]
	}
	err = conn.QueryRowContext(ctx, q, args...).Scan(dest...)
	if err == sql.ErrNoRows {
		return r, false, nil
	}
	if err != nil {
		return r, false, obs.E(obs.Internal, "read indexed row", err)
	}
	return r, true, nil
}
