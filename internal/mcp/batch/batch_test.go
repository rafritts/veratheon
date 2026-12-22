package batch

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func golden(t *testing.T, name, got string) {
	t.Helper()
	got = verbtest.Scrub(got) + "\n"
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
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

// afters counts the After calls of the probe verb.
var afters int

// probe is a verb whose op does nothing in the file and has an After, and
// one op that redeems a code, to test what a batch carries.
var probe = verb.Verb{Name: "probe", Ops: []verb.Op{
	{Name: "touch", Mutates: true, Build: func(verb.Args) (verb.Work, error) {
		return verb.Work{
			Run: func(context.Context, *workspace.Tx) (answer.Answer, error) {
				return answer.Answer{Status: &answer.Status{Did: "probe touch"}}, nil
			},
			After: func(context.Context) { afters++ },
		}, nil
	}},
	{Name: "wait", Mutates: true, Build: func(verb.Args) (verb.Work, error) {
		return verb.Work{Wait: time.Second, Run: func(context.Context, *workspace.Tx) (answer.Answer, error) { return answer.Answer{}, nil }}, nil
	}},
	{Name: "redeem", Mutates: true, Redeems: true, Build: func(verb.Args) (verb.Work, error) {
		return verb.Work{Run: func(context.Context, *workspace.Tx) (answer.Answer, error) { return answer.Answer{}, nil }}, nil
	}},
	{Name: "noop", Mutates: true, Build: func(verb.Args) (verb.Work, error) {
		return verb.Work{Run: func(_ context.Context, tx *workspace.Tx) (answer.Answer, error) {
			tx.Unchanged()
			return answer.Answer{Body: "already done"}, nil
		}}, nil
	}},
}}

type scene struct {
	*verbtest.World
	lib, bot workspace.Credential
	verb     verb.Verb
}

func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{World: w, lib: w.Redeem("keeper", store.KindBot, store.RankLibrarian), bot: w.Redeem("fin-bot", store.KindBot, store.RankWorking)}
	verbtest.Want(t, s.Do(s.A, s.lib, note.Verb, "write", verb.Args{"path": "secret/plan", "body": "x\n"}), obs.OK)
	s.verb = New([]verb.Verb{note.Verb, comment.Verb, probe})
	return s
}

func (s *scene) batch(cred workspace.Credential, args verb.Args) answer.Answer {
	s.T.Helper()
	return s.Do(s.A, cred, s.verb, "run", args)
}

func write(path, body string) map[string]any {
	return map[string]any{"verb": "note", "op": "write", "path": path, "body": body}
}

func notes(s *scene) []string {
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) ([]string, error) {
		ns, err := store.NoteInfosUnder(ctx, conn, "general/")
		var out []string
		for _, n := range ns {
			out = append(out, n.Path)
		}
		return out, err
	})
}

func TestThreeWritesAreOneUpload(t *testing.T) {
	s := newScene(t)
	before := s.Store.Count(memstore.OpPut)
	a := s.batch(s.bot, verb.Args{"steps": []any{write("general/a", "one\n"), write("general/b", "two\n"), write("general/c", "three\n")}})
	verbtest.Want(t, a, obs.OK)
	if puts := s.Store.Count(memstore.OpPut) - before; puts != 1 {
		t.Fatalf("a batch of three made %d uploads", puts)
	}
	golden(t, "applied", a.Render())
	if got := strings.Join(notes(s), ","); got != "general/a,general/b,general/c" {
		t.Fatalf("notes: %s", got)
	}
}

func TestAFailingStepChangesNothing(t *testing.T) {
	s := newScene(t)
	a := s.batch(s.bot, verb.Args{"steps": []any{write("general/a", "one\n"), write("secret/b", "two\n"), write("general/c", "three\n")}})
	verbtest.Want(t, a, obs.NoWriteGrant)
	golden(t, "refused", a.Render())
	if got := notes(s); len(got) != 0 {
		t.Fatalf("a refused batch left %v", got)
	}

	c := s.batch(s.bot, verb.Args{"continue": true, "steps": []any{write("general/a", "one\n"), write("secret/b", "two\n"), write("general/c", "three\n")}})
	verbtest.Want(t, c, obs.OK)
	has(t, c.Render(), "2 of 3 steps applied as one change, 1 refused and left out", "2  note op=write: refused (no_write_grant)", "desk op=file")
	if got := strings.Join(notes(s), ","); got != "general/a,general/c" {
		t.Fatalf("notes: %s", got)
	}
}

