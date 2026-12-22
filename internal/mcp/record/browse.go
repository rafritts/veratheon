package record

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Browsing is paging through one table with simple filters and an order:
// the table page a human reads. The query is ours, built only from column
// names checked against the table's real columns, with every value bound,
// and it runs under the caller's guard on the read path like any select.

// Filter ops.
const (
	FilterEq       = "eq"
	FilterNe       = "ne"
	FilterContains = "contains"
	FilterGt       = "gt"
	FilterLt       = "lt"
	FilterGe       = "ge"
	FilterLe       = "le"
	FilterNull     = "null"
	FilterNotNull  = "notnull"
)

var filterSQL = map[string]string{
	FilterEq: " = ?", FilterNe: " <> ?", FilterGt: " > ?", FilterLt: " < ?", FilterGe: " >= ?", FilterLe: " <= ?",
	FilterNull: " IS NULL", FilterNotNull: " IS NOT NULL",
}

// Filter keeps rows whose column compares to Value by Op.
type Filter struct {
	Column, Op, Value string
}

// Browse is one page of a table asked for.
type Browse struct {
	Table         string
	Order         string // a column; "" for the table's own order
	Desc          bool
	Filters       []Filter
	Offset, Limit int
	// ByKey keeps only the row Key names, as a reference names it.
	ByKey bool
	Key   string
}

// Page is one page of rows. Keys[i] names Rows[i] in a reference: its
// one-column key or rowid; nil when the table has neither (a view, or a
// table keyed by several columns without a rowid).
type Page struct {
	Columns []ResultColumn
	Rows    [][]any
	Keys    []any
	Total   int64 // rows the filters match, exactly
}

// BrowseRows reads one page of a table as the caller.
func BrowseRows(ctx context.Context, tx *workspace.Tx, b Browse) (Page, *answer.Refusal, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return Page{}, nil, err
	}
	sh, found, err := ShapeOf(ctx, tx.Conn, b.Table)
	if err != nil {
		return Page{}, nil, err
	}
	if !found {
		return Page{}, &answer.Refusal{Code: obs.NotFound, Why: "There is no table named " + b.Table + "."}, nil
	}
	where, args, ref := filterClause(sh, b.Filters)
	if ref != nil {
		return Page{}, ref, nil
	}
	key, err := keyExpr(ctx, tx.Conn, sh)
	if err != nil {
		return Page{}, nil, err
	}
	if b.ByKey {
		if key == "" {
			return Page{}, &answer.Refusal{Code: obs.NotFound, Why: "Rows of " + b.Table + " have no single key to name one by."}, nil
		}
		if where == "" {
			where = " WHERE "
		} else {
			where += " AND "
		}
		where += key + " = ?"
		args = append(args, b.Key)
	}
	order := ""
	if b.Order != "" {
		if !hasColumn(sh, b.Order) {
			return Page{}, badColumn(b.Table, b.Order), nil
		}
		order = sqlquote.Name(b.Order)
		if b.Desc {
			order += " DESC"
		}
	}
	if key != "" {
		if order != "" {
			order += ", "
		}
		order += key
	}
	if order != "" {
		order = " ORDER BY " + order
	}
	keySel := "NULL"
	if key != "" {
		keySel = key
	}
	from := " FROM " + sqlquote.Name(b.Table) + where

	restore, err := sqlite.Harden(ctx, tx.Conn, false)
	if err != nil {
		return Page{}, nil, err
	}
	defer restore()
	g, unguard, err := guard(tx.Conn, &readOnly{Access: s.access})
	if err != nil {
		return Page{}, nil, err
	}
	defer unguard()
	limited, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()

	var p Page
	cnt := g.bound(limited, "SELECT count(*)"+from, args, 1)
	if ref, err := s.browseFailed(ctx, cnt); ref != nil || err != nil {
		return Page{}, ref, err
	}
	if len(cnt.rows) == 1 {
		p.Total, _ = cnt.rows[0][0].(int64)
	}
	q := "SELECT " + keySel + ", *" + from + order + " LIMIT ? OFFSET ?"
	r := g.bound(limited, q, append(args, b.Limit, b.Offset), b.Limit)
	if ref, err := s.browseFailed(ctx, r); ref != nil || err != nil {
		return Page{}, ref, err
	}
	if len(r.cols) > 0 {
		p.Columns = resultColumns(r.cols[1:], r.types[min(1, len(r.types)):])
	}
	for _, row := range r.rows {
		p.Keys = append(p.Keys, row[0])
		p.Rows = append(p.Rows, row[1:])
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(p.Rows))})
	return p, nil, nil
}

