package watch_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
)

// After a move, the overview shows an area's tables and docs, not "0
// notes"; a new area is not an inconsistency; and a table's Rules count
// toward its area.
func TestTheOverviewShowsAMoveAsTheTeamWillFindIt(t *testing.T) {
	s := newWorld(t)
	s.must(s.tyrant, s.lib, "area", verb.Args{"name": "crm", "purpose": "Customers and tickets."})
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		at := store.FormatTime(now)
		for _, q := range []string{
			`CREATE TABLE crm_customers (id INTEGER PRIMARY KEY, stage TEXT)`,
			`INSERT INTO crm_customers (stage) VALUES ('open'), ('won'), ('open')`,
			`INSERT INTO v_tables (name, area, created_at) VALUES ('crm_customers', 'crm', '` + at + `')`,
			`INSERT INTO v_docs (path, type, size, sha256, author, created_at, updated_at)
			 VALUES ('crm/contract.pdf', 'application/pdf', 2048, '` + strings.Repeat("a", 64) + `', '` + store.TyrantID + `', '` + at + `', '` + at + `')`,
		} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		np, err := rules.Normalize(rules.OneOf, rules.Params{Column: "stage", Values: []string{"open", "won"}})
		if err != nil {
			return err
		}
		_, err = rules.Insert(ctx, conn, rules.Rule{On: rules.On{Kind: rules.OnTable, Name: "crm_customers"}, Kind: rules.OneOf,
			Params: np, Statement: "stage is open or won", MadeBy: store.TyrantID, MadeAt: now})
		return err
	})
	over := s.w(s.tyrant, "overview", nil)
	has(t, over, "1 table, 3 rows · 1 doc, 2,048 bytes", "crm/        · 1 table, 3 rows · 1 doc, 2,048 bytes")
	if strings.Contains(over, "inconsisten") && !strings.Contains(over, "no inconsistencies") {
		t.Errorf("a new area was called an inconsistency:\n%s", over)
	}
	st := s.w(s.tyrant, "structure", nil)
	has(t, st, "crm/  area crm · prefix crm_, 1 table · 1 Rule", "· 0 inconsistencies")
}

// A call refused because it could not run as sent is in the trail, and
// the refusals view says where, instead of leaving it out.
func TestTheRefusalsViewCountsInvalidCalls(t *testing.T) {
	s := newWorld(t)
	a := s.do(s.tyrant, note.Verb, "read", verb.Args{"path": "general/nothing-here"})
	if !a.Refused() {
		t.Fatalf("want a refusal, got:\n%s", a.Render())
	}
	// A read's row, refused or not, reaches the trail with the next write.
	s.must(s.human, note.Verb, "write", verb.Args{"path": "general/after", "body": "x"})
	r := s.w(s.tyrant, "refusals", nil)
	has(t, r, "also refused as invalid (the call could not run as sent", "1 call · watch op=log outcome=invalid")
	l := s.w(s.tyrant, "log", verb.Args{"outcome": "invalid"})
	has(t, l, "tyrant", "note read")
}
