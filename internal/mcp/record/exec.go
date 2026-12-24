package record

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rafritts/veratheon/internal/limits"
	"github.com/rafritts/veratheon/internal/membudget"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlguard"
)

// guarded is a connection with the SQL guard installed. Every query that
// carries any of the bot's text runs through it, inside Begin and End, so
// the authorizer is in force from prepare until the last row is read.
type guarded struct {
	conn  *sql.Conn
	guard *sqlguard.Guard
	wide  *membudget.Hold // memory for rows wider than a stored value, held until unguarded
}

func guard(conn *sql.Conn) (*guarded, func(), error) {
	sg, err := sqlguard.Install(conn)
	if err != nil {
		return nil, nil, err
	}
	g := &guarded{conn: conn, guard: sg}
	return g, func() {
		_ = sqlguard.Remove(conn)
		if g.wide != nil {
			g.wide.Release()
		}
	}, nil
}

// guardReadOnly installs the guard and sets PRAGMA query_only = ON so a
// statement taken for a read can never write even on a write connection.
func guardReadOnly(ctx context.Context, conn *sql.Conn) (*guarded, func(), error) {
	var prev string
	if err := conn.QueryRowContext(ctx, `PRAGMA query_only`).Scan(&prev); err != nil {
		return nil, nil, obs.E(obs.Internal, "read query_only setting", err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA query_only = ON`); err != nil {
		return nil, nil, obs.E(obs.Internal, "set query_only", err)
	}
	g, unguard, err := guard(conn)
	if err != nil {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA query_only = `+prev)
		return nil, nil, err
	}
	return g, func() {
		unguard()
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA query_only = `+prev)
	}, nil
}

// result is what running one query found.
type result struct {
	cols    []string
	types   []string // declared types, "" for an expression
	rows    [][]any  // at most the number asked for
	read    int      // rows read, which is len(rows) unless reading stopped at keep
	more    bool     // there were rows after the last one kept
	eff     sqlguard.Effects
	denial  *sqlguard.Denial
	err     error
	stopped bool // the time limit ran out
}

// What a call holds of a result in memory. Rows past keptBytes are
// counted, not kept, and the answer pages on from the last row kept: it
// is enough for every row of a full page whose values are cut evenly to
// fit an answer. A single row past rowBytes is refused (errRowTooBig): no
// answer could show it. Each kept byte is held several times over while a
// call answers (the copy out of SQLite, the answer's Data, the stored
// answer for replay): 16 MB kept was measured at up to 110 MiB live, so a
// call keeps 4 MB, and the first row whatever its size; a turn's share of the machine's memory (sqlite.TurnBytes) covers what
// that holds. A row wider than a stored value (limits.ValueBytes), which
// only a computed result can be, is held up to seven times over while the
// call answers (a 16 MB row was measured at 66 to 113 MiB live), so the call
// takes wideCopies times its size from the machine's budget as well,
// until the turn ends, or is refused as busy.
const (
	keptBytes  = 4 << 20
	rowBytes   = 16 << 20
	wideCopies = 8
	wideWait   = 5 * time.Second
)

var errRowTooBig = obs.E(obs.TooLarge, "a row of a result is past the most one row may be", nil)

// query runs q under the guard and keeps up to keep rows. It always ends
// the guard's window, also when q fails.
func (g *guarded) query(ctx context.Context, q string, keep int) result {
	return g.scan(ctx, q, keep, keep)
}

// scan runs q under the guard, keeps up to keep rows and goes on reading,
// only to count them, up to upTo rows. The driver interrupts a statement
// on the deadline only while it computes its first row, so the deadline is
// also checked between rows.
func (g *guarded) scan(ctx context.Context, q string, keep, upTo int) result {
	return g.run(ctx, q, keep, upTo, true)
}

// change runs a statement of a change call under the guard, keeping up to
// keep rows of what it returns. Every statement except DDL (CREATE, ALTER,
// DROP) runs with the real catalogue closed; DDL leaves it open for SQLite's
// own schema housekeeping, after prepareCatalogue has refused any DDL that
// names the catalogue itself.
func (g *guarded) change(ctx context.Context, st statement, keep int) result {
	return g.run(ctx, st.exec(), keep, keep, !st.shapes())
}

func (g *guarded) run(ctx context.Context, q string, keep, upTo int, closed bool) result {
	var r result
	kept := 0
	g.guard.Begin()
	if closed {
		g.guard.CloseCatalogue()
	}
	rows, err := g.conn.QueryContext(ctx, q)
	if err == nil {
		r.cols, _ = rows.Columns()
		if ct, cerr := rows.ColumnTypes(); cerr == nil {
			for _, t := range ct {
				r.types = append(r.types, t.DatabaseTypeName())
			}
		}
		for rows.Next() {
			if r.read >= upTo {
				r.more = true
				break
			}
			if err = ctx.Err(); err != nil {
				break
			}
			if r.read >= keep {
				r.read++
				continue
			}
			vals := make([]any, len(r.cols))
			ptrs := make([]any, len(vals))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err = rows.Scan(ptrs...); err != nil {
				break
			}
			size := valuesSize(vals)
			if size > rowBytes {
				err = errRowTooBig
				break
			}
			if size > limits.ValueBytes {
				if g.wide == nil {
					g.wide = membudget.Machine.Hold(ctx, wideWait, "a row wider than 4 MB")
				}
				if err = g.wide.Grow(int64(wideCopies * size)); err != nil {
					break
				}
			}
			if len(r.rows) > 0 && kept+size > keptBytes {
				// Past what a call keeps: this row and the rest are counted.
				keep = r.read
				r.read++
				continue
			}
			r.rows = append(r.rows, vals)
			r.read++
			kept += size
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
	if err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil) {
		r.stopped = true
	}
	return r
}

// count runs a query of ours that returns one integer, under the guard.
func (g *guarded) count(ctx context.Context, q string) (int64, result) {
	r := g.query(ctx, q, 1)
	if r.err != nil || r.denial != nil || len(r.rows) != 1 || len(r.rows[0]) != 1 {
		if r.err == nil && r.denial == nil {
			r.err = obs.E(obs.Internal, "count query returned no row", nil)
		}
		return 0, r
	}
	n, _ := r.rows[0][0].(int64)
	return n, r
}
