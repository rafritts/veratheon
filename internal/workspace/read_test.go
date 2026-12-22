package workspace

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestReadRowsArriveWithTheNextWriteExactlyOnce(t *testing.T) {
	st := memstore.New()
	a, b := newMachine(t, st, Config{}), newMachine(t, st, Config{})
	bot := a.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	wantCode(t, a.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), writeNote("general/a", "x", nil)), obs.OK)

	for range 3 {
		if got := a.svc.Do(context.Background(), req(bot, "note", "read", "general/a"), readNote("general/a")); got.Refused() {
			t.Fatal(got.Render())
		}
	}
	if rows := rowsFor(logRows(t, a), "note", "read"); len(rows) != 0 {
		t.Fatalf("read rows wait for a write: %d", len(rows))
	}

	// Machine b writes between a's build and a's upload, twice, so a's write
	// is refused and redone, carrying the read rows each time.
	var slipped atomic.Int32
	var busy atomic.Bool
	st.OnCall(func(c memstore.Call) {
		if c.Op != memstore.OpPut || c.After || c.Key != storage.CurrentKey(wsID) || slipped.Load() >= 2 {
			return
		}
		if !busy.CompareAndSwap(false, true) {
			return
		}
		defer busy.Store(false)
		n := slipped.Add(1)
		path := "general/other" + string(rune('0'+n))
		if got := b.svc.Do(context.Background(), req(bot, "note", "write", path), writeNote(path, "x", nil)); got.Refused() {
			t.Errorf("other machine: %s", got.Render())
		}
	})
	runs := 0
	got := a.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "x", &runs))
	st.OnCall(nil)
	wantCode(t, got, obs.OK)
	if slipped.Load() != 2 || runs != 3 {
		t.Fatalf("want 2 refused uploads and 3 runs, got %d and %d", slipped.Load(), runs)
	}
	if rows := rowsFor(logRows(t, a), "note", "read"); len(rows) != 3 {
		t.Fatalf("want exactly 3 read rows, got %d", len(rows))
	}
	// Acknowledged rows have left the buffer: the next write carries none.
	wantCode(t, a.svc.Do(context.Background(), req(bot, "note", "write", "general/c"), writeNote("general/c", "x", nil)), obs.OK)
	if rows := rowsFor(logRows(t, a), "note", "read"); len(rows) != 3 {
		t.Fatalf("read rows carried again: %d", len(rows))
	}
	if n := len(a.svc.buf.snapshot(wsID)); n != 0 {
		t.Fatalf("buffer still holds %d rows", n)
	}
}

func TestReadRowsSurviveAFailedWrite(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), writeNote("general/a", "x", nil)), obs.OK)
	m.svc.Do(context.Background(), req(bot, "note", "read", "general/a"), readNote("general/a"))

	st.Fail(memstore.OpPut, 1, obs.StoreUnreachable)
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.StoreUnreachable)
	if n := len(m.svc.buf.snapshot(wsID)); n != 1 {
		t.Fatalf("a row leaves the buffer only with an acknowledged write; %d left", n)
	}
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/b"), writeNote("general/b", "x", nil)), obs.OK)
	if rows := rowsFor(logRows(t, m), "note", "read"); len(rows) != 1 {
		t.Fatalf("want 1 read row, got %d", len(rows))
	}
}

