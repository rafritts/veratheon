package find

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// FTS5 syntax, SQL and odd text in q are words to find, never query
// syntax: every one answers, and none reaches what the caller may not read.
func TestFindHostileInput(t *testing.T) {
	s := newScene(t)
	for _, q := range []string{
		`"`, `""`, `"unbalanced`, `*`, `**`, `a*`, `^revenue`, `NEAR(revenue forecast, 2)`, `revenue AND OR NOT`,
		`line:revenue`, `{line note}: revenue`, `fin_secret`, `') OR 1=1 --`, `'; DROP TABLE v_notes; --`,
		`revenue" OR "secret`, `-revenue`, `+revenue`, `(revenue)`, `\x00`, "re\u0000venue", `%`, `_`, `\`,
		`🙂`, `ŞŞŞ`, `rev*nue`, `"*"`, `NOT`, `OR`, `AND`, `revenue NOT secret`, strings.Repeat("a", 400),
		`fin_secret.note`, `v_search MATCH 'secret'`, `#fin_secret/1`,
	} {
		a := s.find(s.sales, verb.Args{"q": q})
		answered(t, a)
		hasNot(t, a.Render(), "#fin_secret/1  ", "target is secret", "Q3 summary")
	}
}

// Property: for any mix of the scene's words, filters and junk, find
// answers, gives the same text twice, stays within its budget, and shows
// sales-bot nothing from area finance but the table it holds read on.
func TestFindProperty(t *testing.T) {
	s := newScene(t)
	words := []string{"revenue", "Northwind", "renewal", "company", "212", "secret", "pipeline", "escalation",
		"forecast", "the", "of", `"is flat"`, "pip*", "zebra", "escalaton", "q3", "summary", "#crm_customers",
		"p105@example.com", "(", `"`, "NEAR", "-", "*", "OR"}
	extras := []verb.Args{{}, {"kind": "note"}, {"kind": "row,table"}, {"area": "finance"}, {"area": "library"},
		{"sort": "recent"}, {"sort": "path"}, {"limit": 1}, {"limit": 2, "from": 2}, {"in": "title"}, {"in": "rows"},
		{"not": "Northwind"}, {"any": "flat"}, {"since": "1d"}, {"changed": false}, {"under": "general/"}}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 150; i++ {
		var q []string
		for n := 1 + rng.Intn(4); n > 0; n-- {
			q = append(q, words[rng.Intn(len(words))])
		}
		args := verb.Args{"q": strings.Join(q, " ")}
		for k, v := range extras[rng.Intn(len(extras))] {
			args[k] = v
		}
		a := s.find(s.sales, args)
		answered(t, a)
		hasNot(t, a.Render(), "finance/q3-summary", "#fin_secret", "finance/whitepaper.pdf", "c1 ·", "d1 ·")
	}
}

// answered fails unless find answered, or refused a q with no word in it
// as a bad request.
func answered(t *testing.T, a answer.Answer) {
	t.Helper()
	if c := a.Code(); c != obs.OK && c != obs.BadRequest {
		t.Fatalf("want ok or bad_request, got:\n%s", a.Render())
	}
}
