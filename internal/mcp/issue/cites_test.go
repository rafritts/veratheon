package issue

import "testing"

func TestCitedShortensRowsOfOneTable(t *testing.T) {
	for _, c := range []struct {
		refs, tables []string
		want         string
	}{
		{[]string{"#t/1", "#t/2"}, []string{"t", "t"}, "#t/1, /2"},
		{[]string{"#t/1", "#u/2", "#t/3"}, []string{"t", "u", "t"}, "#t/1, #u/2, #t/3"},
		{[]string{"#notes/a", "#notes/b"}, []string{"", ""}, "#notes/a, #notes/b"},
		{[]string{"#t/1", "#t/2", "#t/3", "#t/4", "#t/5", "#t/6"}, []string{"t", "t", "t", "t", "t", "t"}, "#t/1, /2, /3, /4, and 2 more"},
	} {
		if got := cited(Citing{Refs: c.refs, table: c.tables}); got != c.want {
			t.Errorf("cited(%v) = %q, want %q", c.refs, got, c.want)
		}
	}
}
