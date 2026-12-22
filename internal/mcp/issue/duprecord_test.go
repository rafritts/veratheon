package issue

import "testing"

// One issue per faulty row, titled as the workspace's
// naming Convention asks, was refused as a repeat of the issue for
// another row.
func TestTitlesNamingDifferentRecordsAreNotDuplicates(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Malformed phone: Tidewell Bakery (#7 in sales_metro_businesses)", "Malformed phone: Greywater Removals (#6 in sales_metro_businesses)", true},
		{"Duplicate: Brightline (#2) and Brightline Ltd (#18)", "Possible duplicate: Brightline Plumbing (#2) and (#18)", false},
		{"Duplicate: Brightline (#2) and Brightline Ltd (#18)", "Brightline Ltd (#18) repeats a row", false},
		{"Malformed phone: Tidewell Bakery (#7 in sales)", "Malformed phones in sales", false},
		{"Q3 totals wrong", "Q3 totals disagree with the ledger", false},
		{"Row #sales_leads/7 is wrong", "Row #sales_leads/8 is wrong", true},
	} {
		if got := namesAnotherRecord(c.a, c.b); got != c.want {
			t.Errorf("namesAnotherRecord(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
