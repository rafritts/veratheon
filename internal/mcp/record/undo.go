package record

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// maxListed is how many rows an undo names, put back or left alone.
const maxListed = 8

func (r *records) undoOp() verb.Op {
	return verb.Op{
		Name: "undo",
		Summary: "Take back your last change to a table, or change=<id> from record op=history: rows go back to what they were, " +
			"and a table the change created is dropped. Rows changed since are left alone and listed. The librarian and above undo anyone's change.",
		Mutates: true,
		Example: []string{"table", "general_leads", "request_id", "u1"},
		Args: []verb.Arg{
			{Name: "table", Type: verb.String, Summary: "The table whose last change by you to take back."},
			{Name: "change", Type: verb.String, Summary: "A change id from record op=history, such as c14."},
			declareArg,
		},
		Build: func(args verb.Args) (verb.Work, error) {
			table, err := args.String("table")
			if err != nil {
				return verb.Work{}, err
			}
			cs, err := args.String("change")
			if err != nil {
				return verb.Work{}, err
			}
			var id int64
			if strings.TrimSpace(cs) != "" {
				var ok bool
				if id, ok = parseChange(cs); !ok {
					return verb.Work{}, obs.E(obs.BadRequest, "argument change must be a change id such as c14", nil)
				}
			} else if strings.TrimSpace(table) == "" {
				return verb.Work{}, obs.E(obs.BadRequest, "argument table or change is required", nil)
			}
			declare, err := declareFrom(args)
			if err != nil {
				return verb.Work{}, err
			}
			target := table
			if id > 0 {
				target = changeName(id)
			}
			return verb.Work{Target: target, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				return runUndo(ctx, tx, strings.TrimSpace(table), id, declare)
			}}, nil
		},
	}
}

func runUndo(ctx context.Context, tx *workspace.Tx, table string, id int64, declare string) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	c, ref, err := s.findChange(ctx, table, id)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	if c.PrincipalID != tx.Caller.ID && !s.librarianOrAbove() {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.RankRequired, Missing: "rank librarian or above, to undo another bot's change",
			Why: fmt.Sprintf("Change %s was made by %s. A bot takes back its own changes; the librarian and above take back anyone's. Nothing was changed.",
				changeName(c.ID), s.name(ctx, c.PrincipalID))}}, nil
	}
	give, err := holdHistory(ctx, func() (int64, error) { return store.HistoryBytesOfChange(ctx, tx.Conn, c.ID) })
	if obs.CodeOf(err) == obs.TooLarge {
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.TooLarge,
			Why: "Change " + changeName(c.ID) + " recorded more row history than one machine can hold to take it back. " + historyTooLarge}}, nil
	}
	if err != nil {
		return answer.Answer{}, err
	}
	defer give()
	u, err := s.planUndo(ctx, c)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(u.steps) == 0 && len(u.drops) == 0 {
		return u.nothing(ctx, s), nil
	}
	if tx.RequestID == "" && !tx.DryRun {
		// Sent twice without one, an undo would take itself back.
		fix := answer.C("record", "undo", "change", changeName(c.ID), "request_id", newRequestID())
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: RequestIDRule + " Nothing was changed."}}, nil
	}
	return s.applyUndo(ctx, u, declare)
}

// findChange is the change named, or the caller's last change to table.
func (s *session) findChange(ctx context.Context, table string, id int64) (store.Change, *answer.Refusal, error) {
	conn := s.tx.Conn
	if id > 0 {
		c, found, err := store.ChangeByID(ctx, conn, id)
		if err != nil || found {
			return c, nil, err
		}
		return c, &answer.Refusal{Code: obs.NotFound,
			Why: "There is no change " + changeName(id) + " (history is kept 90 days). Nothing was changed."}, nil
	}
	c, found, err := store.LastChangeTo(ctx, conn, table, s.tx.Caller.ID)
	if err != nil || found {
		return c, nil, err
	}
	fix := answer.C("record", "history", "table", table)
	return c, &answer.Refusal{Code: obs.NotFound, Fix: &fix,
		Why: "You have made no change to " + table + " in the last 90 days, so there is nothing of yours to take back. Nothing was changed."}, nil
}

// undoPlan is everything an undo will do and leave.
type undoPlan struct {
	change  store.Change
	steps   []step
	drops   []string // tables (and indexes) the change created, to drop
	dropSQL []string
	left    []movedOn
	notes   []string // what undo does not take back, said plainly
}

