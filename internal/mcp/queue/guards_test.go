package queue_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Both Tyrant and the human have full access to every queue operation.
func TestBothTyrantAndHumanCanRunEveryOp(t *testing.T) {
	cases := []struct {
		name string
		op   string
		args verb.Args
	}{
		{"create", "create", verb.Args{"name": "triage"}},
		{"add", "add", verb.Args{"queue": "research", "payload": "Acme"}},
		{"take", "take", verb.Args{"queue": "research", "request_id": "t"}},
		{"list", "list", nil},
		{"read", "read", verb.Args{"queue": "research"}},
		{"pause", "change", verb.Args{"queue": "research", "paused": true}},
	}
	for _, c := range cases {
		for _, who := range []string{"tyrant", "human"} {
			t.Run(c.name+" "+who, func(t *testing.T) {
				s := newScene(t)
				s.line()
				s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Initech"})
				cred := map[string]workspace.Credential{"tyrant": s.tyrant, "human": s.human}[who]
				args := verb.Args{}
				for k, v := range c.args {
					args[k] = v
				}
				verbtest.Want(t, s.do(cred, c.op, args), obs.OK)
			})
		}
	}
}

// A Rule on the next queue stops a pass: the finish is refused whole, the
// item stays taken by the caller, and declare= passes it on purpose.
func TestARuleRefusesAPass(t *testing.T) {
	s := newScene(t)
	s.line()
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := rules.Insert(ctx, conn, rules.Rule{
			On:        rules.On{Kind: rules.OnFolder, Name: "queues/writing/"},
			Kind:      rules.Title,
			Statement: "Every item for the writers has a title.",
			MadeBy:    store.HumanID,
			MadeAt:    now,
		})
		return err
	})
	s.must(s.human, "add", verb.Args{"queue": "research", "payload": "Acme"})
	s.must(s.tyrant, "take", verb.Args{"queue": "research", "request_id": "a"})
	before := s.puts()
	refused := s.do(s.tyrant, "finish", verb.Args{"id": 1, "result": "Acme summarised", "pass": "writing"})
	verbtest.Want(t, refused, obs.RuleBroken)
	golden(t, "rule_refused", refused.Render())
	if s.state(1) != "taken" {
		t.Fatalf("a refused pass must leave the item taken, got %s", s.state(1))
	}
	if s.puts() != before+1 {
		t.Errorf("a refused finish uploads its log row and nothing else (puts %d → %d)", before, s.puts())
	}
	s.must(s.tyrant, "finish", verb.Args{"id": 1, "result": "Acme summarised",
		"pass": map[string]any{"queue": "writing", "payload": "Write up Acme", "title": "Acme write-up"}})
	if s.state(2) != "waiting" {
		t.Fatal("the pass with a title must be added")
	}
}

// items_kept prunes finished items a bounded number per write, never a
// stuck one, and a journey that crosses a pruned item still reads.
func TestPruning(t *testing.T) {
	s := newScene(t)
	s.line()
	items := []any{}
	for i := 0; i < 30; i++ {
		items = append(items, map[string]any{"payload": "company"})
	}
	s.must(s.human, "add", verb.Args{"queue": "research", "items": items})
	for round := 0; round < 2; round++ {
		s.must(s.tyrant, "take", verb.Args{"queue": "research", "n": 15, "request_id": "r" + string(rune('a'+round))})
	}
	var fin []any
	for id := 1; id <= 29; id++ {
		fin = append(fin, map[string]any{"id": id, "result": "ok"})
	}
	for k := 0; k < len(fin); k += 20 {
		end := min(k+20, len(fin))
		args := verb.Args{"items": fin[k:end]}
		if k == 0 {
			args["items"].([]any)[0] = map[string]any{"id": 1, "result": "ok", "pass": "writing"}
		}
		s.must(s.tyrant, "finish", args)
	}
	s.must(s.tyrant, "fail", verb.Args{"id": 30, "reason": "x", "retry": false})
	s.Setup(func(ctx context.Context, conn *sql.Conn, _ time.Time) error {
		return store.SetWorkspaceSetting(ctx, conn, store.SettingItemsKept, "7d")
	})

	s.Clock.Advance(8 * 24 * time.Hour)
	left := func() int {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
			var n int
			err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_queue_items WHERE queue = 'research'`).Scan(&n)
			return n, err
		})
	}
	// One pass prunes at most its limit (limits.PrunePerWrite on a write).
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		n, err := store.PruneKept(ctx, conn, now, 10)
		if err == nil && n != 10 {
			t.Errorf("pruned %d, want the limit of 10", n)
		}
		return err
	})
	if n := left(); n != 20 {
		t.Fatalf("%d left of 30 after a bounded prune, want 20", n)
	}
	s.must(s.human, "add", verb.Args{"queue": "writing", "payload": "x"}) // every write prunes
	if n := left(); n != 1 {
		t.Fatalf("all done items past items_kept go, the stuck one stays: %d left", n)
	}
	if s.state(30) != "stuck" {
		t.Fatal("a stuck item is never pruned")
	}
	j := s.must(s.human, "read", verb.Args{"id": 31})
	has(t, j.Render(), "since removed under items_kept")
}
