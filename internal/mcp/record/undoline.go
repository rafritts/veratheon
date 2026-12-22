package record

import (
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// changeName is how a change is named to a bot: c14.
func changeName(id int64) string { return "c" + strconv.FormatInt(id, 10) }

// parseChange reads change=c14 (or 14).
func parseChange(s string) (int64, bool) {
	s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "c")
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}

// undoable reports whether undo takes back a change of shape of this kind:
// it drops a table or an index the change created. Anything else comes
// back from a retained copy.
func undoable(kind string) bool { return kind == "create_table" || kind == "create_index" }

// librarianOrAbove reports whether the caller may use library ops.
func (s *session) librarianOrAbove() bool {
	switch s.tx.Caller.Rank {
	case store.RankLibrarian, store.RankChiefOfStaff, store.RankHuman:
		return true
	}
	return false
}

// undoLine fills the status block's undo: line for a kept change, and
// returns the change id when record op=undo takes it back.
func (s *session) undoLine(ex *execution, st *answer.Status) string {
	for _, sh := range ex.shapes {
		switch {
		case sh.kind == "drop_table":
			at := store.FormatTime(s.tx.Now)
			recover := answer.C("library", "recover", "table", sh.table, "at", at)
			if s.librarianOrAbove() {
				st.Undo = &recover
				return ""
			}
			st.NoUndo = "a dropped table comes back from the marked copy kept just before this change: the librarian can run " +
				recover.String() + " (ask with desk op=file)"
			return ""
		case !undoable(sh.kind):
			what := strings.ReplaceAll(sh.kind, "_", " ")
			st.NoUndo = "undo takes back rows and a created table, not a change of shape (" + what + " " + sh.table + "); "
			if ex.drops() {
				st.NoUndo += "the human can restore the marked copy kept just before this change"
			} else {
				st.NoUndo += "the shape before is in record op=history table=" + sh.table
			}
			return ""
		}
	}
	var off []string
	for t, on := range ex.history {
		if !on {
			off = append(off, t)
		}
	}
	if len(ex.shapes) == 0 && len(off) == len(ex.history) && len(off) > 0 {
		st.NoUndo = "row history is off for " + strings.Join(off, ", ") + ", so this change cannot be taken back"
		return ""
	}
	undo := answer.C("record", "undo", "change", changeName(ex.changeID))
	st.Undo = &undo
	return changeName(ex.changeID)
}
