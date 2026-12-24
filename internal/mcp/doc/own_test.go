package doc

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/extract/extracttest"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
)

func TestTheMakerRevisesItsOwnDocWithoutBasedOn(t *testing.T) {
	e := newEnv(t)
	v2 := extracttest.PDF([][]string{{"Ada Lovelace", "Now with Babbage"}})
	e.ok(e.tyrant, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	e.ok(e.tyrant, "describe", verb.Args{"path": "general/cv.pdf", "description": "Ada's CV"})
	a := e.ok(e.tyrant, "revise", verb.Args{"path": "general/cv.pdf", "bytes": b64(v2)})
	if !strings.Contains(a.Render(), "replaced version 2, which you made, so no based_on was needed") ||
		!strings.Contains(a.Render(), "doc revise  general/cv.pdf  (version 3)") {
		t.Fatal(a.Render())
	}
	// based_on, when sent, is checked for the maker too.
	wrong := e.do(e.tyrant, "revise", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume), "based_on": 2})
	verbtest.Want(t, wrong, obs.Conflict)
	if e.doc("general/cv.pdf").Version != 3 {
		t.Fatal("a refused revise changes nothing")
	}
}

func TestAReviseWithoutBasedOnIsRefusedUnlessTheCallerMadeWhatIsThere(t *testing.T) {
	v2 := extracttest.PDF([][]string{{"Ada Lovelace", "Now with Babbage"}})
	cases := []struct {
		name  string
		setup func(e *env)
	}{
		{"the human made it", func(e *env) {
			e.ok(e.human, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
		}},
		{"the human changed it since", func(e *env) {
			e.ok(e.tyrant, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
			e.ok(e.human, "describe", verb.Args{"path": "general/cv.pdf", "description": "theirs"})
		}},
		{"the caller restored an old version", func(e *env) {
			e.ok(e.human, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
			e.ok(e.human, "revise", verb.Args{"path": "general/cv.pdf", "bytes": b64(v2), "based_on": 1})
			e.ok(e.tyrant, "restore", verb.Args{"path": "general/cv.pdf", "version": 1})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			c.setup(e)
			before := e.doc("general/cv.pdf").Version
			a := e.do(e.tyrant, "revise", verb.Args{"path": "general/cv.pdf", "bytes": b64(v2)})
			verbtest.Want(t, a, obs.BadRequest)
			if !strings.Contains(a.Render(), "based_on is required") {
				t.Fatal(a.Render())
			}
			if e.doc("general/cv.pdf").Version != before {
				t.Fatal("a refused revise changes nothing")
			}
		})
	}
}
