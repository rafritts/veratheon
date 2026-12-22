package queue_test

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
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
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

func hasNot(t *testing.T, text string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(text, n) {
			t.Errorf("unexpected %q in:\n%s", n, text)
		}
	}
}

type scene struct {
	*verbtest.World
	lib                         verb.Verb
	keeper, cos, scout, writer  workspace.Credential
	sales, vetter, guest, human workspace.Credential
	support, developer          workspace.Credential
}

const humanID = "00000000-0000-4000-8000-0000000000aa"

func newScene(t *testing.T) *scene { return sceneIn(verbtest.New(t)) }

// sceneIn is newScene over a World made another way (verbtest.NewLocked).
func sceneIn(w *verbtest.World) *scene {
	s := &scene{World: w,
		lib:       library.New(library.Config{MCPURL: "https://mcp.veratheon.test/mcp"}),
		keeper:    w.Redeem("keeper", store.KindBot, store.RankLibrarian),
		cos:       w.Redeem("chief", store.KindBot, store.RankChiefOfStaff),
		scout:     w.Redeem("scout", store.KindBot, store.RankWorking),
		writer:    w.Redeem("writer", store.KindBot, store.RankWorking),
		sales:     w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		vetter:    w.Redeem("vetter", store.KindBot, store.RankWorking),
		guest:     w.Redeem("visitor-x", store.KindGuest, store.RankNone),
		human:     workspace.Credential{HumanID: humanID},
		support:   workspace.Credential{Support: "staff@veratheon"},
		developer: workspace.Credential{Developer: true},
	}
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		for _, g := range []struct{ group, member string }{{"vetters", "p_vetter"}, {"sweepers", "p_sales-bot"}} {
			if err := store.InsertGroup(ctx, conn, g.group, "", now); err != nil {
				return err
			}
			if err := store.AddMember(ctx, conn, g.group, g.member, now); err != nil {
				return err
			}
		}
		return nil
	})
	return s
}

func (s *scene) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	return s.Do(s.A, cred, queue.Verb, op, args)
}

func (s *scene) must(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.do(cred, op, args)
	verbtest.Want(s.T, a, obs.OK)
	return a
}

func (s *scene) puts() int { return s.Store.Count(memstore.OpPut) }

// the research → writing line every test starts from: research with a
// 30 minute lease and 2 attempts, writing with the defaults.
func (s *scene) line() {
	s.T.Helper()
	s.must(s.keeper, "create", verb.Args{"name": "research", "description": "One company. Done means a summary note under general/research/.", "attempts": 2})
	s.must(s.keeper, "create", verb.Args{"name": "writing"})
}

func (s *scene) state(id int64) string {
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		it, err := store.QueueItemByID(ctx, conn, id)
		return it.State, err
	})
}

// A queue from create to a finish that passes its items on: the create
// receipt lists the Grants it seeded; an add by key is idempotent and
// uploads nothing the second time; a take of three, retried with the same
// request_id, hands the same three; a finish of all three passes each on;
// the list and the plate show where the work is.
func TestAQueueFromCreateToPass(t *testing.T) {
	s := newScene(t)
	created := s.must(s.keeper, "create", verb.Args{"name": "research", "description": "One company. Done means a summary note under general/research/."})
	golden(t, "create", created.Render())
	s.must(s.keeper, "create", verb.Args{"name": "writing"})

	added := s.must(s.sales, "add", verb.Args{"queue": "research", "items": []any{
		map[string]any{"payload": "Acme Corp, acme.example", "key": "acme"},
		map[string]any{"payload": map[string]any{"company": "Globex", "site": "globex.example"}, "key": "globex", "title": "Globex"},
		map[string]any{"payload": "Initech", "key": "initech"},
	}})
	golden(t, "add_many", added.Render())
	before := s.puts()
	again := s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Acme Corp again", "key": "acme"})
	has(t, again.Render(), "already")
	if s.puts() != before {
		t.Fatal("an add whose key is there must upload nothing")
	}

	s.Clock.Advance(5 * time.Minute)
	take := s.must(s.scout, "take", verb.Args{"queue": "research", "n": 3, "request_id": "take-research-1"})
	golden(t, "take_3", take.Render())
	if n := len(take.Render()); n > 1500+300 {
		t.Errorf("a take of 3 small items is %d bytes; keep it near 1.5 KB plus payloads", n)
	}
	replay := s.must(s.scout, "take", verb.Args{"queue": "research", "n": 3, "request_id": "take-research-1"})
	if replay.Render() != take.Render() {
		t.Fatalf("a retried take must hand the same items:\n%s\n---\n%s", replay.Render(), take.Render())
	}

	s.Clock.Advance(10 * time.Minute)
	s.must(s.scout, "extend", verb.Args{"id": "i2", "note": "fetched the about page"})
	fin := s.must(s.scout, "finish", verb.Args{"items": []any{
		map[string]any{"id": 1, "result": "Acme: 40 staff, B2B. Summary at #general/research", "pass": "writing"},
		map[string]any{"id": "i2", "result": "Globex: summary written", "pass": map[string]any{"queue": "writing", "payload": "Write up Globex", "title": "Globex write-up"}},
		map[string]any{"id": "#queues/research/3", "result": "Initech is gone", "pass": []any{"writing", "writing"}},
	}})
	golden(t, "finish_many_pass", fin.Render())
	if len(fin.Status.Changed)+len(fin.Status.Did) > 1000 {
		t.Errorf("a finish receipt should stay near 1 KB")
	}
	before = s.puts()
	rep := s.must(s.scout, "finish", verb.Args{"id": 1, "result": "Acme again"})
	has(t, rep.Render(), "already finished by you")
	if s.puts() != before {
		t.Fatal("a repeated finish must upload nothing")
	}

	golden(t, "list", s.must(s.writer, "list", nil).Render())
	plate := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		p, _, err := queue.Plate(ctx, conn, workspace.Caller{ID: "p_writer", Name: "writer", Kind: store.KindBot, Rank: store.RankWorking, Groups: []string{"everyone"}}, s.Clock.Now())
		return p, err
	})
	golden(t, "plate", plate)

	s.Clock.Advance(time.Minute)
	took := s.must(s.writer, "take", verb.Args{"queue": "writing", "n": 1, "request_id": "w-1"})
	has(t, took.Render(), "passed from i1 in queue research, finished by scout", "Acme Corp, acme.example")
	golden(t, "read_journey", s.must(s.human, "read", verb.Args{"id": "i4"}).Render())
}

