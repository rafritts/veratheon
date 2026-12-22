package record

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// riskyFloor is the Proposed rule's number: a change to more than half the
// rows of a table of over 100 rows is risky.
const riskyFloor = 100

// risks lists why the call is risky, in a bot's words; none means it is
// not. The rule is Proposed in VERATHEON_APP.md ("Risky changes"): an
// UPDATE or DELETE with no WHERE that changes any row, a change to more
// than half the rows of a table of over 100 rows, or a drop of a table or
// a column.
func risks(p plan, ex *execution, tables []tableChanges) ([]string, error) {
	var out []string
	// Rows are counted only for statements with no WHERE: a file may
	// hold many statements.
	perStmt := map[int]int{}
	for i, st := range ex.ran {
		if st.unbounded {
			perStmt[i] = 0
		}
	}
	err := ex.changes.Each(func(c rowChange) error {
		if _, ok := perStmt[c.stmt]; ok {
			perStmt[c.stmt]++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	n := len(ex.ran)
	if p.file != "" {
		n = -1
	}
	for i, st := range ex.ran {
		if st.unbounded && perStmt[i] > 0 {
			out = append(out, fmt.Sprintf("%s has no WHERE and changes %s", strconvQ(st.verb, i, n), plural(perStmt[i], "row")))
		}
	}
	for _, t := range tables {
		before := t.rowsBefore()
		changed := int64(t.updated + t.deleted)
		if before > riskyFloor && changed*2 > before {
			out = append(out, fmt.Sprintf("it changes %s of the %s rows of %s", count(changed), count(before), t.table))
		}
	}
	for _, s := range ex.shapes {
		switch {
		case s.kind == "drop_table":
			out = append(out, "it drops table "+s.table)
		case s.droppedColumn():
			out = append(out, "it drops a column of "+s.table)
		}
	}
	return out, nil
}

func strconvQ(verb string, i, n int) string {
	if n == 1 {
		return "the " + verb
	}
	if n < 0 {
		return "statement " + strconv.Itoa(i+1) + " of the file (" + verb + ")"
	}
	return "statement " + strconv.Itoa(i+1) + " (" + verb + ")"
}

// decide says whether the change is kept, and if not, the answer.
func (r *records) decide(ctx context.Context, s *session, p plan, ex *execution) (answer.Answer, bool, error) {
	tables, err := byTable(ctx, s.tx.Conn, ex.changes, 3)
	if err != nil {
		return answer.Answer{}, false, err
	}
	why, err := risks(p, ex, tables)
	if err != nil {
		return answer.Answer{}, false, err
	}
	print, err := fingerprint(ex.changes, ex.shapes)
	if err != nil {
		return answer.Answer{}, false, err
	}
	in := codeInput{workspace: s.tx.WorkspaceID, caller: s.tx.Caller.ID, statement: p.text, fingerprint: print}

	if s.tx.DryRun {
		body := s.preview("dry run: nothing was changed. This is what the call would do.", ex, tables, why)
		for _, sh := range ex.shapes {
			if sh.kind != "create_table" && sh.kind != "rename_table" {
				continue
			}
			t := sh.table
			if sh.renamedTo != "" {
				t = sh.renamedTo
			}
			l, err := s.landing(ctx, t)
			if err != nil {
				return answer.Answer{}, false, err
			}
			body += "\n" + l
		}
		out, err := changeOutcome("dry_run", ex, tables, why, "", "")
		if err != nil {
			return answer.Answer{}, false, err
		}
		a, err := answer.Answer{Body: body, Next: dryRunNext(s.tx, p, why)}.WithData(out)
		return a, false, err
	}
	if p.confirm != "" {
		used, err := store.ConfirmationUsed(ctx, s.tx.Conn, codeHash(p.confirm))
		if err != nil {
			return answer.Answer{}, false, err
		}
		if used {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict,
				Why: "This confirmation code was already used: each code applies its change once. Nothing was changed."}}, false, nil
		}
	}
	if len(why) > 0 {
		verdict := codeMalformed
		if p.confirm != "" {
			verdict = checkCode(r.key, in, p.confirm, s.tx.Now)
		}
		if verdict != codeOK {
			a, err := r.needsConfirm(s, p, ex, tables, why, in, verdict)
			return a, false, err
		}
		ex.confirmed = true
	}
	if p.expect >= 0 && ex.rowsChanged() != p.expect {
		a, err := s.expectMismatch(p, ex, tables)
		return a, false, err
	}
	if s.tx.RequestID == "" {
		return needsRequestID(p), false, nil
	}
	return answer.Answer{}, true, nil
}

// needsConfirm is the preview of a risky change and its one-use code.
func (r *records) needsConfirm(s *session, p plan, ex *execution, tables []tableChanges, why []string, in codeInput, verdict codeVerdict) (answer.Answer, error) {
	code := makeCode(r.key, in, s.tx.Now)
	out, err := changeOutcome("preview", ex, tables, why, code, "")
	if err != nil {
		return answer.Answer{}, err
	}
	lead := "Nothing was changed. This is a risky change, so it takes two calls: read what it would do, then send the same call again with confirm=" + code + "."
	switch verdict {
	case codeLapsed:
		lead = "The confirmation code had lapsed (codes last 10 minutes). " + lead
	case codeMismatch:
		lead = "The confirmation code does not match: it was made for another statement or another caller, or the rows this would change have changed since. " + lead
	case codeMalformed:
		if p.confirm != "" {
			lead = "That is not a confirmation code. " + lead
		}
	}
	// A new request id: this preview is kept in the log under the id it
	// was sent with, and a confirmation sent with that id would be answered
	// with this preview again.
	rid := newRequestID()
	ref := &answer.Refusal{Code: obs.NeedsConfirm, Why: "Risky: " + joinAnd(why) + "."}
	if fix, ok := sameCall(p, "confirm", code, "request_id", rid); ok {
		ref.Fix = &fix
	} else {
		ref.Ask = "send the same sql again with confirm=" + code + " and request_id=" + rid
	}
	return answer.Answer{Refusal: ref, Body: s.preview(lead, ex, tables, nil)}.WithData(out)
}

// expectMismatch is the answer when expect_rows did not match.
func (s *session) expectMismatch(p plan, ex *execution, tables []tableChanges) (answer.Answer, error) {
	got := ex.rowsChanged()
	out, err := changeOutcome("mismatch", ex, tables, nil, "", "")
	if err != nil {
		return answer.Answer{}, err
	}
	ref := &answer.Refusal{Code: obs.Conflict, Why: fmt.Sprintf(
		"expect_rows=%d, but %s would change. Nothing was applied. Look at the rows below before deciding.",
		p.expect, plural(got, "row"))}
	return answer.Answer{Refusal: ref, Body: s.preview("", ex, tables, nil)}.WithData(out)
}

// needsRequestID is the refusal of a change sent without a request_id: a
// repeated insert cannot otherwise be told from a new one.
func needsRequestID(p plan) answer.Answer {
	rid := newRequestID()
	ref := &answer.Refusal{Code: obs.BadRequest,
		Why: RequestIDRule + " Nothing was changed."}
	if fix, ok := sameCall(p, "request_id", rid); ok {
		ref.Fix = &fix
	} else {
		ref.Ask = "send the same sql again with request_id=" + rid
	}
	return answer.Answer{Refusal: ref}
}

// sameCall is the call the bot sent with extra arguments. It is offered
// only when the statement is short enough to repeat.
func sameCall(p plan, extra ...string) (answer.Call, bool) {
	if p.file != "" {
		return answer.C("record", "sql", append([]string{"file", p.file}, extra...)...), true
	}
	if len(p.text) > 4*maxEmbedded {
		return answer.Call{}, false
	}
	args := []string{"sql", p.text}
	if p.expect >= 0 {
		args = append(args, "expect_rows", strconv.Itoa(p.expect))
	}
	if p.declare != "" {
		args = append(args, "declare", p.declare)
	}
	return answer.C("record", "sql", append(args, extra...)...), true
}

// dryRunNext offers the real call after a dry run. A risky one is not
// offered: sent for real it is previewed again and gets its code then.
func dryRunNext(tx *workspace.Tx, p plan, why []string) []answer.Call {
	if len(why) > 0 {
		return nil
	}
	if c, ok := sameCall(p, "request_id", againRequestID(tx)); ok {
		return []answer.Call{c}
	}
	return nil
}

// againRequestID is the request_id for a call an answer offers in place of
// the one sent: the caller's own when it sent one, since a refused call or
// a dry run uses none up (only a kept change is answered again under its
// id), and a fresh one otherwise.
func againRequestID(tx *workspace.Tx) string {
	if tx.RequestID != "" {
		return tx.RequestID
	}
	return newRequestID()
}

func newRequestID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "rq_" + hex.EncodeToString(b)
}

func joinAnd(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	out := ""
	for i, p := range parts {
		switch {
		case i == 0:
			out = p
		case i == len(parts)-1:
			out += ", and " + p
		default:
			out += ", " + p
		}
	}
	return out
}
