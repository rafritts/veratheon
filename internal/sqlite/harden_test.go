package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/obs"

	driver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestHardenAppliesLimitsAndPutsThemBack(t *testing.T) {
	ctx := context.Background()
	db, err := OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before, _ := driver.Limit(conn, sqlite3.SQLITE_LIMIT_SQL_LENGTH, -1)

	restore, err := Harden(ctx, conn, false)
	if err != nil {
		t.Fatal(err)
	}
	long := "SELECT '" + strings.Repeat("x", sqlLengthBytes) + "'"
	if _, err := conn.ExecContext(ctx, long); err == nil {
		t.Fatal("a statement over 2 MB ran")
	}
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ':memory:' AS other"); err == nil {
		t.Fatal("a database was attached")
	}
	var trusted int
	if err := conn.QueryRowContext(ctx, "PRAGMA trusted_schema").Scan(&trusted); err != nil || trusted != 0 {
		t.Fatalf("trusted_schema %d %v", trusted, err)
	}
	// Defensive mode, from the DSN: the schema cannot be made writable.
	if _, err := conn.ExecContext(ctx, "PRAGMA writable_schema = ON"); err == nil {
		var on int
		_ = conn.QueryRowContext(ctx, "PRAGMA writable_schema").Scan(&on)
		if on != 0 {
			t.Fatal("writable_schema turned on under defensive mode")
		}
	}

	restore()
	if got, _ := driver.Limit(conn, sqlite3.SQLITE_LIMIT_SQL_LENGTH, -1); got != before {
		t.Fatalf("statement length limit %d after restore, want %d", got, before)
	}
	if _, err := conn.ExecContext(ctx, long); err != nil {
		t.Fatalf("the service's own long statement fails after restore: %v", err)
	}
}

func openConn(t *testing.T) *sql.Conn {
	t.Helper()
	db, err := OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// Temporary storage is memory while hardened, so a sort or a recursive
// query is held by the heap limit and never fills the disk.
func TestHardenKeepsTemporaryStorageInMemory(t *testing.T) {
	ctx := context.Background()
	conn := openConn(t)
	if _, err := conn.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	restore, err := Harden(ctx, conn, false)
	if err != nil {
		t.Fatal(err)
	}
	var ts int
	if err := conn.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&ts); err != nil || ts != 2 {
		t.Fatalf("temp_store %d %v, want 2 (memory)", ts, err)
	}
	restore()
	if err := conn.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&ts); err != nil || ts != 0 {
		t.Fatalf("temp_store %d %v after restore, want 0", ts, err)
	}
}

// The statement limits hold between LimitStatement and its restore, and
// the service's own statements are free of them afterwards.
func TestLimitStatement(t *testing.T) {
	ctx := context.Background()
	conn := openConn(t)
	restore, err := LimitStatement(conn)
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	err = conn.QueryRowContext(ctx, "SELECT length(zeroblob(?))", limits.ValueBytes+1).Scan(&n)
	if !IsTooBig(err) {
		t.Fatalf("a value past the limit: %v", err)
	}
	if err := conn.QueryRowContext(ctx, "SELECT length(zeroblob(?))", limits.ValueBytes).Scan(&n); err != nil {
		t.Fatalf("a value at the limit: %v", err)
	}
	restore()
	if err := conn.QueryRowContext(ctx, "SELECT length(zeroblob(?))", 3*limits.ValueBytes).Scan(&n); err != nil {
		t.Fatalf("the service's own statement after restore: %v", err)
	}
}

// SQLite's heap is held to HeapBytes for the whole process: a
// statement asking for more fails with SQLITE_NOMEM and the process lives.
func TestTheHeapLimitHolds(t *testing.T) {
	ctx := context.Background()
	conn := openConn(t)
	if _, err := conn.ExecContext(ctx, "PRAGMA temp_store = MEMORY"); err != nil {
		t.Fatal(err)
	}
	HeapHighwater(true)
	var n int64
	err := conn.QueryRowContext(ctx, `WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c LIMIT 100)
		SELECT length(b) FROM (SELECT zeroblob(4000000) AS b FROM c ORDER BY random())`).Scan(&n)
	if !IsNoMem(err) {
		t.Fatalf("a 400 MB sort: %v", err)
	}
	if hw := HeapHighwater(false); hw > HeapBytes {
		t.Fatalf("SQLite held %d bytes, past its limit of %d", hw, HeapBytes)
	}
	if err := conn.QueryRowContext(ctx, "SELECT 1").Scan(&n); err != nil {
		t.Fatalf("the connection after: %v", err)
	}
}

// Calls running SQL take turns: past the pool's size a call waits, then is
// refused as rate_limited, in words, and runs once a turn is free.
func TestTurns(t *testing.T) {
	ctx := context.Background()
	var held []func()
	for range bulkTurns {
		r, err := takeTurn(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, r)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_, err := takeTurn(short, true)
	if obs.CodeOf(err) != obs.RateLimited {
		t.Fatalf("a call past the turns: %v", err)
	}
	var s interface{ Say() string }
	if !errors.As(err, &s) || !strings.Contains(s.Say(), "send the same call again") {
		t.Fatalf("the refusal does not say what to do: %v", err)
	}
	// Ordinary calls have their own pool.
	r, err := takeTurn(ctx, false)
	if err != nil {
		t.Fatalf("an ordinary call while the bulk turn is taken: %v", err)
	}
	r()
	for _, r := range held {
		r()
	}
	r, err = takeTurn(ctx, true)
	if err != nil {
		t.Fatalf("after the turn was given back: %v", err)
	}
	r()
}

// The bot's share of SQLite's memory finds the driver's connection state:
// if a driver upgrade moved it, a bot's statement could fill the arena.
func TestBotShareFindsTheConnection(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	found := false
	_ = conn.Raw(func(dc any) error { found = connTLS(dc) != nil; return nil })
	if !found {
		t.Fatal("the driver's connection state was not found")
	}
}

// A bot's statement stops at the bot's share of SQLite's memory, while
// the service's own statement on another connection still gets memory.
func TestABotStatementLeavesTheServiceItsShare(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	bot, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer bot.Close()
	svc, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	restore, err := Harden(ctx, bot, false)
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	unlimit, err := LimitStatement(bot)
	if err != nil {
		t.Fatal(err)
	}
	// 30 rows of 3 MB sorted: 90 MB, more than the bot's share.
	_, err = bot.ExecContext(ctx, `WITH RECURSIVE r(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM r WHERE i<30)
		SELECT count(*) FROM (SELECT randomblob(3000000) b FROM r ORDER BY b)`)
	unlimit()
	if err == nil {
		t.Fatal("a 90 MB sort ran within the bot's share")
	}
	if used, _ := heap.stats(); used > BotHeapBytes {
		t.Fatalf("SQLite holds %d bytes after the bot's statement, more than its share", used)
	}
	var n int
	if err := svc.QueryRowContext(ctx, `SELECT length(randomblob(8000000))`).Scan(&n); err != nil {
		t.Fatalf("the service's own statement failed: %v", err)
	}
}
