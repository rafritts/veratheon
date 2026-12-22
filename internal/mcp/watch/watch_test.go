package watch_test

import (
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
)

// Every op leads with its headline, stays within a screen, is stable, and
// offers only calls that exist. The goldens are the exact text a bot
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
		{"log", "log", verb.Args{"bot": "@runner"}},
		{"log_refused", "log", verb.Args{"outcome": "refused", "verb": "note write"}},
		{"refusals", "refusals", nil},
		{"stats", "stats", nil},
		{"now", "now", verb.Args{"since": "30m"}},
		{"bot", "bot", verb.Args{"bot": "@runner"}},
		{"bot_sales", "bot", verb.Args{"bot": "@sales-bot"}},
		{"item", "item", verb.Args{"at": "ops/incidents"}},
		{"item_folder", "item", verb.Args{"at": "ops/"}},
		{"grants_at", "grants", verb.Args{"at": "ops/runbook"}},
		{"grants_all", "grants", nil},
		{"grants_bot", "grants", verb.Args{"bot": "@runner"}},
		{"declarations", "declarations", nil},
		{"stale", "stale", verb.Args{"days": 1}},
		{"can_no", "can", verb.Args{"bot": "@sales-bot", "call": "note op=write path=ops/leads"}},
		{"can_yes", "can", verb.Args{"bot": "@runner", "call": "note op=write path=ops/new"}},
		{"can_rank", "can", verb.Args{"bot": "@runner", "call": "library op=grant who=@crew level=write on=ops/"}},
		{"can_override", "can", verb.Args{"bot": "@helper", "call": "write ops/x"}},
	}
	for _, c := range cases {
		golden(t, c.name, s.w(s.keeper, c.op, c.args))
	}
}

// health depends on the size of every table in this build, so it is
// checked by its parts.
func TestHealthSaysWhatItCannotKnow(t *testing.T) {
	s := newScene(t)
	has(t, s.w(s.keeper, "health", nil), "watch op=health: the file is ", "schema version ", "cap: the plan's caps are not known to this file yet",
		"largest notes: ops/runbook 22 bytes", "growth in the last 7 days, note versions by area: ops/ +30 bytes",
		"trail: 30 rows in detail", "last folded on 2026-11-26", "not knowable from inside the file")
}

func TestTheRefusalsFixIsReadyToSend(t *testing.T) {
	s := newScene(t)
	text := s.w(s.keeper, "refusals", nil)
	has(t, text, "4× sales-bot refused write on ops/ (no_write_grant)",
		"asked at the desk as d2, still open", "fix: desk op=resolve id=d2 decision=granted",
		"2× runner refused write on ops/ (no_write_grant)", "fixed since: it now holds write, through a Grant to it by name",
		"1× runner refused Rule")
	// The suggested grant previews, and the bot is then allowed.
	a := s.must(s.keeper, s.watch, "can", verb.Args{"bot": "@sales-bot", "call": "note op=read path=ops/runbook"})
	has(t, a.Render(), "watch op=can: no", "missing:   read on ops/", "fix: library op=grant who=@sales-bot level=read on=ops/ dry_run=true")
	puts := s.Store.Count(memstore.OpPut)
	dry := s.follow(s.keeper, a.Next[0])
	wantCode(t, dry, obs.OK)
	if s.Store.Count(memstore.OpPut) != puts {
		t.Fatalf("the suggested dry run uploaded the file:\n%s", dry.Render())
	}
}

func wantCode(t *testing.T, a interface{ Code() obs.Code }, code obs.Code) {
	t.Helper()
	if a.Code() != code {
		t.Fatalf("want %s, got %s", code, a.Code())
	}
}

func TestAWorkingBotAsksCanAboutItselfOnly(t *testing.T) {
	s := newScene(t)
	a := s.must(s.sales, s.watch, "can", verb.Args{"call": "note op=write path=ops/leads"})
	has(t, a.Render(), "watch op=can: no · @sales-bot may not", `fix:       desk op=file ask="I need the Grant for write on ops/"`)
	s.want(s.sales, s.watch, "can", verb.Args{"bot": "@runner", "call": "note op=read path=ops/runbook"}, obs.RankRequired)
	s.must(s.sales, s.watch, "can", verb.Args{"bot": "@sales-bot", "call": "desk op=file ask=x"})
	for _, bad := range []verb.Args{
		{"call": "note op=burn path=x"},
		{"call": "nothing op=read"},
		{"call": "write"},
		{},
	} {
		s.want(s.sales, s.watch, "can", bad, obs.BadRequest)
	}
}

// Every op but can is for the librarian and above; the door enforces it.
func TestRanks(t *testing.T) {
	s := newWorld(t)
	for _, op := range s.watch.Ops {
		if op.Mutates {
			t.Errorf("watch op=%s must not change anything", op.Name)
		}
		want := "librarian"
		if op.Name == "can" {
			want = ""
		}
		if op.Rank != want {
			t.Errorf("watch op=%s has rank %q, want %q", op.Name, op.Rank, want)
		}
	}
}

// A digest without since= starts where the caller's last digest ended:
// its own trail row, which reaches the file with the next write.
func TestDigestSinceTheLastOne(t *testing.T) {
	s := newScene(t)
	first := s.w(s.keeper, "digest", nil)
	has(t, first, "the last 24 hours, since 2026-11-25 10:25 UTC (1 day ago): no earlier digest of yours is recorded")
	s.Clock.Advance(time.Hour)
	s.must(s.runner, note.Verb, "write", verb.Args{"path": "ops/later", "title": "Later", "body": "x"})
	s.Clock.Advance(time.Minute)
	second := s.w(s.keeper, "digest", nil)
	has(t, second, "since your last digest, 2026-11-26 10:25 UTC (1 hour ago)", "ops/", "1 note changed (1 new)")
	explicit := s.w(s.keeper, "digest", verb.Args{"since": "2026-11-26"})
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
		{"log", verb.Args{"page": 0}, obs.BadRequest},
		{"tree", verb.Args{"depth": 9}, obs.BadRequest},
		{"bot", verb.Args{"bot": "@nobody"}, obs.NotFound},
		{"log", verb.Args{"group": "nogroup"}, obs.NotFound},
		{"item", verb.Args{"at": "table nothing"}, obs.NotFound},
		{"grants", verb.Args{"at": "ops/", "bot": "@keeper"}, obs.BadRequest},
	} {
		s.want(s.keeper, s.watch, c.op, c.args, c.code)
	}
}
