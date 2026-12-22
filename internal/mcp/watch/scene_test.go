package watch_test

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/desk"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/find"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/look"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/source"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/staff"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/watch"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// maxAnswer is the most text any watch answer may be: about a screen.
const maxAnswer = 4 << 10

// scene is a small team that has done a day's work: areas, a group, a
// Grant, notes, refusals, a desk request granted, a Rule declared around.
type scene struct {
	*verbtest.World
	verbs                             []verb.Verb
	watch, lib                        verb.Verb
	chief, keeper, runner, sales, gst workspace.Credential
}

func newWorld(t *testing.T) *scene {
	w := verbtest.New(t)
	lib := library.New(library.Config{MCPURL: "https://mcp.veratheon.test/mcp"})
	others := []verb.Verb{look.Verb, note.Verb, source.Verb, desk.Verb, lib, staff.New(library.Config{})}
	s := &scene{World: w, lib: lib, watch: watch.New(others)}
	// enter is built from a PAT signer in the registry; only its names
	// matter here, so offered calls to it can be checked.
	enter := verb.Verb{Name: "enter", Ops: []verb.Op{{Name: "request"}, {Name: "briefing"}, {Name: "guide"}}}
	s.verbs = append(others, s.watch, enter, find.Verb)
	s.chief = w.Redeem("helper", store.KindBot, store.RankChiefOfStaff)
	s.keeper = w.Redeem("keeper", store.KindBot, store.RankLibrarian)
	s.runner = w.Redeem("runner", store.KindBot, store.RankWorking)
	s.sales = w.Redeem("sales-bot", store.KindBot, store.RankWorking)
	s.gst = w.Redeem("coder", store.KindGuest, store.RankNone)
	// The seed is stamped with the wall clock; put it on the test's clock
	// so answers that say how long ago it was made are stable.
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		start := store.FormatTime(verbtest.Start)
		for _, q := range []string{`UPDATE v_grants SET made_at = ?`, `UPDATE v_areas SET created_at = ?`,
			`UPDATE v_groups SET created_at = ?`, `UPDATE v_custody SET since = ?`} {
			if _, err := conn.ExecContext(ctx, q, start); err != nil {
				return err
			}
		}
		return nil
	})
	return s
}

// newScene is newWorld after a morning's work.
func newScene(t *testing.T) *scene {
	s := newWorld(t)
	s.must(s.keeper, s.lib, "area", verb.Args{"name": "ops", "purpose": "Runbooks and incident notes."})
	s.must(s.keeper, s.lib, "group", verb.Args{"name": "crew", "purpose": "Bots that run operations."})
	s.must(s.keeper, s.lib, "group", verb.Args{"name": "idle", "purpose": "Nobody yet."})
	s.must(s.keeper, s.lib, "join", verb.Args{"who": "@runner", "group": "crew"})
	s.must(s.keeper, s.lib, "grant", verb.Args{"who": "@crew", "level": "read", "on": "area ops"})
	s.must(s.keeper, s.lib, "custody", verb.Args{"on": "ops/", "to": "@keeper"})
	s.must(s.keeper, note.Verb, "write", verb.Args{"path": "ops/runbook", "title": "Runbook", "body": "# Runbook\nRestart it.\n"})
	s.must(s.keeper, s.lib, "rule", verb.Args{"action": "add", "on": "ops/", "kind": "title", "statement": "Every ops note has a title."})

	s.Clock.Advance(time.Hour)
	for range 3 {
		s.must(s.runner, note.Verb, "read", verb.Args{"path": "ops/runbook"})
	}
	for range 2 {
		s.want(s.runner, note.Verb, "write", verb.Args{"path": "ops/incidents", "body": "none yet"}, obs.NoWriteGrant)
	}
	for range 4 {
		s.want(s.sales, note.Verb, "write", verb.Args{"path": "ops/leads", "body": "x"}, obs.NoWriteGrant)
	}
	s.want(s.sales, note.Verb, "read", verb.Args{"path": "ops/runbook"}, obs.NoReadGrant)
	s.must(s.runner, desk.Verb, "file", verb.Args{"ask": "I need the Grant for write on ops/", "want": "write on ops/", "why": "to log incidents"})
	s.must(s.sales, desk.Verb, "file", verb.Args{"ask": "I need the Grant for write on ops/", "want": "write on ops/", "why": "to keep leads"})

	s.Clock.Advance(20 * time.Minute)
	s.must(s.keeper, desk.Verb, "resolve", verb.Args{"id": "d1", "decision": "granted", "note": "for incidents"})
	s.want(s.runner, note.Verb, "write", verb.Args{"path": "ops/incidents", "body": "none yet"}, obs.RuleBroken)
	s.must(s.runner, note.Verb, "write", verb.Args{"path": "ops/incidents", "body": "none yet", "declare": "the incident log has no title yet"})
	s.must(s.sales, note.Verb, "write", verb.Args{"path": "general/sales-notes", "title": "Sales notes", "body": "Leads to follow up."})
	s.must(s.gst, note.Verb, "write", verb.Args{"title": "Deploy notes", "body": "x"})
	s.Clock.Advance(5 * time.Minute)
	return s
}

