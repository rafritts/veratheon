package record

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Rows is what a select run for another verb found.
type Rows struct {
	Cols   []string
	Rows   [][]any // at most the keep asked for
	Total  int64   // rows the select returns
	Tables []string
}

// Select runs one read-only select for another verb (queue op=add
// from_sql=) under the caller's Grants and the guard record op=sql reads
// through, keeping up to keep rows. Anything but a single select, or a
// select the guard or SQLite refuses, comes back as record op=sql's
// refusal for it.
func Select(ctx context.Context, tx *workspace.Tx, text string, keep int) (Rows, *answer.Refusal, error) {
	if len(text) > sqlite.MaxStatementBytes {
		return Rows{}, nil, obs.E(obs.TooLarge, "select is over 1 MB", nil)
	}
	p := plan{text: text, stmts: split(text), read: true, rows: keep, expect: -1}
	if len(p.stmts) != 1 || !p.stmts[0].reads() || !countable(p.stmts[0]) {
		fix := answer.C("record", "sql", "sql", "SELECT id, … FROM … WHERE …")
		return Rows{}, &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: "from_sql= takes one SELECT, which only reads. Nothing was added."}, nil
	}
	s, err := newSession(ctx, tx)
	if err != nil {
		return Rows{}, nil, err
	}
	if _, ref, err := s.withCatalogue(ctx, tx.Conn, &p); err != nil || ref != nil {
		return Rows{}, ref, err
	}
	restore, err := sqlite.Harden(ctx, tx.Conn, false)
	if err != nil {
		return Rows{}, nil, err
	}
	defer restore()
	ro := &readOnly{Access: s.access}
	g, unguard, err := guard(tx.Conn, ro)
	if err != nil {
		return Rows{}, nil, err
	}
	defer unguard()
	limited, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	st := p.stmts[0]
	sel, r := selectRows(limited, g, st, keep)
	switch {
	case r.denial != nil && ro.tried:
		return Rows{}, misread(ctx, 0, 1), nil
	case r.denial != nil:
		ref, err := s.denied(ctx, st, 0, 1, r.denial)
		return Rows{}, ref, err
	case r.stopped:
		return Rows{}, timedOut(0, 1), nil
	case r.err != nil:
		ref, err := s.failed(ctx, &p, st, 0, 1, r.err)
		return Rows{}, ref, err
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(sel.rows))})
	return Rows{Cols: sel.cols, Rows: sel.rows, Total: sel.total, Tables: sel.reads}, nil, nil
}

// Cell is a value of a selected row as text: "" for NULL.
func Cell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(x)
	case string:
		return x
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
