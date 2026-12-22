// Package verbtest runs verb ops the way a door does, against a real
// workspace.Service over memstore, for the tests of every verb. Two
// machines share one store, so concurrency is real; time comes from a
// clock the test moves.
package verbtest

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"regexp"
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
	"github.com/rafritts/veratheon-tyrant/internal/storage/memlock"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// WorkspaceID is the one workspace every World made with New serves.
const WorkspaceID = "6f1c2b9e-1d2a-4b3c-8d4e-5f6a7b8c9d0e"

// Start is where every World's clock begins.
var Start = time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)

var signer = func() *identity.PATSigner {
	s, err := identity.NewPATSigner([]byte("a test signing secret of 32+ bytes"))
	if err != nil {
		panic(err)
	}
	return s
}()

// Clock is a time the test moves by hand.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

// Now is the current test time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock on.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// Machine is one Fly machine: a checkout Manager with its own cache and a
// Service over it.
type Machine struct {
	Mgr *checkout.Manager
	Svc *workspace.Service
}

// World is one workspace served by two machines, A and B.
type World struct {
	T     *testing.T
	Store *memstore.Store // nil in a World made with Over
	Lock  *memlock.Lock   // the workspace lock both machines take; set only by NewLocked
	Clock *Clock
	A, B  Machine
	ID    string // the workspace served
	// Sleep is how a call sent with a wait waits between its runs
	// (verb.Waiter). By default it moves the clock on, so no test really
	// sleeps; a test replaces it to make something happen meanwhile.
	Sleep func(ctx context.Context, d time.Duration) bool
	// Stopping, when set, stands in for the machine shutting down.
	Stopping func() bool

	objects storage.ObjectStore
	lock    storage.Lock
}

// New makes a World over memstore. The workspace file exists once the
// first principal is made with Redeem.
func New(t *testing.T) *World {
	t.Helper()
	return newWorld(t, nil)
}

// NewLocked is New with the workspace lock both machines take as
// production does, for a test that counts lock takes. Its hold keeps
// real time, let go when a runner idles; the test clock moves only the
// workspace's own times. An op that writes from the other machine while
// it runs would wait out the lock, so most tests use New.
func NewLocked(t *testing.T) *World {
	t.Helper()
	return newWorld(t, memlock.New(nil))
}

func newWorld(t *testing.T, lock *memlock.Lock) *World {
	st := memstore.New()
	w := &World{T: t, Store: st, Lock: lock, objects: st, Clock: &Clock{now: Start}, ID: WorkspaceID}
	if lock != nil {
		w.lock = lock
	}
	w.Sleep = w.advance
	w.A, w.B = w.machine(), w.machine()
	return w
}

// Over makes a World over another store and lock, a real S3 for the fault
// tests, serving workspace id with the wall clock's time as its start.
func Over(t *testing.T, objects storage.ObjectStore, lock storage.Lock, id string) *World {
	t.Helper()
	w := &World{T: t, objects: objects, lock: lock, Clock: &Clock{now: time.Now().UTC().Truncate(time.Second)}, ID: id}
	w.Sleep = w.advance
	w.A, w.B = w.machine(), w.machine()
	return w
}

func (w *World) machine() Machine {
	t := w.T
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, w.objects)
	if err != nil {
		t.Fatal(err)
	}
	mgr := checkout.New(checkout.Config{IdleHold: 5 * time.Millisecond}, w.objects, w.lock, cache, checkout.Hooks{Schema: store.Schema{}})
	svc := workspace.New(workspace.Config{Now: w.Clock.Now, FlushAfter: time.Hour}, mgr)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		svc.Close(ctx)
		mgr.Close(ctx)
		cache.Close()
	})
	return Machine{Mgr: mgr, Svc: svc}
}

// advance is the default Sleep: the clock moves on by d.
func (w *World) advance(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	w.Clock.Advance(d)
	return true
}

// Redeem stands in for enter op=request: it makes a principal and its PAT.
func (w *World) Redeem(name string, kind store.Kind, rank store.Rank) workspace.Credential {
	t := w.T
	t.Helper()
	var token string
	op := workspace.Op{Mutates: true, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
		tok, hash, err := signer.Issue(tx.WorkspaceID)
		if err != nil {
			return answer.Answer{}, err
		}
		id := "p_" + name
		p := store.Principal{ID: id, Name: name, Kind: kind, Rank: rank, CreatedAt: tx.Now}
		if err := store.InsertPrincipal(ctx, tx.Conn, p); err != nil {
			return answer.Answer{}, err
		}
		if err := store.InsertCredential(ctx, tx.Conn, store.Credential{Hash: hash, PrincipalID: id, CreatedAt: tx.Now}); err != nil {
			return answer.Answer{}, err
		}
		tx.Became(id)
		token = tok
		return answer.Answer{Body: "ok"}, nil
	}}
	a := w.A.Svc.Do(context.Background(), workspace.Request{WorkspaceID: w.ID, Credential: workspace.Credential{Redeeming: true}, Verb: "enter", Op: "request"}, op)
	if a.Refused() {
		t.Fatalf("redeem: %s", a.Render())
	}
	pat, err := signer.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	return workspace.Credential{PAT: &pat}
}

