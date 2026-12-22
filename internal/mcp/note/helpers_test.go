package note

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// MaxAnswerBytes is the most text any note answer may be. A read carries
// up to limits.ReadBytes of the note; everything else is far smaller.
const MaxAnswerBytes = limits.ReadBytes + 4<<10

// env is a World with the bots most tests need: two working bots and a
// guest.
type env struct {
	*verbtest.World
	sales, finance, guest workspace.Credential
	librarian             workspace.Credential // only where a test redeems one
}

func newEnv(t *testing.T) *env {
	w := verbtest.New(t)
	return &env{
		World:   w,
		sales:   w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		finance: w.Redeem("finance-bot", store.KindBot, store.RankWorking),
		guest:   w.Redeem("coder", store.KindGuest, store.RankNone),
	}
}

// do runs a note op on machine A, and holds every answer to the size budget.
func (e *env) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	e.T.Helper()
	return e.on(e.A, cred, op, args)
}

func (e *env) on(m verbtest.Machine, cred workspace.Credential, op string, args verb.Args) answer.Answer {
	e.T.Helper()
	a := e.Do(m, cred, Verb, op, args)
	if n := len(a.Render()); n > MaxAnswerBytes {
		e.T.Errorf("note op=%s answered %d bytes, over the %d budget", op, n, MaxAnswerBytes)
	}
	return a
}

// ok runs an op that must succeed.
func (e *env) ok(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	e.T.Helper()
	a := e.do(cred, op, args)
	verbtest.Want(e.T, a, obs.OK)
	return a
}

func (e *env) note(path string) store.Note {
	e.T.Helper()
	return verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) (store.Note, error) {
		return store.NoteByPath(ctx, conn, path)
	})
}

func (e *env) versions(path string) int {
	e.T.Helper()
	n := e.note(path)
	return verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		vs, err := store.NoteVersions(ctx, conn, n.ID, 0, 1000)
		return len(vs), err
	})
}

func (e *env) exists(path string) bool {
	e.T.Helper()
	return verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		_, err := store.NoteByPath(ctx, conn, path)
		if obs.CodeOf(err) == obs.NotFound {
			return false, nil
		}
		return err == nil, err
	})
}

// golden compares rendered text with testdata/<name>.golden; -update
// rewrites it.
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

func hasNot(t *testing.T, text string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(text, n) {
			t.Errorf("must not contain %q:\n%s", n, text)
		}
	}
}

func edits(pairs ...string) []any {
	var out []any
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, map[string]any{"old": pairs[i], "new": pairs[i+1]})
	}
	return out
}
