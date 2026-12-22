package workspace

import (
	"context"
	"database/sql"
	"strconv"
	"sync"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestAWriteIsVisibleFromTheOtherMachine(t *testing.T) {
	st := memstore.New()
	a, b := newMachine(t, st, Config{}), newMachine(t, st, Config{})
	bot := a.redeem(t, "writer", store.KindBot, store.RankWorking, 0)

	ctx, call := obs.Begin(context.Background(), "test", "")
	got := a.svc.Do(ctx, req(bot, "note", "write", "general/a"), writeNote("general/a", "hello", nil))
	wantCode(t, got, obs.OK)
	if call.Verb != "note" || call.CallerKind != "bot" || call.Rank != "working" || call.Workspace != wsID {
		t.Fatalf("the call record must be filled: %+v", call)
	}
	if _, n, _ := call.Snapshot(); n.RowsChanged != 1 {
		t.Fatalf("rows changed must reach the call once, got %d", n.RowsChanged)
	}

	read := b.svc.Do(context.Background(), req(bot, "note", "read", "general/a"), readNote("general/a"))
	if read.Refused() || read.Body != "hello" {
		t.Fatalf("other machine: %s", read.Render())
	}
	rows := rowsFor(logRows(t, a), "note", "write")
	if len(rows) != 1 || rows[0].RowsChanged != 1 || rows[0].Outcome != "ok" || rows[0].Target != "general/a" || rows[0].Mode != "write" {
		t.Fatalf("one v_log row for the write: %+v", rows)
	}
	if enter := rowsFor(logRows(t, a), "enter", "request"); len(enter) != 1 || enter[0].PrincipalID == "" || enter[0].Rank != "working" {
		t.Fatalf("a redeemed code is attributed to the principal it made: %+v", enter)
	}
}

func TestARefusalRollsBackButIsLogged(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)

	ops := map[string]Op{
		"rule": {Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
			if _, err := store.InsertNote(ctx, tx.Conn, "general/half", "", "x", tx.Caller.ID, tx.Now); err != nil {
				return answer.Answer{}, err
			}
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.RuleBroken, Why: "Anything filed here must cite its sources."}}, nil
		}},
		"error": {Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
			if _, err := store.InsertNote(ctx, tx.Conn, "general/half", "", "x", tx.Caller.ID, tx.Now); err != nil {
				return answer.Answer{}, err
			}
			return answer.Answer{}, obs.E(obs.Conflict, "changed under us", nil)
		}},
		"panic": {Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
			if _, err := store.InsertNote(ctx, tx.Conn, "general/half", "", "x", tx.Caller.ID, tx.Now); err != nil {
				return answer.Answer{}, err
			}
			panic("bug in a verb")
		}},
	}
	want := map[string]obs.Code{"rule": obs.RuleBroken, "error": obs.Conflict, "panic": obs.Internal}
	for name, op := range ops {
		got := m.svc.Do(context.Background(), req(bot, "note", name, "general/half"), op)
		wantCode(t, got, want[name])
		if hasNote(t, m, "general/half") {
			t.Fatalf("%s: a refused op must leave nothing behind", name)
		}
		rows := rowsFor(logRows(t, m), "note", name)
		if len(rows) != 1 || rows[0].Code != string(want[name]) || rows[0].RowsChanged != 0 {
			t.Fatalf("%s: a refusal is a write and is logged: %+v", name, rows)
		}
		if name == "rule" && rows[0].Missing != "Anything filed here must cite its sources." {
			t.Fatalf("the broken Rule is logged: %q", rows[0].Missing)
		}
	}
}

func TestAMissingGrantIsNamedLoggedAndAskable(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	guest := m.redeem(t, "coder", store.KindGuest, store.RankNone, 0)

	got := m.svc.Do(context.Background(), req(guest, "note", "write", "general/a"), writeNote("general/a", "x", nil))
	wantCode(t, got, obs.NoWriteGrant)
	text := got.Render()
	if !contains(text, "missing: write on general/") || !contains(text, `fix:     desk op=file ask="I need the Grant for write on general/" want="write on general/" why=…`) {
		t.Fatalf("a refusal names the Grant and the desk call that asks for it:\n%s", text)
	}
	rows := rowsFor(logRows(t, m), "note", "write")
	if len(rows) != 1 || rows[0].Missing != "write on general/" || rows[0].Outcome != "refused" || rows[0].CallerKind != "guest" {
		t.Fatalf("%+v", rows)
	}
	// Its own folder needs no Grant.
	wantCode(t, m.svc.Do(context.Background(), req(guest, "note", "write", "guests/coder/a"), writeNote("guests/coder/a", "x", nil)), obs.OK)
}