// Setup changes the file directly, for what no verb does yet: groups,
// Grants, custody, areas.
func (w *World) Setup(fn func(ctx context.Context, conn *sql.Conn, now time.Time) error) {
	w.T.Helper()
	err := w.A.Mgr.Write(context.Background(), w.ID, func(ctx context.Context, conn *sql.Conn) error {
		return fn(ctx, conn, w.Clock.Now())
	})
	if err != nil {
		w.T.Fatal(err)
	}
}

// Read reads the file as the store has it.
func Read[T any](w *World, fn func(ctx context.Context, conn *sql.Conn) (T, error)) T {
	w.T.Helper()
	var out T
	_, err := w.A.Mgr.Read(context.Background(), w.ID, func(ctx context.Context, conn *sql.Conn) error {
		var err error
		out, err = fn(ctx, conn)
		return err
	})
	if err != nil {
		w.T.Fatal(err)
	}
	return out
}

// Do runs one op of v on machine m as a door would: Build, then
// Service.Do. dry_run, request_id and why are read from args, as a door
// reads the universal arguments, and not passed to Build.
func (w *World) Do(m Machine, cred workspace.Credential, v verb.Verb, op string, args verb.Args) answer.Answer {
	w.T.Helper()
	return w.DoContext(context.Background(), m, cred, v, op, args)
}

// DoContext is Do with the caller's context, for a caller that goes away.
// A call with a wait (verb.Work.Wait) waits as the door makes it, its
// clock moved by Sleep.
func (w *World) DoContext(ctx context.Context, m Machine, cred workspace.Credential, v verb.Verb, op string, args verb.Args) answer.Answer {
	w.T.Helper()
	o, ok := v.Find(op)
	if !ok {
		w.T.Fatalf("%s has no op %q", v.Name, op)
	}
	args = clone(args)
	req := workspace.Request{WorkspaceID: w.ID, Credential: cred, Verb: v.Name, Op: o.Name}
	if d, _ := args.Bool("dry_run"); d {
		req.DryRun = true
	}
	req.RequestID, _ = args.String("request_id")
	req.Why, _ = args.String("why")
	delete(args, "dry_run")
	delete(args, "request_id")
	delete(args, "why")
	args.Lists(o.Args)
	if unknown := args.Unknown(o.Args); len(unknown) > 0 {
		w.T.Fatalf("%s op=%s: undeclared arguments %v", v.Name, o.Name, unknown)
	}
	work, err := o.Build(args)
	if err != nil {
		return BuildRefusal(err)
	}
	req.Target = work.Target
	wop := verb.WorkspaceOp(v, o, work)
	waiter := verb.Waiter{Now: w.Clock.Now, Sleep: w.Sleep, Stopping: w.Stopping}
	var check func(context.Context, workspace.Request) answer.Answer
	if rop, ok := verb.ReadyOp(v, o, work); ok {
		check = func(ctx context.Context, req workspace.Request) answer.Answer { return m.Svc.Do(ctx, req, rop) }
	}
	return waiter.Run(ctx, work.Wait, req, func(ctx context.Context, req workspace.Request) answer.Answer {
		return m.Svc.Do(ctx, req, wop)
	}, check)
}

// BuildRefusal is how a door answers an argument error: the standard
// refusal, with the maintainer message, which names the argument, as why.
func BuildRefusal(err error) answer.Answer {
	r := answer.Refuse(err)
	var oe *obs.Error
	if errors.As(err, &oe) {
		r.Why = "The call was not understood as sent: " + oe.Msg + "."
	}
	return answer.Answer{Refusal: r}
}

func clone(a verb.Args) verb.Args {
	out := make(verb.Args, len(a))
	for k, v := range a {
		out[k] = v
	}
	return out
}

// Want fails the test unless the answer has the code.
func Want(t *testing.T, a answer.Answer, code obs.Code) {
	t.Helper()
	if a.Code() != code {
		t.Fatalf("want %s, got:\n%s", code, a.Render())
	}
}

var request = regexp.MustCompile(`req_[0-9a-f]+`)

// Scrub makes rendered text independent of anything random. Times are
// already fixed by the Clock.
func Scrub(s string) string { return request.ReplaceAllString(s, "req_…") }

// Adopt makes a World serve an existing workspace file, as the store
// would hold it, for a test that replays calls against real data (the
// search benchmark's workspace, say). The file is read once into the
// test store.
func (w *World) Adopt(path string) {
	w.T.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		w.T.Fatal(err)
	}
	if _, err := w.objects.Put(context.Background(), storage.CurrentKey(w.ID), bytes.NewReader(data), int64(len(data)), storage.PutCondition{}); err != nil {
		w.T.Fatal(err)
	}
}

// Issue gives an existing principal a new PAT, for a World made with Adopt.
func (w *World) Issue(principalID string) workspace.Credential {
	w.T.Helper()
	var token string
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		tok, hash, err := signer.Issue(w.ID)
		if err != nil {
			return err
		}
		token = tok
		return store.InsertCredential(ctx, conn, store.Credential{Hash: hash, PrincipalID: principalID, CreatedAt: now})
	})
	pat, err := signer.Parse(token)
	if err != nil {
		w.T.Fatal(err)
	}
	return workspace.Credential{PAT: &pat}
}
