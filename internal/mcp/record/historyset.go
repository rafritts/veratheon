package record

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// SetHistory is library op=describe table=… history=off|on: the librarian
// turns a table's row history off or back on. The switch is recorded as a
// change of shape, so history shows the gap and a recovery never rebuilds
// across it.
func SetHistory(ctx context.Context, tx *workspace.Tx, table string, on bool) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	exists, err := store.TableExists(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	if !exists || reservedName(table) {
		fix := answer.C("record", "tables")
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NotFound, Fix: &fix, Why: "There is no table named " + table + ". Nothing was changed."}}, nil
	}
	was, err := store.TableHistoryOn(ctx, tx.Conn, table)
	if err != nil {
		return answer.Answer{}, err
	}
	word := map[bool]string{true: "on", false: "off"}
	undo := answer.C("library", "describe", "table", table, "history", word[was])
	st := &answer.Status{Did: "library describe  " + table + " history=" + word[on], Undo: &undo}
	if st.Where, err = s.where(ctx, table); err != nil {
		return answer.Answer{}, err
	}
	if was == on {
		st.Changed = "nothing: row history was already " + word[on]
		st.Checked.Add("row history", word[on])
		return answer.Answer{Status: st}, nil
	}
	area := ""
	if a, ok := s.access.AreaOf(table); ok {
		area = a.Name
	}
	if err := store.SetTableHistory(ctx, tx.Conn, table, area, on, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	if err := store.InsertSchemaChange(ctx, tx.Conn, store.SchemaChange{Table: table, Kind: "history_" + word[on],
		PrincipalID: tx.Caller.ID, RequestID: tx.RequestID, At: tx.Now, Why: tx.Why}); err != nil {
		return answer.Answer{}, err
	}
	tx.MarkOverride()
	tx.Count(obs.Counts{RowsChanged: 1})
	if on {
		st.Changed = "row history of " + table + " is on again from now; changes while it was off are not recorded"
		st.Checked.Add("undo and recovery", "work again for changes from now on; never across the time it was off")
	} else {
		st.Changed = "row history of " + table + " is off: changes to its rows are no longer recorded"
		st.Checked.Add("undo and recovery", "record op=undo and library op=recover cannot take back its row changes from now on")
	}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
	}
	return answer.Answer{Status: st, Next: []answer.Call{answer.C("record", "history", "table", table)}}, nil
}
