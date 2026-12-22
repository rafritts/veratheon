package search

import (
	"database/sql"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestParse(t *testing.T) {
	cases := []struct {
		q                string
		terms            []string // each term's Words joined by spaces
		ignored, dropped []string
	}{
		{"refund policy", []string{"refund", "policy"}, nil, nil},
		{"Where do we keep the on-call rota?", []string{"keep", "on call", "rota"}, []string{"Where", "do", "we", "the"}, nil},
		{`"Status: current" owner`, []string{"status current", "owner"}, nil, nil},
		{"p212@example.com", []string{"p212 example com"}, nil, nil},
		{"ops/security_FINAL_v5_18.md", []string{"ops security final v5 18 md"}, nil, nil},
		{"the", []string{"the"}, nil, nil},
		{"the of", []string{"the", "of"}, nil, nil},
		{"Northwind's forecast", []string{"northwind", "forecast"}, nil, nil},
		{"pip*", []string{"pip"}, nil, nil},
		{"a b c e f g h", []string{"b", "c", "e"}, []string{"a"}, []string{"f", "g", "h"}},
		{"Ünïcödé café", []string{"unicode", "cafe"}, nil, nil},
		{`"unbalanced quote`, []string{"unbalanced quote"}, nil, nil},
		{"(revenue)", []string{"revenue"}, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.q, func(t *testing.T) {
			q := Parse(c.q, 3)
			var got []string
			for _, term := range q.Terms {
				got = append(got, strings.Join(term.Words, " "))
			}
			if !reflect.DeepEqual(got, c.terms) {
				t.Errorf("terms %q, want %q", got, c.terms)
			}
			if !reflect.DeepEqual(q.Ignored, c.ignored) {
				t.Errorf("ignored %q, want %q", q.Ignored, c.ignored)
			}
			if !reflect.DeepEqual(q.Dropped, c.dropped) {
				t.Errorf("dropped %q, want %q", q.Dropped, c.dropped)
			}
		})
	}
}

func TestPrefix(t *testing.T) {
	for _, c := range []struct {
		q      string
		prefix bool
	}{{"pip*", true}, {"p*", false}, {"on-call*", false}, {`"pip*"`, false}, {"pip", false}} {
		q := Parse(c.q, 5)
		if len(q.Terms) != 1 || q.Terms[0].Prefix != c.prefix {
			t.Errorf("%s: terms %+v, want prefix %v", c.q, q.Terms, c.prefix)
		}
	}
	term := Parse("pip*", 5).Terms[0]
	if !term.Matches("pipeline") || term.Matches("ripple") {
		t.Error("a prefix term matches words that begin with it, and only those")
	}
}

func TestStemAndMatch(t *testing.T) {
	for _, c := range []struct {
		term  string
		words []string
		not   []string
	}{
		{"invoice", []string{"invoice", "invoices", "invoicing"}, []string{"invo"}},
		{"renewals", []string{"renewal", "renewals"}, []string{"renew"}},
		{"escalate", []string{"escalate", "escalates", "escalated", "escalating"}, []string{"escape", "escalation"}},
		{"free", []string{"free", "frees"}, []string{"freeze", "freedom"}},
		{"apple", []string{"apple", "apples"}, []string{"appliances", "applied"}},
		{"referral", []string{"referral", "referrals"}, []string{"refer", "referred"}},
		{"comet", []string{"comet", "comets"}, []string{"come", "comes"}},
		{"owes", []string{"owe", "owes", "owed"}, []string{"ones", "own"}},
		{"sla", []string{"sla"}, []string{"slack"}},
		{"212", []string{"212"}, []string{"2120", "21"}},
	} {
		term := Parse(c.term, 5).Terms[0]
		for _, w := range c.words {
			if !term.Matches(w) {
				t.Errorf("%s must match %s", c.term, w)
			}
		}
		for _, w := range c.not {
			if term.Matches(w) {
				t.Errorf("%s must not match %s", c.term, w)
			}
		}
	}
}

func TestDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		max  int
		want int
	}{
		{"escalaton", "escalation", 2, 1}, {"pipeline", "pipeline", 2, 0}, {"refnud", "refund", 2, 1}, // a swap is one edit
		{"abc", "xyz", 1, 2}, // past max: max+1
	} {
		if got := Distance(c.a, c.b, c.max); got != c.want {
			t.Errorf("Distance(%s, %s, %d) = %d, want %d", c.a, c.b, c.max, got, c.want)
		}
	}
	if Reach("sla") != 0 || Reach("escalaton") == 0 {
		t.Error("short words are never corrected; long ones are")
	}
	if Reach("2045") != 0 || Reach("p212example") != 0 {
		t.Error("a word with a digit is never corrected")
	}
}

