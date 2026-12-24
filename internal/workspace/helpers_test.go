package workspace

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/checkout"
	"github.com/rafritts/veratheon/internal/host"
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlite"
	"github.com/rafritts/veratheon/internal/storage"
	"github.com/rafritts/veratheon/internal/store"
)

const wsID = "6f1c2b9e-1d2a-4b3c-8d4e-5f6a7b8c9d0e"

type machine struct {
	mgr *checkout.Manager
	svc *Service
}

func newMachine(t *testing.T, objects storage.ObjectStore, cfg Config) machine {
	t.Helper()
	cache, err := host.New(host.Config{Dir: t.TempDir(), Verify: sqlite.Verify}, objects)
	if err != nil {
		t.Fatal(err)
	}
	mgr := checkout.New(checkout.Config{IdleHold: 5 * time.Millisecond}, objects, nil, cache, checkout.Hooks{Schema: store.Schema{}})
	svc := New(cfg, mgr)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		svc.Close(ctx)
		mgr.Close(ctx)
		cache.Close()
	})
	return machine{mgr: mgr, svc: svc}
}

func req(cred Credential, verb, op, target string) Request {
	return Request{WorkspaceID: wsID, Credential: cred, Verb: verb, Op: op, Target: target}
}

func tyrantCred() Credential { return Credential{} }
func humanCred() Credential  { return Credential{Human: true} }

// initFile ensures the workspace file is seeded in storage.
func (m machine) initFile(t *testing.T) {
	t.Helper()
	a := m.svc.Do(context.Background(), req(tyrantCred(), "workspace", "init", ""), Op{
		Mutates: true,
		Run:     func(context.Context, *Tx) (answer.Answer, error) { return answer.Answer{Body: "ok"}, nil },
	})
	if a.Refused() {
		t.Fatalf("initFile: %s", a.Render())
	}
}

func writeNote(path, body string, runs *int) Op {
	return Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		if runs != nil {
			*runs++
		}
		if tx.DryRun {
			return answer.Answer{Body: "would file " + path}, nil
		}
		n, err := store.InsertNote(ctx, tx.Conn, path, "", body, tx.Caller.ID, tx.Now)
		if err != nil {
			return answer.Answer{}, err
		}
		tx.Count(obs.Counts{RowsChanged: 1})
		return answer.Answer{Status: &answer.Status{Did: "note write " + path + " (version 1) by " + tx.Caller.Name + " " + store.NewID("")[:6]}, Where: n.Path}, nil
	}}
}

func readNote(path string) Op {
	return Op{Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		n, err := store.NoteByPath(ctx, tx.Conn, path)
		if err != nil {
			return answer.Answer{}, err
		}
		tx.Count(obs.Counts{RowsReturned: 1})
		return answer.Answer{Body: n.Body}, nil
	}}
}

func inFile[T any](t *testing.T, m machine, fn func(ctx context.Context, conn *sql.Conn) (T, error)) T {
	t.Helper()
	var out T
	_, err := m.mgr.Read(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		var err error
		out, err = fn(ctx, conn)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func logRows(t *testing.T, m machine) []store.LogEntry {
	t.Helper()
	return inFile(t, m, func(ctx context.Context, conn *sql.Conn) ([]store.LogEntry, error) {
		return store.LogRows(ctx, conn, 1000)
	})
}

func rowsFor(rows []store.LogEntry, verb, op string) []store.LogEntry {
	var out []store.LogEntry
	for _, r := range rows {
		if r.Verb == verb && r.Op == op {
			out = append(out, r)
		}
	}
	return out
}

func hasNote(t *testing.T, m machine, path string) bool {
	t.Helper()
	return inFile(t, m, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		_, err := store.NoteByPath(ctx, conn, path)
		if obs.CodeOf(err) == obs.NotFound {
			return false, nil
		}
		return err == nil, err
	})
}

func wantCode(t *testing.T, a answer.Answer, code obs.Code) {
	t.Helper()
	if a.Code() != code {
		t.Fatalf("want %s, got:\n%s", code, a.Render())
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
