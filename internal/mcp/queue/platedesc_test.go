package queue

import (
	"strings"
	"testing"
)

// The plate cut a queue's "done means" before the
// checklist a taker had to follow, and two vetters each spent a find on
// it. A cut keeps the references the cut part held.
func TestAPlateDescriptionKeepsTheReferencesItCuts(t *testing.T) {
	long := "One item per lead to vet: a business from sales_metro_businesses that @sweeper thinks could use Halyard. " +
		"Added only by @sweeper, keyed by business id, with the id and why it looks like a lead in the payload. " +
		"Vet against #sales/vetting-checklist and report data problems to @ops, as #library/data-problems-go-to-ops says. Row #14 in sales_metro_businesses is an example."
	got := plateDescription("vetting", long, plateDoneMeans)
	want := " (also #sales/vetting-checklist, @ops, #library/data-problems-go-to-ops) (whole: queue op=read queue=vetting)"
	if !strings.HasSuffix(got, want) {
		t.Errorf("got %q\nwant it to end %q", got, want)
	}
	if strings.Count(got, "@sweeper") != 1 {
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
	desc := "One item per lead from sales_metro_businesses, added by @sweeper with key=biz-<id>, title '<business name> (#<id> in sales_metro_businesses)' and payload holding the id (look the row up; it may change). Only @vetters take. Vet against #sales/vetting-checklist: write each of the three answers."
	got := plateDescription("vetting", desc, plateDoneMeans)
	if strings.Contains(got, "row up; (") || strings.Contains(got, "row up;  (") {
		t.Errorf("cut inside brackets: %q", got)
	}
	if !strings.Contains(got, "#sales/vetting-checklist") {
		t.Errorf("the cut part's reference is lost: %q", got)
	}
	t.Log(got)
}