func TestDryRunPreviewsEveryStep(t *testing.T) {
	s := newScene(t)
	puts := s.Store.Count(memstore.OpPut)
	a := s.batch(s.bot, verb.Args{"dry_run": true, "steps": []any{write("general/a", "one\n"), write("general/b", "two\n")}})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "1  note write", "2  note write")
	if got := notes(s); len(got) != 0 || s.Store.Count(memstore.OpPut) != puts {
		t.Fatalf("a dry run left %v, puts %d → %d", got, puts, s.Store.Count(memstore.OpPut))
	}
}

func TestWhatABatchCannotCarry(t *testing.T) {
	s := newScene(t)
	cases := []struct {
		name string
		step map[string]any
		code obs.Code
		want string
	}{
		{"a batch", map[string]any{"verb": "batch", "steps": []any{}}, obs.BadRequest, "cannot contain a batch"},
		{"a redemption", map[string]any{"verb": "probe", "op": "redeem"}, obs.BadRequest, "spends a one-time code"},
		{"a wait", map[string]any{"verb": "probe", "op": "wait"}, obs.BadRequest, "wait= cannot be part of a batch"},
		{"a confirmation", map[string]any{"verb": "note", "op": "write", "confirm": "AB12"}, obs.BadRequest, "two calls of its own"},
		{"a read", map[string]any{"verb": "note", "op": "read", "path": "general/a"}, obs.BadRequest, "changes nothing, so it is not a step"},
		{"a whole-call argument", map[string]any{"verb": "note", "op": "write", "body": "x", "dry_run": true}, obs.BadRequest, "may not carry dry_run"},
		{"an unknown verb", map[string]any{"verb": "teleport"}, obs.BadRequest, `"teleport" is not one a step can run`},
		{"a misspelt argument", map[string]any{"verb": "note", "op": "write", "bdy": "x"}, obs.BadRequest, `does not take "bdy"`},
		{"a higher rank's op", map[string]any{"verb": "comment", "op": "assign", "id": "c1", "to": "@keeper"}, obs.RankRequired, "rank librarian or above"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := s.batch(s.bot, verb.Args{"steps": []any{write("general/a", "one\n"), c.step}})
			verbtest.Want(t, a, c.code)
			has(t, a.Render(), "Step 2 of 2", c.want, "nothing was changed")
		})
	}
	if got := notes(s); len(got) != 0 {
		t.Fatalf("refused batches left %v", got)
	}
	verbtest.Want(t, s.batch(s.bot, verb.Args{"steps": []any{}}), obs.BadRequest)
	many := make([]any, MaxSteps+1)
	for i := range many {
		many[i] = write("general/x", "x")
	}
	verbtest.Want(t, s.batch(s.bot, verb.Args{"steps": many}), obs.BadRequest)
}

// A step's After runs once, when the whole batch is accepted, and only for
// steps that changed something; not for a replay of the batch, a dry run,
// or a batch refused as a whole.
func TestAfterRunsForAppliedSteps(t *testing.T) {
	s := newScene(t)
	touch := map[string]any{"verb": "probe", "op": "touch"}
	cases := []struct {
		name  string
		args  verb.Args
		code  obs.Code
		after int
	}{
		{"accepted", verb.Args{"continue": true, "request_id": "b1", "steps": []any{touch, write("secret/x", "x"), touch}}, obs.OK, 2},
		{"replayed", verb.Args{"continue": true, "request_id": "b1", "steps": []any{touch, write("secret/x", "x"), touch}}, obs.OK, 0},
		{"dry run", verb.Args{"dry_run": true, "steps": []any{touch, touch}}, obs.OK, 0},
		{"refused", verb.Args{"request_id": "b2", "steps": []any{touch, write("secret/x", "x")}}, obs.NoWriteGrant, 0},
	}
	for _, c := range cases {
		afters = 0
		a := s.batch(s.bot, c.args)
		if a.Code() != c.code || afters != c.after {
			t.Errorf("%s: After ran %d times, want %d; got:\n%s", c.name, afters, c.after, a.Render())
		}
	}
}

// A step that returns Status == nil and calls Unchanged must neither panic
// nor roll back earlier writes in the same batch.
func TestBatchStepWithoutStatusAndUnchangedKeepsEarlierWrites(t *testing.T) {
	s := newScene(t)
	noop := map[string]any{"verb": "probe", "op": "noop"}
	a := s.batch(s.bot, verb.Args{"request_id": "b_noop", "steps": []any{write("general/kept", "hello\n"), noop}})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "2 of 2 steps applied", "probe op=noop: already done", "step 2 changed nothing")
	got := notes(s)
	if len(got) != 1 || got[0] != "general/kept" {
		t.Fatalf("earlier write lost: notes = %v", got)
	}
}