// A take that finds nothing uploads nothing, and says what else is there.
func TestAnEmptyTakeUploadsNothing(t *testing.T) {
	s := newScene(t)
	s.line()
	before := s.puts()
	a := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "t-empty"})
	has(t, a.Render(), "nothing is waiting")
	if s.puts() != before {
		t.Fatal("an empty take must upload nothing")
	}
}

// A lapsed lease: the holder may still finish while nobody took the item;
// once another bot takes it over, the old holder's finish is lease_lost
// and the new taker sees who tried before. Spent attempts put the item on
// the stuck pile, never dropped; a manager opens an issue from it,
// requeues it, and it is taken again.
func TestLapsedLeasesAndTheStuckPile(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Hooli", "key": "hooli"})
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Pied Piper", "key": "pp"})

	s.must(s.scout, "take", verb.Args{"queue": "research", "n": 2, "request_id": "a"})
	s.must(s.scout, "extend", verb.Args{"id": 1, "note": "half the filings read"})
	s.Clock.Advance(40 * time.Minute)
	// Nobody took i2 after its lease lapsed, so scout's finish stands.
	late := s.must(s.scout, "finish", verb.Args{"id": 2, "result": "Pied Piper done late"})
	has(t, late.Render(), "lapsed")

	over := s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "b"})
	golden(t, "take_taken_over", over.Render())
	lost := s.do(s.scout, "finish", verb.Args{"id": 1, "result": "Hooli done"})
	verbtest.Want(t, lost, obs.LeaseLost)
	golden(t, "lease_lost", lost.Render())

	s.Clock.Advance(5 * time.Minute)
	failed := s.must(s.writer, "fail", verb.Args{"id": 1, "reason": "the filings site is down"})
	has(t, failed.Render(), "stuck", "its 2 attempts are spent")
	if st := s.state(1); st != "stuck" {
		t.Fatalf("i1 is %s, want stuck", st)
	}
	golden(t, "stuck_pile", s.must(s.keeper, "read", verb.Args{"queue": "research", "state": "stuck"}).Render())

	s.must(s.keeper, "requeue", verb.Args{"id": 1, "why": "the site is back"})
	again := s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "c"})
	has(t, again.Render(), "attempt 1 of 2", "requeued by a manager")
}

// A stuck item becomes an issue in one call, and names it.
func TestAnIssueFromAStuckItem(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Umbrella"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.scout, "fail", verb.Args{"id": 1, "reason": "no such company", "retry": false})
	if st := s.state(1); st != "stuck" {
		t.Fatalf("a give-up must leave the item stuck, got %s", st)
	}
	read := s.must(s.keeper, "read", verb.Args{"id": 1})
	has(t, read.Render(), "set aside as stuck by scout", "issue op=open from=#queues/research/1")
}

// A paused queue refuses takes without uploading, and still takes adds
// and finishes; resuming hands items out again.
func TestAPausedQueue(t *testing.T) {
	s := newScene(t)
	s.line()
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Soylent"})
	s.must(s.scout, "take", verb.Args{"queue": "research", "request_id": "a"})
	s.must(s.keeper, "change", verb.Args{"queue": "research", "paused": true, "note": "the research budget is spent until Monday"})
	s.must(s.sales, "add", verb.Args{"queue": "research", "payload": "Tyrell"})
	before := s.puts()
	p := s.do(s.writer, "take", verb.Args{"queue": "research", "request_id": "b"})
	verbtest.Want(t, p, obs.QueuePaused)
	golden(t, "paused", p.Render())
	if s.puts() != before {
		t.Fatal("a take from a paused queue must upload nothing")
	}
	s.must(s.scout, "finish", verb.Args{"id": 1, "result": "Soylent done"})
	s.must(s.keeper, "change", verb.Args{"queue": "research", "paused": false})
	s.must(s.writer, "take", verb.Args{"queue": "research", "request_id": "c"})
}
