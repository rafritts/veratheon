package record

import (
	"context"
	"database/sql"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// indexSearch keeps find's index of rows in step with a kept change. It
// runs in keepChange, the one step every route that changes a bot table
// passes through (op=sql, a file, a load, an undo, every recovery), with
// the rows the pre-update hook saw, whatever the table's row history
// setting.
//
// Rows are indexed one by one, except in a table whose shape changed in
// the call: one made, dropped, or altered in its columns is indexed whole
// once the call is done, which also covers rows written with no hook (a
// recovered copy). A table only renamed carries its rows to the new name.
func indexSearch(ctx context.Context, conn *sql.Conn, ex *execution) error {
	whole := map[string]bool{}
	var order []string
	mark := func(name string) {
		if !whole[name] {
			whole[name] = true
			order = append(order, name)
		}
	}
	var renames [][2]string
	var refresh []string
	for _, sh := range ex.shapes {
		switch sh.kind {
		case "rename_table":
			renames = append(renames, [2]string{sh.table, sh.renamedTo})
		case "create_table", "drop_table", "create_view", "drop_view":
			mark(sh.table)
		case "alter_table":
			if sh.before == nil || sh.after == nil || len(sh.before.columns) != len(sh.after.columns) {
				mark(sh.table)
			} else {
				refresh = append(refresh, sh.table) // a column renamed: the values are as they were
			}
		}
	}
	// A rename in a call that also writes rows of either name, or changes
	// either's shape otherwise, is indexed whole under both names.
	edited := map[string]bool{}
	for _, t := range ex.changes.Tables() {
		edited[t] = true
	}
	var carry [][2]string
	for _, r := range renames {
		if edited[r[0]] || edited[r[1]] || whole[r[0]] || whole[r[1]] {
			mark(r[0])
			mark(r[1])
			continue
		}
		carry = append(carry, r)
	}
	// A table the index does not know yet is indexed whole, once.
	for _, t := range ex.changes.Tables() {
		if whole[t] {
			continue
		}
		known, err := store.SearchKnows(ctx, conn, t)
		if err != nil {
			return err
		}
		if !known {
			mark(t)
		}
	}
	// Indexed in batches as the log is read, so a large change is never
	// held whole.
	edits := make([]store.RowEdit, 0, historyBatch)
	held := 0
	err := ex.changes.Each(func(ch rowChange) error {
		if whole[ch.table] {
			return nil
		}
		e := store.RowEdit{Table: ch.table, Old: ch.old, New: ch.new}
		switch ch.op {
		case opInsert:
			e.NewRowID = ch.rowid
		case opUpdate:
			e.OldRowID, e.NewRowID = ch.rowid, ch.newRowID
		default:
			e.OldRowID = ch.rowid
		}
		edits = append(edits, e)
		if held += valuesSize(e.Old) + valuesSize(e.New); len(edits) < historyBatch && held < historyBatchBytes {
			return nil
		}
		err := store.IndexRowEdits(ctx, conn, edits)
		edits, held = edits[:0], 0
		return err
	})
	if err != nil {
		return err
	}
	if err := store.IndexRowEdits(ctx, conn, edits); err != nil {
		return err
	}
	for _, r := range carry {
		if err := store.RenameTableIndex(ctx, conn, r[0], r[1]); err != nil {
			return err
		}
	}
	for _, name := range order {
		if err := store.ReindexTable(ctx, conn, name); err != nil {
			return err
		}
	}
	for _, name := range refresh {
		if whole[name] {
			continue
		}
		if err := store.RefreshTableItem(ctx, conn, name); err != nil {
			return err
		}
	}
	return nil
}