func TestAReplayReturnsTheStoredAnswerAndChangesNothing(t *testing.T) {
	st := memstore.New()
	a, b := newMachine(t, st, Config{}), newMachine(t, st, Config{})
	bot := a.redeem(t, "writer", store.KindBot, store.RankWorking, 0)

	r := req(bot, "note", "write", "general/a")
	r.RequestID = "retry-1"
	runs := 0
	first := a.svc.Do(context.Background(), r, writeNote("general/a", "x", &runs))
	wantCode(t, first, obs.OK)
	puts := st.Count(memstore.OpPut)

	for _, m := range []machine{a, b} {
		again := m.svc.Do(context.Background(), r, writeNote("general/a", "x", &runs))
		if again.Render() != first.Render() {
			t.Fatalf("a replay must be the same text:\n%s\n---\n%s", first.Render(), again.Render())
		}
	}
	if runs != 1 {
		t.Fatalf("the op ran %d times; a replay must not run it", runs)
	}
	if st.Count(memstore.OpPut) != puts {
		t.Fatal("a replay must upload nothing")
	}
	if rows := rowsFor(logRows(t, a), "note", "write"); len(rows) != 1 {
		t.Fatalf("a replay writes no row: %d", len(rows))
	}
}

func TestAReplayedRefusalIsTheSameRefusal(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	guest := m.redeem(t, "coder", store.KindGuest, store.RankNone, 0)
	r := req(guest, "note", "write", "general/a")
	r.RequestID = "r"
	first := m.svc.Do(context.Background(), r, writeNote("general/a", "x", nil))
	again := m.svc.Do(context.Background(), r, writeNote("general/a", "x", nil))
	if again.Render() != first.Render() || again.Code() != obs.NoWriteGrant {
		t.Fatalf("got:\n%s", again.Render())
	}
}

func TestAnotherCallerReusingARequestIDGetsItsOwnAnswer(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	one := m.redeem(t, "one", store.KindBot, store.RankWorking, 0)
	two := m.redeem(t, "two", store.KindBot, store.RankWorking, 0)

	r1 := req(one, "note", "write", "general/one")
	r1.RequestID = "same"
	r2 := req(two, "note", "write", "general/two")
	r2.RequestID = "same"
	a1 := m.svc.Do(context.Background(), r1, writeNote("general/one", "1", nil))
	a2 := m.svc.Do(context.Background(), r2, writeNote("general/two", "2", nil))
	if a1.Render() == a2.Render() || !contains(a2.Render(), "general/two") {
		t.Fatalf("caller two got someone else's answer:\n%s", a2.Render())
	}
	if !hasNote(t, m, "general/two") {
		t.Fatal("caller two's write must have run")
	}
}

func TestADryRunChangesAndUploadsNothing(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	puts := st.Count(memstore.OpPut)

	r := req(bot, "note", "write", "general/a")
	r.DryRun = true
	op := Op{Mutates: true, Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		if !tx.DryRun || tx.ReadOnly {
			t.Error("a dry run gets a writable connection and knows it is a dry run")
		}
		// It sees the true state and may even make the change to measure it.
		if _, err := store.InsertNote(ctx, tx.Conn, "general/a", "", "x", tx.Caller.ID, tx.Now); err != nil {
			return answer.Answer{}, err
		}
		return answer.Answer{Body: "would file general/a"}, nil
	}}
	got := m.svc.Do(context.Background(), r, op)
	if got.Refused() || got.Body != "would file general/a" {
		t.Fatalf("%s", got.Render())
	}
	if st.Count(memstore.OpPut) != puts {
		t.Fatal("a dry run must upload nothing")
	}
	if hasNote(t, m, "general/a") {
		t.Fatal("a dry run must change nothing")
	}
	// Its row waits like a read's and arrives with the next write.
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.OK)
	rows := logRows(t, m)
	n := 0
	for _, row := range rows {
		if row.Mode == store.ModeDryRun {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want one dry_run row, got %d", n)
	}
}

func TestATooNewFileIsRefused(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	// A newer service wrote this file.
	err := m.mgr.Write(context.Background(), wsID, func(ctx context.Context, conn *sql.Conn) error {
		return store.MetaSet(ctx, conn, store.MetaSchemaVersion, strconv.Itoa(store.Latest()+1))
	})
	if err != nil {
		t.Fatal(err)
	}
	got := m.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), writeNote("general/a", "x", nil))
	wantCode(t, got, obs.WorkspaceTooNew)
}

func TestConcurrentWritesAllLand(t *testing.T) {
	st := memstore.New()
	a, b := newMachine(t, st, Config{}), newMachine(t, st, Config{})
	bot := a.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	var wg sync.WaitGroup
	for i := range 12 {
		m := a
		if i%2 == 1 {
			m = b
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			path := "general/n" + strconv.Itoa(i)
			if got := m.svc.Do(context.Background(), req(bot, "note", "write", path), writeNote(path, "x", nil)); got.Refused() {
				t.Errorf("%s", got.Render())
			}
		}()
	}
	wg.Wait()
	if rows := rowsFor(logRows(t, a), "note", "write"); len(rows) != 12 {
		t.Fatalf("want 12 rows, got %d", len(rows))
	}
}
