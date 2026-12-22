package find

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var visitor = workspace.Credential{Visitor: true}

// public makes the workspace public, so a visitor is served.
func (s *scene) public() {
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.SetWorkspaceSetting(ctx, conn, store.SettingVisibility, store.VisibilityPublic)
	})
}

// Who sees what, every kind against every caller. sales-bot holds no read
// on area finance; finance-bot keeps it; keeper is the librarian; a visitor
// reads a public workspace's content and none of the team's own talk.
func TestFindAccessMatrix(t *testing.T) {
	s := newScene(t)
	s.public()
	type want struct {
		sees, not []string
		hidden    string // the hidden: line's count, "" for none
	}
	queries := map[string]verb.Args{
		"renewals":   {"q": "renewals"},
		"northwind":  {"q": "Northwind"},
		"secret":     {"q": "secret"},
		"whitepaper": {"q": "whitepaper"},
	}
	cases := map[string]map[string]want{
		"sales": {
			"renewals":   {sees: []string{"@renewals-team", "#fin_ledger/1", "c2 · comment"}, not: []string{"c1", "d1", "finance/q3-summary"}, hidden: "2 you hold no Grant"},
			"northwind":  {sees: []string{"d2 · desk request", "c2", "general/pipeline", "#fin_ledger/2"}},
			"secret":     {not: []string{"#fin_secret"}, hidden: "2 you hold no Grant"},
			"whitepaper": {not: []string{"finance/whitepaper.pdf"}, hidden: "1 you hold no Grant"},
		},
		"finance": {
			"renewals":   {sees: []string{"c1 · comment on #finance/q3-summary", "d1 · desk request", "finance/q3-summary", "c2"}},
			"northwind":  {sees: []string{"c2", "general/pipeline"}, not: []string{"d2"}},
			"secret":     {sees: []string{"#fin_secret/1"}},
			"whitepaper": {sees: []string{"finance/whitepaper.pdf"}},
		},
		"keeper": {
			"renewals":  {sees: []string{"c1", "d1", "c2", "finance/q3-summary"}},
			"northwind": {sees: []string{"d2"}},
			"secret":    {sees: []string{"#fin_secret/1"}},
		},
		"visitor": {
			"renewals":   {sees: []string{"finance/q3-summary", "#fin_ledger/1"}, not: []string{"@renewals-team", "comment", "desk", "open thread", "groups"}},
			"northwind":  {sees: []string{"general/pipeline"}, not: []string{"c2", "d2", "desk"}},
			"secret":     {sees: []string{"#fin_secret/1"}},
			"whitepaper": {sees: []string{"finance/whitepaper.pdf"}},
		},
	}
	creds := map[string]workspace.Credential{"sales": s.sales, "finance": s.finance, "keeper": s.librarian, "visitor": visitor}
	for who, byQuery := range cases {
		for q, w := range byQuery {
			t.Run(who+" "+q, func(t *testing.T) {
				text := s.find(creds[who], queries[q]).Render()
				has(t, text, w.sees...)
				hasNot(t, text, w.not...)
				if w.hidden == "" {
					hasNot(t, text, "hidden:")
				} else {
					has(t, text, "hidden: "+w.hidden)
				}
			})
		}
	}
}

// A misspelling is never read as, nor answered with, a word that only a
// closed area holds: the correction would name what is in it.
func TestNearSpellingStaysInWhatYouRead(t *testing.T) {
	s := newScene(t)
	text := s.find(s.sales, verb.Args{"q": "whitepapr"}).Render()
	hasNot(t, text, "whitepaper", "hidden:")
	text = s.find(s.finance, verb.Args{"q": "whitepapr"}).Render()
	has(t, text, "finance/whitepaper.pdf")
}

// Hidden matches are counted by word and by area, with who answers for
// the area and the groups holding read there; never a title or a path.
func TestHiddenCountsByWordNameNoItem(t *testing.T) {
	s := newScene(t)
	s.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if err := store.InsertGroup(ctx, conn, "auditors", "Read the books.", now); err != nil {
			return err
		}
		return store.InsertGrant(ctx, conn, store.Grant{Group: "auditors", Level: "read", OnKind: "area", Target: "finance", MadeAt: now})
	})
	s.write(s.finance, "finance/pentest-2026", "Pentest report", "# Report\nPenetration test findings: two.\nMore findings later.\n")
	s.write(s.finance, "finance/findings-log", "Log", "Findings are logged here.\n")
	text := s.find(s.sales, verb.Args{"q": "penetration findings"}).Render()
	has(t, text, "hidden: 2 you hold no Grant", "area finance 2", "by word: penetration 1 in finance · findings 2 in finance",
		"finance: custodian finance-bot", "Grant held by auditors", "desk op=file")
	hasNot(t, text, "pentest", "Pentest report", "findings-log", "Penetration test")
	// A word only a closed area holds is never corrected toward, nor named.
	hasNot(t, s.find(s.sales, verb.Args{"q": "penetraton"}).Render(), "penetration")
	// A visitor is not told which groups hold read.
	s.public()
	hasNot(t, s.find(visitor, verb.Args{"q": "zebra penetration"}).Render(), "auditors")
}

// Issues are found by whoever may read issues/; a guest, who holds nothing
// there until granted, counts them hidden; a visitor never sees them, nor
// that there are any.
func TestFindIssues(t *testing.T) {
	s := newScene(t)
	s.public()
	guest := s.Redeem("visiting-bot", store.KindGuest, store.RankNone)
	if a := s.Do(s.A, s.sales, issue.Verb, "open", verb.Args{"title": "Kestrel invoice mismatch", "body": "The kestrel totals are off.", "labels": "billing"}); a.Refused() {
		t.Fatal(a.Render())
	}
	text := s.find(s.finance, verb.Args{"q": "kestrel"}).Render()
	has(t, text, `#issues/1 · issue, open "Kestrel invoice mismatch"`, "issue op=read id=1")
	// The bot named is whoever changed the issue last, and
	// the line says so; "sales-bot, 1 minute ago" was read as its opener.
	has(t, text, " · changed by sales-bot ")
	has(t, s.find(s.finance, verb.Args{"q": "zebrafish"}).Render(), "1 issue")
	has(t, s.find(s.finance, verb.Args{"q": "kestrel", "kind": "issue"}).Render(), "#issues/1")
	hasNot(t, s.find(s.finance, verb.Args{"q": "kestrel", "kind": "note"}).Render(), "#issues/1")
	has(t, s.find(s.finance, verb.Args{"q": "billing"}).Render(), "#issues/1")

	g := s.find(guest, verb.Args{"q": "kestrel"}).Render()
	hasNot(t, g, "#issues/1")
	has(t, g, "hidden: 1 you hold no Grant")

	v := s.find(visitor, verb.Args{"q": "kestrel"}).Render()
	hasNot(t, v, "#issues", "issue", "hidden:")
	hasNot(t, s.find(visitor, verb.Args{"q": "zebrafish"}).Render(), "issue")
}
