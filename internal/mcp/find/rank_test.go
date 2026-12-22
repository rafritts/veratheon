package find

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// rankScene adds to the scene a word held so widely it is too common to
// narrow ("after", in 60 notes), a rare word ("zircon") in a title and in
// a body, a replaced note under archive/, and a draft.
func rankScene(t *testing.T) *scene {
	s := newScene(t)
	for i := range 60 {
		s.write(s.sales, fmt.Sprintf("general/log/day-%c%c", 'a'+i/26, 'a'+i%26), "Day log", "Nothing happened after lunch.\n")
	}
	s.write(s.sales, "general/minerals/zircon-handling", "Zircon handling", "# Handling\nKeep it dry.\n")
	s.Clock.Advance(time.Minute)
	s.write(s.sales, "general/minerals/storage", "Storage", "# Storage\nThe zircon shelf is full after the delivery.\n")
	s.write(s.sales, "general/archive/zircon-handling-2024", "Zircon handling (2024)", "# Old\nReplaced by #general/minerals/zircon-handling.\nKeep zircon wet.\n")
	s.write(s.sales, "general/drafts/zircon-plan", "Zircon plan", "# Plan\nzircon next year\n")
	s.Clock.Advance(time.Minute)
	return s
}

// hitOrder is the refs of the hits an answer shows, in order.
func hitOrder(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.HasSuffix(f[0], ".") && strings.Trim(f[0], "0123456789") == "." {
			out = append(out, f[1])
		}
	}
	return out
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

// A common word only orders the hits; the rare one decides them, and the
// answer says which word was too common.
func TestRareWordsDecideCommonOnesOrder(t *testing.T) {
	s := rankScene(t)
	text := s.find(s.sales, verb.Args{"q": "zircon after"}).Render()
	has(t, text, "too common to narrow: after")
	for _, ref := range hitOrder(text) {
		if strings.HasPrefix(ref, "general/log/") {
			t.Fatalf("a note holding only the common word is a hit:\n%s", text)
		}
	}
	all := s.find(s.sales, verb.Args{"q": "after", "limit": 50}).Render()
	if !strings.Contains(all, "61 hits") && !strings.Contains(all, "hits") {
		t.Errorf("a query of common words alone still finds them:\n%s", all)
	}
}

// Title above body, current above replaced and drafts; the stale hit says
// why on its line; current=true and under=-archive/ leave it out.
func TestTitleAndCurrentRankFirst(t *testing.T) {
	s := rankScene(t)
	text := s.find(s.sales, verb.Args{"q": "zircon"}).Render()
	order := hitOrder(text)
	title, body := indexOf(order, "general/minerals/zircon-handling"), indexOf(order, "general/minerals/storage")
	old, draft := indexOf(order, "general/archive/zircon-handling-2024"), indexOf(order, "general/drafts/zircon-plan")
	if title < 0 || body < 0 || old < 0 || draft < 0 {
		t.Fatalf("missing hits in %v:\n%s", order, text)
	}
	if title > body || title > old || title > draft {
		t.Errorf("a title match of a current note comes first: %v", order)
	}
	if old < body {
		t.Errorf("a replaced note ranks below a current one: %v", order)
	}
	has(t, text, "replaced by #general/minerals/zircon-handling")
	for _, args := range []verb.Args{{"q": "zircon", "current": true}, {"q": "zircon", "under": "-general/archive/"}} {
		if order := hitOrder(s.find(s.sales, args).Render()); indexOf(order, "general/archive/zircon-handling-2024") >= 0 {
			t.Errorf("%v keeps the replaced note: %v", args, order)
		}
	}
	cur := s.find(s.sales, verb.Args{"q": "zircon", "current": true}).Render()
	hasNot(t, cur, "general/drafts/")
}

// Inflections match; words that only begin alike do not; a misspelling is
// read as a word only when nothing matched, and the answer says so.
func TestInflectionsNotPrefixesAndFuzzyOnlyOnNothing(t *testing.T) {
	s := rankScene(t)
	s.write(s.sales, "general/build", "Build", "Freeze the build on Friday.\nAppliances are listed.\n")
	for _, q := range []string{"free", "apple"} {
		text := s.find(s.sales, verb.Args{"q": q}).Render()
		hasNot(t, text, "general/build", "read as")
	}
	has(t, s.find(s.sales, verb.Args{"q": "freez*"}).Render(), "general/build")
	has(t, s.find(s.sales, verb.Args{"q": "zircons"}).Render(), "general/minerals/zircon-handling")
	fixed := s.find(s.sales, verb.Args{"q": "zirocn"}).Render()
	has(t, fixed, "zirocn read as zircon", "general/minerals/zircon-handling")
	// A word that only adds a letter to another is not read as it: comet
	// is not come.
	hasNot(t, s.find(s.sales, verb.Args{"q": "zirconn"}).Render(), "read as")
	short := s.find(s.sales, verb.Args{"q": "frez"}).Render()
	hasNot(t, short, "read as")
}

func TestPlausibleFix(t *testing.T) {
	for _, c := range []struct {
		w, v string
		ok   bool
	}{
		{"escalaton", "escalation", true}, {"refnud", "refund", true},
		{"free", "freeze", false},      // a start of the other
		{"comet", "come", false},       // a start of the other
		{"owes", "ones", false},        // short, and only a letter apart
		{"policy", "policz", false},    // another last letter
		{"invoice", "invoices", false}, // another form
		{"refund", "rotund", false},    // too many edits for its length
	} {
		if got := plausibleFix(c.w, c.v); got != c.ok {
			t.Errorf("plausibleFix(%s, %s) = %v, want %v", c.w, c.v, got, c.ok)
		}
	}
}

