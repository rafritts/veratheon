package doc

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/blobs/memblobs"
	"github.com/rafritts/veratheon-tyrant/internal/extract/extracttest"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

var resume = extracttest.PDF([][]string{{"Ada Lovelace", "Analyst, Analytical Engine"}})

func TestAddFilesInOneCallInTheHomeFolder(t *testing.T) {
	e := newEnv(t)
	a := e.ok(e.sales, "add", verb.Args{"bytes": b64(resume), "description": "Resume of Ada Lovelace"})
	golden(t, "add_home", a.Render())

	d := e.doc("home/sales-bot/resume-of-ada-lovelace.pdf")
	if d.Type != "application/pdf" || d.Size != int64(len(resume)) || !d.HasText || !strings.Contains(d.Text, "Analytical Engine") {
		t.Fatalf("stored doc %+v", d)
	}
	if got := e.blobs.Keys(); len(got) != 1 || got[0] != blobs.Key(verbtest.WorkspaceID, d.SHA256) {
		t.Fatalf("blobs %v", got)
	}
}

func TestAnIdenticalDocElsewhereIsReported(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	e.Clock.Advance(time.Minute)
	a := e.ok(e.finance, "add", verb.Args{"path": "general/candidates/ada.pdf", "bytes": b64(resume)})
	golden(t, "add_identical", a.Render())
	if n := len(e.blobs.Keys()); n != 1 {
		t.Fatalf("identical bytes are stored once, got %d blobs", n)
	}
}

func TestAddRefusals(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sales, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	cases := []struct {
		name string
		args verb.Args
		code obs.Code
		want string
	}{
		{"taken", verb.Args{"path": "general/cv.pdf", "bytes": b64([]byte("x"))}, obs.Conflict, "doc op=revise path=general/cv.pdf based_on=1"},
		{"too large", verb.Args{"bytes": b64(make([]byte, MaxInline+1))}, obs.TooLarge, "over 524288 bytes"},
		{"not base64", verb.Args{"bytes": "%%%"}, obs.BadRequest, "not base64"},
		{"no Grant", verb.Args{"path": "home/finance-bot/x.pdf", "bytes": b64(resume)}, obs.NoWriteGrant, "desk op=file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := e.do(e.sales, "add", c.args)
			verbtest.Want(t, a, c.code)
			if !strings.Contains(a.Render(), c.want) {
				t.Fatalf("missing %q in:\n%s", c.want, a.Render())
			}
		})
	}
}

func TestADocCannotShareANotesPath(t *testing.T) {
	e := newEnv(t)
	e.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := store.InsertNote(ctx, conn, "general/plan", "Plan", "body", "p_sales-bot", now)
		return err
	})
	a := e.do(e.sales, "add", verb.Args{"path": "general/plan", "bytes": b64(resume)})
	verbtest.Want(t, a, obs.Conflict)
	if !strings.Contains(a.Render(), "A note is filed at general/plan") {
		t.Fatal(a.Render())
	}
}

func TestDryRunStoresNoBytes(t *testing.T) {
	e := newEnv(t)
	puts := e.Store.Count(memstore.OpPut)
	e.ok(e.sales, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume), "dry_run": true})
	if n := len(e.blobs.Keys()); n != 0 || e.Store.Count(memstore.OpPut) != puts {
		t.Fatalf("a dry run stored %d blobs, puts %d → %d", n, puts, e.Store.Count(memstore.OpPut))
	}
}

