package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// The rows of bot tables in find's index (0120_search.sql). No trigger is
// put on a bot table: record calls IndexRowEdits with the rows a change
// touched, in the step that writes row history, and ReindexTable,
// DropTableIndex or RenameTableIndex after a change of shape. Every route
// that changes a bot table goes through that step; the record tests check
// the index against a rebuild after every call.

// RowEdit is one changed row of a bot table, as the pre-update hook saw it.
type RowEdit struct {
	Table              string
	OldRowID, NewRowID int64 // meaningless in a WITHOUT ROWID table
	Old, New           []any // nil: the row did not exist before, or after
}

// Row index states, as in v_search_tables.
const (
	RowsIndexed = "indexed"
	RowsTooBig  = "too_big"
)

const (
	tnoShift   = 40
	mappedBit  = int64(1) << 39
	searchRows = `v_search_rows`
)

// rowTable is what indexing one table's rows needs to know of it.
type rowTable struct {
	tno     int64
	state   string
	rows    int64
	keyed   bool  // WITHOUT ROWID: rows are named by their key
	pk      []int // positions of the key columns
	skip    bool  // indexed whole in this call: its edits are already in
	changed bool
}

func (t *rowTable) lo() int64 { return t.tno << tnoShift }
func (t *rowTable) hi() int64 { return (t.tno+1)<<tnoShift - 1 }

// IndexRowEdits brings the index in step with rows a change touched. A
// table the index does not know yet is indexed whole.
func IndexRowEdits(ctx context.Context, conn *sql.Conn, edits []RowEdit) error {
	tables := map[string]*rowTable{}
	for _, e := range edits {
		t, ok := tables[e.Table]
		if !ok {
			var err error
			if t, err = openRowTable(ctx, conn, e.Table); err != nil {
				return err
			}
			tables[e.Table] = t
		}
		if t == nil || t.skip || t.state != RowsIndexed {
			continue
		}
		if err := t.edit(ctx, conn, e); err != nil {
			return err
		}
	}
	for _, t := range tables {
		if t == nil || !t.changed {
			continue
		}
		if t.state == RowsIndexed && t.rows > limits.SearchTableRows {
			if err := t.tooBig(ctx, conn); err != nil {
				return err
			}
			continue
		}
		if _, err := conn.ExecContext(ctx, `UPDATE v_search_tables SET rows = ?, state = ? WHERE tno = ?`, t.rows, t.state, t.tno); err != nil {
			return obs.E(obs.Internal, "count indexed rows", err)
		}
	}
	return nil
}

// openRowTable reads what the index has of a table, indexing it whole if
// it has nothing. It returns nil for what is not a table.
func openRowTable(ctx context.Context, conn *sql.Conn, name string) (*rowTable, error) {
	t := &rowTable{}
	err := conn.QueryRowContext(ctx, `SELECT tno, state, rows FROM v_search_tables WHERE name = ?`, name).Scan(&t.tno, &t.state, &t.rows)
	if err == sql.ErrNoRows {
		if err := ReindexTable(ctx, conn, name); err != nil {
			return nil, err
		}
		return &rowTable{skip: true}, nil
	}
	if err != nil {
		return nil, obs.E(obs.Internal, "read indexed table", err)
	}
	if err := t.describe(ctx, conn, name); err != nil {
		return nil, err
	}
	return t, nil
}