func (s *session) planUndo(ctx context.Context, c store.Change) (undoPlan, error) {
	conn := s.tx.Conn
	u := undoPlan{change: c}
	shapes, err := store.ShapeChangesOfChange(ctx, conn, c.ID)
	if err != nil {
		return u, err
	}
	dropping := map[string]bool{}
	for _, sh := range shapes {
		switch {
		case sh.Kind == "create_table" || sh.Kind == "create_index":
			later, err := store.ChangedSince(ctx, conn, sh.Table, c.ID)
			if err != nil {
				return u, err
			}
			exists, err := store.TableExists(ctx, conn, sh.Table)
			if err != nil {
				return u, err
			}
			if sh.Kind == "create_index" {
				exists, err = indexExists(ctx, s, sh.Table)
				if err != nil {
					return u, err
				}
			}
			switch {
			case !exists:
				u.notes = append(u.notes, sh.Table+" is already gone")
			case later:
				u.notes = append(u.notes, sh.Table+" was not dropped: it has changed since (record op=history table="+sh.Table+")")
			default:
				dropping[sh.Table] = true
				u.drops = append(u.drops, sh.Table)
				word := "TABLE"
				if sh.Kind == "create_index" {
					word = "INDEX"
				}
				u.dropSQL = append(u.dropSQL, "DROP "+word+" "+sqlquote.Name(sh.Table))
			}
		case sh.Kind == "drop_table":
			u.notes = append(u.notes, "the drop of "+sh.Table+" is taken back from the marked copy kept before it: library op=recover table="+
				sh.Table+" at="+store.FormatTime(sh.At)+" (the librarian and above)")
		default:
			u.notes = append(u.notes, "the "+strings.ReplaceAll(sh.Kind, "_", " ")+" of "+sh.Table+" is not taken back by undo: the shape before is in record op=history table="+sh.Table)
		}
	}
	changes, err := store.RowChangesOfChange(ctx, conn, c.ID)
	if err != nil {
		return u, err
	}
	var lastID int64
	for _, rc := range changes {
		lastID = max(lastID, rc.ID)
	}
	rows, err := netRows(changes)
	if err != nil {
		return u, err
	}
	var keep []netRow
	for _, r := range rows {
		if dropping[r.table] {
			continue
		}
		m, err := s.checkMovedOn(ctx, r, lastID)
		if err != nil {
			return u, err
		}
		if m != nil {
			u.left = append(u.left, *m)
			continue
		}
		keep = append(keep, r)
	}
	u.steps = undoSteps(keep, fkDepth(ctx, conn))
	if len(changes) == 0 && c.RowsChanged > 0 {
		u.notes = append(u.notes, "its rows were not recorded: row history was off for "+strings.Join(c.Writes, ", "))
	}
	return u, nil
}

func indexExists(ctx context.Context, s *session, name string) (bool, error) {
	var n int
	err := s.tx.Conn.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type = 'index' AND name = ?`, name).Scan(&n)
	if err != nil {
		return false, obs.E(obs.Internal, "look an index up", err)
	}
	return n > 0, nil
}

// nothing is the answer when no row can be put back.
func (u undoPlan) nothing(ctx context.Context, s *session) answer.Answer {
	why := "Nothing of change " + changeName(u.change.ID) + " can be taken back"
	switch {
	case len(u.left) > 0:
		why += ": every row it changed has moved on since, so all are left alone (listed below)."
	case len(u.notes) > 0:
		why += "."
	default:
		why += ": it left no row different from before."
	}
	ref := &answer.Refusal{Code: obs.Conflict, Why: why + " Nothing was changed."}
	return answer.Answer{Refusal: ref, Body: u.leftText(ctx, s), Next: u.leftNext()}
}

// leftText lists rows left alone, and what undo does not take back.
func (u undoPlan) leftText(ctx context.Context, s *session) string {
	var b strings.Builder
	if len(u.left) > 0 {
		fmt.Fprintf(&b, "left alone, %s:", plural(len(u.left), "row"))
		for i, m := range u.left {
			if i == maxListed {
				fmt.Fprintf(&b, "\n  … and %s", plural(len(u.left)-maxListed, "more row"))
				break
			}
			fmt.Fprintf(&b, "\n  %s: %s", m.row.label(), m.why)
			if m.changeID > 0 {
				fmt.Fprintf(&b, " by %s %s (%s)", s.name(ctx, m.by), answer.Ago(s.tx.Now, m.at), changeName(m.changeID))
			}
			fmt.Fprintf(&b, " · see %s", rowHistoryCall(m.row))
		}
	}
	for _, n := range u.notes {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("not taken back: " + n)
	}
	return b.String()
}

func rowHistoryCall(r netRow) answer.Call {
	k := r.afterKey
	if k == nil {
		k = r.beforeKey
	}
	row := ""
	if len(k.names) == 1 {
		row, _ = cell(k.vals[0], 60)
	} else {
		parts := make([]string, len(k.names))
		for i, n := range k.names {
			v, _ := cell(k.vals[i], 40)
			parts[i] = n + "=" + v
		}
		row = strings.Join(parts, ",")
	}
	return answer.C("record", "history", "table", r.table, "row", row)
}

func (u undoPlan) leftNext() []answer.Call {
	var out []answer.Call
	for i, m := range u.left {
		if i == 3 {
			break
		}
		out = append(out, rowHistoryCall(m.row))
	}
	return out
}
