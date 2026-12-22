package record

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// applyUndo runs the plan as the caller, checks it, and keeps it as a
// change of its own, which can itself be undone.
func (s *session) applyUndo(ctx context.Context, u undoPlan, declare string) (answer.Answer, error) {
	a, err := s.newApplier(ctx, fileLimit, fileCapturedBytes)
	if err != nil {
		return answer.Answer{}, err
	}
	defer a.close()
	stop := func(ref *answer.Refusal) (answer.Answer, error) {
		if rerr := a.finish(ctx, false); rerr != nil {
			if ref != nil && ref.Code == obs.Timeout {
				return answer.Answer{Refusal: ref}, obs.E(obs.Timeout, "undo interrupted by the time limit", rerr)
			}
			return answer.Answer{}, rerr
		}
		return answer.Answer{Refusal: ref}, nil
	}
	for _, st := range u.steps {
		res, err := a.exec(ctx, st.q, st.args...)
		if err != nil {
			_, _ = stop(nil)
			return answer.Answer{}, err
		}
		if ref := undoStepRefusal(res, st); ref != nil {
			if isForeignKeyFailure(res.err) {
				set, err := probeForeignKeys(a.limited, s.tx.Conn, a.g, st.q, st.args)
				if err != nil {
					_, _ = stop(nil)
					return answer.Answer{}, err
				}
				if !set.empty() {
					ref.Why += " It would leave " + strings.Join(set.lines(), "; ") + "."
				}
			}
			return stop(ref)
		}
	}
	for _, q := range u.dropSQL {
		res, err := a.ddl(ctx, q)
		if err != nil {
			_, _ = stop(nil)
			return answer.Answer{}, err
		}
		if res.denial != nil {
			return stop(res.denial)
		}
		if res.err != nil {
			return stop(&answer.Refusal{Code: obs.Conflict, Why: "SQLite would not run " + q + ": " + sqliteMessage(res.err) + ". Nothing was changed."})
		}
	}
	ex := a.ex
	if ex.rules, err = s.checkRules(ctx, ex, declare); err != nil {
		_, _ = stop(nil)
		return answer.Answer{}, err
	}
	again := func(extra ...string) (answer.Call, bool) {
		return answer.C("record", "undo", append([]string{"change", changeName(u.change.ID)}, extra...)...), true
	}
	if ex.rules.stops() {
		ans := s.ruleRefusal(ctx, ex.rules, again)
		if _, err := stop(nil); err != nil {
			return answer.Answer{}, err
		}
		return ans, nil
	}
	if s.tx.DryRun {
		body := s.undoPreview(ctx, u)
		if _, err := stop(nil); err != nil {
			return answer.Answer{}, err
		}
		c, _ := again("request_id", againRequestID(s.tx))
		return answer.Answer{Body: body, Next: append([]answer.Call{c}, u.leftNext()...)}, nil
	}
	if err := a.finish(ctx, true); err != nil {
		return answer.Answer{}, err
	}
	if err := s.keepChange(ctx, ex, change{kind: store.ChangeUndo, statement: "undo of " + changeName(u.change.ID),
		op: "undo", undoes: u.change.ID}); err != nil {
		return answer.Answer{}, err
	}
	return s.undoAnswer(ctx, u, ex)
}

// undoStepRefusal refuses the whole undo when one row cannot go back
// exactly: SQLite refused it, or it would change more than that one row
// (a cascade into rows added since, say).
func undoStepRefusal(res applied, st step) *answer.Refusal {
	switch {
	case res.denial != nil:
		return res.denial
	case res.stopped:
		return &answer.Refusal{Code: obs.Timeout, Why: "The undo ran past the time limit of " + fileLimit.String() + " and was stopped. Nothing was changed."}
	case res.overCap:
		return &answer.Refusal{Code: obs.TooLarge, Why: "The undo changes more rows than one call can carry. Nothing was changed."}
	case res.err != nil:
		return &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf("%s cannot be put back: SQLite says %s. "+
			"Nothing was changed; the rows in the way are newer than the change.", st.row.label(), sqliteMessage(res.err))}
	case res.n != 1:
		var others []string
		for _, r := range res.rows {
			if r.table != st.row.table || r.keyText() != keyLabel(st.row.afterKey) {
				others = append(others, r.table+" "+r.keyText())
			}
		}
		if len(others) > 3 {
			others = append(others[:3], "and "+plural(len(others)-3, "more"))
		}
		return &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf("Putting back %s would also change %s (%s), through a foreign key or a trigger. "+
			"Nothing was changed; take those rows back first, or change them yourself.", st.row.label(), plural(res.n-1, "other row"), strings.Join(others, ", "))}
	}
	return nil
}

// undoPreview says exactly what the undo would do.
func (s *session) undoPreview(ctx context.Context, u undoPlan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "dry run: nothing was changed. Taking back change %s (%s by %s, %s) would:", changeName(u.change.ID),
		statementShape(u.change), s.name(ctx, u.change.PrincipalID), answer.Ago(s.tx.Now, u.change.At))
	for i, st := range u.steps {
		if i == maxListed {
			fmt.Fprintf(&b, "\n  … and %s", plural(len(u.steps)-maxListed, "more row"))
			break
		}
		fmt.Fprintf(&b, "\n  %s: %s", st.row.label(), st.what)
	}
	for _, t := range u.drops {
		fmt.Fprintf(&b, "\n  drop %s, which that change created (a marked copy is kept first)", t)
	}
	if left := u.leftText(ctx, s); left != "" {
		b.WriteString("\n" + left)
	}
	return b.String()
}

func (s *session) undoAnswer(ctx context.Context, u undoPlan, ex *execution) (answer.Answer, error) {
	tables, err := byTable(ctx, s.tx.Conn, ex.changes, 1)
	if err != nil {
		return answer.Answer{}, err
	}
	touched := touchedTables(ex, tables)
	where := ""
	if len(touched) > 0 {
		if where, err = s.whereAll(ctx, touched); err != nil {
			return answer.Answer{}, err
		}
	}
	st := &answer.Status{Did: "record undo  " + changeName(u.change.ID) + " (" + statementShape(u.change) + ")", Where: where}
	var parts []string
	for _, t := range tables {
		parts = append(parts, t.table+": "+t.counts())
	}
	for _, d := range u.drops {
		parts = append(parts, "dropped "+d+", which that change created")
	}
	st.Changed = strings.Join(parts, " · ") + ", as before " + changeName(u.change.ID)
	rows := plural(len(u.steps), "row") + " taken back"
	if len(u.left) > 0 {
		rows += fmt.Sprintf("; %s left alone because %s changed since (listed above)", plural(len(u.left), "row"),
			map[bool]string{true: "it", false: "they"}[len(u.left) == 1])
	}
	st.Checked.Add("rows", rows)
	st.Checked.Add("Rules", ex.rules.finding(true))
	if ex.drops() {
		st.Checked.Add("marked copy", "kept just before this change")
	}
	if st.Recent, err = s.recent(ctx, touched); err != nil {
		return answer.Answer{}, err
	}
	kept := Kept{Undo: s.undoLine(ex, st)}
	body := u.leftText(ctx, s)
	if d := ex.rules.declaredLine(); d != "" {
		body = strings.TrimSpace(d + "\n\n" + body)
	}
	next := u.leftNext()
	for _, t := range touched {
		if len(next) >= answer.MaxNext {
			break
		}
		if s.may(grants.Read, t) {
			next = append(next, answer.C("record", "history", "table", t))
		}
	}
	return answer.Answer{Status: st, Body: body, Next: next}.WithData(kept)
}
