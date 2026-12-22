package watch_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// After a move, the overview shows an area's tables and docs, not "0
// notes"; a new area answered for by a stand-in is not an inconsistency;
// and a table's Rules count toward its area. A bot that had just moved a
// team's tables in was told its areas held nothing.
func TestTheOverviewShowsAMoveAsTheTeamWillFindIt(t *testing.T) {
	s := newWorld(t)
	s.must(s.chief, s.lib, "area", verb.Args{"name": "crm", "purpose": "Customers and tickets."})
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		at := store.FormatTime(now)
		for _, q := range []string{
			`CREATE TABLE crm_customers (id INTEGER PRIMARY KEY, stage TEXT)`,
			`INSERT INTO crm_customers (stage) VALUES ('open'), ('won'), ('open')`,
			`INSERT INTO v_tables (name, area, created_at) VALUES ('crm_customers', 'crm', '` + at + `')`,
			`INSERT INTO v_docs (path, type, size, sha256, author, created_at, updated_at)
			 VALUES ('crm/contract.pdf', 'application/pdf', 2048, '` + strings.Repeat("a", 64) + `', 'p_helper', '` + at + `', '` + at + `')`,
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
			Params: np, Statement: "stage is open or won", MadeBy: "p_helper", MadeAt: now})
		return err
	})
	over := s.w(s.chief, "overview", nil)
	has(t, over, "1 table, 3 rows · 1 doc, 2,048 bytes", "crm/        · 1 table, 3 rows · 1 doc, 2,048 bytes")
	if strings.Contains(over, "inconsisten") && !strings.Contains(over, "no inconsistencies") {
		t.Errorf("a new area with a stand-in custodian was called an inconsistency:\n%s", over)
	}
	st := s.w(s.chief, "structure", nil)
	has(t, st, "crm/  area crm · prefix crm_, 1 table · 1 Rule", "· 0 inconsistencies", "no custodian named, so ")
}

// A call refused because it could not run as sent is in the trail, and
// the refusals view says where, instead of leaving it out: a bot looked for
// four refused loads in the refusals view and did not find them.
func TestTheRefusalsViewCountsInvalidCalls(t *testing.T) {
	s := newWorld(t)
	a := s.do(s.runner, note.Verb, "read", verb.Args{"path": "general/nothing-here"})
	if !a.Refused() {
		t.Fatalf("want a refusal, got:\n%s", a.Render())
	}
	// A read's row, refused or not, reaches the trail with the next write.
	s.must(s.keeper, note.Verb, "write", verb.Args{"path": "general/after", "body": "x"})
	r := s.w(s.keeper, "refusals", nil)
	has(t, r, "also refused as invalid (the call could not run as sent", "1 call · watch op=log outcome=invalid")
	l := s.w(s.keeper, "log", verb.Args{"outcome": "invalid"})
	has(t, l, "runner", "note read")
}

// Health reads the size cap from the plan's last answer the file keeps, as
// the limits page does, instead of saying it cannot know while the limits
// page names it.
func TestHealthReadsTheCapTheFileKeeps(t *testing.T) {
	s := newWorld(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.MetaSet(ctx, conn, "plans.answer",
			`{"plan":"small","status":"active","caps":{"MaxFileBytes":104857600},"checked_at":"2026-11-26T09:00:00Z"}`)
	})
	h := s.w(s.keeper, "health", nil)
	has(t, h, "cap: 104,857,600 bytes, 0% used", `% used · plan "small", as of 2026-11-26 09:00 UTC`)
	if strings.Contains(h, "not known") {
		t.Fatalf("health says the cap is not known:\n%s", h)
	}
}