func TestBlobStoreDownIsRetryableAndFilesNothing(t *testing.T) {
	e := newEnv(t)
	e.blobs.Fail(memblobs.OpPut, 1, obs.StoreUnreachable)
	a := e.do(e.sales, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
	verbtest.Want(t, a, obs.StoreUnreachable)
	if !strings.Contains(a.Render(), "send the same call again") {
		t.Fatal(a.Render())
	}
	e.ok(e.sales, "add", verb.Args{"path": "general/cv.pdf", "bytes": b64(resume)})
}

// The orphan sweep can take identical bytes that nothing referenced a
// moment before a doc names them; the bytes are put back once the doc's
// write is accepted.
func TestBytesSweptDuringAFilingArePutBack(t *testing.T) {
	e := newEnv(t)
	d := &deps{blobs: e.blobs, maxBytes: DefaultMaxBytes}
	in := inline{data: resume}
	in.sha256 = sha(resume)
	if err := d.putInline(context.Background(), verbtest.WorkspaceID, in, "application/pdf"); err != nil {
		t.Fatal(err)
	}
	f := &filing{d: d, in: in, typ: "application/pdf", ws: verbtest.WorkspaceID, ran: true}
	if err := e.blobs.Delete(context.Background(), blobs.Key(verbtest.WorkspaceID, in.sha256)); err != nil {
		t.Fatal(err)
	}
	f.after(context.Background())
	if len(e.blobs.Keys()) != 1 {
		t.Fatal("bytes were not put back")
	}
}

func TestRulesApplyToDocs(t *testing.T) {
	e := newEnv(t)
	e.Redeem("librarian-bot", store.KindBot, store.RankLibrarian)
	e.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := rules.Insert(ctx, conn, rules.Rule{On: rules.On{Kind: rules.OnFolder, Name: "general/notes/"}, Kind: rules.Accepts,
			Params: rules.Params{Kinds: []string{"note"}}, Statement: "Only notes go here.", MadeBy: "p_librarian-bot", MadeAt: now})
		return err
	})
	a := e.do(e.sales, "add", verb.Args{"path": "general/notes/cv.pdf", "bytes": b64(resume)})
	verbtest.Want(t, a, obs.RuleBroken)
	golden(t, "add_rule_refused", a.Render())
	if len(e.blobs.Keys()) != 0 {
		t.Fatal("a refused filing stored bytes")
	}
	a = e.ok(e.sales, "add", verb.Args{"path": "general/notes/cv.pdf", "bytes": b64(resume), "declare": "the candidate's file belongs with the notes"})
	if !strings.Contains(a.Render(), "is broken on purpose") {
		t.Fatal(a.Render())
	}
}

// Sources are stored as lineage from the doc, so a sources Rule counts
// what earlier versions declared, as it does for a note.
func TestSourcesAreStoredAndCountedByASourcesRule(t *testing.T) {
	e := newEnv(t)
	e.Redeem("librarian-bot", store.KindBot, store.RankLibrarian)
	e.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if _, err := store.InsertNote(ctx, conn, "general/plan", "Plan", "body", "p_sales-bot", now); err != nil {
			return err
		}
		_, err := rules.Insert(ctx, conn, rules.Rule{On: rules.On{Kind: rules.OnFolder, Name: "general/reports/"}, Kind: rules.Sources,
			Params: rules.Params{Count: 1}, Statement: "Reports name their sources.", MadeBy: "p_librarian-bot", MadeAt: now})
		return err
	})
	verbtest.Want(t, e.do(e.sales, "add", verb.Args{"path": "general/reports/q3.pdf", "bytes": b64(resume)}), obs.RuleBroken)
	e.ok(e.sales, "add", verb.Args{"path": "general/reports/q3.pdf", "bytes": b64(resume), "sources": []any{"general/plan", "the October call"}})
	stored := verbtest.Read(e.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		d, err := store.DocInfoByPath(ctx, conn, "general/reports/q3.pdf")
		if err != nil {
			return 0, err
		}
		return store.CountLinksFrom(ctx, conn, "doc", strconv.FormatInt(d.ID, 10))
	})
	if stored != 2 {
		t.Fatalf("%d sources stored, want 2", stored)
	}
	a := e.ok(e.sales, "describe", verb.Args{"path": "general/reports/q3.pdf", "description": "Q3"})
	if !strings.Contains(a.Render(), "Rules: 1 checked, ok") || !strings.Contains(a.Render(), "sources: 2 declared") {
		t.Fatal(a.Render())
	}
}
