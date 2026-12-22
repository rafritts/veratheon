package comment

import (
	"context"
	"regexp"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/refs"
)

// nearMiss is a number written beside the name of a table or queue
// instead of in a reference: "#25 in sales_metro_businesses", "row 25 of
// leads". An issue said "#25 in sales_metro_businesses", linked nothing,
// and its writer was not told.
var nearMiss = regexp.MustCompile(`(?i)(?:#|\brow\s+|\bitem\s+)(\d+)\s+(?:in|of|from)\s+(?:the\s+)?[#]?([a-z_][a-z0-9_-]*)`)

// nearMisses says, once per call, how to write each near miss as a
// reference, when the reference it would be names something the writer
// may read: `"row 25 of sales_metro_businesses" links nothing;
// #sales_metro_businesses/25 would`. Nothing is refused. "#25 in
// sales_metro_businesses" is itself a reference when the writer may see
// what it names (refs.Ref.In), so it has no hint: a Convention may tell
// every bot to write exactly that.
func nearMisses(ctx context.Context, rs *refs.Resolver, text string) (string, error) {
	var out []string
	seen := map[string]bool{}
	for _, m := range nearMiss.FindAllStringSubmatch(text, 4) {
		n, name := m[1], m[2]
		if p := refs.Parse(m[0]); len(p) == 1 && p[0].In == len(m[0]) {
			continue
		}
		for _, try := range []string{"#" + name + "/" + n, "#queues/" + name + "/" + n} {
			r, ok := refs.ParseOne(try)
			if !ok {
				continue
			}
			t, err := rs.Resolve(ctx, r)
			if err != nil {
				return "", err
			}
			if t.What == refs.Missing || seen[try] {
				continue
			}
			if rs.Sees != nil && (t.What == refs.Row || t.What == refs.Item) {
				if ok, err := rs.Sees(t); err != nil || !ok {
					if err != nil {
						return "", err
					}
					continue
				}
			}
			seen[try] = true
			out = append(out, `"`+strings.Join(strings.Fields(m[0]), " ")+`" links nothing; `+try+" would")
			break
		}
	}
	return strings.Join(out, " · "), nil
}
