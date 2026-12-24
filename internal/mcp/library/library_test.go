package library

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/mcp/record"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// maxAnswer is the most text any library answer may be.
const maxAnswer = 4 << 10

type scene struct {
	*verbtest.World
	v      verb.Verb
	rec    verb.Verb
	tyrant workspace.Credential
	human  workspace.Credential
}

func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	return &scene{
		World:  w,
		v:      New(Config{Copies: w.Store}),
		rec:    record.New(verbtest.ConfirmKey),
		tyrant: w.Tyrant(),
		human:  w.Human(),
	}
}

func (s *scene) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.Do(s.A, cred, s.v, op, args)
	if n := len(a.Render()); n > maxAnswer {
		s.T.Errorf("library op=%s answered %d bytes, over %d", op, n, maxAnswer)
	}
	return a
}

func (s *scene) ok(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.do(cred, op, args)
	verbtest.Want(s.T, a, obs.OK)
	return a
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	got = verbtest.Scrub(got) + "\n"
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != got {
		t.Fatalf("%s drifted; run with -update if intended.\n--- got\n%s--- want\n%s", path, got, want)
	}
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

func TestAreaCreateDescribeArchiveAndUndo(t *testing.T) {
	s := newScene(t)

	// Dry run creates nothing.
	dry := s.ok(s.tyrant, "area", verb.Args{"name": "finance", "purpose": "Money in and out.", "dry_run": true})
	has(t, dry.Render(), "dry run", "folder finance/: free")
	verbtest.Want(t, s.do(s.tyrant, "area", verb.Args{"name": "finance"}), obs.NotFound)

	// Real create works and prints an undo call.
	a := s.ok(s.tyrant, "area", verb.Args{"name": "finance", "purpose": "Money in and out: statements and reports."})
	has(t, a.Render(), "folder finance/: free", "prefix finance_: free", "undo:       library op=area name=finance archive=true")

	// Area name alone describes it.
	desc := s.ok(s.human, "area", verb.Args{"name": "finance"})
	has(t, desc.Render(), "library: area finance", "purpose: Money in and out: statements and reports.", "folder: finance/", "tables: finance_…")

	// Archive and bring back.
	arch := s.ok(s.tyrant, "area", verb.Args{"name": "finance", "archive": true})
	has(t, arch.Render(), "area finance archived", "undo:       library op=area name=finance archive=false")

	// Archiving an already archived area is a no-op.
	again := s.ok(s.tyrant, "area", verb.Args{"name": "finance", "archive": true})
	has(t, again.Render(), "nothing: the area was already archived")

	back := s.ok(s.human, "area", verb.Args{"name": "finance", "archive": false})
	has(t, back.Render(), "area finance brought back")

	// Structure changes were logged.
	n := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		var count int
		err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_structure_changes WHERE kind = ?`, store.StructArea).Scan(&count)
		return count, err
	})
	if n != 3 {
		t.Fatalf("want 3 area structure changes (create, archive, unarchive), got %d", n)
	}
}

func TestAreaRefusals(t *testing.T) {
	s := newScene(t)
	s.ok(s.tyrant, "area", verb.Args{"name": "finance", "purpose": "Money."})

	cases := []struct {
		name string
		args verb.Args
		code obs.Code
		want string
	}{
		{"reserved library folder", verb.Args{"name": "conventions", "purpose": "x", "folder": "library/sub/"}, obs.BadRequest, "library/"},
		{"duplicate area name", verb.Args{"name": "finance", "purpose": "Duplicate."}, obs.Conflict, "already exists"},
		{"overlapping folder", verb.Args{"name": "fin-sub", "purpose": "x", "folder": "finance/sub/"}, obs.Conflict, "sit inside or around"},
		{"overlapping prefix", verb.Args{"name": "fin2", "purpose": "x", "prefix": "finance_"}, obs.Conflict, "overlaps area finance"},
		{"builtin general cannot be archived", verb.Args{"name": "general", "archive": true}, obs.BadRequest, "built in"},
		{"builtin issues cannot be archived", verb.Args{"name": "issues", "archive": true}, obs.BadRequest, "built in"},
		{"builtin queues cannot be archived", verb.Args{"name": "queues", "archive": true}, obs.BadRequest, "built in"},
		{"unknown area archive", verb.Args{"name": "nowhere", "archive": true}, obs.NotFound, "no area named nowhere"},
		{"unknown area describe", verb.Args{"name": "nowhere"}, obs.NotFound, "no area named nowhere"},
		{"archive with purpose", verb.Args{"name": "finance", "purpose": "x", "archive": true}, obs.BadRequest, "cannot be sent with purpose"},
		{"bad prefix", verb.Args{"name": "ops", "purpose": "x", "prefix": "BAD-PREFIX"}, obs.BadRequest, "argument prefix"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := s.do(s.tyrant, "area", c.args)
			verbtest.Want(t, a, c.code)
			if c.want != "" {
				has(t, a.Render(), c.want)
			}
		})
	}
}

func TestRuleOpThroughLibrary(t *testing.T) {
	s := newScene(t)
	s.ok(s.tyrant, "area", verb.Args{"name": "ops", "purpose": "Runbooks."})

	add := s.ok(s.tyrant, "rule", verb.Args{"action": "add", "on": "area:ops", "kind": "title", "statement": "Every ops note has a title."})
	has(t, add.Render(), "Rule 1", "Every ops note has a title.")

	list := s.ok(s.human, "rule", verb.Args{"action": "list", "on": "area:ops"})
	has(t, list.Render(), "Rule 1", "Every ops note has a title.")

	rem := s.ok(s.tyrant, "rule", verb.Args{"action": "remove", "id": 1})
	has(t, rem.Render(), "Rule 1")

	after := s.ok(s.tyrant, "rule", verb.Args{"action": "list"})
	has(t, after.Render(), "no Rules")
}

func TestView(t *testing.T) {
	s := newScene(t)
	s.ok(s.tyrant, "area", verb.Args{"name": "finance", "purpose": "Money."})
	s.ok(s.tyrant, "rule", verb.Args{"action": "add", "on": "area:finance", "kind": "title", "statement": "Finance notes need a title."})
	verbtest.Want(t, s.Do(s.A, s.tyrant, note.Verb, "write", verb.Args{"path": "library/naming", "title": "Naming notes", "body": "Use lower-case names."}), obs.OK)

	golden(t, "view", s.ok(s.tyrant, "view", nil).Render())
	golden(t, "view_on", s.ok(s.tyrant, "view", verb.Args{"on": "finance/"}).Render())

	// Both colon and space syntax work for on=area and on=table.
	has(t, s.ok(s.tyrant, "view", verb.Args{"on": "area:finance"}).Render(), "library: view · on=area finance", "Rule 1")
	has(t, s.ok(s.tyrant, "view", verb.Args{"on": "area finance"}).Render(), "library: view · on=area finance", "Rule 1")

	// View on library/ shows Conventions under library/.
	has(t, s.ok(s.tyrant, "view", verb.Args{"on": "library/"}).Render(), "Conventions (1 of 1):", "library/naming — Naming notes")

	// View on a table.
	verbtest.Want(t, s.Do(s.A, s.tyrant, s.rec, "sql", verb.Args{"sql": "CREATE TABLE finance_ledger (id INTEGER PRIMARY KEY, amount INTEGER)", "request_id": "sql-view-1"}), obs.OK)
	s.ok(s.tyrant, "rule", verb.Args{"action": "add", "on": "table:finance_ledger", "kind": "required", "columns": []any{"amount"}})
	has(t, s.ok(s.tyrant, "view", verb.Args{"on": "table:finance_ledger"}).Render(), "library: view · on=table finance_ledger", "area finance", "Rule 2")

	// Refusals.
	verbtest.Want(t, s.do(s.tyrant, "view", verb.Args{"on": "area:nowhere"}), obs.NotFound)
	verbtest.Want(t, s.do(s.tyrant, "view", verb.Args{"on": "table:nowhere"}), obs.NotFound)
	verbtest.Want(t, s.do(s.tyrant, "view", verb.Args{"on": "not-a-place"}), obs.BadRequest)
}

func TestDescribeAreaAndTable(t *testing.T) {
	s := newScene(t)
	s.ok(s.tyrant, "area", verb.Args{"name": "finance", "purpose": "Money."})
	s.ok(s.tyrant, "rule", verb.Args{"action": "add", "on": "area:finance", "kind": "title"})
	verbtest.Want(t, s.Do(s.A, s.tyrant, s.rec, "sql", verb.Args{"sql": "CREATE TABLE finance_ledger (id INTEGER PRIMARY KEY, amount INTEGER)", "request_id": "sql-desc-1"}), obs.OK)
	verbtest.Want(t, s.Do(s.A, s.tyrant, s.rec, "describe", verb.Args{"table": "finance_ledger", "description": "General ledger entries."}), obs.OK)
	s.ok(s.tyrant, "rule", verb.Args{"action": "add", "on": "table:finance_ledger", "kind": "no_delete"})

	areaDesc := s.ok(s.tyrant, "describe", verb.Args{"area": "finance"}).Render()
	has(t, areaDesc, "library: area finance", "purpose: Money.", "tables (1): finance_ledger", "Rules (2):")

	tblDesc := s.ok(s.tyrant, "describe", verb.Args{"table": "finance_ledger"}).Render()
	has(t, tblDesc, "library: table finance_ledger", "where: area finance", "description: General ledger entries.", "row history: on", "Rules (1):")

	// Toggle row history off and back on.
	off := s.ok(s.tyrant, "describe", verb.Args{"table": "finance_ledger", "history": "off"})
	has(t, off.Render(), "row history of finance_ledger is off")
	has(t, s.ok(s.tyrant, "describe", verb.Args{"table": "finance_ledger"}).Render(), "row history: off")

	on := s.ok(s.human, "describe", verb.Args{"table": "finance_ledger", "history": "on"})
	has(t, on.Render(), "row history of finance_ledger is on again")

	// Refusals.
	verbtest.Want(t, s.do(s.tyrant, "describe", verb.Args{"area": "nowhere"}), obs.NotFound)
	verbtest.Want(t, s.do(s.tyrant, "describe", verb.Args{"table": "nowhere"}), obs.NotFound)
	verbtest.Want(t, s.do(s.tyrant, "describe", verb.Args{}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "describe", verb.Args{"area": "finance", "table": "finance_ledger"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "describe", verb.Args{"area": "finance", "history": "off"}), obs.BadRequest)
	verbtest.Want(t, s.do(s.tyrant, "describe", verb.Args{"table": "finance_ledger", "history": "maybe"}), obs.BadRequest)
}

func TestRecoverOpThroughLibrary(t *testing.T) {
	s := newScene(t)
	verbtest.Want(t, s.Do(s.A, s.tyrant, s.rec, "sql", verb.Args{"sql": "CREATE TABLE general_items (id INTEGER PRIMARY KEY, label TEXT)", "request_id": "sql-rec-1"}), obs.OK)
	verbtest.Want(t, s.Do(s.A, s.tyrant, s.rec, "sql", verb.Args{"sql": "INSERT INTO general_items (id, label) VALUES (1, 'before')", "request_id": "sql-rec-2"}), obs.OK)
	s.Clock.Advance(time.Minute)
	checkpoint := s.Clock.Now().UTC().Format(time.RFC3339)
	s.Clock.Advance(time.Minute)
	verbtest.Want(t, s.Do(s.A, s.tyrant, s.rec, "sql", verb.Args{"sql": "UPDATE general_items SET label = 'after' WHERE id = 1", "request_id": "sql-rec-3"}), obs.OK)
	s.Clock.Advance(time.Minute)

	recAns := s.ok(s.tyrant, "recover", verb.Args{"table": "general_items", "at": checkpoint})
	has(t, recAns.Render(), "new table general_items_recovered_")
}

func TestLibraryOpsAndExamples(t *testing.T) {
	v := New(Config{})
	wantOps := []string{"area", "rule", "view", "describe", "recover", "workspace"}
	if len(v.Ops) != len(wantOps) {
		t.Fatalf("got %d ops, want %d", len(v.Ops), len(wantOps))
	}
	for i, o := range v.Ops {
		if o.Name != wantOps[i] {
			t.Errorf("op[%d] = %q, want %q", i, o.Name, wantOps[i])
		}
		ex := verb.Example(v, o)
		args := verb.Args{}
		for _, a := range ex.Args {
			if strings.HasPrefix(a.Value, "<") && strings.HasSuffix(a.Value, ">") {
				t.Errorf("op=%s example has placeholder: %s", o.Name, ex)
			}
			args[a.Name] = a.Value
		}
		if _, err := o.Build(args); err != nil {
			t.Errorf("op=%s example %s refused: %v", o.Name, ex, err)
		}
	}
}
