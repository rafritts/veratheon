package record

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlguard"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// readOnly is the caller's Access on the read path: it may read what its
// Grants allow and nothing else. A statement that tries to write, create,
// alter or drop is refused by the authorizer while SQLite prepares it,
// before anything runs, and tried records that it happened.
type readOnly struct {
	sqlguard.Access
	tried bool
}

func (r *readOnly) CanWrite(string) bool  { r.tried = true; return false }
func (r *readOnly) CanManage(string) bool { r.tried = true; return false }
func (r *readOnly) CanCreate(string) bool { r.tried = true; return false }
func (r *readOnly) CanMakeViews() bool    { r.tried = true; return false }

// misread is the refusal for a statement that was sent down the read path
// and turned out to change something. Classification is conservative, so
// this is a defect in Veratheon, and is reported as one.
func misread(ctx context.Context, i, n int) *answer.Refusal {
	obs.Fail(ctx, "record sql", obs.E(obs.Internal, "a statement classified as a read tried to change something", nil))
	return &answer.Refusal{Code: obs.Internal, Why: which(i, n) +
		" was taken for a read, but it changes something, so it was not run. Nothing was changed. " +
		"This is a defect in Veratheon, not something you did; please tell the human."}
}

// runRead answers statements that only read, on the read-only connection.
func runRead(ctx context.Context, tx *workspace.Tx, p plan) (answer.Answer, error) {
	s, err := newSession(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	catalogue, ref, err := s.withCatalogue(ctx, tx.Conn, &p)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	restore, err := sqlite.Harden(ctx, tx.Conn, false)
	if err != nil {
		return answer.Answer{}, err
	}
	defer restore()
	ro := &readOnly{Access: s.access}
	g, unguard, err := guard(tx.Conn, ro)
	if err != nil {
		return answer.Answer{}, err
	}
	defer unguard()
	limited, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()

	n := len(p.stmts)
	var earlier []string
	reads := map[string]bool{}
	var last selected
	for i, st := range p.stmts {
		keep := p.rows
		if p.fit {
			keep = fitAll
		}
		if i < n-1 {
			keep = 0
		}
		sel, r := selectRows(limited, g, st, keep)
		switch {
		case r.denial != nil && ro.tried:
			return answer.Answer{Refusal: misread(ctx, i, n)}, nil
		case r.denial != nil:
			ref, err := s.denied(ctx, st, i, n, r.denial)
			return answer.Answer{Refusal: ref}, err
		case r.stopped:
			return answer.Answer{Refusal: timedOut(i, n)}, nil
		case r.err != nil:
			ref, err := s.failed(ctx, &p, st, i, n, r.err)
			return answer.Answer{Refusal: ref}, err
		}
		for _, t := range sel.reads {
			reads[t] = true
		}
		if i < n-1 {
			earlier = append(earlier, fmt.Sprintf("statement %d: %s (send it alone to see them)", i+1, plural(int(sel.total), "row")))
			continue
		}
		last = sel
		last.page, last.fit = p.rows, p.fit
		profileRows(limited, g, &last)
	}
	tables := keys(reads)
	s.overrides(ctx, grants.Read, tables)
	body := renderSelect(&last)
	out, err := readOutcome(last)
	if err != nil {
		return answer.Answer{}, err
	}
	out.Reads = tables
	tx.Count(obs.Counts{RowsReturned: int64(len(last.rows))})

	if len(earlier) > 0 {
		body = strings.Join(earlier, "\n") + "\n\n" + body
	}
	a := answer.Answer{Body: body, Next: s.selectNext(last)}
	if catalogue {
		a.Body += "\n\n" + catalogueNote
		a.Next = append([]answer.Call{answer.C("record", "tables")}, a.Next...)
		for k := 1; k < len(a.Next); k++ {
			if c := a.Next[k]; c.Verb == "record" && c.Op == "tables" && len(c.Args) == 0 {
				a.Next = append(a.Next[:k], a.Next[k+1:]...)
				break
			}
		}
	}
	if len(tables) > 0 {
		if a.Where, err = s.whereAll(ctx, tables); err != nil {
			return answer.Answer{}, err
		}
		if a.Recent, err = s.recent(ctx, tables); err != nil {
			return answer.Answer{}, err
		}
	}
	return a.WithData(out)
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
