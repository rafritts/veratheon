package find

import (
	"context"
	"database/sql"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// The answers a bot reads most, kept as goldens: a word, a sentence, rows
// grouped by table, nothing found, a second page, and hidden matches.
func TestFindGoldens(t *testing.T) {
	s := newScene(t)
	for _, c := range []struct {
		name string
		args verb.Args
	}{
		{"word", verb.Args{"q": "revenue"}},
		{"sentence", verb.Args{"q": "What is the revenue forecast for Northwind?"}},
		{"rows", verb.Args{"q": "company"}},
		{"row-exact", verb.Args{"q": "p212@example.com"}},
		{"nothing", verb.Args{"q": "zebra unicorn", "kind": "notes"}},
		{"page-two", verb.Args{"q": "revenue", "limit": 2, "from": 3}},
		{"misspelt", verb.Args{"q": "escalaton"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := s.find(s.sales, c.args)
			verbtest.Want(t, a, obs.OK)
			golden(t, c.name, a.Render())
		})
	}
}

func TestFindReadsQueriesForgivingly(t *testing.T) {
	s := newScene(t)
	cases := []struct {
		name  string
		args  verb.Args
		has   []string
		nots  []string
		first string // the first hit's line starts with this
	}{
		{"a number as q", verb.Args{"q": 105}, []string{"#crm_customers/105"}, nil, "#crm_customers"},
		{"a word's other ending", verb.Args{"q": "renewal"}, []string{"#fin_ledger/1", "@renewals-team", "c2"}, nil, ""},
		{"a prefix", verb.Args{"q": "pipel*"}, []string{"general/pipeline"}, nil, "general/pipeline"},
		{"part of a name", verb.Args{"q": "pipelin"}, []string{"general/pipeline"}, nil, ""},
		{"a misspelling", verb.Args{"q": "escalaton"}, []string{"read as escalation", "library/escalation"}, nil, ""},
		{"a phrase", verb.Args{"q": `"forecast is flat"`}, []string{"general/pipeline"}, []string{"#fin_ledger"}, ""},
		{"stop-words only kept", verb.Args{"q": "the"}, []string{"find \"the\""}, nil, ""},
		{"a contraction", verb.Args{"q": "Northwind's forecast"}, []string{"general/pipeline"}, nil, "general/pipeline"},
		{"kind plural", verb.Args{"q": "revenue", "kind": "notes,pointers"}, []string{"general/pipeline", "pr-1042"}, []string{"#fin_ledger"}, ""},
		{"area library", verb.Args{"q": "on-call", "area": "library"}, []string{"library/escalation"}, nil, ""},
		{"kind convention lists", verb.Args{"kind": "convention"}, []string{"library/escalation"}, []string{"general/pipeline"}, ""},
		{"in title", verb.Args{"q": "pipeline", "in": "title"}, []string{"general/pipeline"}, nil, ""},
		{"not", verb.Args{"q": "revenue", "not": "Northwind"}, []string{"pr-1042"}, []string{"general/pipeline"}, ""},
		{"any", verb.Args{"q": "revenue", "any": "rounding"}, []string{"pr-1042"}, []string{"general/pipeline"}, ""},
		{"sort path", verb.Args{"q": "revenue", "sort": "path", "kind": "note,pointer"}, []string{"by path"}, nil, "general/pipeline"},
		{"since keeps the recent", verb.Args{"q": "revenue", "since": "30 minutes ago"}, []string{"general/pipeline"}, []string{"pr-1042"}, ""},
		{"since accepts RFC3339", verb.Args{"q": "revenue", "since": "2020-01-01T00:00:00Z"}, []string{"general/pipeline"}, nil, ""},
		{"before accepts RFC3339", verb.Args{"q": "revenue", "before": "2099-01-01T00:00:00Z"}, []string{"general/pipeline"}, nil, ""},
		{"before keeps the old", verb.Args{"q": "revenue", "before": "30m", "kind": "note,pointer"}, []string{"pr-1042"}, []string{"general/pipeline"}, ""},
		{"author", verb.Args{"q": "revenue", "author": "me"}, []string{"general/pipeline"}, []string{"#fin_ledger"}, ""},
		{"changed=false", verb.Args{"q": "revenue", "changed": false, "kind": "note"}, []string{"general/pipeline"}, nil, ""},
		{"changed=true", verb.Args{"q": "revenue", "changed": true}, []string{"no hits"}, nil, ""},
		{"rows with filters say so", verb.Args{"q": "company", "since": "7d"}, []string{"rows not searched"}, nil, ""},
		{"table", verb.Args{"q": "212", "table": "crm_customers"}, []string{"#crm_customers/212"}, nil, ""},
		{"comment and desk", verb.Args{"q": "Northwind"}, []string{"c2 · comment on the board", "desk request"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := s.find(s.sales, c.args)
			verbtest.Want(t, a, obs.OK)
			text := a.Render()
			has(t, text, c.has...)
			hasNot(t, text, c.nots...)
			if c.first != "" && !strings.Contains(text, " 1. "+c.first) {
				t.Errorf("first hit is not %s:\n%s", c.first, text)
			}
		})
	}
}

func TestFindRefusesWhatDoesNotExist(t *testing.T) {
	s := newScene(t)
	for _, c := range []struct {
		args verb.Args
		code obs.Code
		fix  string
	}{
		{verb.Args{"q": "revenue", "area": "fnance"}, obs.NotFound, "find q=revenue area=finance"},
		{verb.Args{"q": "revenue", "table": "fin_ledgr"}, obs.NotFound, "find q=revenue table=fin_ledger"},
		{verb.Args{"q": "revenue", "author": "salesbot"}, obs.NotFound, "find q=revenue author=sales-bot"},
		{verb.Args{"q": "revenue", "kind": "notez"}, obs.BadRequest, ""},
		{verb.Args{"q": "revenue", "sort": "random"}, obs.BadRequest, ""},
		{verb.Args{"q": "revenue", "since": "the other day"}, obs.BadRequest, ""},
		{verb.Args{"q": "revenue", "limit": 500}, obs.BadRequest, ""},
		{verb.Args{"q": "revenue", "from": 0}, obs.BadRequest, ""},
		{verb.Args{"q": strings.Repeat("word ", 200)}, obs.BadRequest, ""},
		{verb.Args{}, obs.BadRequest, ""},
	} {
		a := s.Do(s.A, s.sales, Verb, "search", c.args)
		verbtest.Want(t, a, c.code)
		if c.fix != "" {
			has(t, a.Render(), "fix:     "+c.fix)
		}
	}
}

// Paging: every hit is on exactly one page, the count is honest on each,
// and a page past the end says how many there are.
func TestFindPages(t *testing.T) {
	s := newScene(t)
	all := s.find(s.finance, verb.Args{"q": "revenue"}).Render()
	hitLine := regexp.MustCompile(`\n\s*\d+\. `)
	n := len(hitLine.FindAllString(all, -1))
	if n < 5 {
		t.Fatalf("want at least 5 hits for paging, have %d:\n%s", n, all)
	}
	seen := 0
	for from := 1; from <= n; from += 2 {
		page := s.find(s.finance, verb.Args{"q": "revenue", "limit": 2, "from": from}).Render()
		has(t, page, " 6 hits · showing ")
		seen += len(hitLine.FindAllString(page, -1))
		if from+2 <= n {
			has(t, page, "from="+strconv.Itoa(from+2))
		}
	}
	if seen != n {
		t.Errorf("pages showed %d hits, the whole list %d", seen, n)
	}
	past := s.find(s.finance, verb.Args{"q": "revenue", "from": 40}).Render()
	has(t, past, "no hits from 40: there are 6", "next:   find q=revenue ·")
}

// Find is a read: one trail row per call, carried by the next write; none
// for a visitor. It answers while the workspace is archived.
func TestFindTrailAndArchive(t *testing.T) {
	s := newScene(t)
	logRows := func() int {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
			var n int
			err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_log WHERE verb = 'find'`).Scan(&n)
			return n, err
		})
	}
	s.public()
	verbtest.Want(t, s.Do(s.A, s.sales, Verb, "search", verb.Args{"q": "revenue"}), obs.OK)
	verbtest.Want(t, s.Do(s.A, visitor, Verb, "search", verb.Args{"q": "revenue"}), obs.OK)
	s.write(s.sales, "general/carrier", "Carrier", "Carries the read rows.\n")
	if got := logRows(); got != 1 {
		t.Errorf("a bot's find and a visitor's find left %d trail rows, want the bot's one", got)
	}
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.SetArchived(ctx, conn, now, "p_keeper")
	})
	a := s.find(s.sales, verb.Args{"q": "revenue"})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "general/pipeline")
}

// A word in nothing is held by no hit, so the title never says the hits
// hold all the words: it names the word and counts the hits holding the
// others.
func TestTitleNeverClaimsAllWordsPastAWordInNothing(t *testing.T) {
	s := newScene(t)
	text := s.find(s.sales, verb.Args{"q": "revenue failover forecast"}).Render()
	title, _, _ := strings.Cut(text, "\n")
	has(t, title, "none holds failover", "1 holds the other words")
	hasNot(t, title, "all the words")
	has(t, text, "in nothing you may read: failover")
	// Every word matching something keeps the count of hits holding all.
	title, _, _ = strings.Cut(s.find(s.sales, verb.Args{"q": "revenue forecast"}).Render(), "\n")
	has(t, title, "1 holds all the words")
}

func TestFindRegressions(t *testing.T) {
	// in=body must not double-weight title matches.
	if got := titleColumns([]string{store.ColBody}); len(got) != 0 {
		t.Fatalf("titleColumns(body) = %v, want nil", got)
	}
	// Pagination / facet calls must preserve current, versions and show.
	pairs := callPairs(verb.Args{"q": "revenue", "current": true, "versions": "all", "show": "full"})
	r := request{pairs: pairs}
	nextCall := r.call("from", "21").String()
	for _, want := range []string{"current=true", "versions=all", "show=full", "from=21"} {
		if !strings.Contains(nextCall, want) {
			t.Errorf("next call %q missing %q", nextCall, want)
		}
	}
	// Unreadable table names must not leak in closest-table suggestions.
	s := newScene(t)
	guest := s.Redeem("outsider", store.KindGuest, store.RankNone)
	a := s.Do(s.A, guest, Verb, "search", verb.Args{"q": "revenue", "table": "fin_ledgr"})
	verbtest.Want(t, a, obs.NotFound)
	hasNot(t, a.Render(), "fin_ledger")
}
