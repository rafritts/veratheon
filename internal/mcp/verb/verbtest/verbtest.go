// Package verbtest runs verb ops the way a door does, against a real
// workspace.Service over memstore, for the tests of every verb.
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

	"github.com/rafritts/veratheon/internal/checkout"
	"github.com/rafritts/veratheon/internal/host"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlite"
	"github.com/rafritts/veratheon/internal/storage"
	"github.com/rafritts/veratheon/internal/storage/memlock"
	"github.com/rafritts/veratheon/internal/storage/memstore"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// WorkspaceID is the one workspace every World made with New serves.
const WorkspaceID = "6f1c2b9e-1d2a-4b3c-8d4e-5f6a7b8c9d0e"

// Start is where every World's clock begins.
var Start = time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)

// ConfirmKey is the test key for record SQL confirmation codes.
var ConfirmKey = []byte("a test confirmation signing key!")

// Clock is a time the test moves by hand.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// Machine is a checkout Manager with its own cache and a Service over it.
type Machine struct {
	Mgr *checkout.Manager
	Svc *workspace.Service
}

// World is one workspace served by two machines, A and B.
type World struct {
	T        *testing.T
	Store    *memstore.Store
	Lock     *memlock.Lock
	Clock    *Clock
	A, B     Machine
	ID       string
	Sleep    func(ctx context.Context, d time.Duration) bool
	Stopping func() bool

	objects storage.ObjectStore
	lock    storage.Lock
}

// New makes a World over memstore and seeds the workspace file.
func New(t *testing.T) *World {
	t.Helper()
	w := newWorld(t, nil)
	w.Init()
	return w
}

// NewLocked is New with a real lock between A and B.
func NewLocked(t *testing.T) *World {
	t.Helper()
	w := newWorld(t, memlock.New(nil))
	w.Init()
	return w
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

// Over makes a World over another store and lock.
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

func (w *World) advance(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	w.Clock.Advance(d)
	return true
}

// Init ensures the workspace file is seeded in storage.
func (w *World) Init() {
	w.T.Helper()
	w.Setup(func(context.Context, *sql.Conn, time.Time) error { return nil })
}

// Tyrant returns the credential for the single Tyrant agent.
func (w *World) Tyrant() workspace.Credential { return workspace.Credential{} }

// Human returns the credential for the human owner.
func (w *World) Human() workspace.Credential { return workspace.Credential{Human: true} }

// Setup changes the file directly in tests.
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

// Do runs one op of v on machine m as a door would.
func (w *World) Do(m Machine, cred workspace.Credential, v verb.Verb, op string, args verb.Args) answer.Answer {
	w.T.Helper()
	return w.DoContext(context.Background(), m, cred, v, op, args)
}

// DoContext is Do with the caller's context.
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

// BuildRefusal is how a door answers an argument error.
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

// Scrub makes rendered text independent of anything random.
func Scrub(s string) string { return request.ReplaceAllString(s, "req_…") }

// Adopt makes a World serve an existing workspace file.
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
