package workspace

import (
	"context"
	"database/sql"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// The caller seam for Veratheon's own callers: the developer reads and
// leaves nothing; support reads leave nothing, its changes need a why and
// record veratheon-support once; neither counts toward a plan's caps.
func TestDeveloperAndSupportCallers(t *testing.T) {
	ctx := context.Background()
	st := memstore.New()
	admitted := 0
	m := newMachine(t, st, Config{Admit: func(context.Context, *sql.Conn, string, store.Kind) error {
		admitted++
		return nil
	}})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	wantCode(t, m.svc.Do(ctx, req(bot, "note", "write", "general/a"), writeNote("general/a", "hello", nil)), obs.OK)
	m.svc.Close(ctx) // writes the buffered rows, so the file is settled
	head := func() string {
		o, err := st.Head(ctx, storage.CurrentKey(wsID))
		if err != nil {
			t.Fatal(err)
		}
		return o.ETag
	}
	before, rowsBefore := head(), len(logRows(t, m))
	admittedBefore := admitted

	developer := Credential{Developer: true}
	support := Credential{Support: "0123456789abcdef"}
	for _, cred := range []Credential{developer, support} {
		a := m.svc.Do(ctx, req(cred, "note", "read", "general/a"), readNote("general/a"))
		if a.Code() != obs.OK || a.Body != "hello" {
			t.Fatalf("read as %+v: %s", cred, a.Render())
		}
		// A read the caller is refused leaves nothing either.
		wantCode(t, m.svc.Do(ctx, req(cred, "note", "read", "general/none"), readNote("general/none")), obs.NotFound)
	}
	wantCode(t, m.svc.Do(ctx, req(developer, "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.DeveloperReadOnly)
	wantCode(t, m.svc.Do(ctx, req(support, "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.WhyRequired)
	m.svc.Close(ctx)
	if head() != before || len(logRows(t, m)) != rowsBefore {
		t.Fatal("a developer or support read, or a refused change, wrote to the file")
	}

	// A support change with a why is made as veratheon-support, recorded
	// once, with the reason in the log.
	r := req(support, "note", "write", "general/b")
	r.Why = "ticket 42"
	wantCode(t, m.svc.Do(ctx, r, writeNote("general/b", "x", nil)), obs.OK)
	r.Target = "general/c"
	wantCode(t, m.svc.Do(ctx, r, writeNote("general/c", "y", nil)), obs.OK)
	people := inFile(t, m, func(ctx context.Context, conn *sql.Conn) ([]store.Principal, error) {
		return store.Principals(ctx, conn)
	})
	var staff []store.Principal
	for _, p := range people {
		if p.Kind == store.KindSupport {
			staff = append(staff, p)
		}
	}
	if len(staff) != 1 || staff[0].Name != store.SupportName || staff[0].Rank != store.RankHuman {
		t.Fatalf("support principals: %+v", staff)
	}
	rows := rowsFor(logRows(t, m), "note", "write")
	last := rows[0] // newest first
	if last.CallerKind != "support" || last.Why != "ticket 42" || last.PrincipalID != store.SupportName || last.Override {
		t.Fatalf("support log row: %+v", last)
	}
	if admitted != admittedBefore {
		t.Fatal("a plan's cap was consulted for Veratheon's own principal")
	}
	counts := inFile(t, m, func(ctx context.Context, conn *sql.Conn) (map[store.Kind]int, error) {
		return store.CountPrincipals(ctx, conn)
	})
	if counts[store.KindBot]+counts[store.KindGuest] != 1 || counts[store.KindHuman] != 0 {
		t.Fatalf("counts toward caps: %v", counts)
	}
}
