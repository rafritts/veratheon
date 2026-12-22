package workspace

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/checkout"
	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/host"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

const wsID = "6f1c2b9e-1d2a-4b3c-8d4e-5f6a7b8c9d0e"

var signer = func() *identity.PATSigner {
	s, err := identity.NewPATSigner([]byte("a test signing secret of 32+ bytes"))
	if err != nil {
		panic(err)
	}
	return s
}()

// machine is one Fly machine: a checkout Manager with its own cache, and a
// Service over it.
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

// redeem stands in for enter op=request: it makes a principal and its PAT
// and returns a credential carrying the parsed PAT.
func (m machine) redeem(t *testing.T, name string, kind store.Kind, rank store.Rank, lapses time.Duration) Credential {
	t.Helper()
	var token string
	op := Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		tok, hash, err := signer.Issue(tx.WorkspaceID)
		if err != nil {
			return answer.Answer{}, err
		}
		id := store.NewID("p_")
		name, err := store.FreeName(ctx, tx.Conn, name)
		if err != nil {
			return answer.Answer{}, err
		}
		p := store.Principal{ID: id, Name: name, Kind: kind, Rank: rank, CreatedAt: tx.Now}
		if err := store.InsertPrincipal(ctx, tx.Conn, p); err != nil {
			return answer.Answer{}, err
		}
		c := store.Credential{Hash: hash, PrincipalID: id, CreatedAt: tx.Now}
		if lapses != 0 {
			c.LapsesAt = tx.Now.Add(lapses)
		}
		if err := store.InsertCredential(ctx, tx.Conn, c); err != nil {
			return answer.Answer{}, err
		}
		tx.Became(id)
		token = tok
		return answer.Answer{Body: "your PAT is " + tok}, nil
	}}
	a := m.svc.Do(context.Background(), req(Credential{Redeeming: true}, "enter", "request", ""), op)
	if a.Refused() {
		t.Fatalf("redeem: %s", a.Render())
	}
	return patCred(t, token)
}

func patCred(t *testing.T, token string) Credential {
	t.Helper()
	pat, err := signer.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	return Credential{PAT: &pat}
}

// writeNote files a note, needing write on its folder. runs counts how many
// times the op ran.
func writeNote(path, body string, runs *int) Op {
	return Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		if runs != nil {
			*runs++
		}
		if err := tx.Allow(grants.Write, grants.Item(path)); err != nil {
			return answer.Answer{}, err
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
		if err := tx.Allow(grants.Read, grants.Item(path)); err != nil {
			return answer.Answer{}, err
		}
		n, err := store.NoteByPath(ctx, tx.Conn, path)
		if err != nil {
			return answer.Answer{}, err
		}
		tx.Count(obs.Counts{RowsReturned: 1})
		return answer.Answer{Body: n.Body}, nil
	}}
}

// inFile reads the file as the store has it, through m.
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
