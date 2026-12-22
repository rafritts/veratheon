package watch

import (
	"context"
	"database/sql"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// cond is a WHERE clause built from parts joined with AND.
type cond struct {
	parts []string
	args  []any
}

func (c *cond) add(sql string, args ...any) {
	c.parts = append(c.parts, "("+sql+")")
	c.args = append(c.args, args...)
}

// in adds col IN (ids…); an empty list matches nothing.
func (c *cond) in(col string, ids []string) {
	if len(ids) == 0 {
		c.add("0")
		return
	}
	c.parts = append(c.parts, col+" IN ("+strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")+")")
	for _, id := range ids {
		c.args = append(c.args, id)
	}
}

// prefix adds col starts with p, as a range an index can serve: the
// upper bound is p with its last byte raised by one, exact under SQLite's
// binary comparison of text.
func (c *cond) prefix(col, p string) {
	if p == "" {
		return
	}
	hi := p[:len(p)-1] + string([]byte{p[len(p)-1] + 1})
	c.add(col+" >= ? AND "+col+" < ?", p, hi)
}

// with is a copy of c with one more part.
func (c cond) with(sql string, args ...any) cond {
	out := cond{parts: append([]string(nil), c.parts...), args: append([]any(nil), c.args...)}
	out.add(sql, args...)
	return out
}

// where is " WHERE …", or "" with no parts.
func (c cond) where() string {
	if len(c.parts) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(c.parts, " AND ")
}

// scalar runs a query that returns one number.
func scalar(ctx context.Context, conn *sql.Conn, step, q string, args ...any) (int64, error) {
	var n sql.NullInt64
	if err := conn.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return 0, obs.E(obs.Internal, step, err)
	}
	return n.Int64, nil
}
