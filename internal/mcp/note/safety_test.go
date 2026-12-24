package note

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage"
	"github.com/rafritts/veratheon/internal/storage/memstore"
)

func TestADryRunReportsAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.ok(e.tyrant, "write", verb.Args{"path": "general/memo", "body": memo})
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
		a := e.do(e.tyrant, c.op, c.args)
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
	verbtest.Want(t, e.do(e.human, "write", verb.Args{"path": "general/memo", "body": "y", "dry_run": true}), obs.Conflict)
}

// The write path may run an op more than once, on fresh copies of the file,
// when another machine's upload lands first. The note must end at the right
// version with one version row per change.
func TestAnOpThatRunsAgainLeavesOneVersion(t *testing.T) {
	e := newEnv(t)
	base := "one\ntwo\nthree\nfour\nfive\n"
	e.ok(e.tyrant, "write", verb.Args{"path": "general/memo", "body": base})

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
		got := e.on(e.B, e.human, "edit", verb.Args{"path": "general/memo", "edits": edits("five", "five, by human")})
		if got.Refused() {
			t.Errorf("other machine: %s", got.Render())
		}
	})
	a := e.do(e.tyrant, "write", verb.Args{"path": "general/memo", "based_on": 1, "body": strings.Replace(base, "one", "one, by tyrant", 1)})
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
	if !strings.Contains(n.Body, "one, by tyrant") || !strings.Contains(n.Body, "five, by human") {
		t.Fatalf("%q", n.Body)
	}
}

func TestARetryWithTheSameRequestIDChangesNothingMore(t *testing.T) {
	e := newEnv(t)
	args := verb.Args{"path": "general/log", "mode": "append", "body": "once\n", "request_id": "r1"}
	first := e.ok(e.tyrant, "write", args)
	again := e.on(e.B, e.tyrant, "write", args)
	if again.Render() != first.Render() {
		t.Fatalf("a retry gets the first answer:\n%s\n---\n%s", first.Render(), again.Render())
	}
	if e.note("general/log").Body != "once\n" || e.versions("general/log") != 1 {
		t.Fatal("a retry appends nothing")
	}
}
