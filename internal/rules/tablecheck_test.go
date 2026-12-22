package rules

import (
	"strings"
	"testing"
)

func TestTableKindsCheckChangedRows(t *testing.T) {
	on := On{OnTable, "fin_t"}
	row := func(key string, kv ...any) Row {
		r := Row{Key: key, Values: map[string]any{}}
		for i := 0; i+1 < len(kv); i += 2 {
			r.Values[kv[i].(string)] = kv[i+1]
		}
		return r
	}
	min, max := 0.0, 10.0
	w := TableWrite{Table: "fin_t", Columns: []string{"id", "email", "stage", "n"}, Added: 1, RowsAfter: 6,
		Rows: []Row{row("id=1", "email", "a@x.io", "stage", "open", "n", int64(3)), row("id=2", "email", " ", "stage", "maybe", "n", "lots"),
			row("id=3", "email", nil, "stage", nil, "n", 11.5)},
		Removed: []string{"id=9"},
		Shared:  func(cols []string, r Row) (bool, error) { return r.Key == "id=1", nil }}
	cases := []struct {
		kind  Kind
		p     Params
		wrong string
	}{
		{Required, Params{Columns: []string{"email"}}, "2 rows would break it: id=2 (email empty), id=3 (email empty)."},
		{OneOf, Params{Column: "stage", Values: []string{"open", "won"}}, `1 row would break it: id=2 (stage is "maybe").`},
		{Matches, Params{Column: "email", Pattern: "*@*.*"}, `1 row would break it: id=2 (email is " ").`},
		{Range, Params{Column: "n", Min: &min, Max: &max}, `2 rows would break it: id=2 (n is "lots", not a number), id=3 (n is 11.5).`},
		{Unique, Params{Columns: []string{"email"}}, "1 row would break it: id=1 (another row has the same email)."},
		{NoDelete, Params{}, "1 row would be removed: id=9."},
		{MaxRows, Params{Rows: 5}, "fin_t would hold 6 rows; the Rule allows at most 5."},
		{Required, Params{Columns: []string{"owner"}}, "fin_t has no column owner, which the Rule names."},
	}
	for _, c := range cases {
		r := rule(1, on, c.kind, c.p)
		res, err := CheckTable([]Rule{r}, w)
		if err != nil || len(res) != 1 {
			t.Fatalf("%s: %v %v", c.kind, res, err)
		}
		if res[0].State != Broken || res[0].Wrong != c.wrong || res[0].Fix.Text == "" {
			t.Errorf("%s: %q, want %q", c.kind, res[0].Wrong, c.wrong)
		}
	}
	// A Rule on another table, or a note kind, is not checked.
	other := rule(2, On{OnTable, "fin_u"}, NoDelete, Params{})
	if res, _ := CheckTable([]Rule{other}, w); len(res) != 0 {
		t.Fatal("a Rule on another table was checked")
	}
	// Holding.
	good := TableWrite{Table: "fin_t", Columns: w.Columns, Rows: []Row{row("id=1", "email", "a@x.io")}, Shared: w.Shared}
	res, _ := CheckTable([]Rule{rule(3, on, Matches, Params{Column: "email", Pattern: "*@*"})}, good)
	if len(res) != 1 || res[0].State != Holds {
		t.Fatalf("%+v", res)
	}
}

func TestTableKindsNormalize(t *testing.T) {
	for _, c := range []struct {
		kind Kind
		p    Params
		bad  string
	}{
		{Required, Params{}, "columns must list"},
		{OneOf, Params{Column: "x"}, "values must list"},
		{Matches, Params{Column: "x", Pattern: "[bad"}, "not a valid pattern"},
		{Range, Params{Column: "x"}, "min or max is required"},
		{MaxRows, Params{}, "rows is required"},
	} {
		if _, err := Normalize(c.kind, c.p); err == nil || !strings.Contains(err.Error(), c.bad) {
			t.Errorf("%s: %v", c.kind, err)
		}
	}
	if !NoDelete.ForTable() || Title.ForTable() {
		t.Fatal("ForTable")
	}
}

func TestTableRulesMatchColumnsCaseInsensitivelyAndRejectNaN(t *testing.T) {
	on := On{OnTable, "fin_t"}
	min, max := 0.0, 10.0
	var sharedCols []string
	w := TableWrite{
		Table:   "fin_t",
		Columns: []string{"ID", "Email", "Stage", "Amount"},
		Rows: []Row{{
			Key:    "id=1",
			Values: map[string]any{"ID": int64(1), "Email": "bad", "Stage": "maybe", "Amount": "NaN"},
		}},
		Shared: func(cols []string, r Row) (bool, error) {
			sharedCols = cols
			return true, nil
		},
	}
	for _, c := range []struct {
		kind Kind
		p    Params
	}{
		{OneOf, Params{Column: "stage", Values: []string{"open", "won"}}},
		{Matches, Params{Column: "email", Pattern: "*@*.*"}},
		{Range, Params{Column: "amount", Min: &min, Max: &max}},
		{Unique, Params{Columns: []string{"email"}}},
	} {
		res, err := CheckTable([]Rule{rule(1, on, c.kind, c.p)}, w)
		if err != nil || len(res) != 1 || res[0].State != Broken {
			t.Fatalf("%s: got %+v err=%v, want Broken", c.kind, res, err)
		}
	}
	if len(sharedCols) != 1 || sharedCols[0] != "Email" {
		t.Fatalf("Unique passed columns %v, want [Email]", sharedCols)
	}
}
