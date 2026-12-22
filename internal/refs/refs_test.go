package refs

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestParse(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string // canonical forms, in order
	}{
		{"a bot", "ask @sales-bot today", []string{"@sales-bot"}},
		{"a note", "see #finance/q3-summary.", []string{"#finance/q3-summary"}},
		{"line range", "in #finance/q3 L21-34, the figure", []string{"#finance/q3 L21-34"}},
		{"line range with an en dash", "#finance/q3 L21–34", []string{"#finance/q3 L21-34"}},
		{"one line", "#finance/q3 L7", []string{"#finance/q3 L7"}},
		{"a version", "#finance/q3 v6 has it", []string{"#finance/q3 v6"}},
		{"a change", "#finance/q3 v6..v7 did it", []string{"#finance/q3 v6..v7"}},
		{"a change without the second v", "#finance/q3 v6..7.", []string{"#finance/q3 v6..v7"}},
		{"a backwards change is one version", "#finance/q3 v7..v6", []string{"#finance/q3 v7"}},
		{"a row", "look at #sales_leads/1103 and ask @sales", []string{"#sales_leads/1103", "@sales"}},
		{"a table", "(#leads)", []string{"#leads"}},
		{"a heading is not a reference", "# Title\n## Costs\n", nil},
		{"an email is not a reference", "write to me@example.com", nil},
		{"a word with a sharp", "C# and F#", nil},
		{"a number is prose", "item #3 and #42", nil},
		{"inline code is skipped", "run `@nobody #nothing` then @real", []string{"@real"}},
		{"a fenced block is skipped", "```\n@inside #code\n```\n@after", []string{"@after"}},
		{"a tilde fence", "~~~go\n#x\n~~~\n#y", []string{"#y"}},
		{"an anchor link is not a reference", "[up](#top) but (#leads) is", []string{"#leads"}},
		{"trailing slash and dash", "#general/ @bot-", []string{"#general", "@bot"}},
		{"suffix glued to a word is not a suffix", "#a Lots of", []string{"#a"}},
		{"bare sigils", "@ # @@ ##", nil},
		{"unicode name", "#café/menü", []string{"#café/menü"}},
		// A template's #sales/outreach/<slug> was checked
		// as a reference to #sales/outreach and reported not found.
		{"a template placeholder is not a reference", "write #sales/outreach/<slug> for @<bot>, from #sales/template", []string{"#sales/template"}},
		{"other placeholders", "#queues/{name}/1 #general/[path] #sales/…/x @{bot} @bot[s] #general/plan", []string{"#general/plan"}},
		{"an ellipsis glued to a name", "#sales/outreach/… and #sales…", nil},
		{"an ellipsis after a space is prose", "#sales/plan … more", []string{"#sales/plan"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, r := range Parse(c.text) {
				got = append(got, r.String())
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestParseRecordsLines(t *testing.T) {
	got := Parse("one\n@a\n\nthree #b")
	if len(got) != 2 || got[0].Line != 2 || got[1].Line != 4 {
		t.Fatalf("%+v", got)
	}
}

func TestParseOne(t *testing.T) {
	cases := []struct {
		in string
		ok bool
	}{
		{"@sales-bot", true},
		{" #finance/q3 L21-34 ", true},
		{"#finance/q3 v2", true},
		{"finance/q3", false},
		{"#finance/q3 and more", false},
		{"#", false},
		{"", false},
	}
	for _, c := range cases {
		if _, ok := ParseOne(c.in); ok != c.ok {
			t.Errorf("%q: ok=%v", c.in, ok)
		}
	}
}

func TestNearest(t *testing.T) {
	paths := []string{"finance/q4-summary", "finance/q3-summary", "sales/plan", "reports/q4-sumary"}
	cases := []struct {
		name string
		want []string
	}{
		{"finance/q4-sumary", []string{"finance/q4-summary", "finance/q3-summary", "reports/q4-sumary"}},
		{"sales/plna", []string{"sales/plan"}},
		{"elsewhere/plan", []string{"sales/plan"}},
		{"zzzzzzzz", nil},
	}
	for _, c := range cases {
		if got := Nearest(c.name, paths, 3); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q", c.name, got)
		}
	}
}

func TestResolve(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(); db.Close() })
	if _, err := store.Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.InsertPrincipal(ctx, conn, store.Principal{ID: "s", Name: "sales-bot", Kind: store.KindBot, Rank: store.RankWorking, CreatedAt: now}))
	must(store.InsertPrincipal(ctx, conn, store.Principal{ID: "g", Name: "coder", Kind: store.KindGuest, Rank: store.RankNone, CreatedAt: now}))
	must(store.InsertGroup(ctx, conn, "sales", "selling", now))
	_, err = store.InsertNote(ctx, conn, "finance/q4-summary", "", "x", "s", now)
	must(err)
	_, err = store.InsertNote(ctx, conn, "secret/q4-summary", "", "x", "s", now)
	must(err)
	_, err = conn.ExecContext(ctx, `CREATE TABLE sales_leads (id INTEGER PRIMARY KEY)`)
	must(err)
	must(store.InsertHandle(ctx, conn, store.Handle{Name: "q4", Kind: "note", Target: "1", LineFrom: 2, LineTo: 3, MadeBy: "s", MadeAt: now}))
	must(store.InsertHandle(ctx, conn, store.Handle{Name: "big", Kind: "row", Target: "sales_leads", RowID: "7", MadeBy: "s", MadeAt: now}))
	must(store.InsertHandle(ctx, conn, store.Handle{Name: "gone", Kind: "table", Target: "dropped", MadeBy: "s", MadeAt: now}))
	d, err := store.CreateDoc(ctx, conn, store.Doc{Path: "finance/q3.pdf", Type: "application/pdf", Size: 3,
		SHA256: strings.Repeat("a", 64), Author: "s"}, now)
	must(err)
	must(store.InsertHandle(ctx, conn, store.Handle{Name: "pack", Kind: "doc", Target: fmt.Sprint(d.ID), MadeBy: "s", MadeAt: now}))

	rs := &Resolver{Conn: conn, Readable: func(p string) (bool, error) { return !strings.HasPrefix(p, "secret/"), nil }}
	cases := []struct {
		ref     string
		what    What
		is      string
		nearest []string
	}{
		{"@sales-bot", Principal, "working bot", nil},
		{"@SALES-BOT", Principal, "working bot", nil},
		{"@coder", Principal, "guest", nil},
		{"@sales", Group, "group", nil},
		{"@everyone", Group, "group", nil},
		{"@sales-bto", Missing, "nothing", []string{"@sales-bot"}},
		{"#finance/q4-summary", Note, "note", nil},
		{"#finance/q4-summary L2-3", Note, "note", nil},
		{"#sales_leads", Table, "table", nil},
		{"#sales_leads/1103", Row, "row of table sales_leads", nil},
		// The unreadable note is never offered as a near miss.
		{"#finance/q4-sumary", Missing, "nothing", []string{"#finance/q4-summary"}},
		{"#sales_leads/1103 L2", Missing, "nothing", nil},
		{"#finance/q4-summary v1..v2", Note, "note", nil},
		{"#finance/q3.pdf", Doc, "doc", nil},
		{"#finance/q3.pdf L4-9", Doc, "doc", nil},
		// A doc is offered as a near miss as a note is.
		{"#finance/q3.pfd", Missing, "nothing", []string{"#finance/q3.pdf"}},
		{"#pack", Doc, "handle for doc", nil},
		{"#q4", Note, "handle for note", nil},
		{"#big", Row, "handle for row of table sales_leads", nil},
		{"#gone", Missing, "nothing: what the handle named is gone", nil},
	}
	for _, c := range cases {
		r, ok := ParseOne(c.ref)
		if !ok {
			t.Fatalf("%s does not parse", c.ref)
		}
		got, err := rs.Resolve(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		if got.What != c.what || got.Is() != c.is || !reflect.DeepEqual(got.Nearest, c.nearest) {
			t.Errorf("%s: what=%v is=%q nearest=%q", c.ref, got.What, got.Is(), got.Nearest)
		}
	}
}

func TestAHandleResolvesToWhatItNamesNow(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.Conn(ctx)
	t.Cleanup(func() { conn.Close(); db.Close() })
	if _, err := store.Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if err := store.InsertPrincipal(ctx, conn, store.Principal{ID: "s", Name: "s", Kind: store.KindBot, Rank: store.RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	n, _ := store.InsertNote(ctx, conn, "a/b", "", "x", "s", now)
	if err := store.InsertHandle(ctx, conn, store.Handle{Name: "q3", Kind: "note", Target: "1", LineFrom: 2, LineTo: 4, MadeBy: "s", MadeAt: now}); err != nil {
		t.Fatal(err)
	}
	n.Path = "c/d"
	if _, err := store.UpdateNote(ctx, conn, n, 1, now); err != nil {
		t.Fatal(err)
	}
	r, _ := ParseOne("#q3")
	got, err := (&Resolver{Conn: conn}).Resolve(ctx, r)
	if err != nil || got.Handle == nil || got.Effective().String() != "#c/d L2-4" || got.Ref.String() != "#q3" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestRewrite(t *testing.T) {
	cases := []struct {
		in, want string
		n        int
	}{
		{"see #a/b and #a/b L2-3.", "see #x/y and #x/y L2-3.", 2},
		{"#a/bc and `#a/b` stay", "#a/bc and `#a/b` stay", 0},
		{"```\n#a/b\n```\nthen #a/b v2", "```\n#a/b\n```\nthen #x/y v2", 1},
		{"@a/b and #a/b/c", "@a/b and #a/b/c", 0},
	}
	for _, c := range cases {
		got, n := Rewrite(c.in, "a/b", "x/y")
		if got != c.want || n != c.n {
			t.Errorf("%q: got %q (%d)", c.in, got, n)
		}
	}
}

func TestIsHandleName(t *testing.T) {
	for s, want := range map[string]bool{"q3": true, "overdue_leads": true, "Q-3": true, "3q": false, "a/b": false, "a.b": false, "": false} {
		if IsHandleName(s) != want {
			t.Errorf("%q", s)
		}
	}
}

func TestRowSelect(t *testing.T) {
	cases := []struct{ table, key, id, want string }{
		{"sales_leads", "id", "1103", "SELECT * FROM sales_leads WHERE id = 1103"},
		{"sales_leads", "code", "N-1", "SELECT * FROM sales_leads WHERE code = 'N-1'"},
		{"odd name", "rowid", "o'k", `SELECT * FROM "odd name" WHERE rowid = 'o''k'`},
	}
	for _, c := range cases {
		if got := RowSelect(c.table, c.key, c.id); got != c.want {
			t.Errorf("RowSelect(%q, %q, %q) = %q, want %q", c.table, c.key, c.id, got, c.want)
		}
	}
}
