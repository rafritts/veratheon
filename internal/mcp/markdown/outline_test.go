package markdown

import (
	"reflect"
	"strings"
	"testing"
)

func TestOutline(t *testing.T) {
	body := "intro\n# Top\ntext\n## One\n```\n# not a heading\n```\n## Two ##\n#not-a-heading\n### Deep\nend\n"
	got := Outline(body)
	want := []Heading{
		{1, "Top", 2, 11},
		{2, "One", 4, 7},
		{2, "Two", 8, 11},
		{3, "Deep", 10, 11},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	var many strings.Builder
	for i := range 50 {
		many.WriteString("## Section\n### Sub\n")
		_ = i
	}
	lines := RenderOutline(Outline(many.String()), "")
	if len(lines) != 31 || !strings.Contains(lines[30], "70 more headings") {
		t.Fatalf("deeper levels go first, and what is left out is counted: %d lines, last %q", len(lines), lines[len(lines)-1])
	}
}
