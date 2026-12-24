package doc

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/extract/extracttest"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
)

func (e *env) doc2(path string) (store.Doc, error) {
	var out store.Doc
	var derr error
	_, err := e.A.Mgr.Read(context.Background(), verbtest.WorkspaceID, func(ctx context.Context, conn *sql.Conn) error {
		out, derr = store.DocByPath(ctx, conn, path)
		return nil
	})
	if err != nil {
		return out, err
	}
	return out, derr
}

func longPDF() []byte {
	var pages [][]string
	for p := 1; p <= 40; p++ {
		var lines []string
		for l := 1; l <= 30; l++ {
			lines = append(lines, "Page "+strconv.Itoa(p)+", line "+strconv.Itoa(l)+": the quarterly figures, in words.")
		}
		pages = append(pages, lines)
	}
	return extracttest.PDF(pages)
}

func TestReadALongPDFGivesItsOutlineAndAFirstPart(t *testing.T) {
	e := newEnv(t)
	e.ok(e.tyrant, "add", verb.Args{"path": "general/q3.pdf", "bytes": b64(longPDF()), "description": "Q3 figures"})
	e.Clock.Advance(2 * time.Minute)
	a := e.ok(e.tyrant, "read", verb.Args{"path": "general/q3.pdf"})
	golden(t, "read_long_pdf", a.Render())
	next := e.ok(e.tyrant, "read", verb.Args{"path": "general/q3.pdf", "lines": "201-400"})
	if !strings.Contains(next.Render(), "showing lines 201–") {
		t.Fatal(next.Render())
	}
}

func TestReadADocWithoutText(t *testing.T) {
	e := newEnv(t)
	png := []byte("\x89PNG\r\n\x1a\n not really an image")
	e.ok(e.tyrant, "add", verb.Args{"path": "general/logo.png", "bytes": b64(png)})
	a := e.ok(e.tyrant, "read", verb.Args{"path": "general/logo.png"})
	if !strings.Contains(a.Render(), "text: not extracted (no text is extracted from image/png files)") || !strings.Contains(a.Render(), "doc op=fetch path=general/logo.png") {
		t.Fatal(a.Render())
	}
}

func TestFetchDownloadsTheBytesUnderTheirName(t *testing.T) {
	e := newEnv(t)
	e.ok(e.tyrant, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	a := e.ok(e.tyrant, "fetch", verb.Args{"path": "general/cv.pdf"})
	golden(t, "fetch", a.Render())
	got, h := e.get(signed(t, a.Render()))
	if string(got) != string(resume) || !strings.Contains(h.Get("Content-Disposition"), "cv.pdf") {
		t.Fatalf("download: %d bytes, %q", len(got), h.Get("Content-Disposition"))
	}
}

func TestReviseHistoryRestoreUndo(t *testing.T) {
	e := newEnv(t)
	v2 := extracttest.PDF([][]string{{"Ada Lovelace", "Now with Babbage"}})
	e.ok(e.tyrant, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})

	refused := e.do(e.human, "revise", verb.Args{"path": "general/cv.pdf", "bytes": b64(v2), "based_on": 2})
	verbtest.Want(t, refused, obs.NotFound)

	e.Clock.Advance(time.Minute)
	e.ok(e.human, "revise", verb.Args{"path": "general/cv.pdf", "bytes": b64(v2), "based_on": 1, "why": "added Babbage"})
	stale := e.do(e.tyrant, "revise", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume), "based_on": 1})
	verbtest.Want(t, stale, obs.Conflict)
	if !strings.Contains(stale.Render(), "now at version 2: version 2 by human") {
		t.Fatal(stale.Render())
	}
	e.ok(e.tyrant, "describe", verb.Args{"path": "general/cv.pdf", "description": "Ada's CV"})

	e.Clock.Advance(time.Minute)
	h := e.ok(e.tyrant, "history", verb.Args{"path": "general/cv.pdf"})
	golden(t, "history", h.Render())

	// Every version stays fetchable.
	old := e.ok(e.tyrant, "fetch", verb.Args{"path": "general/cv.pdf", "version": 1})
	if got, _ := e.get(signed(t, old.Render())); string(got) != string(resume) {
		t.Fatal("version 1 is not fetchable")
	}

	r := e.ok(e.tyrant, "restore", verb.Args{"path": "general/cv.pdf", "version": 1})
	if !strings.Contains(r.Render(), "doc restore  general/cv.pdf  (version 4)") {
		t.Fatal(r.Render())
	}
	if d := e.doc("general/cv.pdf"); d.SHA256 != sha(resume) || d.Description != "Ada's CV" && d.Description != "" {
		t.Fatalf("restored %+v", d.SHA256)
	}
	u := e.ok(e.tyrant, "undo", verb.Args{"path": "general/cv.pdf"})
	if !strings.Contains(u.Render(), "took back version 4") {
		t.Fatal(u.Render())
	}
	if d := e.doc("general/cv.pdf"); d.SHA256 != sha(v2) || d.Description != "Ada's CV" {
		t.Fatalf("after undo: %s %q", d.SHA256, d.Description)
	}

	st := e.ok(e.human, "status", verb.Args{"path": "general/cv.pdf", "since": 2})
	if !strings.Contains(st.Render(), "changed since version 2: yes, versions 3–5 by tyrant") {
		t.Fatal(st.Render())
	}
}

