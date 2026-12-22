package record

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/checkout"
	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"

	sqlitedrv "modernc.org/sqlite"
)

// A real workspace.Service over memstore, run the way a door runs a verb:
// Build, then Service.Do on the path Op.Mutates or Work.Mutates chooses.

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

const wsID = "6f1c2b9e-1d2a-4b3c-8d4e-5f6a7b8c9d0e"

var start = time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)

var secret = []byte("a test signing secret of 32+ bytes")

var signer = func() *identity.PATSigner {
	s, err := identity.NewPATSigner(secret)
	if err != nil {
		panic(err)
	}
	return s
}()

var testVerb = New(signer)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type machine struct {
	mgr *checkout.Manager
	svc *workspace.Service
}

type world struct {
	t     *testing.T
	store *memstore.Store
	clock *clock
	a, b  machine
	verb  verb.Verb // testVerb unless the test gave the verb blob storage
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, store: memstore.New(), clock: &clock{now: start}}
	w.a, w.b = w.machine(), w.machine()
	return w
}

func (w *world) machine() machine {
	t := w.t
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, w.store)
	if err != nil {
		t.Fatal(err)
	}
	mgr := checkout.New(checkout.Config{IdleHold: 5 * time.Millisecond, Now: w.clock.Now}, w.store, nil, cache, checkout.Hooks{Schema: store.Schema{}})
	svc := workspace.New(workspace.Config{Now: w.clock.Now, FlushAfter: time.Hour}, mgr)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		svc.Close(ctx)
		mgr.Close(ctx)
		cache.Close()
	})
	return machine{mgr: mgr, svc: svc}
}

// redeem makes a principal and its PAT, as enter op=request does.
func (w *world) redeem(name string, kind store.Kind, rank store.Rank) workspace.Credential {
	t := w.t
	t.Helper()
	var token string
	op := workspace.Op{Mutates: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		tok, hash, err := signer.Issue(tx.WorkspaceID)
		if err != nil {
			return answer.Answer{}, err
		}
		id := "p_" + name
		if err := store.InsertPrincipal(ctx, tx.Conn, store.Principal{ID: id, Name: name, Kind: kind, Rank: rank, CreatedAt: tx.Now}); err != nil {
			return answer.Answer{}, err
		}
		if err := store.InsertCredential(ctx, tx.Conn, store.Credential{Hash: hash, PrincipalID: id, CreatedAt: tx.Now}); err != nil {
			return answer.Answer{}, err
		}
		tx.Became(id)
		token = tok
		return answer.Answer{Body: "ok"}, nil
	}}
	a := w.a.svc.Do(context.Background(), workspace.Request{WorkspaceID: wsID, Credential: workspace.Credential{Redeeming: true}, Verb: "enter", Op: "request"}, op)
	if a.Refused() {
		t.Fatalf("redeem: %s", a.Render())
	}
	pat, err := signer.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	return workspace.Credential{PAT: &pat}
}

// setup changes the file directly, as the service, for what no verb does.
func (w *world) setup(stmts ...string) {
	w.t.Helper()
	w.setupFn(func(ctx context.Context, conn *sql.Conn) error {
		for _, s := range stmts {
			if _, err := conn.ExecContext(ctx, s); err != nil {
				return errors.Join(err, errors.New(s))
			}
		}
		return nil
	})
}

// setupFn is setup with a function. What it writes passes no verb, so
// find's index is rebuilt after it, as the service would have to.
func (w *world) setupFn(fn func(ctx context.Context, conn *sql.Conn) error) {
	w.t.Helper()
	err := w.a.mgr.Write(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		if err := fn(ctx, conn); err != nil {
			return err
		}
		return store.RebuildSearch(ctx, conn)
	})
	if err != nil {
		w.t.Fatal(err)
	}
}

