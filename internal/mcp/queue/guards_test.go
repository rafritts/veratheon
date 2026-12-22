package queue_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Who may call what on a queue made with the defaults: every op, as every
// kind of caller. The developer writes nothing.
func TestWhoMayCallWhat(t *testing.T) {
	ok, rd, wr, mg := obs.OK, obs.NoReadGrant, obs.NoWriteGrant, obs.NoManageGrant
	support, dev := obs.NotForSupport, obs.DeveloperReadOnly
	cases := []struct {
		name string
		op   string
		args verb.Args
		want map[string]obs.Code
	}{
		{"create", "create", verb.Args{"name": "triage"}, map[string]obs.Code{
			"working": mg, "librarian": ok, "chief": ok, "human": ok, "guest": mg, "support": support, "developer": dev}},
		{"add", "add", verb.Args{"queue": "research", "payload": "Acme"}, map[string]obs.Code{
			"working": ok, "librarian": ok, "chief": ok, "human": ok, "guest": rd, "support": support, "developer": dev}},
		{"take", "take", verb.Args{"queue": "research", "request_id": "t"}, map[string]obs.Code{
			"working": ok, "librarian": ok, "chief": ok, "human": ok, "guest": wr, "support": support, "developer": dev}},
		{"list", "list", nil, map[string]obs.Code{
			"working": ok, "librarian": ok, "chief": ok, "human": ok, "guest": ok, "support": ok, "developer": ok}},
		{"read", "read", verb.Args{"queue": "research"}, map[string]obs.Code{
			"working": ok, "librarian": ok, "chief": ok, "human": ok, "guest": rd, "support": ok, "developer": ok}},
		{"pause", "change", verb.Args{"queue": "research", "paused": true}, map[string]obs.Code{
			"working": mg, "librarian": ok, "chief": ok, "human": ok, "guest": rd, "support": support, "developer": dev}},
	}
	for _, c := range cases {
		for who, want := range c.want {
			t.Run(c.name+" "+who, func(t *testing.T) {
				s := newScene(t)
				s.line()
				s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Initech"})
				cred := map[string]workspace.Credential{"working": s.scout, "librarian": s.keeper, "chief": s.cos, "human": s.human,
					"guest": s.guest, "support": s.support, "developer": s.developer}[who]
				before := s.puts()
				args := verb.Args{}
				for k, v := range c.args {
					args[k] = v
				}
				if who == "support" {
					args["why"] = "the human asked for it"
				}
				a := s.do(cred, c.op, args)
				verbtest.Want(t, a, want)
				// Support's refusal is logged in its own write, as every
				// refusal is; the developer writes nothing at all.
				if who == "developer" && s.puts() != before {
					t.Errorf("the developer changed the workspace")
				}
			})
		}
	}
}

// Only the vetters take from vetting, and the sweepers add but do not
// take: the Grants create seeds, and the two calls that change them.
func TestTakersAndAdders(t *testing.T) {
	s := newScene(t)
	made := s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}})
	has(t, made.Render(), "group vetters write on queues/vetting/", "group everyone read on queues/vetting/",
		"library op=revoke who=@vetters level=write on=queues/vetting/", "library op=revoke who=@everyone level=read on=queues/vetting/")

	s.must(s.scout, "add", verb.Args{"queue": "vetting", "payload": "lead 1"})
	refused := s.do(s.scout, "take", verb.Args{"queue": "vetting", "request_id": "x"})
	verbtest.Want(t, refused, obs.NoWriteGrant)
	golden(t, "grant_refused", refused.Render())
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "y"})

	// The sweepers add but do not take, and nobody else adds.
	s.Do(s.A, s.keeper, s.lib, "revoke", verb.Args{"who": "@everyone", "level": "read", "on": "queues/vetting/"})
	verbtest.Want(t, s.Do(s.A, s.keeper, s.lib, "grant", verb.Args{"who": "@sweepers", "level": "read", "on": "queues/vetting/"}), obs.OK)
	s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": "lead 2"})
	verbtest.Want(t, s.do(s.sales, "take", verb.Args{"queue": "vetting", "request_id": "z"}), obs.NoWriteGrant)
	verbtest.Want(t, s.do(s.scout, "add", verb.Args{"queue": "vetting", "payload": "lead 3"}), obs.NoReadGrant)
}

// A Rule on the next queue stops a pass: the finish is refused whole, the
// item stays taken by the caller, and declare= passes it on purpose.
func TestARuleRefusesAPass(t *testing.T) {
	s := newScene(t)
	s.line()
	verbtest.Want(t, s.Do(s.A, s.keeper, s.lib, "rule", verb.Args{"action": "add", "on": "queues/writing/", "kind": "title",
		"statement": "Every item for the writers has a title."}), obs.OK)
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Acme"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	before := s.puts()
	refused := s.do(s.scout, "finish", verb.Args{"id": 1, "result": "Acme summarised", "pass": "writing"})
	verbtest.Want(t, refused, obs.RuleBroken)
	golden(t, "rule_refused", refused.Render())
	if s.state(1) != "taken" {
		t.Fatalf("a refused pass must leave the item taken, got %s", s.state(1))
	}
	if s.puts() != before+1 {
		t.Errorf("a refused finish uploads its log row and nothing else (puts %d → %d)", before, s.puts())
	}
	s.must(s.scout, "finish", verb.Args{"id": 1, "result": "Acme summarised",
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
	s.must(s.sales, "add", verb.Args{"queue": "research", "items": items})
	for round := 0; round < 2; round++ {
		took := s.must(s.scout, "take", verb.Args{"queue": "research", "n": 15, "request_id": "r" + string(rune('a'+round))})
		_ = took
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
		s.must(s.scout, "finish", args)
	}
	s.must(s.scout, "fail", verb.Args{"id": 30, "reason": "x", "retry": false})
	verbtest.Want(t, s.Do(s.A, s.keeper, s.lib, "workspace", verb.Args{"items_kept": "7d", "why": "keep the file small"}), obs.OK)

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
	s.must(s.sales, "add", verb.Args{"queue": "writing", "payload": "x"}) // every write prunes
	if n := left(); n != 1 {
		t.Fatalf("all done items past items_kept go, the stuck one stays: %d left", n)
	}
	if s.state(30) != "stuck" {
		t.Fatal("a stuck item is never pruned")
	}
	j := s.must(s.keeper, "read", verb.Args{"id": 31})
	has(t, j.Render(), "since removed under items_kept")
}
