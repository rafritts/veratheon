package source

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
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

type scene struct {
	*verbtest.World
	sales, finance workspace.Credential
}

func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{World: w,
		sales:   w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		finance: w.Redeem("finance-bot", store.KindBot, store.RankWorking)}
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		for _, err := range []error{
			store.InsertArea(ctx, conn, store.Area{Name: "finance", Purpose: "Money.", Folder: "finance/", CreatedAt: now}),
			store.InsertGrant(ctx, conn, store.Grant{PrincipalID: "p_finance-bot", Level: "write", OnKind: "area", Target: "finance", MadeAt: now}),
		} {
			if err != nil {
				return err
			}
		}
		return nil
	})
	return s
}

func (s *scene) ok(cred workspace.Credential, v verb.Verb, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.Do(s.A, cred, v, op, args)
	verbtest.Want(s.T, a, obs.OK)
	return a
}

// Lineage declared with a write, with source op=declare and through a
// pointer is traced both ways as a small tree; items the caller may not
// read are counted, not named.
func TestDeclareAndTrace(t *testing.T) {
	s := newScene(t)
	s.ok(s.finance, note.Verb, "write", verb.Args{"path": "finance/raw", "body": "numbers"})
	s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/call", "body": "notes from the call"})
	pt := s.ok(s.sales, Verb, "point", verb.Args{"name": "pr-7", "system": "github", "address": "https://example.com/pr/7", "area": "general", "description": "The fix."})
	has(t, pt.Render(), "did:        source point  pr-7", "undo:       source op=unpoint name=pr-7")
	s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/report", "body": "the report",
		"sources": []any{"general/call", "#finance/raw", "pr-7", "the October call", "#general/nope"}})
	s.ok(s.sales, note.Verb, "write", verb.Args{"path": "general/summary", "body": "short", "sources": []any{"#general/report"}})

	d := s.ok(s.sales, Verb, "declare", verb.Args{"item": "general/report", "sources": []any{"general/call", "an email from Ann"}})
	golden(t, "declare", d.Render())
	has(t, d.Render(), "changed:    1 source added", `"an email from Ann" (text)`, "sources: 6 declared · already declared before: 1", "source op=trace item=general/report")

	tr := s.ok(s.sales, Verb, "trace", verb.Args{"item": "general/report"})
	golden(t, "trace", tr.Render())
	has(t, tr.Render(), "trace: general/report (note)", "made from (6 links):", "general/call (note)", "a note you hold no Grant to read",
		"pr-7 (pointer · github · https://example.com/pr/7)", `"the October call" (text)`, `"#general/nope" (text)`,
		"used by (1 link):", "general/summary (note)")
	hasNot(t, tr.Render(), "finance/raw")

	up := s.ok(s.sales, Verb, "trace", verb.Args{"item": "general/summary", "depth": 2})
	has(t, up.Render(), "    general/report (note)\n      general/call (note)")
	fromPointer := s.ok(s.sales, Verb, "trace", verb.Args{"item": "pr-7"})
	has(t, fromPointer.Render(), "trace: pr-7 (pointer", "used by (1 link):", "general/report (note)")
	hasNot(t, fromPointer.Render(), "made from")

	verbtest.Want(t, s.Do(s.A, s.sales, Verb, "declare", verb.Args{"item": "finance/raw", "sources": []any{"x"}}), obs.NoWriteGrant)
	nf := s.Do(s.A, s.sales, Verb, "trace", verb.Args{"item": "general/reprt"})
	verbtest.Want(t, nf, obs.NotFound)
	has(t, nf.Render(), "fix:     source op=trace item=general/report")

	un := s.ok(s.sales, Verb, "unpoint", verb.Args{"name": "pr-7"})
	has(t, un.Render(), "lineage: 1 item name it as a source; they keep it, shown as unpointed",
		`undo:       source op=point name=pr-7 system=github address=https://example.com/pr/7 area=general description="The fix."`)
	has(t, s.ok(s.sales, Verb, "trace", verb.Args{"item": "general/report"}).Render(), "pr-7 (pointer · unpointed)")
	back := s.ok(s.sales, Verb, "point", verb.Args{"name": "pr-7", "system": "github", "address": "https://example.com/pr/7", "area": "general"})
	has(t, back.Render(), "pointer brought back")
	verbtest.Want(t, s.Do(s.A, s.sales, Verb, "point", verb.Args{"name": "x", "system": "s", "address": "a", "area": "finance"}), obs.NoWriteGrant)
	verbtest.Want(t, s.Do(s.A, s.sales, Verb, "point", verb.Args{"name": "pr-7", "system": "s", "address": "a", "area": "general"}), obs.Conflict)
	na := s.Do(s.A, s.sales, Verb, "point", verb.Args{"name": "y", "system": "s", "address": "a", "area": "genral"})
	verbtest.Want(t, na, obs.NotFound)
	has(t, na.Render(), "area=general")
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

func hasNot(t *testing.T, text string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(text, n) {
			t.Errorf("must not contain %q:\n%s", n, text)
		}
	}
}
