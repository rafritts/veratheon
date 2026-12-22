package grantcheck

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/refs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// RowVisible reports whether the caller can see the row #table/id now:
// it holds read on the table, the Grant record op=sql would read it under,
// and the row is there. A row the caller may not read and a row that is
// not there give the same answer, so neither says anything about the other.
// It is a preflight: the read stays the fresh fetch.
func RowVisible(ctx context.Context, tx *workspace.Tx, table, id string) (bool, error) {
	if !tx.May(grants.Read, grants.Table(table)) {
		return false, nil
	}
	key, err := refs.RowKey(ctx, tx.Conn, table)
	if err != nil {
		return false, err
	}
	if key == "rowid" {
		// A table with no single key and no rowid: no row of it can be
		// named by #table/key, so none is one the caller can see.
		if has, err := refs.HasRowid(ctx, tx.Conn, table); err != nil || !has {
			return false, err
		}
	}
	return refs.RowExists(ctx, tx.Conn, table, key, id)
}

// RowAbsent is how a row the caller cannot see is worded, whether it is
// not there or not readable: one wording, so nothing leaks.
func RowAbsent(table, key, id string) string {
	return "no row of " + table + " with " + key + " " + id + " that you can read now"
}