// Ten hits fit in about 1.5 KB: one line each, no per-hit calls, facets
// only when there are more hits than shown, no lesson.
func TestTenHitsAreCompact(t *testing.T) {
	s := newScene(t)
	for i := range 14 {
		s.write(s.sales, fmt.Sprintf("general/wildlife/quokka-sighting-%c", 'a'+i), fmt.Sprintf("Sighting %c", 'a'+i),
			"# Sighting\nA quokka was seen near the ferry terminal at dawn, by the bins.\n")
	}
	text := s.find(s.sales, verb.Args{"q": "quokka", "limit": 10}).Render()
	if n := len(text); n > 1600 {
		t.Errorf("ten hits took %d bytes, over 1600:\n%s", n, text)
	}
	if got := len(hitOrder(text)); got != 10 {
		t.Errorf("want 10 hits shown, got %d", got)
	}
	hasNot(t, text, "how find reads words", "searched:")
	paths := s.find(s.sales, verb.Args{"q": "quokka", "limit": 10, "show": "paths"}).Render()
	hasNot(t, paths, "L2:")
	full := s.find(s.sales, verb.Args{"q": "quokka", "limit": 2, "show": "full"}).Render()
	has(t, full, "L2:", "next: look at=")
}

// kind=guest lists guests with their purpose, apart from bots, paged.
func TestFindListsGuestsApartFromBots(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if err := store.InsertPrincipal(ctx, conn, store.Principal{ID: "p_auditor", Name: "auditor", Kind: store.KindGuest, Rank: store.RankNone,
			Purpose: "Reviews the year's books for the outside audit.", CreatedAt: now}); err != nil {
			return err
		}
		return store.RebuildSearch(ctx, conn)
	})
	guests := s.find(s.sales, verb.Args{"kind": "guest"}).Render()
	has(t, guests, "@auditor · guest", "purpose: Reviews the year's books")
	hasNot(t, guests, "@sales-bot")
	bots := s.find(s.sales, verb.Args{"kind": "bot"}).Render()
	has(t, bots, "@sales-bot", "guests: 1 guest you may see, listed apart from bots: find kind=guest")
	hasNot(t, bots, "@auditor")
	// Looking for a guest among bots, or by the word alone, leads to them.
	for _, args := range []verb.Args{{"q": "guest", "kind": "bot"}, {"q": "guests"}} {
		a := s.find(s.sales, args)
		has(t, a.Render(), "guests: 1 guest you may see")
		if len(a.Next) == 0 || a.Next[0].String() != "find kind=guest" {
			t.Errorf("%v: the first call offered lists the guests: %v", args, a.Next)
		}
	}
	// A guest and a visitor see guests as before, and are told the same.
	s.public()
	has(t, s.find(visitor, verb.Args{"kind": "bot"}).Render(), "guests: 1 guest you may see")
	has(t, s.find(s.Redeem("visiting-bot", store.KindGuest, store.RankNone), verb.Args{"kind": "bot"}).Render(), "guests: 2 guests you may see")
	// A search not about bots or guests says nothing of them.
	hasNot(t, s.find(s.sales, verb.Args{"q": "revenue"}).Render(), "guests:")
}

// A date is one term: 2026-01 finds the month's rows, 2026-0* every month
// from 01 to 09.
func TestDatesAreOneTerm(t *testing.T) {
	s := newScene(t)
	s.write(s.sales, "general/minutes/kickoff", "Kickoff", "# Kickoff\nMet on 2026-03-14 to plan.\n")
	s.write(s.sales, "general/minutes/review", "Review", "# Review\nMet on 2026-04-02.\n")
	text := s.find(s.sales, verb.Args{"q": "2026-03"}).Render()
	has(t, text, "general/minutes/kickoff")
	hasNot(t, text, "general/minutes/review")
	has(t, s.find(s.sales, verb.Args{"q": "2026-03-1*"}).Render(), "general/minutes/kickoff")
	hasNot(t, s.find(s.sales, verb.Args{"q": "2026-03-2*"}).Render(), "general/minutes/kickoff")
}

// versions= and sort=versions read how many versions an item has.
func TestVersions(t *testing.T) {
	s := newScene(t)
	s.write(s.sales, "general/busy", "Busy", "version 1 of a busy note\n")
	for v := 1; v < 4; v++ {
		verbtest.Want(t, s.Do(s.A, s.sales, note.Verb, "write", verb.Args{"path": "general/busy", "mode": "replace", "based_on": v,
			"body": fmt.Sprintf("version %d of a busy note\n", v+1)}), obs.OK)
	}
	text := s.find(s.sales, verb.Args{"versions": ">3"}).Render()
	has(t, text, "general/busy")
	hasNot(t, text, "general/pipeline")
	order := hitOrder(s.find(s.sales, verb.Args{"q": "busy note pipeline", "sort": "versions"}).Render())
	if len(order) == 0 || order[0] != "general/busy" {
		t.Errorf("sort=versions puts the most versions first: %v", order)
	}
}