func TestRemoveAndBringBack(t *testing.T) {
	e := newEnv(t)
	e.ok(e.tyrant, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	rm := e.ok(e.tyrant, "remove", verb.Args{"path": "general/cv.pdf", "based_on": 1})
	golden(t, "remove", rm.Render())
	verbtest.Want(t, e.do(e.tyrant, "read", verb.Args{"path": "general/cv.pdf"}), obs.NotFound)
	e.ok(e.tyrant, "history", verb.Args{"path": "general/cv.pdf"})
	e.ok(e.tyrant, "restore", verb.Args{"path": "general/cv.pdf", "version": 1})
	e.ok(e.tyrant, "read", verb.Args{"path": "general/cv.pdf"})
}

func TestUndoOfOwnFilingRemovesIt(t *testing.T) {
	e := newEnv(t)
	e.ok(e.human, "add", verb.Args{"path": "general/human-cv.pdf", "bytes": b64(resume)})
	verbtest.Want(t, e.do(e.tyrant, "undo", verb.Args{"path": "general/human-cv.pdf"}), obs.NotFound)
	e.ok(e.human, "undo", verb.Args{"path": "general/human-cv.pdf"})
	verbtest.Want(t, e.do(e.human, "status", verb.Args{"path": "general/human-cv.pdf"}), obs.NotFound)

	// Human can undo Tyrant's filing too.
	e.ok(e.tyrant, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	e.ok(e.human, "undo", verb.Args{"path": "general/cv.pdf"})
	verbtest.Want(t, e.do(e.tyrant, "status", verb.Args{"path": "general/cv.pdf"}), obs.NotFound)
}

func TestListAndNearMisses(t *testing.T) {
	e := newEnv(t)
	e.ok(e.tyrant, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume), "description": "Ada's CV"})
	e.ok(e.tyrant, "add", verb.Args{"path": "general/notes.md", "bytes": b64([]byte("# Notes\n\nplain words\n"))})
	l := e.ok(e.tyrant, "list", verb.Args{"folder": "general/"})
	golden(t, "list", l.Render())
	all := e.ok(e.tyrant, "list", verb.Args{})
	if !strings.Contains(all.Render(), "general/cv.pdf") || !strings.Contains(all.Render(), "general/notes.md") {
		t.Fatal(all.Render())
	}
	miss := e.do(e.tyrant, "read", verb.Args{"path": "general/cv.pd"})
	verbtest.Want(t, miss, obs.NotFound)
	if !strings.Contains(miss.Render(), "fix:     doc op=read path=general/cv.pdf") {
		t.Fatal(miss.Render())
	}
}
