package plans

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/supabase"
)

const ws = "6b1f8d0e-0000-4000-8000-000000000001"

// source is a Supabase that answers what it is set to, and counts asks.
type source struct {
	mu    sync.Mutex
	ps    supabase.PlanStatus
	err   error
	asked int
}

func (s *source) PlanStatus(context.Context, string) (supabase.PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	return s.ps, s.err
}

func (s *source) set(ps supabase.PlanStatus, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ps, s.err = ps, err
}

func (s *source) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newBook(src *source) (*Book, *clock) {
	c := &clock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	return New(Config{Source: src, Refresh: time.Minute, Retry: 10 * time.Second, Now: c.now}), c
}

func caps(file int64) *supabase.Caps {
	return &supabase.Caps{MaxFileBytes: file, MaxBlobBytes: 1000, MaxBots: 2, MaxHumans: 1}
}

func TestBookCachesRefreshesAndKeepsTheLastAnswer(t *testing.T) {
	ctx := context.Background()
	src := &source{ps: supabase.PlanStatus{Plan: "dev", Status: supabase.StatusActive, Caps: caps(1 << 20)}}
	b, c := newBook(src)

	a, err := b.Get(ctx, ws)
	if err != nil || !a.Known || a.Plan != "dev" || src.count() != 1 {
		t.Fatalf("first get: %+v %v asked %d", a, err, src.count())
	}
	if _, _ = b.Get(ctx, ws); src.count() != 1 {
		t.Fatal("a fresh answer was asked again")
	}

	// Stale: answered at once from memory, refreshed in the background.
	src.set(supabase.PlanStatus{Plan: "big", Status: supabase.StatusPastDue}, nil)
	c.add(2 * time.Minute)
	if a, _ = b.Get(ctx, ws); a.Plan != "dev" {
		t.Fatalf("stale get did not answer from memory: %+v", a)
	}
	b.Wait()
	if a, _ = b.Get(ctx, ws); a.Plan != "big" || a.Status != supabase.StatusPastDue {
		t.Fatalf("refresh not applied: %+v", a)
	}

	// Supabase unreachable: the last answer stands, and it is not asked
	// again until Retry has passed.
	src.set(supabase.PlanStatus{}, obs.E(obs.AccountsUnreachable, "down", nil))
	c.add(2 * time.Minute)
	_, _ = b.Get(ctx, ws)
	b.Wait()
	asked := src.count()
	for range 5 {
		if a, _ = b.Get(ctx, ws); a.Plan != "big" {
			t.Fatalf("unreachable Supabase lost the answer: %+v", a)
		}
	}
	b.Wait()
	if src.count() != asked {
		t.Fatalf("asked %d times during the retry pause", src.count()-asked)
	}
}

func TestBookWithNothingKnown(t *testing.T) {
	ctx := context.Background()
	src := &source{err: obs.E(obs.AccountsUnreachable, "down", nil)}
	b, c := newBook(src)
	if a, err := b.Get(ctx, ws); err != nil || a.Known {
		t.Fatalf("unreachable with nothing known: %+v %v", a, err)
	}
	if _, _ = b.Get(ctx, ws); src.count() != 1 {
		t.Fatal("asked again within the retry pause: a call would wait on Supabase every time")
	}
	c.add(11 * time.Second)
	src.set(supabase.PlanStatus{}, obs.E(obs.WorkspaceNotFound, "none", nil))
	if _, err := b.Get(ctx, ws); obs.CodeOf(err) != obs.WorkspaceNotFound {
		t.Fatalf("unknown workspace: %v", err)
	}
}

