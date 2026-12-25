package queue

import (
	"strings"
	"testing"
)

// A plate cut preserves references that appeared past the truncation point
// so callers do not need an extra find call to locate referenced checklists.
func TestAPlateDescriptionKeepsTheReferencesItCuts(t *testing.T) {
	long := "One item per lead to review: a business from sales_metro_businesses that @tyrant flagged as a candidate. " +
		"Added only by @tyrant, keyed by business id, with the id and why it looks like a lead in the payload. " +
		"Check against #sales/review-checklist and report data problems to @human, as #library/data-problems says. Row #14 in sales_metro_businesses is an example."
	got := plateDescription("review", long, plateDoneMeans)
	want := " (also #sales/review-checklist, @human, #library/data-problems) (whole: queue op=read queue=review)"
	if !strings.HasSuffix(got, want) {
		t.Errorf("got %q\nwant it to end %q", got, want)
	}
	if strings.Count(got, "@tyrant") != 1 {
		t.Errorf("a reference already shown is named again: %q", got)
	}

	// Nothing cut, nothing added; a cut with no references says only how
	// to see it whole.
	if got := plateDescription("q", "Short. See #a/b.", plateDoneMeans); got != "Short. See #a/b." {
		t.Errorf("an uncut description changed: %q", got)
	}
	plain := strings.Repeat("Plain words with no links. ", 20)
	if got := plateDescription("q", plain, plateDoneMeans); strings.Contains(got, "also") {
		t.Errorf("a cut with no references names some: %q", got)
	}
}

// A cut at the ";" inside brackets left "(look the row up;"
// hanging before the kept references. A sentence end inside brackets is
// not a place to cut.
func TestADescriptionIsNotCutInsideBrackets(t *testing.T) {
	desc := "One item per lead from sales_metro_businesses, added by @tyrant with key=biz-<id>, title '<business name> (#<id> in sales_metro_businesses)' and payload holding the id (look the row up; it may change). Check against #sales/review-checklist: write each of the three answers."
	got := plateDescription("review", desc, plateDoneMeans)
	if strings.Contains(got, "row up; (") || strings.Contains(got, "row up;  (") {
		t.Errorf("cut inside brackets: %q", got)
	}
	if !strings.Contains(got, "#sales/review-checklist") {
		t.Errorf("the cut part's reference is lost: %q", got)
	}
	t.Log(got)
}
