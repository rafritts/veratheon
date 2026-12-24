package doc

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/extract/extracttest"
	"github.com/rafritts/veratheon/internal/mcp/find"
	"github.com/rafritts/veratheon/internal/mcp/look"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

// A doc is found by the words of its extracted text and its description,
// and leaves the index when it is removed.
func TestFindSeesDocText(t *testing.T) {
	e := newEnv(t)
	pdf := extracttest.PDF([][]string{{"Quarterly figures for the zeppelin fleet"}})
	e.ok(e.tyrant, "add", verb.Args{"path": "general/fleet.pdf", "bytes": b64(pdf), "description": "Airship report"})
	for _, q := range []string{"zeppelin", "airship"} {
		a := e.Do(e.A, e.tyrant, find.Verb, "", verb.Args{"q": q})
		verbtest.Want(t, a, obs.OK)
		if !strings.Contains(a.Render(), "general/fleet.pdf") {
			t.Fatalf("find q=%s:\n%s", q, a.Render())
		}
	}
	e.ok(e.tyrant, "remove", verb.Args{"path": "general/fleet.pdf", "based_on": 1})
	if a := e.Do(e.A, e.tyrant, find.Verb, "", verb.Args{"q": "zeppelin"}); strings.Contains(a.Render(), "fleet.pdf") {
		t.Fatalf("a removed doc was found:\n%s", a.Render())
	}
}

// A doc found by find is shown by look at=<path>, with the calls that read it.
func TestLookShowsADoc(t *testing.T) {
	e := newEnv(t)
	e.ok(e.tyrant, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume), "description": "Ada's CV"})
	a := e.Do(e.A, e.tyrant, look.Verb, "", verb.Args{"at": "general/cv.pdf"})
	verbtest.Want(t, a, obs.OK)
	for _, want := range []string{"look: general/cv.pdf  (doc)", `description: "Ada's CV"`, "text: 3 lines, 1 page", "doc op=read path=general/cv.pdf"} {
		if !strings.Contains(a.Render(), want) {
			t.Fatalf("missing %q in:\n%s", want, a.Render())
		}
	}
}
