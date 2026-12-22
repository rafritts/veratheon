package record

import (
	"context"
	"fmt"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlguard"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func itoaPlain(n int) string { return strconv.Itoa(n) }

func emptyEffects() sqlguard.Effects { return sqlguard.Effects{} }

// recoverInPlace takes back, on the table itself, every change recorded
// since at. It is previewed first and applied with the preview's code, as
// the caller, so the recovery is in row history and can itself be undone.
func (s *session) recoverInPlace(ctx context.Context, rc recoverArgs) (answer.Answer, error) {
	why, err := s.rewindable(ctx, rc.table, rc.at, timeZero)
	if err != nil || why != "" {
		return refuseRecover(why), err
	}
	changes, tooMany, err := s.changesSince(ctx, rc.table, rc.at, timeZero)
	if err != nil || tooMany != nil {
		return refuseRecover(deref(tooMany)), err
	}
	if len(changes) == 0 {
		return answer.Answer{Body: rc.table + " has no recorded change since " + when(rc.at) + ": it is as it was then. Nothing was changed."}, nil
	}
	code := confirmCode(s.tx.WorkspaceID, s.tx.Caller.ID, rc.table, rc.at, changes)
	again := answer.C("library", "recover", "table", rc.table, "at", store.FormatTime(rc.at), "in_place", "true", "confirm", code, "request_id", newRequestID())
	if rc.confirm != code || s.tx.DryRun {
		ins, upd, del := 0, 0, 0
		for _, c := range changes {
			switch c.Op {
			case "insert":
				del++
			case "delete":
				ins++
			default:
				upd++
			}
		}
		lead := "Nothing was changed. Rebuilding " + rc.table + " in place takes two calls: read what it would do, then send it again with confirm=" + code + "."
		if rc.confirm != "" && rc.confirm != code {
			lead = "The confirmation code does not match: the table has changed since the preview, or the code is for another time. " + lead
		}
		body := fmt.Sprintf("%s\n%s as of %s: %s since then would be taken back: %s.\nTo keep %s as it is and see the old rows beside it, leave out in_place: %s",
			lead, rc.table, when(rc.at), plural(len(changes), "recorded change"), countsText(ins, upd, del), rc.table,
			answer.C("library", "recover", "table", rc.table, "at", store.FormatTime(rc.at)))
		if s.tx.DryRun {
			return answer.Answer{Body: "dry run: " + body}, nil
		}
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.NeedsConfirm, Why: "Rebuilding a table in place replaces its rows.", Fix: &again}, Body: body}, nil
	}
	steps, err := rewindSteps(rc.table, changes)
	if err != nil {
		return answer.Answer{}, err
	}
	a, err := s.newApplier(ctx, fileLimit, fileCapturedBytes)
	if err != nil {
		return answer.Answer{}, err
	}
	defer a.close()
	for _, st := range steps {
		res, err := a.exec(ctx, st.q, st.args...)
		if err != nil {
			_ = a.finish(ctx, false)
			return answer.Answer{}, err
		}
		if ref := rewindRefusal(rc.table, res); ref != nil {
			if rerr := a.finish(ctx, false); rerr != nil {
				return answer.Answer{Refusal: ref}, rerr
			}
			return answer.Answer{Refusal: ref}, nil
		}
	}
	ex := a.ex
	if err := a.finish(ctx, true); err != nil {
		return answer.Answer{}, err
	}
	if err := s.keepChange(ctx, ex, change{kind: store.ChangeRecover, op: "recover",
		statement: "recover " + rc.table + " in place as of " + store.FormatTime(rc.at)}); err != nil {
		return answer.Answer{}, err
	}
	tables, err := byTable(ctx, s.tx.Conn, ex.changes, 1)
	if err != nil {
		return answer.Answer{}, err
	}
	return s.recoverAnswer(ctx, ex, "library recover  "+rc.table+" in place, as of "+when(rc.at),
		changedLine(ex, tables), [][2]string{{"row history", plural(len(changes), "recorded change") + " taken back, newest first"}}, rc.table)
}

// rewindRefusal refuses a step that did not take back exactly one row.
func rewindRefusal(table string, res applied) *answer.Refusal {
	switch {
	case res.denial != nil:
		return res.denial
	case res.stopped:
		return &answer.Refusal{Code: obs.Timeout, Why: "The recovery ran past its time limit and was stopped. Nothing was changed."}
	case res.overCap:
		return &answer.Refusal{Code: obs.TooLarge, Why: "The recovery changes more rows than one call carries. Recover into a new table instead. Nothing was changed."}
	case res.err != nil:
		return &answer.Refusal{Code: obs.Conflict, Why: "Row history does not take " + table + " back cleanly (SQLite says " + sqliteMessage(res.err) +
			"). Recover into a new table instead. Nothing was changed."}
	case res.n != 1:
		return &answer.Refusal{Code: obs.Conflict, Why: "Taking back a change of " + table + " would change " + plural(res.n, "row") +
			" (a foreign key or a gap in history). Recover into a new table instead. Nothing was changed."}
	}
	return nil
}