func TestPassages(t *testing.T) {
	text := "# Pipeline\nNorthwind is close.\nRevenue forecast is flat.\nOwner: sales-bot\n"
	ps := Passages(text, Parse("revenue northwind", 5).Terms, 2, 80)
	if len(ps) != 2 || ps[0].Line != 2 || ps[1].Line != 3 {
		t.Fatalf("passages %+v", ps)
	}
	if got := ps[1].Marked(); got != "[Revenue] forecast is flat." {
		t.Errorf("marked %q", got)
	}
	long := strings.Repeat("filler ", 60) + "needle " + strings.Repeat("filler ", 60)
	p := Passages(long, Parse("needle", 5).Terms, 1, 60)
	if len(p) != 1 || !strings.Contains(p[0].Marked(), "[needle]") || len([]rune(p[0].Marked())) > 70 {
		t.Errorf("a long line is cut around its match: %+v", p)
	}
}

// Every term Parse makes, from any input, is an expression FTS5 accepts:
// what a bot types is words to find, never query syntax.
func TestExprIsAlwaysValid(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE VIRTUAL TABLE f USING fts5(a, b, tokenize='unicode61 remove_diacritics 2')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO f VALUES ('revenue forecast', 'on-call rota')`); err != nil {
		t.Fatal(err)
	}
	hostile := []string{`"`, `""`, `*`, `^a`, `NEAR(a b, 2)`, `a AND OR NOT b`, `a:b`, `{a b}: c`, `') OR 1=1 --`,
		`a" OR "b`, `-a`, `+a`, `(a)`, `%`, `\`, `🙂`, `rev*nue`, `"*"`, `NOT`, `OR`, `col:x ^ "y`, "a b", `a''b`}
	rng := rand.New(rand.NewSource(1))
	alphabet := []rune(`ab"*^():{}-+ ORNTADE'\%_/.@#ü`)
	for i := 0; i < 500; i++ {
		var b strings.Builder
		for n := rng.Intn(12); n > 0; n-- {
			b.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		hostile = append(hostile, b.String())
	}
	for _, q := range hostile {
		var exprs []string
		for _, term := range Parse(q, 10).Terms {
			exprs = append(exprs, term.Expr())
		}
		if len(exprs) == 0 {
			continue
		}
		for _, e := range []string{And(exprs), Or(exprs), In([]string{"a"}, Or(exprs))} {
			rows, err := db.Query(`SELECT rowid FROM f WHERE f MATCH ?`, e)
			if err != nil {
				t.Errorf("q %q made %q, which FTS5 refuses: %v", q, e, err)
				continue
			}
			rows.Close()
		}
	}
}

// OR, AND and NOT in capitals are named, not searched; alone, OR is a word.
func TestParseOperators(t *testing.T) {
	for _, c := range []struct {
		q     string
		terms int
		ops   []string
	}{
		{"failover OR standby", 2, []string{"OR"}},
		{"refund NOT annual AND monthly OR", 3, []string{"NOT", "AND", "OR"}},
		{"failover or standby", 2, nil}, // lower case "or" is a stop-word
		{`"OR"`, 1, nil},
		{"OR", 1, nil},
	} {
		q := Parse(c.q, 8)
		if len(q.Terms) != c.terms || strings.Join(q.Operators, ",") != strings.Join(c.ops, ",") {
			t.Errorf("%q: %d terms %v, operators %v; want %d, %v", c.q, len(q.Terms), q.Terms, q.Operators, c.terms, c.ops)
		}
	}
}

// An identifier's start is read as one; a word is not.
func TestIDStart(t *testing.T) {
	for w, want := range map[string]bool{
		"a91f3e2": true, "deadbeef1": true, "build4821x": true, "inc12": true,
		"a9f3": false, "decade": false, "invoices": false, "4821": false, "zebra": false, "2026": false,
	} {
		if got := IDStart(w); got != want {
			t.Errorf("IDStart(%q) = %v, want %v", w, got, want)
		}
	}
}
