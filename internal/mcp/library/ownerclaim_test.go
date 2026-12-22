package library

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// A purpose that names an owner other than the
// custodian is kept, and the answer says custody is separate, naming the
// bot in the call when the purpose names one that exists.
func TestAPurposeThatNamesAnOwner(t *testing.T) {
	s := newScene(t)
	for _, c := range []struct{ name, purpose, want string }{
		{"plain", "Runbooks and incident notes.", ""},
		{"stock", "Stock levels, owned by the workshop bot.", "custody is separate: the custodian of stock/ is you (the librarian) until library op=custody on=stock/ to=@… names one"},
		{"opsdocs", "Ops notes; owner: ops-bot.", "library op=custody on=opsdocs/ to=@ops-bot names one"},
		{"mine", "Filing rules, maintained by keeper.", ""},
	} {
		text := s.ok(s.lib, "area", verb.Args{"name": c.name, "purpose": c.purpose}).Render()
		if c.want == "" {
			if strings.Contains(text, "custody is separate") {
				t.Errorf("%s: no claim expected:\n%s", c.name, text)
			}
			continue
		}
		has(t, text, c.want, c.purpose)
	}
}
