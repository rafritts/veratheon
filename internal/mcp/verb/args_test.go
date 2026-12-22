package verb

import (
	"reflect"
	"testing"
)

// A bot sent sources=[#sales_metro_businesses,#queues/outreach/14], not
// JSON, and its two sources were kept as one piece of text.
func TestListsReadsBracketedTextAsAList(t *testing.T) {
	declared := []Arg{{Name: "sources", Type: List}, {Name: "title", Type: String}}
	for _, c := range []struct {
		in   any
		want any
	}{
		{"[#sales_metro_businesses,#queues/outreach/14]", []any{"#sales_metro_businesses", "#queues/outreach/14"}},
		{` [ "a" , 'b c', d ] `, []any{"a", "b c", "d"}},
		{`["a", "b"]`, []any{"a", "b"}},
		{"[]", []any{}},
		{"[ , ]", []any{}},
		{"#one", "#one"},
		{"[draft] notes", "[draft] notes"},
		{`[{id: 1}]`, `[{id: 1}]`},
		{[]any{"x"}, []any{"x"}},
	} {
		a := Args{"sources": c.in, "title": "[not, a list]"}
		a.Lists(declared)
		if !reflect.DeepEqual(a["sources"], c.want) {
			t.Errorf("Lists(%q) = %#v, want %#v", c.in, a["sources"], c.want)
		}
		if a["title"] != "[not, a list]" {
			t.Errorf("a string argument was changed: %#v", a["title"])
		}
	}
}
