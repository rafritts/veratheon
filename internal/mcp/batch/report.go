package batch

import (
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// report is the answer to a batch that was applied: each step's did:,
// changed: and checked: lines in order, then one status block for the lot
// with the steps' undo calls, last first, and their next calls combined.
func (r *run) report(tx *workspace.Tx) answer.Answer {
	var b strings.Builder
	applied, refused := 0, 0
	for _, a := range r.results {
		if a.Refused() {
			refused++
		} else {
			applied++
		}
	}
	n := len(r.steps)
	if refused == 0 {
		fmt.Fprintf(&b, "batch: %d of %d steps applied as one change", applied, n)
	} else {
		fmt.Fprintf(&b, "batch: %d of %d steps applied as one change, %d refused and left out (continue=true)", applied, n, refused)
	}
	var undos, wheres []string
	var next []answer.Call
	seenWhere, seenNext := map[string]bool{}, map[string]bool{}
	for i, a := range r.results {
		fmt.Fprintf(&b, "\n  %d  ", i+1)
		if a.Refused() {
			b.WriteString(r.steps[i].label + ": " + refusalLine(a.Refusal))
			continue
		}
		st := a.Status
		if st == nil {
			line := strings.TrimSpace(a.Body)
			if nl := strings.IndexByte(line, '\n'); nl >= 0 {
				line = strings.TrimSpace(line[:nl])
			}
			if line == "" {
				line = "no changes"
			}
			b.WriteString(r.steps[i].label + ": " + line)
			undos = append([]string{fmt.Sprintf("step %d changed nothing", i+1)}, undos...)
			continue
		}
		b.WriteString(st.Did)
		if st.Changed != "" {
			b.WriteString("\n     changed: " + st.Changed)
		}
		if len(st.Checked) > 0 {
			b.WriteString("\n     checked: " + strings.Join(st.Checked, " · "))
		}
		if st.Recent != "" {
			b.WriteString("\n     recent:  " + st.Recent)
		}
		if st.Where != "" && !seenWhere[st.Where] {
			seenWhere[st.Where] = true
			wheres = append(wheres, st.Where)
		}
		switch {
		case st.Undo != nil:
			undos = append([]string{st.Undo.String()}, undos...)
		default:
			undos = append([]string{fmt.Sprintf("step %d cannot be undone", i+1)}, undos...)
		}
	}
	// Later steps' next calls first: they follow from where the batch ended.
	for i := len(r.results) - 1; i >= 0; i-- {
		for _, c := range r.results[i].Next {
			if k := c.String(); !seenNext[k] {
				seenNext[k] = true
				next = append(next, c)
			}
		}
	}
	if len(wheres) > 3 {
		wheres = append(wheres[:3], fmt.Sprintf("and %d more places", len(wheres)-3))
	}
	var checks answer.Checks
	checks.Add("each step", "its Grants, Rules and arguments, as if sent alone")
	if refused > 0 {
		checks.Add("refused", fmt.Sprintf("%d, left out; the others were applied", refused))
	}
	st := &answer.Status{
		Did:     fmt.Sprintf("batch  %d steps  (one change, one upload)", applied),
		Where:   strings.Join(wheres, " · "),
		Changed: fmt.Sprintf("%d of %d steps applied", applied, n),
		Checked: checks,
		NoUndo:  strings.Join(undos, " · "),
	}
	a := answer.Answer{Body: b.String(), Status: st, Next: next}
	if tx.DryRun {
		st.Did += "  · dry run: not applied"
		a.Body = "dry run: nothing was changed. Below is exactly what this batch would do without dry_run=true.\n\n" + a.Body
	}
	return a
}

// refused is the answer when a step was refused and the batch is all or
// none: nothing was applied, the step's refusal is the batch's, and every
// step says what became of it.
func (r *run) refused(at int) answer.Answer {
	sr := *r.results[at].Refusal
	why := sr.Why
	if why == "" {
		why = answer.Explain(sr.Code)
	}
	sr.Why = fmt.Sprintf("Step %d of %d (%s) was refused, so none of the %d steps were applied. %s", at+1, len(r.steps), r.steps[at].label, len(r.steps), why)
	var b strings.Builder
	b.WriteString("batch: nothing was changed")
	for i, s := range r.steps {
		fmt.Fprintf(&b, "\n  %d  %s: ", i+1, s.label)
		switch {
		case i < at:
			b.WriteString("would have applied; rolled back with the rest")
		case i == at:
			b.WriteString("refused")
		default:
			b.WriteString("not run")
		}
	}
	b.WriteString("\n  fix the refused step and send the batch again, or send continue=true to apply the others without it")
	return answer.Answer{Refusal: &sr, Body: b.String()}
}

// refusalLine is a step's refusal on one line, with its fix.
func refusalLine(r *answer.Refusal) string {
	s := "refused (" + string(r.Code) + ")"
	why := r.Why
	if why == "" {
		why = answer.Explain(r.Code)
	}
	s += " " + why
	if r.Missing != "" {
		s += " · missing " + r.Missing
	}
	if r.Fix != nil {
		s += " · fix: " + r.Fix.String()
	}
	return s
}
