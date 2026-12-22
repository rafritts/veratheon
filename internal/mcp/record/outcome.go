package record

import (
	"encoding/json"
	"math"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// Outcome is what a call of op=sql did, as the Data of its answer, for a
// door that shows it as a page: the human's SQL box and table pages. The
// door runs the op exactly as a bot's call runs, so the two never differ.
//
// An answer of the write path is stored for replay, so there Rows are at
// most the rows its body shows, and Total says how many there were: a
// stored answer grows by no more than its own body's rows.
type Outcome struct {
	// Kind is rows (a read), changed (kept), preview (a risky change that
	// needs Confirm), dry_run, or mismatch (expect_rows did not match).
	Kind    string
	Columns []ResultColumn      `json:",omitempty"`
	Rows    [][]json.RawMessage `json:",omitempty"` // the rows shown, each value as JSONValue gives it
	Total   int64               `json:",omitempty"` // the exact number of rows the last statement returns
	AtLeast bool                `json:",omitempty"` // Total is a lower bound
	Reads   []string            `json:",omitempty"`
	Tables  []TableChange       `json:",omitempty"`
	Shapes  []string            `json:",omitempty"` // each change of shape in one plain line
	Risky   []string            `json:",omitempty"` // why the change needs confirming
	Confirm string              `json:",omitempty"` // the code a preview gave
	Copy    bool                `json:",omitempty"` // a marked copy of the file is (or would be) kept first
	Kept
}

// Kept is what a kept change says to a door: the change record op=undo
// takes back. It is the Data of op=undo, and part of op=sql's Outcome.
type Kept struct {
	Undo string `json:",omitempty"` // the change id, c14; "" when undo cannot take it back
}

// ResultColumn is one column of a result and its declared type.
type ResultColumn struct {
	Name string
	Type string
}

// TableChange is what a call did to one table.
type TableChange struct {
	Table                      string
	Inserted, Updated, Deleted int
	RowsAfter                  int64 // -1 when the table no longer exists
}

func resultColumns(cols, types []string) []ResultColumn {
	out := make([]ResultColumn, len(cols))
	for i, c := range cols {
		out[i].Name = c
		if i < len(types) {
			out[i].Type = types[i]
		}
	}
	return out
}

// resultRows encodes rows as a door shows them. Each value is encoded
// here, not as part of the answer, so an integer keeps every digit when
// the door decodes the Data. JSON has no infinity, which SQLite's REAL
// can hold: it goes as text, so a bot's read never fails on it.
func resultRows(rows [][]any) ([][]json.RawMessage, error) {
	out := make([][]json.RawMessage, len(rows))
	for i, r := range rows {
		out[i] = make([]json.RawMessage, len(r))
		for j, v := range r {
			v = jsonValue(v)
			if f, ok := v.(float64); ok && (math.IsInf(f, 0) || math.IsNaN(f)) {
				v = strconv.FormatFloat(f, 'g', -1, 64)
			}
			b, err := json.Marshal(v)
			if err != nil {
				return nil, obs.E(obs.Internal, "encode a result value", err)
			}
			out[i][j] = b
		}
	}
	return out, nil
}

// readOutcome is what a read returned.
func readOutcome(sel selected) (Outcome, error) {
	rows, err := resultRows(sel.rows)
	return Outcome{Kind: "rows", Columns: resultColumns(sel.cols, sel.types), Rows: rows,
		Total: sel.total, AtLeast: sel.atLeast, Reads: sel.reads}, err
}

func tableOutcomes(tables []tableChanges) []TableChange {
	out := make([]TableChange, len(tables))
	for i, t := range tables {
		out[i] = TableChange{Table: t.table, Inserted: t.inserted, Updated: t.updated, Deleted: t.deleted, RowsAfter: t.rowsAfter}
	}
	return out
}

// changeOutcome is a change kept, previewed, rolled back or not applied.
// undo is the change id of a kept change. A kept change carries no rows
// here: changeAnswer adds the ones its body shows.
func changeOutcome(kind string, ex *execution, tables []tableChanges, risky []string, code, undo string) (Outcome, error) {
	o := Outcome{Kind: kind, Risky: risky, Confirm: code, Copy: ex.drops(), Tables: tableOutcomes(tables),
		Reads: keys(ex.reads), Kept: Kept{Undo: undo}}
	for _, sh := range ex.shapes {
		o.Shapes = append(o.Shapes, shapeLine(sh))
	}
	if len(ex.last.cols) > 0 {
		o.Columns = resultColumns(ex.last.cols, ex.last.types)
		o.Total, o.AtLeast = int64(ex.last.read), ex.last.more
	}
	if len(ex.last.cols) > 0 && kind != "changed" {
		var err error
		if o.Rows, err = resultRows(ex.last.rows); err != nil {
			return Outcome{}, err
		}
	}
	return o, nil
}