// describe reads whether the table has rowids, and its key columns.
func (t *rowTable) describe(ctx context.Context, conn *sql.Conn, name string) error {
	var wr int
	err := conn.QueryRowContext(ctx, `SELECT wr FROM pragma_table_list WHERE schema = 'main' AND name = ?`, name).Scan(&wr)
	if err != nil && err != sql.ErrNoRows {
		return obs.E(obs.Internal, "describe indexed table", err)
	}
	t.keyed = wr == 1
	if !t.keyed {
		return nil
	}
	rows, err := conn.QueryContext(ctx, `SELECT cid, pk FROM pragma_table_xinfo(?) WHERE pk > 0 ORDER BY pk`, name)
	if err != nil {
		return obs.E(obs.Internal, "describe indexed table", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, pk int
		if err := rows.Scan(&cid, &pk); err != nil {
			return obs.E(obs.Internal, "describe indexed table", err)
		}
		t.pk = append(t.pk, cid)
	}
	return rows.Err()
}

func (t *rowTable) edit(ctx context.Context, conn *sql.Conn, e RowEdit) error {
	t.changed = true
	if e.Old != nil {
		id, ok, err := t.id(ctx, conn, e.OldRowID, e.Old, false)
		if err != nil {
			return err
		}
		if ok {
			if _, err := conn.ExecContext(ctx, `DELETE FROM v_search_rows WHERE rowid = ?`, id); err != nil {
				return obs.E(obs.Internal, "unindex row", err)
			}
			if id&mappedBit != 0 {
				if _, err := conn.ExecContext(ctx, `DELETE FROM v_search_rowkeys WHERE id = ?`, id&(mappedBit-1)); err != nil {
					return obs.E(obs.Internal, "unindex row key", err)
				}
			}
			t.rows--
		}
	}
	if e.New != nil {
		id, _, err := t.id(ctx, conn, e.NewRowID, e.New, true)
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO v_search_rows (rowid, text) VALUES (?, ?)`, id, RowText(e.New)); err != nil {
			return obs.E(obs.Internal, "index row", err)
		}
		t.rows++
	}
	return nil
}

// id is a row's rowid in v_search_rows: its own rowid in the table's
// range, or a number kept in v_search_rowkeys for a row named by its key
// or with a rowid out of range. add adds the number when missing.
func (t *rowTable) id(ctx context.Context, conn *sql.Conn, rowid int64, vals []any, add bool) (int64, bool, error) {
	if !t.keyed && rowid >= 0 && rowid < mappedBit {
		return t.lo() | rowid, true, nil
	}
	key := rowKeyText(t.keyed, t.pk, rowid, vals)
	var n int64
	err := conn.QueryRowContext(ctx, `SELECT id FROM v_search_rowkeys WHERE tno = ? AND row_key = ?`, t.tno, key).Scan(&n)
	switch {
	case err == sql.ErrNoRows && add:
		res, err := conn.ExecContext(ctx, `INSERT INTO v_search_rowkeys (tno, row_key) VALUES (?, ?)`, t.tno, key)
		if err != nil {
			return 0, false, obs.E(obs.Internal, "name indexed row", err)
		}
		if n, err = res.LastInsertId(); err != nil {
			return 0, false, obs.E(obs.Internal, "name indexed row", err)
		}
	case err == sql.ErrNoRows:
		return 0, false, nil
	case err != nil:
		return 0, false, obs.E(obs.Internal, "read indexed row key", err)
	}
	return t.lo() | mappedBit | n, true, nil
}

// rowKeyText names a row by its key values, or an out-of-range rowid.
func rowKeyText(keyed bool, pk []int, rowid int64, vals []any) string {
	if !keyed {
		return "rowid:" + strconv.FormatInt(rowid, 10)
	}
	parts := make([]any, len(pk))
	for i, p := range pk {
		if p < len(vals) {
			parts[i] = vals[p]
			if b, ok := vals[p].([]byte); ok {
				parts[i] = map[string]string{"x": hex.EncodeToString(b)}
			}
		}
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (t *rowTable) tooBig(ctx context.Context, conn *sql.Conn) error {
	t.state = RowsTooBig
	if err := clearRowRange(ctx, conn, t.tno); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, `UPDATE v_search_tables SET rows = ?, state = ? WHERE tno = ?`, t.rows, t.state, t.tno)
	if err != nil {
		return obs.E(obs.Internal, "mark table too big to index", err)
	}
	return nil
}

func clearRowRange(ctx context.Context, conn *sql.Conn, tno int64) error {
	t := rowTable{tno: tno}
	if _, err := conn.ExecContext(ctx, `DELETE FROM v_search_rows WHERE rowid BETWEEN ? AND ?`, t.lo(), t.hi()); err != nil {
		return obs.E(obs.Internal, "unindex table rows", err)
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM v_search_rowkeys WHERE tno = ?`, tno); err != nil {
		return obs.E(obs.Internal, "unindex table row keys", err)
	}
	return nil
}

// RowText is what the index holds of a row: its text and numbers, each
// value cut at limits.SearchRowValueBytes and the whole at
// limits.SearchRowBytes. Blobs are left out.
func RowText(vals []any) string {
	var b strings.Builder
	for _, v := range vals {
		var s string
		switch x := v.(type) {
		case string:
			s = clipBytes(x, limits.SearchRowValueBytes)
		case int64:
			s = strconv.FormatInt(x, 10)
		case float64:
			s = strconv.FormatFloat(x, 'g', -1, 64)
		default:
			continue
		}
		if s == "" {
			continue
		}
		if b.Len()+len(s)+1 > limits.SearchRowBytes {
			s = clipBytes(s, limits.SearchRowBytes-b.Len()-1)
			if s != "" {
				b.WriteString(s + "\n")
			}
			break
		}
		b.WriteString(s + "\n")
	}
	return b.String()
}

func clipBytes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// keyWhere is the WHERE clause that reads the row a key text names.
func keyWhere(keyed bool, pk []int, cols []string, key string) (string, []any, bool) {
	if !keyed {
		n, err := strconv.ParseInt(strings.TrimPrefix(key, "rowid:"), 10, 64)
		return ` WHERE rowid = ?`, []any{n}, err == nil
	}
	dec := json.NewDecoder(strings.NewReader(key))
	dec.UseNumber()
	var parts []any
	if err := dec.Decode(&parts); err != nil || len(parts) != len(pk) {
		return "", nil, false
	}
	var where []string
	var args []any
	for i, p := range pk {
		if p >= len(cols) {
			return "", nil, false
		}
		v := parts[i]
		switch x := v.(type) {
		case json.Number:
			if n, err := x.Int64(); err == nil {
				v = n
			} else if f, err := x.Float64(); err == nil {
				v = f
			}
		case map[string]any:
			b, err := hex.DecodeString(fmt.Sprint(x["x"]))
			if err != nil {
				return "", nil, false
			}
			v = b
		}
		where = append(where, sqlquote.Ident(cols[p])+" = ?")
		args = append(args, v)
	}
	return " WHERE " + strings.Join(where, " AND "), args, true
}

// SearchKnows reports whether the index has a record of the table, so that
// a change written to it in batches is not indexed whole by its first
// batch and again row by row by the rest.
func SearchKnows(ctx context.Context, conn *sql.Conn, name string) (bool, error) {
	var n int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_search_tables WHERE name = ?`, name).Scan(&n); err != nil {
		return false, obs.E(obs.Internal, "read indexed table", err)
	}
	return n > 0, nil
}
