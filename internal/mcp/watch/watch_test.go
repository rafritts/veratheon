package watch_test

import (
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage/memstore"
)

// Every op leads with its headline, stays within a screen, is stable, and
// offers only calls that exist. The goldens are the exact text a caller
// reads.
func TestEveryOpAgainstTheMorning(t *testing.T) {
	s := newScene(t)
	cases := []struct {
		name, op string
		args     verb.Args
	}{
		{"overview", "overview", nil},
		{"digest", "digest", nil},
		{"tree", "tree", nil},
		{"structure", "structure", nil},
		{"log", "log", verb.Args{"who": "@tyrant"}},
		{"log_refused", "log", verb.Args{"outcome": "refused", "verb": "note write"}},
		{"refusals", "refusals", nil},
		{"stats", "stats", nil},
		{"now", "now", verb.Args{"since": "30m"}},
		{"item", "item", verb.Args{"at": "ops/incidents"}},
		{"item_folder", "item", verb.Args{"at": "ops/"}},
		{"declarations", "declarations", nil},
		{"stale", "stale", verb.Args{"days": 1}},
	}
	for _, c := range cases {
		golden(t, c.name, s.w(s.tyrant, c.op, c.args))
	}
}

// health depends on the size of every table in this build, so it is
// checked by its parts.
func TestHealthSaysWhatItCannotKnow(t *testing.T) {
	s := newScene(t)
	has(t, s.w(s.tyrant, "health", nil), "watch op=health: the file is ", "schema version ",
		"largest notes: general/notes 26 bytes · ops/runbook 22 bytes",
		"growth in the last 7 days, note versions by area: ops/ +30 bytes",
		"trail: 12 rows in detail", "last folded on 2026-11-26", "not knowable from inside the file")
}

func TestRefusalsExplainsBrokenRule(t *testing.T) {
	s := newScene(t)
	a := s.must(s.tyrant, s.watch, "refusals", nil)
	has(t, a.Render(),
		"4× tyrant refused Rule 1 on folder ops/ (title) (rule_broken)",
		`the Rule (in force): "Every ops note has a title."`,
		"see: library op=rule action=list on=ops/")
	listed := s.follow(s.tyrant, a.Next[0])
	if listed.Code() != obs.OK {
		t.Fatalf("want ok, got:\n%s", listed.Render())
	}
	has(t, listed.Render(), "Rule 1", "Every ops note has a title.")
	puts := s.Store.Count(memstore.OpPut)
	dry := s.follow(s.tyrant, listed.Next[0])
	if dry.Code() != obs.OK {
		t.Fatalf("want ok, got:\n%s", dry.Render())
	}
	if s.Store.Count(memstore.OpPut) != puts {
		t.Fatalf("the suggested dry run uploaded the file:\n%s", dry.Render())
	}
}

// Every watch op is read-only and callable by both Tyrant and the human.
func TestReadOnlyAndBothCallersAllowed(t *testing.T) {
	s := newWorld(t)
	for _, op := range s.watch.Ops {
		if op.Mutates {
			t.Errorf("watch op=%s must not change anything", op.Name)
		}
	}
	for _, op := range []string{"overview", "digest", "tree", "structure", "log", "refusals", "declarations", "stats", "now", "stale", "health"} {
		s.must(s.tyrant, s.watch, op, nil)
		s.must(s.human, s.watch, op, nil)
	}
}

// A digest without since= starts where the caller's last digest ended:
// its own trail row, which reaches the file with the next write.
func TestDigestSinceTheLastOne(t *testing.T) {
	s := newScene(t)
	first := s.w(s.tyrant, "digest", nil)
	has(t, first, "the last 24 hours, since 2026-11-25 10:25 UTC (1 day ago): no earlier digest of yours is recorded")
	s.Clock.Advance(time.Hour)
	s.must(s.tyrant, note.Verb, "write", verb.Args{"path": "ops/later", "title": "Later", "body": "x"})
	s.Clock.Advance(time.Minute)
	second := s.w(s.tyrant, "digest", nil)
	has(t, second, "since your last digest, 2026-11-26 10:25 UTC (1 hour ago)", "ops/", "1 note changed (1 new)")
	explicit := s.w(s.tyrant, "digest", verb.Args{"since": "2026-11-26"})
	has(t, explicit, "since 2026-11-26 00:00 UTC")
}

func TestBadArguments(t *testing.T) {
	s := newWorld(t)
	for _, c := range []struct {
		op   string
		args verb.Args
		code obs.Code
	}{
		{"log", verb.Args{"since": "last tuesday"}, obs.BadRequest},
		{"log", verb.Args{"outcome": "maybe"}, obs.BadRequest},
		{"log", verb.Args{"outcome": "override"}, obs.BadRequest},
		{"log", verb.Args{"page": 0}, obs.BadRequest},
		{"tree", verb.Args{"depth": 9}, obs.BadRequest},
		{"log", verb.Args{"who": "@nobody"}, obs.NotFound},
		{"item", verb.Args{"at": "table nothing"}, obs.NotFound},
		{"stale", verb.Args{"days": 0}, obs.BadRequest},
	} {
		s.want(s.tyrant, s.watch, c.op, c.args, c.code)
	}
}
