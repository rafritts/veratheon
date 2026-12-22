package guide

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/plans"
)

// The limits page states every limit with the value the code enforces,
// and names every plan cap without a number.
func TestLimitsPageMatchesTheConstants(t *testing.T) {
	page := Limits()
	for _, l := range limits.All() {
		if !strings.Contains(page, "- "+l.What+": "+Value(l)+".") {
			t.Errorf("the page does not state %s as %s", l.Key, Value(l))
		}
	}
	for _, c := range plans.Table {
		if !strings.Contains(page, "- "+c.Noun+" ("+c.Unit+")") {
			t.Errorf("the page does not name the cap %s", c.Name)
		}
	}
	for _, want := range []string{"512 KB (524,288 bytes)", "50 MB (52,428,800 bytes)", "2,000", "5 seconds", "60 seconds", "120 minutes"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if d, ok := Topic("limits"); !ok || d.Text != page {
		t.Error("enter op=guide topic=limits serves another text")
	}
	if d, ok := Topic("moving-in"); !ok || !strings.Contains(d.Text, "note op=load") || !strings.Contains(d.Text, "topic=limits") {
		t.Error("the moving-in chapter lost its routes")
	}
}

func TestValue(t *testing.T) {
	for _, c := range []struct {
		l    limits.Limit
		want string
	}{
		{limits.Limit{Value: 300, Unit: limits.Bytes}, "300 bytes"},
		{limits.Limit{Value: 8 << 10, Unit: limits.Bytes}, "8 KB (8,192 bytes)"},
		{limits.Limit{Value: 1, Unit: limits.Minutes}, "1 minute"},
		{limits.Limit{Value: 2000, Unit: limits.Count}, "2,000"},
	} {
		if got := Value(c.l); got != c.want {
			t.Errorf("Value(%+v) = %q, want %q", c.l, got, c.want)
		}
	}
}
