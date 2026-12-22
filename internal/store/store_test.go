package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
)

// open gives a connection to a new, empty file.
func open(t *testing.T) *sql.Conn {
	t.Helper()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(); db.Close() })
	return conn
}

func count(t *testing.T, conn *sql.Conn, q string, args ...any) int {
	t.Helper()
	var n int
	if err := conn.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func TestANewFileIsSeededPerSection9(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	keep, err := Prepare(ctx, conn, false)
	if err != nil || keep {
		t.Fatalf("prepare a new file: keep=%v err=%v", keep, err)
	}
	if v, _ := Version(ctx, conn); v != Latest() {
		t.Fatalf("version %d, want %d", v, Latest())
	}
	checks := []struct {
		what string
		q    string
	}{
		{"everyone group, built in", `SELECT count(*) FROM v_groups WHERE name = 'everyone' AND builtin = 1`},
		{"general area and folder", `SELECT count(*) FROM v_areas WHERE name = 'general' AND folder = 'general/'`},
		{"home area", `SELECT count(*) FROM v_areas WHERE name = 'home' AND folder = 'home/'`},
		{"guests area", `SELECT count(*) FROM v_areas WHERE name = 'guests' AND folder = 'guests/'`},
		{"write on general to everyone", `SELECT count(*) FROM v_grants WHERE group_name = 'everyone' AND level = 'write' AND on_kind = 'area' AND target = 'general'`},
		{"issues area, no tables", `SELECT count(*) FROM v_areas WHERE name = 'issues' AND folder = 'issues/' AND table_prefix IS NULL`},
		{"queues area, no tables", `SELECT count(*) FROM v_areas WHERE name = 'queues' AND folder = 'queues/' AND table_prefix IS NULL`},
		{"write on issues to everyone", `SELECT count(*) FROM v_grants WHERE group_name = 'everyone' AND level = 'write' AND on_kind = 'area' AND target = 'issues'`},
		{"custody of every built-in folder with the librarian", `SELECT count(*) = 5 FROM v_custody WHERE kind = 'folder' AND custodian IS NULL AND target IN ('general/', 'home/', 'guests/', 'issues/', 'queues/')`},
	}
	for _, c := range checks {
		if count(t, conn, c.q) != 1 {
			t.Errorf("missing: %s", c.what)
		}
	}
	if n := count(t, conn, `SELECT count(*) FROM v_grants`); n != 2 {
		t.Errorf("a new file has exactly two Grants, got %d", n)
	}

	// Preparing again is a no-op: one query, nothing changed.
	keep, err = Prepare(ctx, conn, true)
	if err != nil || keep {
		t.Fatalf("prepare a current file: keep=%v err=%v", keep, err)
	}
	if n := count(t, conn, `SELECT count(*) FROM v_groups`); n != 1 {
		t.Fatalf("seed ran twice: %d groups", n)
	}
}

func TestAnOlderFileIsUpgradedAndMarked(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	for _, m := range all[:len(all)-1] {
		if _, err := conn.ExecContext(ctx, m.sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := MetaSet(ctx, conn, MetaSchemaVersion, strconv.Itoa(Latest()-1)); err != nil {
		t.Fatal(err)
	}
	keep, err := Prepare(ctx, conn, true)
	if err != nil || !keep {
		t.Fatalf("an upgrade must ask for a marked copy: keep=%v err=%v", keep, err)
	}
	if v, _ := Version(ctx, conn); v != Latest() {
		t.Fatalf("version %d", v)
	}
}

func TestATooNewFileIsRefusedUntouched(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	if err := MetaSet(ctx, conn, MetaSchemaVersion, strconv.Itoa(Latest()+1)); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(ctx, conn, true); obs.CodeOf(err) != obs.WorkspaceTooNew {
		t.Fatalf("want workspace_too_new, got %v", err)
	}
}

func TestAFailedMigrationLeavesNothing(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	// A table in the way makes a later file fail after earlier ones ran.
	if _, err := conn.ExecContext(ctx, `CREATE TABLE v_notes (x)`); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, conn); err == nil {
		t.Fatal("want a failure")
	}
	if n := count(t, conn, `SELECT count(*) FROM sqlite_schema WHERE name IN ('v_meta', 'v_principals')`); n != 0 {
		t.Fatalf("a failed migration left %d tables behind", n)
	}
}

func TestMeta(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := MetaGet(ctx, conn, "retention.hourly"); ok || err != nil {
		t.Fatalf("unset key: ok=%v err=%v", ok, err)
	}
	for _, v := range []string{"a", "b"} {
		if err := MetaSet(ctx, conn, "retention.hourly", v); err != nil {
			t.Fatal(err)
		}
	}
	if v, ok, _ := MetaGet(ctx, conn, "retention.hourly"); !ok || v != "b" {
		t.Fatalf("got %q %v", v, ok)
	}
	if err := EnsureWorkspaceID(ctx, conn, "w1"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureWorkspaceID(ctx, conn, "w2"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := MetaGet(ctx, conn, MetaWorkspaceID); v != "w1" {
		t.Fatalf("the workspace id is set once, got %q", v)
	}
}

func TestPrincipalsCredentialsCodesNotes(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	bot := Principal{ID: "p1", Name: "Writer", Kind: KindBot, Rank: RankWorking, CreatedAt: now}
	if err := InsertPrincipal(ctx, conn, bot); err != nil {
		t.Fatal(err)
	}
	if name, _ := FreeName(ctx, conn, "writer"); name != "writer-2" {
		t.Fatalf("names compare without case: got %q", name)
	}
	if err := InsertPrincipal(ctx, conn, Principal{ID: "p2", Name: "x", Kind: KindGuest, Rank: RankWorking, CreatedAt: now}); err == nil {
		t.Fatal("a guest has no rank; the table must refuse one")
	}
	h, err := EnsureHuman(ctx, conn, "sb-user", now)
	if err != nil || h.Rank != RankHuman || h.Name != "human" {
		t.Fatalf("human: %+v %v", h, err)
	}
	if again, _ := EnsureHuman(ctx, conn, "sb-user", now); again.Name != "human" {
		t.Fatal("a human is recorded once")
	}
	groups, _ := GroupsOf(ctx, conn, bot)
	if len(groups) != 1 || groups[0] != GroupEveryone {
		t.Fatalf("a team bot is in everyone: %v", groups)
	}

	cred := Credential{Hash: "h1", PrincipalID: "p1", CreatedAt: now, LapsesAt: now.Add(time.Hour)}
	if err := InsertCredential(ctx, conn, cred); err != nil {
		t.Fatal(err)
	}
	got, err := CredentialByHash(ctx, conn, "h1")
	if err != nil || !got.LapsesAt.Equal(cred.LapsesAt) || got.Lapsed(now) || !got.Lapsed(now.Add(time.Hour)) {
		t.Fatalf("credential: %+v %v", got, err)
	}
	if _, err := CredentialByHash(ctx, conn, "nope"); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("unknown hash: %v", err)
	}

	code := Code{Hash: "c1", Makes: RankNone, Groups: []string{"g"}, Purpose: "p", CreatedAt: now, LapsesAt: now.Add(5 * time.Minute)}
	if err := InsertCode(ctx, conn, code); err != nil {
		t.Fatal(err)
	}
	taken, err := TakeCode(ctx, conn, "c1", now)
	if err != nil || taken.Makes != RankNone || len(taken.Groups) != 1 {
		t.Fatalf("take code: %+v %v", taken, err)
	}
	if _, err := TakeCode(ctx, conn, "c1", now); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("a code is taken once: %v", err)
	}

	n, err := InsertNote(ctx, conn, "general/a", "A", "one", "p1", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InsertNote(ctx, conn, "general/a", "A", "dup", "p1", now); obs.CodeOf(err) != obs.Conflict {
		t.Fatalf("second note at a path: %v", err)
	}
	n.Body = "two"
	if _, err := UpdateNote(ctx, conn, n, 1, now); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateNote(ctx, conn, n, 1, now); obs.CodeOf(err) != obs.Conflict {
		t.Fatalf("stale based_on: %v", err)
	}
	cur, _ := NoteByPath(ctx, conn, "general/a")
	if cur.Body != "two" || cur.Version != 2 || count(t, conn, `SELECT count(*) FROM v_note_versions`) != 2 {
		t.Fatalf("note: %+v", cur)
	}
}

func TestLogRowsAreIdempotentAndReplayable(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	e := LogEntry{ID: "l1", At: now, PrincipalID: "p1", Verb: "note", Op: "write", Mode: ModeWrite,
		Outcome: "ok", Code: "ok", RequestID: "r1", Answer: `{"Body":"x"}`, CallDigest: "d1"}
	for range 2 {
		if err := InsertLog(ctx, conn, e); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, conn, `SELECT count(*) FROM v_log`); n != 1 {
		t.Fatalf("a row carried twice is inserted once, got %d", n)
	}
	cases := []struct {
		who, id string
		since   time.Time
		want    bool
	}{
		{"p1", "r1", now.Add(-time.Hour), true},
		{"p2", "r1", now.Add(-time.Hour), false},
		{"p1", "r2", now.Add(-time.Hour), false},
		{"p1", "r1", now.Add(time.Second), false},
	}
	for _, c := range cases {
		got, ok, err := StoredAnswer(ctx, conn, c.who, c.id, c.since)
		if err != nil || ok != c.want {
			t.Errorf("%+v: ok=%v err=%v", c, ok, err)
		}
		if ok && (got.CallDigest != "d1" || got.Verb != "note" || got.Op != "write" || !got.At.Equal(now)) {
			t.Errorf("the stored answer comes back with the call it answered: %+v", got)
		}
	}
}

func TestAncestors(t *testing.T) {
	cases := map[string][]string{
		"a/b/c":  {"a/b/", "a/"},
		"a/b/":   {"a/b/", "a/"},
		"/a/":    {"a/"},
		"single": nil,
	}
	for in, want := range cases {
		got := Ancestors(in)
		if len(got) != len(want) {
			t.Errorf("%q: got %v", in, got)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%q: got %v", in, got)
			}
		}
	}
}
