package rules

import (
	"strings"
	"testing"
)

func rule(id int64, on On, k Kind, p Params) Rule {
	np, err := Normalize(k, p)
	if err != nil {
		panic(err)
	}
	return Rule{ID: id, On: on, Kind: k, Params: np, Statement: DefaultStatement(k, np)}
}

var reports = On{OnFolder, "finance/reports/"}

func TestEveryKindHoldsAndBreaks(t *testing.T) {
	good := Item{
		Kind: "note", Path: "finance/reports/q3-summary", Title: "Q3 summary",
		Body:     "# Summary\n\n## Sources\nsee #finance/q2\n",
		Headings: []string{"Summary", "Sources"},
		Sources:  1,
		Refs:     []Ref{{Text: "#finance/q2", Exists: true}},
	}
	cases := []struct {
		name  string
		rule  Rule
		bad   func(it *Item)
		wrong string
		arg   string
	}{
		{"accepts", rule(1, reports, Accepts, Params{Kinds: []string{"doc"}}), nil,
			"this place takes only docs, and this is a note.", FixPath},
		{"accepts notes", rule(1, reports, Accepts, Params{Kinds: []string{"note", "doc"}}), func(it *Item) { it.Kind = "table" },
			"this place takes only docs and notes, and this is a table.", FixPath},
		{"name", rule(2, reports, Name, Params{Pattern: "q?-*"}), func(it *Item) { it.Path = "finance/reports/summary" },
			"the name summary does not match q?-*.", FixPath},
		{"title present", rule(3, reports, Title, Params{}), func(it *Item) { it.Title = " " },
			"the note has no title.", FixTitle},
		{"a doc's title is its description", rule(3, reports, Title, Params{}), func(it *Item) { it.Kind, it.Title = "doc", "" },
			"the doc has no description.", FixTitle},
		{"a doc's description pattern", rule(3, reports, Title, Params{Pattern: "Q? *"}), func(it *Item) { it.Kind, it.Title = "doc", "Summary" },
			`the description "Summary" does not match Q? *.`, FixTitle},
		{"title pattern", rule(3, reports, Title, Params{Pattern: "Q? *"}), func(it *Item) { it.Title = "Summary / Q3" },
			`the title "Summary / Q3" does not match Q? *.`, FixTitle},
		{"sources", rule(4, reports, Sources, Params{Count: 2}), nil,
			"this note has 1 declared source; the Rule needs at least 2 sources.", FixSources},
		{"no sources", rule(4, reports, Sources, Params{}), func(it *Item) { it.Sources = 0 },
			"this note has no declared sources; the Rule needs at least 1 source.", FixSources},
		{"headings", rule(5, reports, Headings, Params{Headings: []string{"## sources", "summary"}}), func(it *Item) { it.Headings = []string{"Method"} },
			`the text has no heading "sources", "summary".`, FixBody},
		{"max size", rule(6, reports, MaxSize, Params{Bytes: 10}), nil,
			"the text is 38 bytes; the Rule allows at most 10.", FixBody},
		{"contains", rule(7, reports, Contains, Params{Text: "Approved by"}), nil,
			`the text does not contain "Approved by".`, FixBody},
		{"excludes", rule(8, reports, Excludes, Params{Text: "#"}), nil,
			`the text contains "#" 4 times (first at line 1).`, FixBody},
		{"refs resolve", rule(9, reports, RefsResolve, Params{}), func(it *Item) {
			it.Refs = append(it.Refs, Ref{Text: "#finance/q4", Nearest: "#finance/q2"}, Ref{Text: "@nobody"})
		}, "2 references name nothing: #finance/q4 (nearest: #finance/q2), @nobody.", FixBody},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.bad != nil {
				ok := Check([]Rule{c.rule}, nil, good)
				if len(ok) != 1 || ok[0].State != Holds {
					t.Fatalf("holds for a good item: %+v", ok)
				}
			}
			it := good
			it.Refs = append([]Ref(nil), good.Refs...)
			if c.bad != nil {
				c.bad(&it)
			}
			got := Check([]Rule{c.rule}, nil, it)
			if len(got) != 1 || got[0].State != Broken {
				t.Fatalf("want broken, got %+v", got)
			}
			if got[0].Wrong != c.wrong || got[0].Fix.Arg != c.arg || got[0].Fix.Text == "" {
				t.Fatalf("wrong %q fix %+v", got[0].Wrong, got[0].Fix)
			}
		})
	}
}

