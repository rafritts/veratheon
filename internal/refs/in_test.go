package refs

import "testing"

// A Convention told bots to write "(#14 in
// sales_metro_businesses)". That form is read as a reference to row 14,
// or to item 14 of a queue, or to an issue; everything else that starts
// with # and a number stays prose.
func TestParseTheInForm(t *testing.T) {
	for _, c := range []struct {
		text, name, written string
	}{
		{"(#14 in sales_metro_businesses)", "sales_metro_businesses/14", "#14 in sales_metro_businesses"},
		{"See #4 in vetting.", "vetting/4", "#4 in vetting"},
		{"see #3 in issues", "issues/3", "#3 in issues"},
		{"see #3 in Issues, now", "issues/3", "#3 in Issues"},
		{"item #3 is late", "", ""},
		{"#03 in leads", "", ""},
		{"#3 in leads/x", "", ""},
		{"#3 in <table>", "", ""},
		{"`#3 in leads`", "", ""},
		{"a#3 in leads", "", ""},
		// The end of a range is not a reference to that row.
		{"#4 to #14 in leads", "", ""},
		{"#4 To #14 in leads", "", ""},
		{"#4-#14 in leads", "", ""},
		{"#4 - #14 in leads", "", ""},
		{"#4–#14 in leads", "", ""},
		{"#4 — #14 in leads", "", ""},
		{"#4 through #14 in leads", "", ""},
		{"#4..#14 in leads", "", ""},
		{"rows 4 to #14 in leads", "", ""},
		{"went to #14 in leads", "leads/14", "#14 in leads"},
	} {
		rs := Parse(c.text)
		if c.name == "" {
			for _, r := range rs {
				if r.In > 0 {
					t.Errorf("%q: read %q as a reference", c.text, r.Name)
				}
			}
			continue
		}
		if len(rs) != 1 || rs[0].Name != c.name || rs[0].Text != c.written || rs[0].In != len(c.written) {
			t.Errorf("%q: got %+v", c.text, rs)
		}
	}
	body := "Queue vetting has items for businesses #1, #2 and #4 to #14 in sales_metro_businesses, but none for Riverside Dental Lab (#3 in sales_metro_businesses) (two cars collecting impressions twice a day, 17 employees). #library/lead-flow only says to skip #18."
	var in []string
	for _, r := range Parse(body) {
		if r.In > 0 {
			in = append(in, r.Name)
		}
	}
	if len(in) != 1 || in[0] != "sales_metro_businesses/3" {
		t.Errorf("range body: read %v, want only sales_metro_businesses/3", in)
	}
	if got, n := Rewrite("see #14 in sales_old and #sales_old/14.", "sales_old/14", "sales_new/14"); n != 2 || got != "see #14 in sales_new and #sales_new/14." {
		t.Errorf("rewrite: %d %q", n, got)
	}
}
