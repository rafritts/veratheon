package note

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/blobs/memblobs"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var uploadInText = regexp.MustCompile(`file=(u[0-9a-f]{24})`)

var loadUndoInText = regexp.MustCompile(`note op=undo load=([0-9]+)`)

// loader is an env whose note verb has blob storage in memory.
type loader struct {
	*env
	files *memblobs.Store
	v     verb.Verb
}

func newLoader(t *testing.T) *loader {
	e := newRulesEnv(t)
	b := memblobs.New()
	return &loader{env: e, files: b, v: New(b)}
}

func (l *loader) call(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	l.T.Helper()
	return l.Do(l.A, cred, l.v, op, args)
}

// line is one line of a load file.
func line(path, body string, extra ...any) string {
	m := map[string]any{"path": path, "body": body}
	for i := 0; i+1 < len(extra); i += 2 {
		m[extra[i].(string)] = extra[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// upload asks for an address, as a bot's first call does, and puts the
// file there, as its PUT would; it returns the upload id.
func (l *loader) upload(cred workspace.Credential, lines []string, into string) string {
	l.T.Helper()
	data := []byte(strings.Join(lines, "\n") + "\n")
	args := verb.Args{"size": len(data)}
	if into != "" {
		args["into"] = into
	}
	a := l.call(cred, "load", args)
	verbtest.Want(l.T, a, obs.OK)
	m := uploadInText.FindStringSubmatch(a.Render())
	if m == nil {
		l.T.Fatalf("no upload id in:\n%s", a.Render())
	}
	if err := l.files.Put(context.Background(), blobs.UploadKey(verbtest.WorkspaceID, m[1]), bytes.NewReader(data), int64(len(data)), "application/x-ndjson"); err != nil {
		l.T.Fatal(err)
	}
	return m[1]
}

func (l *loader) load(cred workspace.Credential, lines []string, args verb.Args) answer.Answer {
	l.T.Helper()
	into, _ := args["into"].(string)
	id := l.upload(cred, lines, into)
	full := verb.Args{"file": id, "request_id": "rq-" + id}
	for k, v := range args {
		full[k] = v
	}
	return l.call(cred, "load", full)
}

func (l *loader) live(prefix string) int {
	l.T.Helper()
	return verbtest.Read(l.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		var n int
		err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_notes WHERE removed = 0 AND path LIKE ? || '%'`, prefix).Scan(&n)
		return n, err
	})
}

func loadID(t *testing.T, a answer.Answer) string {
	t.Helper()
	m := loadUndoInText.FindStringSubmatch(a.Render())
	if m == nil {
		t.Fatalf("no load undo in:\n%s", a.Render())
	}
	return m[1]
}

// A load of a few hundred notes files every one, as note op=write would:
// references between the notes of the load resolve, sources are stored,
// and one undo line covers the whole load.
func TestLoadFilesHundredsOfNotes(t *testing.T) {
	l := newLoader(t)
	var lines []string
	for i := 0; i < 300; i++ {
		body := fmt.Sprintf("# Note %d\nSee #general/imported/n%d.\n", i, (i+1)%300)
		lines = append(lines, line(fmt.Sprintf("n%d", i), body, "sources", []string{"old wiki page " + fmt.Sprint(i)}))
	}
	a := l.load(l.sales, lines, verb.Args{"into": "general/imported/", "why": "moving in from the old wiki"})
	verbtest.Want(t, a, obs.OK)
	text := a.Render()
	has(t, text, "note load  300 notes from file", "into general/imported/", "area general",
		"300 new notes", "references: 300 found, 300 resolve", "sources: 300 declared", "Rules: none apply", "note op=undo load=1")
	if n := l.live("general/imported/"); n != 300 {
		t.Fatalf("%d notes filed, want 300", n)
	}
	n := l.note("general/imported/n7")
	if n.Title != "Note 7" || n.Version != 1 {
		t.Fatalf("title from the first heading, version 1: %+v", n)
	}
	refs := verbtest.Read(l.World, func(ctx context.Context, conn *sql.Conn) ([]store.StoredRef, error) {
		return store.RefsOf(ctx, conn, n.ID, 1)
	})
	if len(refs) != 1 || !refs[0].Resolved {
		t.Fatalf("the reference to a note of the same load resolves: %+v", refs)
	}
	why := verbtest.Read(l.World, func(ctx context.Context, conn *sql.Conn) (string, error) {
		v, err := store.NoteVersion(ctx, conn, n.ID, 1)
		return v.Why + "/" + v.Event, err
	})
	if why != "moving in from the old wiki/create" {
		t.Fatalf("version 1 keeps the load's why and event create: %q", why)
	}
}

// The dry run reports counts per area and folder, clashes, references that
// do not resolve (row references included), Rules it would break and
// lines over a limit, and files nothing.
func TestLoadDryRunReportsEverything(t *testing.T) {
	l := newLoader(t)
	l.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		_, err := conn.ExecContext(ctx, `CREATE TABLE general_leads (id INTEGER PRIMARY KEY, company TEXT); INSERT INTO general_leads VALUES (1, 'Northwind')`)
		if err != nil {
			return err
		}
		return store.RegisterTable(ctx, conn, store.TableRecord{Name: "general_leads", Area: "general", CreatedBy: "p_sales-bot", CreatedAt: now})
	})
	l.ok(l.sales, "write", verb.Args{"path": "general/kb/taken", "body": "already here"})
	l.addRule(rules.On{Kind: rules.OnFolder, Name: "general/kb/cited/"}, rules.Sources, rules.Params{}, "Cite your sources.")

	clean := l.load(l.sales, []string{
		line("a", "fine, see #general_leads/1 and #general_leads/99 and #general/kb/nowhere"),
		line("deep/b", "fine too"),
	}, verb.Args{"into": "general/kb/", "dry_run": true})
	verbtest.Want(t, clean, obs.OK)
	if n := l.live("general/kb/"); n != 1 {
		t.Fatalf("a dry run filed notes: %d under general/kb/, want only the one already there", n)
	}
	has(t, clean.Render(), "general/kb/ 1 · general/kb/deep/ 1",
		"#general_leads/99 (no row there that you can read now)", "#general/kb/nowhere", "3 found, 1 resolve")
	hasNot(t, clean.Render(), "#general_leads/1 (")

	big := strings.Repeat("x", limits.NoteBodyBytes+1)
	a := l.load(l.sales, []string{
		line("taken", "clashes"),
		line("cited/x", "no sources"),
		line("huge", big),
		`{"path": "general/kb/odd", "content": "misspelt"}`,
		line("ok", "fine"),
	}, verb.Args{"into": "general/kb/", "dry_run": true})
	verbtest.Want(t, a, obs.BadRequest)
	text := a.Render()
	has(t, text, "dry run: nothing was filed",
		"paths where a note already exists", "line 1: general/kb/taken (version 1, by you)",
		"Rule 1 on folder general/kb/cited/", "line 2: general/kb/cited/x",
		"line 3: body is over 524288 bytes", `line 4: unknown key "content"`,
		"notes per area: general 3", "the Rule needs at least 1 source; notes that break it")
	if l.exists("general/kb/ok") || l.exists("general/kb/a") {
		t.Fatal("a dry run files nothing")
	}
}

// A path where a note already is refuses the whole load.
func TestLoadClashRefusesWhole(t *testing.T) {
	l := newLoader(t)
	l.ok(l.sales, "write", verb.Args{"path": "general/x/b", "body": "mine"})
	a := l.load(l.sales, []string{line("a", "new"), line("b", "clash"), line("c", "new")}, verb.Args{"into": "general/x/"})
	verbtest.Want(t, a, obs.BadRequest)
	has(t, a.Render(), "Nothing was filed: a load is all or nothing", "1 of the file's 3 notes cannot go in", "line 2: general/x/b")
	if l.live("general/x/") != 1 || l.note("general/x/b").Body != "mine" {
		t.Fatal("a refused load files nothing and leaves the note alone")
	}
}

// A reference that does not resolve is reported and kept as written, as
// note op=write keeps it; the load goes in.
func TestLoadBrokenReferenceIsReportedNotRefused(t *testing.T) {
	l := newLoader(t)
	a := l.load(l.sales, []string{line("general/r/a", "see #general/r/nowhere and @nobody-here")}, verb.Args{})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "references: 2 found, 0 resolve; not resolving (kept as written, as a write keeps them) 2: line 1: #general/r/nowhere")
	refs := verbtest.Read(l.World, func(ctx context.Context, conn *sql.Conn) ([]store.StoredRef, error) {
		return store.RefsOf(ctx, conn, l.note("general/r/a").ID, 1)
	})
	if len(refs) != 2 || refs[0].Resolved || refs[1].Resolved {
		t.Fatalf("stored unresolved: %+v", refs)
	}
}

// A problem midway through the file (a line past a limit, a path sent
// twice, a Grant missing, the time limit) files nothing at all.
func TestLoadAllOrNothingMidway(t *testing.T) {
	l := newLoader(t)
	var lines []string
	for i := 0; i < 200; i++ {
		lines = append(lines, line(fmt.Sprintf("general/m/n%d", i), "body"))
	}
	bad := append([]string(nil), lines...)
	bad[120] = line("general/m/n120", "x", "title", strings.Repeat("t", limits.NoteTitleBytes+1))
	verbtest.Want(t, l.load(l.sales, bad, verb.Args{}), obs.BadRequest)
	if n := l.live("general/m/"); n != 0 {
		t.Fatalf("%d notes filed by a refused load", n)
	}

	dup := append(append([]string(nil), lines...), line("general/m/n3", "again"))
	a := l.load(l.sales, dup, verb.Args{})
	verbtest.Want(t, a, obs.BadRequest)
	has(t, a.Render(), "paths sent twice 1: lines 4 and 201: general/m/n3")

	grant := append(append([]string(nil), lines...), line("finance/secret", "no Grant"))
	a = l.load(l.sales, grant, verb.Args{})
	verbtest.Want(t, a, obs.NoWriteGrant)
	has(t, a.Render(), "paths you hold no write Grant on 1: line 201: finance/secret", "missing: write on")

	old := loadLimit
	loadLimit = time.Nanosecond
	defer func() { loadLimit = old }()
	a = l.load(l.sales, lines, verb.Args{})
	verbtest.Want(t, a, obs.Timeout)
	has(t, a.Render(), "ran past its time limit", "Nothing was filed")
	loadLimit = old
	if n := l.live("general/m/"); n != 0 {
		t.Fatalf("%d notes filed by refused loads", n)
	}
	verbtest.Want(t, l.load(l.sales, lines, verb.Args{}), obs.OK)
	if n := l.live("general/m/"); n != 200 {
		t.Fatalf("%d notes filed, want 200", n)
	}
}

// A Rule the load would break refuses it whole; with declare it goes in
// and the reason is recorded once per note that breaks it.
func TestLoadRulesAndDeclare(t *testing.T) {
	l := newLoader(t)
	l.addRule(reports, rules.Sources, rules.Params{}, "Anything filed here must cite its sources.")
	lines := []string{line("general/reports/a", "a"), line("general/reports/b", "b", "sources", []string{"the old drive"}), line("general/reports/c", "c")}
	a := l.load(l.sales, lines, verb.Args{})
	verbtest.Want(t, a, obs.RuleBroken)
	has(t, a.Render(), "missing: Rule 1 on folder general/reports/ (sources)", "line 1: general/reports/a · line 3: general/reports/c", "declare=")
	if l.live("general/reports/") != 0 {
		t.Fatal("a Rule refusal files nothing")
	}
	a = l.load(l.sales, lines, verb.Args{"declare": "the old pile has no sources; the librarian will add them"})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "broken on purpose, your reason recorded for the librarian: Rule 1 on folder general/reports/ by 2 notes")
	if d := l.declarations(); len(d) != 2 || d[0].Op != "load" {
		t.Fatalf("one declaration per breaking note: %+v", d)
	}
}

// One undo takes back the whole load; it is refused whole when one of the
// notes changed since, refused to another working bot, and done once.
func TestUndoWholeLoad(t *testing.T) {
	l := newLoader(t)
	var lines []string
	for i := 0; i < 50; i++ {
		lines = append(lines, line(fmt.Sprintf("general/u/n%d", i), "body"))
	}
	a := l.load(l.sales, lines, verb.Args{})
	verbtest.Want(t, a, obs.OK)
	id := loadID(t, a)

	verbtest.Want(t, l.call(l.finance, "undo", verb.Args{"load": id}), obs.RankRequired)

	l.ok(l.finance, "write", verb.Args{"path": "general/u/n7", "mode": "append", "body": "more"})
	r := l.call(l.sales, "undo", verb.Args{"load": id})
	verbtest.Want(t, r, obs.Conflict)
	has(t, r.Render(), "1 note of note load 1 changed since", "general/u/n7 (version 2, last by finance-bot)")
	if l.live("general/u/") != 50 {
		t.Fatal("a refused undo changes nothing")
	}
	l.ok(l.finance, "undo", verb.Args{"path": "general/u/n7"})

	r = l.call(l.sales, "undo", verb.Args{"load": id})
	verbtest.Want(t, r, obs.Conflict) // n7 is at version 3 now, still not as loaded
	l.librarian = l.Redeem("keeper", store.KindBot, store.RankLibrarian)

	// A fresh load, untouched, goes back whole.
	var more []string
	for i := 0; i < 40; i++ {
		more = append(more, line(fmt.Sprintf("general/v/n%d", i), "body"))
	}
	a = l.load(l.sales, more, verb.Args{})
	id = loadID(t, a)
	r = l.call(l.sales, "undo", verb.Args{"load": id, "why": "wrong structure"})
	verbtest.Want(t, r, obs.OK)
	has(t, r.Render(), "note undo  load 2  (40 notes removed)", "general/v/ 40")
	if l.live("general/v/") != 0 {
		t.Fatal("undo removes every note of the load")
	}
	n := verbtest.Read(l.World, func(ctx context.Context, conn *sql.Conn) (store.Note, error) {
		return store.RemovedNoteByPath(ctx, conn, "general/v/n3")
	})
	if n.Version != 2 {
		t.Fatalf("the removal is a new version: %+v", n)
	}
	verbtest.Want(t, l.call(l.sales, "undo", verb.Args{"load": id}), obs.Conflict)
	verbtest.Want(t, l.call(l.sales, "undo", verb.Args{"load": "99"}), obs.NotFound)
	// The path is free again, so the same notes load again.
	verbtest.Want(t, l.load(l.sales, more, verb.Args{}), obs.OK)
}

func TestLoadRefusals(t *testing.T) {
	l := newLoader(t)
	var many []string
	for i := 0; i <= limits.LoadNotes; i++ {
		many = append(many, line(fmt.Sprintf("general/big/n%d", i), "b"))
	}
	a := l.load(l.sales, many, verb.Args{})
	verbtest.Want(t, a, obs.TooLarge)
	has(t, a.Render(), fmt.Sprintf("more than %d notes", limits.LoadNotes))

	id := l.upload(l.sales, []string{line("general/q/a", "a")}, "")
	a = l.call(l.sales, "load", verb.Args{"file": id})
	verbtest.Want(t, a, obs.BadRequest)
	has(t, a.Render(), "carries a request_id", "fix:     note op=load file="+id+" request_id=")

	verbtest.Want(t, l.call(l.sales, "load", verb.Args{"file": "u000000000000000000000000", "request_id": "x"}), obs.NotFound)
	verbtest.Want(t, l.call(l.sales, "load", verb.Args{"size": 10, "into": "finance/"}), obs.NoWriteGrant)
	verbtest.Want(t, l.call(l.sales, "load", verb.Args{"size": limits.UploadBytes + 1}), obs.TooLarge)
	verbtest.Want(t, l.Do(l.A, l.sales, Verb, "load", verb.Args{"size": 10}), obs.BadRequest) // no files on this door
}

// note op=write said "at most 20" sources and did not enforce it.
func TestWriteRefusesMoreSourcesThanOneChangeDeclares(t *testing.T) {
	e := newEnv(t)
	var srcs []any
	for i := 0; i <= limits.SourcesPerChange; i++ {
		srcs = append(srcs, fmt.Sprint("source ", i))
	}
	a := e.do(e.sales, "write", verb.Args{"path": "general/s", "body": "x", "sources": srcs})
	verbtest.Want(t, a, obs.BadRequest)
	has(t, a.Render(), "at most 20 sources")
}

// Past the folders the checked: line names, the answer lists every
// folder: a dry run that said "15 more folders" gave no way to see them.
func TestLoadListsEveryFolder(t *testing.T) {
	l := newLoader(t)
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, line(fmt.Sprintf("f%02d/n", i), "a note"))
	}
	a := l.load(l.sales, lines, verb.Args{"into": "general/kb/", "dry_run": true})
	verbtest.Want(t, a, obs.OK)
	text := a.Render()
	has(t, text, "8 more folders, every folder listed below", "every folder, with its notes (20):", "general/kb/f19/ 1")
}
