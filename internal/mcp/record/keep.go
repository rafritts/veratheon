package record

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/checkout"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// keep writes what a kept change leaves behind, in the same transaction as
// the change: the statement text into v_sql_writes, whose id names the
// change, the changed rows into v_row_changes (except for tables whose row
// history is off) and into find's index, the changes of shape into v_schema_changes, the
// registry of tables and their custody, declarations of Rules broken on
// purpose, and the spent confirmation code. A drop asks the checkout for a
// marked copy of the file as it was.
func (r *records) keep(ctx context.Context, s *session, p plan, ex *execution) error {
	kind, text := store.ChangeSQL, p.text
	if p.file != "" {
		kind = store.ChangeFile
		text = fileStatement(p.file, len(ex.ran), ex.skipped)
	}
	if err := s.keepChange(ctx, ex, change{kind: kind, statement: text, op: "sql"}); err != nil {
		return err
	}
	if ex.confirmed {
		if _, err := store.SpendConfirmation(ctx, s.tx.Conn, codeHash(p.confirm), s.tx.Caller.ID, s.tx.Now, 2*ConfirmLasts); err != nil {
			return err
		}
	}
	return nil
}

// What is written at once: history rows, find's index edits.
const (
	historyBatch      = 256
	historyBatchBytes = 1 << 20
)

// change says what kind of change is being kept, for v_sql_writes.
type change struct {
	kind      string
	statement string
	op        string // the record op, for declarations
	undoes    int64
}

// keepChange records a change made through any route: op=sql, a file, a
// load, an undo, a recovery.
func (s *session) keepChange(ctx context.Context, ex *execution, c change) error {
	tx := s.tx
	conn := tx.Conn
	me, rid := tx.Caller.ID, tx.RequestID
	var shapes []string
	for _, sh := range ex.shapes {
		shapes = append(shapes, sh.kind+" "+sh.table)
	}
	id, err := store.InsertSQLWrite(ctx, conn, store.SQLWrite{
		PrincipalID: me, RequestID: rid, At: tx.Now, Statement: c.statement,
		Reads: keys(ex.reads), Writes: keys(ex.writes), Shapes: shapes,
		RowsChanged: ex.rowsChanged(), Duration: ex.took, Kind: c.kind, Undoes: c.undoes, Why: tx.Why,
	})
	if err != nil {
		return err
	}
	ex.changeID = id
	ex.history = map[string]bool{}
	base := store.RowChange{At: tx.Now, ChangeID: id}
	for _, t := range ex.changes.Tables() {
		if ex.history[t], err = store.TableHistoryOn(ctx, conn, t); err != nil {
			return err
		}
	}
	// Written in batches as the log is read, so a large change is never
	// held whole.
	rows := make([]store.RowChange, 0, historyBatch)
	held := 0
	err = ex.changes.Each(func(ch rowChange) error {
		if !ex.history[ch.table] {
			return nil
		}
		r := ch.record(me, rid, base)
		rows = append(rows, r)
		if held += len(r.Old) + len(r.New); len(rows) < historyBatch && held < historyBatchBytes {
			return nil
		}
		err := store.InsertRowChanges(ctx, conn, rows)
		rows, held = rows[:0], 0
		return err
	})
	if err != nil {
		return err
	}
	if err := store.InsertRowChanges(ctx, conn, rows); err != nil {
		return err
	}
	marked := ex.drops()
	for _, sh := range ex.shapes {
		rec := store.SchemaChange{Table: sh.table, Kind: sh.kind, RenamedTo: sh.renamedTo,
			MarkedCopy: marked, PrincipalID: me, RequestID: rid, At: tx.Now, ChangeID: id, Why: tx.Why}
		if sh.before != nil {
			rec.Before = sh.before.text()
		}
		if sh.after != nil {
			rec.After = sh.after.text()
		}
		if err := s.register(ctx, sh); err != nil {
			return err
		}
		if err := store.InsertSchemaChange(ctx, conn, rec); err != nil {
			return err
		}
	}
	if err := indexSearch(ctx, conn, ex); err != nil {
		return err
	}
	if err := ex.rules.declareRecorded(ctx, s, c.op, id); err != nil {
		return err
	}
	if marked {
		checkout.KeepMarkedCopy(ctx)
	}
	s.overrides(ctx, grants.Read, keys(ex.reads))
	s.overrides(ctx, grants.Write, keys(ex.writes))
	tx.Count(obs.Counts{RowsChanged: int64(ex.rowsChanged()), RowsReturned: int64(len(ex.last.rows))})
	return nil
}

// fileStatement is what v_sql_writes keeps for a SQL file: not its text,
// which can be of any size, but where it came from.
func fileStatement(id string, n, skipped int) string {
	s := "file " + id + ": " + plural(n, "statement")
	if skipped > 0 {
		s += " (" + plural(skipped, "BEGIN or COMMIT") + " skipped)"
	}
	return s
}

// register keeps v_tables and custody in step with the shape: a new table
// is recorded under its area with its creator as custodian, a dropped one
// is forgotten, a renamed one carries its record across.
func (s *session) register(ctx context.Context, sh shapeChange) error {
	conn, tx := s.tx.Conn, s.tx
	area := func(name string) string {
		if a, ok := s.access.AreaOf(name); ok {
			return a.Name
		}
		return ""
	}
	switch sh.kind {
	case "create_table", "create_view":
		return store.RegisterTable(ctx, conn, store.TableRecord{Name: sh.table, Area: area(sh.table), CreatedBy: tx.Caller.ID, CreatedAt: tx.Now})
	case "drop_table", "drop_view":
		return store.ForgetTable(ctx, conn, sh.table)
	case "rename_table":
		if err := store.RenameTable(ctx, conn, sh.table, sh.renamedTo, area(sh.renamedTo)); err != nil {
			return err
		}
		_, err := note.RewriteTableReferences(ctx, tx, sh.table, sh.renamedTo)
		return err
	}
	return nil
}
