package note

import (
	"context"
	"database/sql"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestGrantRefusalsSayWhatIsHeldAndHowToAsk(t *testing.T) {
	e := newEnv(t)
	e.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if err := store.InsertGroup(ctx, conn, "readers", "read finance", now); err != nil {
			return err
		}
		if err := store.AddMember(ctx, conn, "readers", "p_sales-bot", now); err != nil {
			return err
		}
		if err := store.SetCustodian(ctx, conn, "folder", "finance/", "p_finance-bot", now); err != nil {
			return err
		}
		return store.InsertGrant(ctx, conn, store.Grant{Group: "readers", Level: "read", OnKind: "folder", Target: "finance/", MadeAt: now})
	})
	e.ok(e.finance, "write", verb.Args{"path": "home/finance-bot/secret", "body": "the secret marker"})
	e.ok(e.finance, "write", verb.Args{"path": "finance/q3", "body": "x"})

	// Inside its home folder a working bot needs no Grant.
	e.ok(e.sales, "write", verb.Args{"path": "home/sales-bot/draft", "body": "x"})

	cases := []struct {
		name  string
		op    string
		args  verb.Args
		code  obs.Code
		wants []string
	}{
		{"write in another bot's home folder", "write", verb.Args{"path": "home/finance-bot/x", "body": "y"}, obs.NoWriteGrant,
			[]string{"missing: write on home/finance-bot/", "you have: nothing here", "custodian: finance-bot"}},
		{"read another bot's home folder", "read", verb.Args{"path": "home/finance-bot/secret"}, obs.NoReadGrant,
			[]string{"missing: read on home/finance-bot/", "custodian: finance-bot"}},
		{"write where it may only read", "edit", verb.Args{"path": "finance/q3", "edits": edits("x", "y")}, obs.NoWriteGrant,
			[]string{"missing: write on finance/", "you have: read, through group readers", "custodian: finance-bot"}},
		{"status needs read", "status", verb.Args{"path": "home/finance-bot/secret"}, obs.NoReadGrant, nil},
		{"restore needs write", "restore", verb.Args{"path": "finance/q3", "version": 1}, obs.NoWriteGrant, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := e.do(e.sales, c.op, c.args)
			verbtest.Want(t, a, c.code)
			text := a.Render()
			has(t, text, c.wants...)
			has(t, text, "fix:     desk op=file ask=\"I need the Grant for ")
			hasNot(t, text, "the secret marker")
		})
	}
	g := e.do(e.guest, "write", verb.Args{"path": "general/x", "body": "y"})
	verbtest.Want(t, g, obs.NoWriteGrant)
	has(t, g.Render(), "missing: write on general/", "you have: nothing here", "custodian: the human (there is no librarian or Chief of Staff)")

	rows := verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) ([]store.LogEntry, error) {
		return store.LogRows(ctx, conn, 1000)
	})
	logged := false
	for _, r := range rows {
		if r.Verb == "note" && r.Op == "write" && r.Missing == "write on home/finance-bot/" && r.Outcome == "refused" {
			logged = true
		}
	}
	if !logged {
		t.Fatal("a refusal is logged with what was missing")
	}

	// A near miss never offers a path the caller could not read.
	nf := e.do(e.sales, "read", verb.Args{"path": "general/secret"})
	verbtest.Want(t, nf, obs.NotFound)
	hasNot(t, nf.Render(), "home/finance-bot/secret")
	list := e.ok(e.sales, "list", verb.Args{"folder": "home"}).Render()
	has(t, list, "home/sales-bot/draft", "1 more you hold no Grant to read")
	hasNot(t, list, "secret")
}

func TestADryRunReportsAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": memo})
	puts := e.Store.Count(memstore.OpPut)
	cases := []struct {
		op   string
		args verb.Args
		did  string
	}{
		{"write", verb.Args{"path": "general/new", "body": "x"}, "note write  general/new  (version 1)"},
		{"write", verb.Args{"path": "general/memo", "based_on": 1, "body": "replaced"}, "note write  general/memo  (version 2)"},
		{"write", verb.Args{"path": "general/memo", "mode": "append", "body": "more"}, "note write  general/memo  (version 2)"},
		{"edit", verb.Args{"path": "general/memo", "edits": edits("40", "45")}, "note edit  general/memo  (version 2)"},
		{"restore", verb.Args{"path": "general/memo", "version": 1}, ""},
	}
	for _, c := range cases {
		c.args["dry_run"] = true
		a := e.do(e.sales, c.op, c.args)
		if c.did == "" {
			// Restoring the current text changes nothing, dry run or not.
			if a.Status != nil {
				t.Fatalf("%s", a.Render())
			}
			continue
		}
		verbtest.Want(t, a, obs.OK)
		has(t, a.Render(), dryRunLead, c.did+"  · dry run: not applied")
	}
	if e.Store.Count(memstore.OpPut) != puts {
		t.Fatal("a dry run uploads nothing")
	}
	if e.exists("general/new") || e.note("general/memo").Version != 1 || e.versions("general/memo") != 1 {
		t.Fatal("a dry run changes nothing")
	}
	// A refused dry run is refused the same way.
	verbtest.Want(t, e.do(e.guest, "write", verb.Args{"path": "general/x", "body": "y", "dry_run": true}), obs.NoWriteGrant)
}

// The write path may run an op more than once, on fresh copies of the file,
// when another machine's upload lands first. The note must end at the right
// version with one version row per change.
func TestAnOpThatRunsAgainLeavesOneVersion(t *testing.T) {
	e := newEnv(t)
	base := "one\ntwo\nthree\nfour\nfive\n"
	e.ok(e.sales, "write", verb.Args{"path": "general/memo", "body": base})

	var slipped atomic.Int32
	var busy atomic.Bool
	e.Store.OnCall(func(c memstore.Call) {
		if c.Op != memstore.OpPut || c.After || c.Key != storage.CurrentKey(verbtest.WorkspaceID) || slipped.Load() >= 1 {
			return
		}
		if !busy.CompareAndSwap(false, true) {
			return
		}
		defer busy.Store(false)
		slipped.Add(1)
		got := e.on(e.B, e.finance, "edit", verb.Args{"path": "general/memo", "edits": edits("five", "five, by finance")})
		if got.Refused() {
			t.Errorf("other machine: %s", got.Render())
		}
	})
	a := e.do(e.sales, "write", verb.Args{"path": "general/memo", "based_on": 1, "body": strings.Replace(base, "one", "one, by sales", 1)})
	e.Store.OnCall(nil)
	verbtest.Want(t, a, obs.OK)
	if slipped.Load() != 1 {
		t.Fatalf("the upload was refused %d times, want 1", slipped.Load())
	}
	has(t, a.Render(), "note write  general/memo  (version 3)", "carried across")
	n := e.note("general/memo")
	if n.Version != 3 || e.versions("general/memo") != 3 {
		t.Fatalf("want version 3 with 3 version rows, got %d with %d", n.Version, e.versions("general/memo"))
	}
	if !strings.Contains(n.Body, "one, by sales") || !strings.Contains(n.Body, "five, by finance") {
		t.Fatalf("%q", n.Body)
	}
}

func TestARetryWithTheSameRequestIDChangesNothingMore(t *testing.T) {
	e := newEnv(t)
	args := verb.Args{"path": "general/log", "mode": "append", "body": "once\n", "request_id": "r1"}
	first := e.ok(e.sales, "write", args)
	again := e.on(e.B, e.sales, "write", args)
	if again.Render() != first.Render() {
		t.Fatalf("a retry gets the first answer:\n%s\n---\n%s", first.Render(), again.Render())
	}
	if e.note("general/log").Body != "once\n" || e.versions("general/log") != 1 {
		t.Fatal("a retry appends nothing")
	}
}
