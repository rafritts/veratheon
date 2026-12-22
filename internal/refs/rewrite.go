package refs

import "strings"

// Rewrite replaces every # reference to the name from with to, leaving its
// line or version suffix as written, and reports how many it replaced.
// Text that only looks like the name (inside code, inside a longer name)
// is left alone, because the same parser that finds references decides.
// A reference written "#14 in sales_leads" keeps that form.
func Rewrite(text, from, to string) (string, int) {
	var b strings.Builder
	last, n := 0, 0
	for _, r := range Parse(text) {
		if r.Sigil != '#' || r.Name != from || r.Between {
			continue
		}
		if r.In > 0 {
			b.WriteString(text[last:r.Start])
			b.WriteString(inWritten(r.Name, to))
			last = r.Start + r.In
			n++
			continue
		}
		name := r.Start + 1
		b.WriteString(text[last:name])
		b.WriteString(to)
		last = name + len(from)
		n++
	}
	if n == 0 {
		return text, 0
	}
	b.WriteString(text[last:])
	return b.String(), n
}

// inWritten is to in the "#14 in sales_leads" form when it names the same
// number in another table, and as a plain reference otherwise.
func inWritten(from, to string) string {
	_, num, _ := strings.Cut(from, "/")
	table, toNum, ok := strings.Cut(to, "/")
	if ok && toNum == num && !strings.Contains(table, "/") {
		return "#" + num + " in " + table
	}
	return "#" + to
}