func TestRulesApplyFromAncestorFoldersAndAreas(t *testing.T) {
	areas := []Area{{Name: "finance", Folder: "finance/"}, {Name: "general", Folder: "general/"}}
	rs := []Rule{
		rule(1, On{OnFolder, "finance/"}, Title, Params{}),
		rule(2, reports, Title, Params{}),
		rule(3, On{OnFolder, "finance/reports/old/"}, Title, Params{}),
		rule(4, On{OnArea, "finance"}, Title, Params{}),
		rule(5, On{OnArea, "general"}, Title, Params{}),
		rule(6, On{OnTable, "finance_leads"}, Title, Params{}),
		rule(7, On{OnFolder, "fin/"}, Title, Params{}),
	}
	removed := rule(8, reports, Title, Params{})
	removed.RemovedAt = removed.MadeAt.AddDate(1, 0, 0)
	rs = append(rs, removed)
	got := Check(rs, areas, Item{Kind: "note", Path: "finance/reports/q3", Title: "x"})
	var ids []int64
	for _, r := range got {
		ids = append(ids, r.Rule.ID)
	}
	if len(ids) != 3 || ids[0] != 1 || ids[1] != 2 || ids[2] != 4 {
		t.Fatalf("applying: %v", ids)
	}
	if f := Finding(got, false, true); f != "3 checked, ok" {
		t.Fatal(f)
	}
}

func TestFinding(t *testing.T) {
	ok := Result{Rule: Rule{ID: 1}, State: Holds}
	bad := Result{Rule: Rule{ID: 2}, State: Broken}
	cases := []struct {
		rs                 []Result
		declared, recorded bool
		want               string
	}{
		{nil, false, true, "none apply here"},
		{[]Result{ok, ok}, false, true, "2 checked, ok"},
		{[]Result{bad}, true, true, "1 broken, declared (reason recorded)"},
		{[]Result{ok, bad, ok}, true, true, "3 checked, 1 broken, declared (reason recorded)"},
		{[]Result{bad}, true, false, "1 broken, declared (reason would be recorded)"},
		{[]Result{ok, bad}, false, true, "2 checked, 1 broken"},
	}
	for _, c := range cases {
		if got := Finding(c.rs, c.declared, c.recorded); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct {
		kind Kind
		p    Params
		want string // "" for accepted
	}{
		{Accepts, Params{}, "kinds is required"},
		{Accepts, Params{Kinds: []string{"record"}}, "only note and doc"},
		{Name, Params{}, "pattern is required"},
		{Name, Params{Pattern: "[a-"}, "not a valid pattern"},
		{Title, Params{}, ""},
		{Sources, Params{Count: 99}, "between 1 and 20"},
		{Headings, Params{Headings: []string{" ", "#"}}, "1 to 20"},
		{MaxSize, Params{}, "bytes is required"},
		{Contains, Params{Text: "  "}, "text is required"},
		{Excludes, Params{Text: "TODO"}, ""},
		{RefsResolve, Params{Text: "ignored"}, ""},
		{Kind("shape"), Params{}, "not a Rule kind"},
	}
	for _, c := range cases {
		got, err := Normalize(c.kind, c.p)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.kind, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: want %q, got %v", c.kind, c.want, err)
		}
		if c.kind == RefsResolve && got.Text != "" {
			t.Error("a kind keeps only its own parameters")
		}
	}
	if p, _ := Normalize(Sources, Params{}); p.Count != 1 {
		t.Fatal("sources defaults to 1")
	}
	if p, _ := Normalize(Accepts, Params{Kinds: []string{"Note", "doc", "note"}}); strings.Join(p.Kinds, ",") != "doc,note" {
		t.Fatalf("%v", p.Kinds)
	}
	if s := DefaultStatement(Sources, Params{Count: 1}); s != "Anything filed here names at least 1 source." {
		t.Fatal(s)
	}
}
