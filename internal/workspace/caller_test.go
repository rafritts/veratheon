package workspace

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/storage/memstore"
	"github.com/rafritts/veratheon/internal/store"
)

func TestCustomHumanFirstSeenOnAReadIsRecordedAtTheNextWrite(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{FlushAfter: time.Hour})
	wantCode(t, m.svc.Do(context.Background(), req(tyrantCred(), "note", "write", "general/a"), writeNote("general/a", "secret", nil)), obs.OK)

	human := Credential{Human: true, HumanID: "owner-1"}
	ctx, call := obs.Begin(context.Background(), "api", "")
	got := m.svc.Do(ctx, req(human, "note", "read", "general/a"), readNote("general/a"))
	if got.Refused() || got.Body != "secret" {
		t.Fatalf("human reads anything:\n%s", got.Render())
	}
	if call.CallerKind != "human" {
		t.Fatalf("%+v", call)
	}
	recorded := func() bool {
		return inFile(t, m, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			_, err := store.PrincipalByID(ctx, conn, "owner-1")
			return err == nil, nil
		})
	}
	if recorded() {
		t.Fatal("a read records nothing in the file")
	}
	wantCode(t, m.svc.Do(context.Background(), req(tyrantCred(), "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.OK)
	if !recorded() {
		t.Fatal("the next write records the human")
	}
	rows := rowsFor(logRows(t, m), "note", "read")
	if len(rows) != 1 || rows[0].PrincipalID != "owner-1" || rows[0].CallerKind != "human" {
		t.Fatalf("the human's read is attributed: %+v", rows)
	}
}

func TestAHumanWritingIsRecordedThenAndThere(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	got := m.svc.Do(context.Background(), req(Credential{Human: true, HumanID: "u1"}, "note", "write", "general/a"), writeNote("general/a", "x", nil))
	wantCode(t, got, obs.OK)
	p := inFile(t, m, func(ctx context.Context, conn *sql.Conn) (store.Principal, error) {
		return store.PrincipalByID(ctx, conn, "u1")
	})
	if p.Kind != store.KindHuman {
		t.Fatalf("%+v", p)
	}
}