// query reads the file as the store has it, without any guard.
func (w *world) query(q string, args ...any) [][]any {
	w.t.Helper()
	var out [][]any
	_, err := w.a.mgr.Read(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		for rows.Next() {
			v := make([]any, len(cols))
			p := make([]any, len(cols))
			for i := range v {
				p[i] = &v[i]
			}
			if err := rows.Scan(p...); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	if err != nil {
		w.t.Fatalf("%s: %v", q, err)
	}
	return out
}

func (w *world) one(q string, args ...any) int64 {
	w.t.Helper()
	r := w.query(q, args...)
	if len(r) != 1 {
		w.t.Fatalf("%s: %d rows", q, len(r))
	}
	n, _ := r[0][0].(int64)
	return n
}

// marked counts the marked copies of the workspace in the store.
func (w *world) marked() int {
	w.t.Helper()
	list, err := w.store.List(context.Background(), storage.HistoryPrefix(storage.Marked, wsID))
	if err != nil {
		w.t.Fatal(err)
	}
	return len(list)
}

// do runs a record op on machine m and holds the answer to the budget.
func (w *world) do(m machine, cred workspace.Credential, op string, args verb.Args) answer.Answer {
	w.t.Helper()
	v := w.verb
	if v.Name == "" {
		v = testVerb
	}
	o, ok := v.Find(op)
	if !ok {
		w.t.Fatalf("no op %q", op)
	}
	return w.run(m, cred, "record", o, args)
}

// run runs any op of any verb on machine m and holds the answer to the
// budget.
func (w *world) run(m machine, cred workspace.Credential, verbName string, o verb.Op, args verb.Args) answer.Answer {
	w.t.Helper()
	op := o.Name
	in := verb.Args{}
	for k, v := range args {
		in[k] = v
	}
	req := workspace.Request{WorkspaceID: wsID, Credential: cred, Verb: verbName, Op: o.Name}
	req.DryRun, _ = in.Bool("dry_run")
	req.RequestID, _ = in.String("request_id")
	req.Why, _ = in.String("why")
	delete(in, "dry_run")
	delete(in, "request_id")
	delete(in, "why")
	if unknown := in.Unknown(o.Args); len(unknown) > 0 {
		w.t.Fatalf("undeclared arguments %v", unknown)
	}
	work, err := o.Build(in)
	if err != nil {
		r := answer.Refuse(err)
		var oe *obs.Error
		if errors.As(err, &oe) {
			r.Why = "The call was not understood as sent: " + oe.Msg + "."
		}
		return answer.Answer{Refusal: r}
	}
	req.Target = work.Target
	a := m.svc.Do(context.Background(), req, workspace.Op{Mutates: o.Mutates || work.Mutates, Run: verb.Gated(verb.Verb{Name: verbName}, o, work.Run), After: work.After})
	if !a.Refused() && !req.DryRun {
		w.searchAgrees()
	}
	text := a.Render()
	if n := len(text); n > MaxAnswerBytes {
		w.t.Errorf("record op=%s answered %d bytes, over the %d budget", op, n, MaxAnswerBytes)
	}
	// Every call offered is one that exists today.
	for _, m := range offered.FindAllStringSubmatch(text, -1) {
		if m[1] == "desk" && m[2] == "file" || m[1] == "library" && (m[2] == "recover" || m[2] == "describe") {
			continue
		}
		if m[1] != "record" {
			w.t.Errorf("answer offers a call to verb %s:\n%s", m[1], text)
		} else if _, ok := testVerb.Find(m[2]); !ok && m[2] != "help" {
			w.t.Errorf("answer offers record op=%s, which does not exist:\n%s", m[2], text)
		}
	}
	return a
}

// searchAgrees fails the test when find's index differs from one rebuilt
// from the file: a route that changed a table without keeping the index
// in step. It checks a copy, so the file is untouched.
func (w *world) searchAgrees() {
	w.t.Helper()
	copyPath := filepath.Join(w.t.TempDir(), "search-check.sqlite")
	_, err := w.a.mgr.Read(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		return conn.Raw(func(dc any) error {
			b, err := dc.(interface {
				NewBackup(string) (*sqlitedrv.Backup, error)
			}).NewBackup(copyPath)
			if err != nil {
				return err
			}
			if _, err := b.Step(-1); err != nil {
				return err
			}
			return b.Finish()
		})
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || obs.CodeOf(err) == obs.NotFound {
			return
		}
		w.t.Fatalf("copy for the search check: %v", err)
	}
	db, err := sqlite.OpenWork(copyPath)
	if err != nil {
		w.t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	defer conn.Close()
	diff, err := store.SearchIndexDiff(context.Background(), conn)
	if err != nil {
		w.t.Fatalf("search check: %v", err)
	}
	if diff != "" {
		w.t.Fatalf("find's index differs from a rebuild after the call:\n%s", diff)
	}
}

func (w *world) sql(cred workspace.Credential, q string, extra ...any) answer.Answer {
	w.t.Helper()
	args := verb.Args{"sql": q}
	for i := 0; i+1 < len(extra); i += 2 {
		args[extra[i].(string)] = extra[i+1]
	}
	return w.do(w.a, cred, "sql", args)
}

func want(t *testing.T, a answer.Answer, code obs.Code) {
	t.Helper()
	if a.Code() != code {
		t.Fatalf("want %s, got:\n%s", code, a.Render())
	}
}

func has(t *testing.T, a answer.Answer, subs ...string) {
	t.Helper()
	text := a.Render()
	for _, s := range subs {
		if !strings.Contains(text, s) {
			t.Fatalf("answer lacks %q:\n%s", s, text)
		}
	}
}

var offered = regexp.MustCompile(`\b([a-z]+) op=([a-z_]+)`)

var randomID = regexp.MustCompile(`rq_[0-9a-f]{12}|[a-z2-9]{8}-[a-z2-9]{16}`)

func scrub(s string) string { return randomID.ReplaceAllString(s, "…") }

// golden compares an answer with testdata/<name>.golden.
func golden(t *testing.T, name string, a answer.Answer) {
	t.Helper()
	got := scrub(a.Render()) + "\n"
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(b) != got {
		t.Fatalf("%s differs:\n--- want\n%s--- got\n%s", path, b, got)
	}
}

// env is a world with the principals most tests need: a finance bot with
// an area of its own, a sales bot with nothing there, and the librarian.
type env struct {
	*world
	fin, sales, lib workspace.Credential
}

func newEnv(t *testing.T) *env {
	w := newWorld(t)
	e := &env{world: w,
		fin:   w.redeem("finance-bot", store.KindBot, store.RankWorking),
		sales: w.redeem("sales-bot", store.KindBot, store.RankWorking),
		lib:   w.redeem("librarian", store.KindBot, store.RankLibrarian),
	}
	at := store.FormatTime(start)
	w.setup(
		`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES ('finance', 'money', 'finance/', 'fin_', '`+at+`')`,
		`INSERT INTO v_areas (name, purpose, folder, table_prefix, created_at) VALUES ('hr', 'people', 'hr/', 'hr_', '`+at+`')`,
		`INSERT INTO v_grants (principal_id, level, on_kind, target, made_at) VALUES ('p_finance-bot', 'write', 'area', 'finance', '`+at+`')`,
	)
	return e
}