func (s *scene) do(cred workspace.Credential, v verb.Verb, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.Do(s.A, cred, v, op, args)
	s.calls(a)
	return a
}

func (s *scene) must(cred workspace.Credential, v verb.Verb, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.do(cred, v, op, args)
	verbtest.Want(s.T, a, obs.OK)
	return a
}

func (s *scene) want(cred workspace.Credential, v verb.Verb, op string, args verb.Args, code obs.Code) answer.Answer {
	s.T.Helper()
	a := s.do(cred, v, op, args)
	verbtest.Want(s.T, a, code)
	return a
}

// w runs a watch op that must succeed and stay within a screen.
func (s *scene) w(cred workspace.Credential, op string, args verb.Args) string {
	s.T.Helper()
	a := s.must(cred, s.watch, op, args)
	text := a.Render()
	if len(text) > maxAnswer {
		s.T.Errorf("watch op=%s answered %d bytes, over %d", op, len(text), maxAnswer)
	}
	if again := s.must(cred, s.watch, op, args).Render(); again != text {
		s.T.Errorf("watch op=%s is not stable:\n%s\n---\n%s", op, text, again)
	}
	return text
}

// calls fails the test for any offered call that does not exist.
func (s *scene) calls(a answer.Answer) {
	s.T.Helper()
	offered := append([]answer.Call{}, a.Next...)
	if a.Refusal != nil && a.Refusal.Fix != nil {
		offered = append(offered, *a.Refusal.Fix)
	}
	for _, c := range offered {
		if !s.exists(c) {
			s.T.Errorf("offers %s, which does not exist", c)
		}
	}
}

func (s *scene) exists(c answer.Call) bool {
	for _, v := range s.verbs {
		if v.Name == c.Verb {
			_, ok := v.Find(c.Op)
			return ok || c.Op == "help"
		}
	}
	return false
}

// follow sends an offered call, as a bot following next: would.
func (s *scene) follow(cred workspace.Credential, c answer.Call) answer.Answer {
	s.T.Helper()
	for _, v := range s.verbs {
		if v.Name == c.Verb {
			args := verb.Args{}
			for _, a := range c.Args {
				args[a.Name] = a.Value
			}
			op := c.Op
			if op == "" {
				op = v.DefaultOp
			}
			return s.do(cred, v, op, args)
		}
	}
	s.T.Fatalf("no verb %s", c.Verb)
	return answer.Answer{}
}

// unstable are the parts of an answer that measure this run rather than
// the workspace: durations, answer sizes that move with other verbs' text,
// and whether this build records comments.
var unstable = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`\b\d[\d,]* ms\b`), "N ms"},
	{regexp.MustCompile(`answers: [\d,]+ bytes in all, [\d,]+ bytes`), "answers: N bytes in all, N bytes"},
	{regexp.MustCompile(` · (open comment threads: \d+|comments: not recorded in this file)`), " · <comments>"},
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	for _, u := range unstable {
		got = u.re.ReplaceAllString(got, u.with)
	}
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
		t.Fatalf("%s: %v (run with -update)", path, err)
	}
	if string(want) != got {
		t.Errorf("%s differs (run with -update):\n--- want\n%s\n--- got\n%s", name, want, got)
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
