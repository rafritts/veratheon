package doc

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/extract/extracttest"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/find"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/look"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A doc is found by the words of its extracted text and its description,
// and leaves the index when it is removed.
func TestFindSeesDocText(t *testing.T) {
	e := newEnv(t)
	pdf := extracttest.PDF([][]string{{"Quarterly figures for the zeppelin fleet"}})
	e.ok(e.sales, "add", verb.Args{"path": "home/sales-bot/fleet.pdf", "bytes": b64(pdf), "description": "Airship report"})
	for _, q := range []string{"zeppelin", "airship"} {
		a := e.Do(e.A, e.sales, find.Verb, "", verb.Args{"q": q})
		verbtest.Want(t, a, obs.OK)
		if !strings.Contains(a.Render(), "home/sales-bot/fleet.pdf") {
			t.Fatalf("find q=%s:\n%s", q, a.Render())
		}
	}
	// Another bot holds no Grant on the home folder and does not see it.
	if a := e.Do(e.A, e.finance, find.Verb, "", verb.Args{"q": "zeppelin"}); strings.Contains(a.Render(), "fleet.pdf") {
		t.Fatalf("a doc in another bot's home folder was found:\n%s", a.Render())
	}
	e.ok(e.sales, "remove", verb.Args{"path": "home/sales-bot/fleet.pdf", "based_on": 1})
	if a := e.Do(e.A, e.sales, find.Verb, "", verb.Args{"q": "zeppelin"}); strings.Contains(a.Render(), "fleet.pdf") {
		t.Fatalf("a removed doc was found:\n%s", a.Render())
	}
}

// A doc found by find is shown by look at=<path>, with the calls that read
// it, and only to a caller that may read it.
func TestLookShowsADoc(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "add", verb.Args{"path": "home/sales-bot/cv.pdf", "bytes": b64(resume), "description": "Ada's CV"})
	a := e.Do(e.A, e.sales, look.Verb, "", verb.Args{"at": "home/sales-bot/cv.pdf"})
	verbtest.Want(t, a, obs.OK)
	for _, want := range []string{"look: home/sales-bot/cv.pdf  (doc)", `description: "Ada's CV"`, "text: 3 lines, 1 page", "doc op=read path=home/sales-bot/cv.pdf"} {
		if !strings.Contains(a.Render(), want) {
			t.Fatalf("missing %q in:\n%s", want, a.Render())
		}
	}
	verbtest.Want(t, e.Do(e.A, e.finance, look.Verb, "", verb.Args{"at": "home/sales-bot/cv.pdf"}), obs.NoReadGrant)
}
