package workspace

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestCredentialsThatDoNotWork(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	evicted := m.redeem(t, "gone", store.KindBot, store.RankWorking, 0)
	lapsed := m.redeem(t, "visitor", store.KindGuest, store.RankNone, -time.Minute)

	err := m.mgr.Write(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		cr, err := store.CredentialByHash(ctx, conn, evicted.PAT.Hash)
		if err != nil {
			return err
		}
		return store.Evict(ctx, conn, cr.PrincipalID, time.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
	unknownToken, _, _ := signer.Issue(wsID)
	otherWS, _, _ := signer.Issue("00000000-0000-4000-8000-000000000000")

	cases := []struct {
		name string
		cred Credential
		want obs.Code
	}{
		{"unknown PAT", patCred(t, unknownToken), obs.BadCredential},
		{"PAT for another workspace", patCred(t, otherWS), obs.BadCredential},
		{"evicted principal", evicted, obs.Evicted},
		{"lapsed guest", lapsed, obs.Evicted},
		{"nothing at all", Credential{}, obs.NoCredential},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ran := false
			op := writeNote("general/"+c.name, "x", nil)
			inner := op.Run
			op.Run = func(ctx context.Context, tx *Tx) (answer.Answer, error) { ran = true; return inner(ctx, tx) }
			// The read goes first: its row is buffered, and the refused
			// write, which is logged in its own transaction, carries it.
			readOp := readNote("general/x")
			wantCode(t, m.svc.Do(context.Background(), req(c.cred, "note", "read", c.name), readOp), c.want)
			wantCode(t, m.svc.Do(context.Background(), req(c.cred, "note", "write", c.name), op), c.want)
			if ran {
				t.Fatal("the op must not run for a caller that cannot be established")
			}
			rows := logRows(t, m)
			n := 0
			for _, r := range rows {
				if r.Target == c.name && r.Code == string(c.want) && r.PrincipalID == "" {
					n++
				}
			}
			if n != 2 {
				t.Fatalf("both refusals are logged with no caller, got %d", n)
			}
		})
	}
	// The working bot is unaffected.
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/ok"), writeNote("general/ok", "x", nil)), obs.OK)
}

func TestAPATCannotBringAWorkspaceIntoBeing(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	token, _, _ := signer.Issue(wsID)
	got := m.svc.Do(context.Background(), req(patCred(t, token), "note", "write", "general/a"), writeNote("general/a", "x", nil))
	wantCode(t, got, obs.WorkspaceNotFound)
	if st.Count(memstore.OpPut) != 0 {
		t.Fatal("nothing may be uploaded")
	}
}

func TestAHumanFirstSeenOnAReadIsRecordedAtTheNextWrite(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{FlushAfter: time.Hour})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "home/writer/a"), writeNote("home/writer/a", "secret", nil)), obs.OK)

	human := Credential{HumanID: "supabase-user-1"}
	ctx, call := obs.Begin(context.Background(), "api", "")
	got := m.svc.Do(ctx, req(human, "note", "read", "home/writer/a"), readNote("home/writer/a"))
	if got.Refused() || got.Body != "secret" {
		t.Fatalf("a human reads anything:\n%s", got.Render())
	}
	if call.CallerKind != "human" || call.Rank != "human" {
		t.Fatalf("%+v", call)
	}
	recorded := func() bool {
		return inFile(t, m, func(ctx context.Context, conn *sql.Conn) (bool, error) {
			_, err := store.PrincipalByID(ctx, conn, "supabase-user-1")
			return err == nil, nil
		})
	}
	if recorded() {
		t.Fatal("a read records nothing in the file")
	}
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.OK)
	if !recorded() {
		t.Fatal("the next write records the human")
	}
	rows := rowsFor(logRows(t, m), "note", "read")
	// The human's own calls are not overrides: an override is a bot
	// acting by rank, and the human's calls would drown them.
	if len(rows) != 1 || rows[0].PrincipalID != "supabase-user-1" || rows[0].CallerKind != "human" || rows[0].Override || rows[0].Via != "human" {
		t.Fatalf("the human's read is attributed, not as an override: %+v", rows)
	}
}

func TestAHumanWritingIsRecordedThenAndThere(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	got := m.svc.Do(context.Background(), req(Credential{HumanID: "u1"}, "note", "write", "general/a"), writeNote("general/a", "x", nil))
	wantCode(t, got, obs.OK)
	p := inFile(t, m, func(ctx context.Context, conn *sql.Conn) (store.Principal, error) {
		return store.PrincipalByID(ctx, conn, "u1")
	})
	if p.Kind != store.KindHuman || p.Rank != store.RankHuman {
		t.Fatalf("%+v", p)
	}
}

func TestRedeemingIsOnlyForChanges(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	got := m.svc.Do(context.Background(), req(Credential{Redeeming: true}, "enter", "briefing", ""), readNote("x"))
	wantCode(t, got, obs.NoCredential)
}

func TestARedeemedPATIsNeverStoredInTheLog(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	r := req(Credential{Redeeming: true}, "enter", "request", "")
	r.RequestID = "first-contact"
	m.svc.Do(context.Background(), r, Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		return answer.Answer{Body: "vth_pat_secret"}, nil
	}})
	for _, row := range logRows(t, m) {
		if row.Answer != "" {
			t.Fatalf("a redeem answer was stored: %+v", row)
		}
	}
}