func TestGate(t *testing.T) {
	src := &source{}
	b, c := newBook(src)
	long := c.now().Add(-15 * 24 * time.Hour)
	recent := c.now().Add(-time.Hour)
	for _, tc := range []struct {
		name           string
		a              Answer
		mutates, human bool
		want           obs.Code
		whileDeleting  bool
	}{
		{"unknown allows all", Answer{}, true, false, obs.OK, false},
		{"active", Answer{Known: true, Status: "active"}, true, false, obs.OK, false},
		{"past_due in grace: bot writes", Answer{Known: true, Status: "past_due", PastDueSince: &recent}, true, false, obs.OK, false},
		{"past_due no time: in grace", Answer{Known: true, Status: "past_due"}, true, false, obs.OK, false},
		{"past_due over grace: bot reads", Answer{Known: true, Status: "past_due", PastDueSince: &long}, false, false, obs.OK, false},
		{"past_due over grace: bot writes refused", Answer{Known: true, Status: "past_due", PastDueSince: &long}, true, false, obs.PaymentOverdue, false},
		{"past_due over grace: human writes", Answer{Known: true, Status: "past_due", PastDueSince: &long}, true, true, obs.OK, false},
		{"cancelled: bot read", Answer{Known: true, Status: "cancelled"}, false, false, obs.WorkspaceCancelled, false},
		{"cancelled: human read", Answer{Known: true, Status: "cancelled"}, false, true, obs.WorkspaceCancelled, false},
		{"deleting: human", Answer{Known: true, Status: "deleting"}, false, true, obs.WorkspaceDeleting, false},
		{"deleting: bot", Answer{Known: true, Status: "deleting"}, true, false, obs.WorkspaceDeleting, false},
		{"deleting: settings read and cancel pass", Answer{Known: true, Status: "deleting"}, true, false, obs.OK, true},
		{"cancelled: settings still refused", Answer{Known: true, Status: "cancelled"}, false, false, obs.WorkspaceCancelled, true},
	} {
		if got := obs.CodeOf(b.Gate(tc.a, tc.mutates, tc.human, tc.whileDeleting)); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestLimitsAndDefaults(t *testing.T) {
	b := New(Config{Source: &source{}, Default: supabase.Caps{MaxFileBytes: 5}})
	if l := b.Limits(Answer{Known: true}); l[FileBytes] != 5 || l[Bots] != 0 {
		t.Fatalf("no plan takes the defaults: %v", l)
	}
	if l := b.Limits(Answer{Known: true, Caps: caps(9)}); l[FileBytes] != 9 || l[Bots] != 2 || l[Humans] != 1 || l[BlobBytes] != 1000 {
		t.Fatalf("plan caps: %v", l)
	}
	if len(Table) != 4 {
		t.Fatal("ARCHITECTURE.md section 9 names four caps")
	}
}

// workFile is a working copy as a checkout makes one, with v_meta.
func workFile(t *testing.T) *sql.Conn {
	t.Helper()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := conn.ExecContext(context.Background(),
		`CREATE TABLE v_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL); CREATE TABLE rows (body BLOB)`); err != nil {
		t.Fatal(err)
	}
	return conn
}

// op is one op as the workspace layer runs it: Limit, a savepoint, the op,
// explain, roll back to the savepoint if it failed, lift, and then the
// service's own row, which the cap must never refuse.
func op(t *testing.T, b *Book, conn *sql.Conn, stmt string, args ...any) error {
	t.Helper()
	ctx := context.Background()
	mustExec(t, conn, "BEGIN IMMEDIATE")
	explain, lift, err := b.Limit(ctx, conn, ws)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, conn, "SAVEPOINT op")
	_, err = conn.ExecContext(ctx, stmt, args...)
	if explain != nil {
		err = explain(err)
	}
	if err != nil {
		if _, rerr := conn.ExecContext(ctx, "ROLLBACK TO op"); rerr != nil {
			// SQLite rolled the whole transaction back, as it may for
			// SQLITE_FULL: the write fails whole, as the workspace layer does.
			lift()
			return err
		}
	}
	mustExec(t, conn, "RELEASE op")
	lift()
	mustExec(t, conn, "INSERT INTO v_meta VALUES ('log.'||hex(randomblob(8)), hex(randomblob(200)))")
	mustExec(t, conn, "COMMIT")
	return err
}

func mustExec(t *testing.T, conn *sql.Conn, q string) {
	t.Helper()
	if _, err := conn.ExecContext(context.Background(), q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func TestFileCapEndToEnd(t *testing.T) {
	ctx := context.Background()
	src := &source{ps: supabase.PlanStatus{Plan: "small", Status: supabase.StatusActive, Caps: caps(256 << 10)}}
	b, _ := newBook(src)
	if _, err := b.Get(ctx, ws); err != nil {
		t.Fatal(err)
	}
	conn := workFile(t)

	// Grow the file to its cap.
	var refused error
	for i := 0; i < 200 && refused == nil; i++ {
		refused = op(t, b, conn, "INSERT INTO rows VALUES (randomblob(8000))")
	}
	if obs.CodeOf(refused) != obs.SizeCap {
		t.Fatalf("a write past the cap: %v", refused)
	}
	var say interface{ Say() string }
	if !errorsAs(refused, &say) {
		t.Fatal("the refusal carries no sentence")
	}
	if s := say.Say(); !strings.HasPrefix(s, "The workspace is at its size cap: the file is ") ||
		!strings.Contains(s, "of its 262.1 kB cap") || !strings.Contains(s, "Reads and deletes still work") {
		t.Fatalf("sentence: %q", s)
	}

	// Reads work; deletes work; after a delete a write fits again.
	var n int
	if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM rows").Scan(&n); err != nil || n == 0 {
		t.Fatalf("read at the cap: %d %v", n, err)
	}
	if err := op(t, b, conn, "DELETE FROM rows WHERE rowid IN (SELECT rowid FROM rows LIMIT 5)"); err != nil {
		t.Fatalf("delete at the cap: %v", err)
	}
	if err := op(t, b, conn, "INSERT INTO rows VALUES (randomblob(8000))"); err != nil {
		t.Fatalf("write after a delete: %v", err)
	}

	// The cap raised: larger writes go through.
	src.set(supabase.PlanStatus{Plan: "big", Status: supabase.StatusActive, Caps: caps(4 << 20)}, nil)
	b.Forget(ws)
	if _, err := b.Get(ctx, ws); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		if err := op(t, b, conn, "INSERT INTO rows VALUES (randomblob(8000))"); err != nil {
			t.Fatalf("write after the cap was raised: %v", err)
		}
	}
}

func TestFileRemembersTheAnswer(t *testing.T) {
	ctx := context.Background()
	src := &source{ps: supabase.PlanStatus{Plan: "small", Status: supabase.StatusCancelled, Caps: caps(1 << 20)}}
	b, _ := newBook(src)
	_, _ = b.Get(ctx, ws)
	conn := workFile(t)
	if err := op(t, b, conn, "INSERT INTO rows VALUES (1)"); err != nil {
		t.Fatal(err)
	}

	// A new machine, Supabase down: the file's answer is used.
	down := &source{err: obs.E(obs.AccountsUnreachable, "down", nil)}
	b2, _ := newBook(down)
	if a, _ := b2.Get(ctx, ws); a.Known {
		t.Fatal("known before reading the file")
	}
	if err := op(t, b2, conn, "INSERT INTO rows VALUES (2)"); err != nil {
		t.Fatal(err)
	}
	if a := b2.Cached(ws); !a.Known || a.Plan != "small" || a.Status != supabase.StatusCancelled || a.Caps.MaxFileBytes != 1<<20 {
		t.Fatalf("answer from the file: %+v", a)
	}
}

func TestCapErrorSentences(t *testing.T) {
	for _, tc := range []struct {
		e    CapError
		want string
	}{
		{CapError{Cap: BlobBytes, Used: 900, Limit: 1000, Adding: 200}, "The workspace's blobs are at their cap: 900 B stored of 1.0 kB (90%), and this would add 200 B."},
		{CapError{Cap: Bots, Used: 2, Limit: 2, Adding: 1}, "The workspace already has 2 bots and guests, the most its plan allows (2)."},
		// Hosted check 10: a 43.8 MB load into a file of 142.9 MB was refused,
		// and the sentence said the file was at its cap.
		{CapError{Cap: FileBytes, Used: 142_900_000, Limit: 262_144_000}, "This change would take the workspace past its size cap: the file is 142.9 MB of its 262.1 MB cap (54%), and the change needed more than the 119.2 MB left."},
		{CapError{Cap: FileBytes, Used: 250_000_000, Limit: 262_144_000}, "The workspace is at its size cap: the file is 250.0 MB of its 262.1 MB cap (95%)."},
	} {
		if got := tc.e.Say(); !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: %q", tc.e.Cap, got)
		}
	}
	if Bytes(268435456) != "268.4 MB" || Bytes(999) != "999 B" {
		t.Fatalf("bytes: %s %s", Bytes(268435456), Bytes(999))
	}
}

