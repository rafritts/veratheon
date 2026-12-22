package doc

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/extract"
	"github.com/rafritts/veratheon-tyrant/internal/extract/extracttest"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

var uploadArg = regexp.MustCompile(`upload=(u[0-9a-f]{24})`)

// commitArgsFrom reads the commit call a begin answer offers.
func commitArgsFrom(t *testing.T, text string, size int, typ string) verb.Args {
	t.Helper()
	m := uploadArg.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no upload id in:\n%s", text)
	}
	return verb.Args{"upload": m[1], "size": strconv.Itoa(size), "type": typ}
}

func bigDocx() []byte {
	var paras []extracttest.Paragraph
	paras = append(paras, extracttest.Paragraph{Text: "Annual report", Heading: 1})
	for i := 0; len(paras) < 4000; i++ {
		if i%100 == 0 {
			paras = append(paras, extracttest.Paragraph{Text: "Section " + strconv.Itoa(i/100+1), Heading: 2})
		}
		paras = append(paras, extracttest.Paragraph{Text: "Paragraph " + strconv.Itoa(i) + " of the annual report, with enough words to be a line of real prose."})
	}
	return extracttest.Docx(paras)
}

func TestBeginUploadCommit(t *testing.T) {
	e := newEnv(t)
	data := bigDocx()
	begin := e.ok(e.sales, "begin", verb.Args{"path": "general/reports/annual.docx", "size": len(data), "description": "The annual report"})
	golden(t, "begin", begin.Render())

	if st := e.put(signed(t, begin.Render()), extract.TypeDocx, data); st != 200 {
		t.Fatalf("upload: http %d", st)
	}
	args := commitArgsFrom(t, begin.Render(), len(data), extract.TypeDocx)
	args["path"] = "general/reports/annual.docx"
	args["description"] = "The annual report"
	commit := e.ok(e.sales, "commit", args)
	golden(t, "commit", commit.Render())

	d := e.doc("general/reports/annual.docx")
	if d.SHA256 != sha(data) || d.Size != int64(len(data)) || !strings.HasPrefix(d.Text, "# Annual report") {
		t.Fatalf("stored %+v", d.Path)
	}
	// The upload is gone; the content blob stays.
	if got := e.blobs.Keys(); len(got) != 1 || got[0] != blobs.Key(verbtest.WorkspaceID, d.SHA256) {
		t.Fatalf("blobs after commit: %v", got)
	}
}

func TestCommitRefusesAMissingOrShortUpload(t *testing.T) {
	e := newEnv(t)
	begin := e.ok(e.sales, "begin", verb.Args{"path": "general/big.pdf", "size": 2000})
	args := commitArgsFrom(t, begin.Render(), 2000, "application/pdf")
	args["path"] = "general/big.pdf"

	missing := e.do(e.sales, "commit", args)
	verbtest.Want(t, missing, obs.NotFound)
	golden(t, "commit_missing", missing.Render())

	if st := e.put(signed(t, begin.Render()), "application/pdf", []byte("only part of it")); st != 200 {
		t.Fatalf("upload: http %d", st)
	}
	short := e.do(e.sales, "commit", args)
	verbtest.Want(t, short, obs.Conflict)
	if !strings.Contains(short.Render(), "The upload holds 15 bytes, but 2000 were declared") {
		t.Fatal(short.Render())
	}
	if _, err := e.doc2("general/big.pdf"); obs.CodeOf(err) != obs.NotFound {
		t.Fatal("a refused commit filed a doc")
	}
}

func TestBeginRefusals(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	for _, c := range []struct {
		name string
		args verb.Args
		code obs.Code
		want string
	}{
		{"too large", verb.Args{"path": "general/x.pdf", "size": DefaultMaxBytes + 1}, obs.TooLarge, "the largest doc"},
		{"no size", verb.Args{"path": "general/x.pdf"}, obs.BadRequest, "argument size is required"},
		{"taken", verb.Args{"path": "general/cv.pdf", "size": 10}, obs.Conflict, "revise it with based_on=1"},
		{"stale revise", verb.Args{"path": "general/cv.pdf", "size": 10, "based_on": 3}, obs.NotFound, "has no version 3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := e.do(e.sales, "begin", c.args)
			verbtest.Want(t, a, c.code)
			if !strings.Contains(a.Render(), c.want) {
				t.Fatalf("missing %q:\n%s", c.want, a.Render())
			}
		})
	}
}

func TestRevisingThroughAnUpload(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	data := extracttest.PDF([][]string{{"Ada Lovelace", "Revised"}})
	begin := e.ok(e.sales, "begin", verb.Args{"path": "general/cv.pdf", "size": len(data), "based_on": 1})
	if !strings.Contains(begin.Render(), "based_on=1") {
		t.Fatal(begin.Render())
	}
	e.put(signed(t, begin.Render()), "application/pdf", data)
	args := commitArgsFrom(t, begin.Render(), len(data), "application/pdf")
	args["path"], args["based_on"] = "general/cv.pdf", "1"
	a := e.ok(e.sales, "commit", args)
	if !strings.Contains(a.Render(), "doc revise  general/cv.pdf  (version 2)") {
		t.Fatal(a.Render())
	}
}