func (s *session) browseFailed(ctx context.Context, r result) (*answer.Refusal, error) {
	switch {
	case r.denial != nil:
		return s.denied(ctx, statement{}, 0, 1, r.denial)
	case r.stopped:
		return timedOut(0, 1), nil
	case r.err != nil:
		return s.failed(ctx, nil, statement{}, 0, 1, r.err)
	}
	return nil, nil
}

// bound runs a query of ours with bound values under the guard, keeping up
// to keep rows.
func (g *guarded) bound(ctx context.Context, q string, args []any, keep int) result {
	var r result
	g.guard.Begin()
	g.guard.CloseCatalogue()
	rows, err := g.conn.QueryContext(ctx, q, args...)
	if err == nil {
		r.cols, _ = rows.Columns()
		if ct, cerr := rows.ColumnTypes(); cerr == nil {
			for _, t := range ct {
				r.types = append(r.types, t.DatabaseTypeName())
			}
		}
		for rows.Next() && len(r.rows) < keep {
			vals := make([]any, len(r.cols))
			ptrs := make([]any, len(vals))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err = rows.Scan(ptrs...); err != nil {
				break
			}
			if valuesSize(vals) > rowBytes {
				err = errRowTooBig
				break
			}
			r.rows = append(r.rows, vals)
		}
		if err == nil {
			err = rows.Err()
		}
		if cerr := rows.Close(); err == nil {
			err = cerr
		}
	}
	r.eff, r.denial = g.guard.End()
	r.err = err
	r.stopped = err != nil && ctx.Err() != nil
	return r
}

func filterClause(sh Shape, fs []Filter) (string, []any, *answer.Refusal) {
	var parts []string
	var args []any
	for _, f := range fs {
		if !hasColumn(sh, f.Column) {
			return "", nil, badColumn(sh.Name, f.Column)
		}
		col := sqlquote.Name(f.Column)
		if f.Op == FilterContains {
			parts = append(parts, "instr(lower(CAST("+col+" AS TEXT)), lower(?)) > 0")
			args = append(args, f.Value)
			continue
		}
		op, ok := filterSQL[f.Op]
		if !ok {
			return "", nil, &answer.Refusal{Code: obs.BadRequest,
				Why: "A filter's op must be one of eq, ne, contains, gt, lt, ge, le, null or notnull."}
		}
		parts = append(parts, col+op)
		if strings.Contains(op, "?") {
			args = append(args, f.Value)
		}
	}
	if len(parts) == 0 {
		return "", nil, nil
	}
	return " WHERE " + strings.Join(parts, " AND "), args, nil
}

// keyExpr is what names a row: the one-column key, rowid, or "" when
// the table has neither.
func keyExpr(ctx context.Context, conn *sql.Conn, sh Shape) (string, error) {
	if sh.RowKey != "" {
		return sqlquote.Name(sh.RowKey), nil
	}
	if sh.View {
		return "", nil
	}
	var text string
	if err := conn.QueryRowContext(ctx, `SELECT coalesce(sql, '') FROM sqlite_schema WHERE name = ?`, sh.Name).Scan(&text); err != nil {
		return "", obs.E(obs.Internal, "read a table's statement", err)
	}
	if strings.Contains(strings.ToUpper(text), "WITHOUT ROWID") {
		return "", nil
	}
	return "rowid", nil
}

func hasColumn(sh Shape, name string) bool {
	for _, c := range sh.Columns {
		if c.Name == name {
			return true
		}
	}
	return false
}

func badColumn(table, col string) *answer.Refusal {
	return &answer.Refusal{Code: obs.BadRequest, Why: "Table " + table + " has no column named " + col + "."}
}
