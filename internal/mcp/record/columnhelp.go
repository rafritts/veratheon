package record

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// A statement naming a column its tables lack is refused with the columns
// they do have, so the next call is right even when no name is near the
// one sent; and, when one is, with the statement put right.

// The most tables, and columns of each, a refusal names.
const (
	helpTables  = 4
	helpColumns = 16
)

// columnHelp fills in a refusal for a column SQLite does not know: the
// names nearest it, the columns of the tables the statement names, and the
// call with the nearest name in its place where that call can be built.
func (s *session) columnHelp(ctx context.Context, p *plan, st statement, n int, missing string, tables []string, r *answer.Refusal) error {
	var names, lists []string
	var first string
	for i, t := range tables {
		cols, err := readColumns(ctx, s.tx.Conn, t)
		if err != nil {
			return err
		}
		var own []string
		for _, c := range cols {
			if c.hidden == 1 {
				continue
			}
			names = append(names, c.name)
			own = append(own, c.name)
		}
		if i == 0 {
			first = t + ": " + capped(own, helpColumns)
		}
		if i < helpTables {
			lists = append(lists, t+" ("+capped(own, helpColumns)+")")
		}
	}
	r.Closest = nearest(missing, names, 3)
	switch {
	case len(lists) == 1:
		r.Why += " The columns of " + first + "."
	case len(lists) > 1:
		r.Why += " The columns of the tables it names: " + strings.Join(lists, "; ")
		if more := len(tables) - helpTables; more > 0 {
			r.Why += fmt.Sprintf("; %d more tables", more)
		}
		r.Why += "."
	}
	if len(r.Closest) > 0 {
		r.Fix = s.renamedCall(p, st, n, missing, r.Closest[0])
	}
	return nil
}

func capped(list []string, n int) string {
	if len(list) <= n {
		return strings.Join(list, ", ")
	}
	return strings.Join(list[:n], ", ") + fmt.Sprintf(" and %d more", len(list)-n)
}

// renamedCall is the call sent again with every use of the name was
// replaced by want, as a dry run or not as it was sent. It is built only
// for one statement sent as text: a file, or a statement among others,
// cannot be repeated in a call.
func (s *session) renamedCall(p *plan, st statement, n int, was, want string) *answer.Call {
	if p == nil || p.file != "" || n != 1 {
		return nil
	}
	var b strings.Builder
	at, replaced := 0, false
	for _, t := range st.toks {
		if (t.kind != tkWord && t.kind != tkQuoted) || !strings.EqualFold(unquote(t.text), was) {
			continue
		}
		b.WriteString(st.text[at:t.start])
		b.WriteString(sqlquote.Name(want))
		at, replaced = t.start+len(t.text), true
	}
	if !replaced {
		return nil
	}
	b.WriteString(st.text[at:])
	q := *p
	q.text = b.String()
	var extra []string
	if !q.read {
		extra = append(extra, "request_id", againRequestID(s.tx))
	}
	if s.tx.DryRun {
		extra = append(extra, "dry_run", "true")
	}
	c, ok := sameCall(q, extra...)
	if !ok {
		return nil
	}
	return &c
}