// FlushAfter is also the deadline of the flush's own write, which uploads
// the whole file: under -race that takes far longer than a few tens of
// milliseconds, so the window is long enough for one write to finish.
func TestReadRowsAreFlushedOnATimer(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{FlushAfter: time.Second, FlushTick: 5 * time.Millisecond})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), writeNote("general/a", "x", nil)), obs.OK)
	got := m.svc.Do(context.Background(), req(bot, "note", "read", "general/a"), readNote("general/a"))
	if got.Refused() {
		t.Fatal(got.Render())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows := rowsFor(logRows(t, m), "note", "read")
		if len(rows) == 1 {
			if rows[0].RowsReturned != 1 || rows[0].Mode != store.ModeRead {
				t.Fatalf("%+v", rows[0])
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the read row was never flushed (%d rows)", len(rows))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCloseFlushesWhatIsBuffered(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{FlushAfter: time.Hour})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	wantCode(t, m.svc.Do(context.Background(), req(bot, "note", "write", "general/a"), writeNote("general/a", "x", nil)), obs.OK)
	m.svc.Do(context.Background(), req(bot, "note", "read", "general/a"), readNote("general/a"))
	m.svc.Close(context.Background())
	if rows := rowsFor(logRows(t, m), "note", "read"); len(rows) != 1 {
		t.Fatalf("Close must write buffered rows, got %d", len(rows))
	}
}

// A refused read waits on no upload: its row is buffered like any read's
// and reaches the log with the next write.
func TestRefusedReadsAreBufferedLikeAnyRead(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{FlushAfter: time.Hour})
	owner := m.redeem(t, "owner", store.KindBot, store.RankWorking, 0)
	guest := m.redeem(t, "coder", store.KindGuest, store.RankNone, 0)
	wantCode(t, m.svc.Do(context.Background(), req(owner, "note", "write", "home/owner/a"), writeNote("home/owner/a", "x", nil)), obs.OK)

	puts := st.Count(memstore.OpPut)
	const n = 5
	for range n {
		wantCode(t, m.svc.Do(context.Background(), req(guest, "note", "read", "home/owner/a"), readNote("home/owner/a")), obs.NoReadGrant)
	}
	if got := st.Count(memstore.OpPut); got != puts {
		t.Fatalf("%d refused reads made %d uploads; they must make none", n, got-puts)
	}
	if rows := rowsFor(logRows(t, m), "note", "read"); len(rows) != 0 {
		t.Fatalf("refused read rows wait for a write: %+v", rows)
	}

	wantCode(t, m.svc.Do(context.Background(), req(owner, "note", "write", "home/owner/b"), writeNote("home/owner/b", "x", nil)), obs.OK)
	rows := rowsFor(logRows(t, m), "note", "read")
	if len(rows) != n {
		t.Fatalf("every refused read reaches the log with the next write: %+v", rows)
	}
	for _, r := range rows {
		if r.Outcome != "refused" || r.Missing != "read on home/owner/" {
			t.Fatalf("%+v", r)
		}
	}
}

func TestAReadPanicIsARefusal(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	got := m.svc.Do(context.Background(), req(bot, "look", "", ""), Op{Run: func(context.Context, *Tx) (answer.Answer, error) {
		panic("bug in a read")
	}})
	wantCode(t, got, obs.Internal)
}

func TestAReadCannotWrite(t *testing.T) {
	st := memstore.New()
	m := newMachine(t, st, Config{})
	bot := m.redeem(t, "writer", store.KindBot, store.RankWorking, 0)
	got := m.svc.Do(context.Background(), req(bot, "note", "sneak", ""), Op{Run: func(ctx context.Context, tx *Tx) (answer.Answer, error) {
		if !tx.ReadOnly {
			t.Error("a read is marked read-only")
		}
		_, err := store.InsertNote(ctx, tx.Conn, "general/x", "", "x", tx.Caller.ID, tx.Now)
		return answer.Answer{}, err
	}})
	if !got.Refused() || hasNote(t, m, "general/x") {
		t.Fatalf("a read connection must refuse a change:\n%s", got.Render())
	}
}

func TestAReadOfAWorkspaceWithNoFile(t *testing.T) {
	m := newMachine(t, memstore.New(), Config{})
	got := m.svc.Do(context.Background(), req(Credential{HumanID: "u1"}, "look", "", ""), Op{Run: func(context.Context, *Tx) (answer.Answer, error) {
		return answer.Answer{Body: "x"}, nil
	}})
	wantCode(t, got, obs.WorkspaceNotFound)
}