func errorsAs(err error, target *interface{ Say() string }) bool {
	for err != nil {
		if s, ok := err.(interface{ Say() string }); ok {
			*target = s
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// Health once said the size cap was not known inside the file while the
// file kept the plan's answer. What the file says of the caps is the
// plan's last answer it keeps, and for a workspace with no plan the caps
// it is held to then.
func TestTheFileSaysWhatCapsHold(t *testing.T) {
	ctx := context.Background()
	kb := func(n int64) string { return fmt.Sprintf("%d B", n) }
	conn := workFile(t)
	if a, _ := FromFile(ctx, conn); a.Known || !strings.Contains(a.InFile(), "not known to this file yet") {
		t.Fatalf("nothing heard: %q", a.InFile())
	}

	b := New(Config{Source: &source{ps: supabase.PlanStatus{Status: supabase.StatusActive}}, Default: supabase.Caps{MaxFileBytes: 9 << 20}})
	_, _ = b.Get(ctx, ws)
	if err := op(t, b, conn, "INSERT INTO rows VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	a, _ := FromFile(ctx, conn)
	if !strings.HasPrefix(a.InFile(), "this workspace has no plan; it is held to the service's caps") {
		t.Fatalf("no plan, defaults: %q", a.InFile())
	}
	if l := a.CapLines(kb); len(l) != 4 || l[0] != "the workspace file: 9437184 B" || l[2] != "bots and guests: no cap" {
		t.Fatalf("no plan, defaults: %q", l)
	}
	if limit, _, known := a.FileCap(); !known || limit != 9<<20 {
		t.Fatalf("file cap: %d %v", limit, known)
	}

	b = New(Config{Source: &source{ps: supabase.PlanStatus{Status: supabase.StatusActive}}})
	_, _ = b.Get(ctx, ws)
	if err := op(t, b, conn, "INSERT INTO rows VALUES (2)"); err != nil {
		t.Fatal(err)
	}
	a, _ = FromFile(ctx, conn)
	if !strings.HasPrefix(a.InFile(), "this workspace has no plan, and the service holds a workspace with no plan to no caps") || a.CapLines(kb) != nil {
		t.Fatalf("no plan, no defaults: %q %q", a.InFile(), a.CapLines(kb))
	}

	b, _ = newBook(&source{ps: supabase.PlanStatus{Plan: "small", Status: supabase.StatusActive, Caps: caps(1 << 20)}})
	_, _ = b.Get(ctx, ws)
	if err := op(t, b, conn, "INSERT INTO rows VALUES (3)"); err != nil {
		t.Fatal(err)
	}
	a, _ = FromFile(ctx, conn)
	if !strings.HasPrefix(a.InFile(), `plan "small", as of `) || a.CapLines(kb)[0] != "the workspace file: 1048576 B" {
		t.Fatalf("plan: %q %q", a.InFile(), a.CapLines(kb))
	}
}

// A workspace with no plan is held to the service's defaults (the Starter
// plan's, hosted), and its refusal does not tell anyone to move it to a
// larger plan it does not have (pre-launch security review).
func TestNoPlanIsHeldToTheDefaults(t *testing.T) {
	ctx := context.Background()
	src := &source{ps: supabase.PlanStatus{Status: supabase.StatusActive}}
	c := &clock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	b := New(Config{Source: src, Refresh: time.Minute, Retry: 10 * time.Second, Now: c.now,
		Default: supabase.Caps{MaxFileBytes: 256 << 10, MaxBlobBytes: 1 << 30, MaxBots: 3, MaxHumans: 1}})
	if _, err := b.Get(ctx, ws); err != nil {
		t.Fatal(err)
	}
	conn := workFile(t)
	var refused error
	for i := 0; i < 200 && refused == nil; i++ {
		refused = op(t, b, conn, "INSERT INTO rows VALUES (randomblob(8000))")
	}
	if obs.CodeOf(refused) != obs.SizeCap {
		t.Fatalf("a workspace with no plan grew past the default cap: %v", refused)
	}
	var say interface{ Say() string }
	if !errorsAs(refused, &say) {
		t.Fatal("the refusal carries no sentence")
	}
	if s := say.Say(); strings.Contains(s, "larger plan") || !strings.Contains(s, "a workspace with no plan is held to the Starter plan's caps") {
		t.Fatalf("sentence: %q", s)
	}
	for _, e := range []CapError{
		{Cap: Bots, Used: 3, Limit: 3, Adding: 1, NoPlan: true},
		{Cap: BlobBytes, Used: 900, Limit: 1000, Adding: 200, NoPlan: true},
	} {
		if s := e.Say(); strings.Contains(s, "its plan allows") || strings.Contains(s, "larger plan") || !strings.Contains(s, "Starter plan's caps") {
			t.Errorf("%s: %q", e.Cap, s)
		}
	}
}
