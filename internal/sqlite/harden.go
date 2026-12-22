package sqlite

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/membudget"
	"github.com/rafritts/veratheon-tyrant/internal/obs"

	driver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Run-time limits for a connection running a bot's SQL (VERATHEON_APP.md
// section 6, "The limits").
const (
	// MaxStatementBytes is the longest statement text a bot may send.
	MaxStatementBytes = limits.StatementBytes
	// sqlLengthBytes is SQLite's own limit on the text it prepares while
	// hardened. The bot's text is held to MaxStatementBytes before it runs;
	// the service then wraps a statement (in a count, with the catalogue
	// the bot may see in place of its name), so SQLite's limit leaves room
	// for that, and a statement of the full length is not refused for it.
	sqlLengthBytes = 2 * MaxStatementBytes
	// botCacheKiB caps the page cache, SQLite's main use of memory per
	// connection.
	botCacheKiB = 16 << 10
)

// How many calls may run a bot's (or a human's) SQL at once on this
// machine, and how long a call waits for its turn. A bulk call (an export,
// a load, an SQL file, an undo, a recovery) holds its turn up to a minute,
// so it has a pool of one; ordinary calls share four, enough for one
// shared CPU. SQLite's arena bounds what they hold in SQLite together.
// What a turn holds in the Go heap is bounded by the call's own limits
// (rows kept for an answer, the longest row copied out, a change's rows
// go to disk), and a turn takes that much from the machine's budget
// (membudget) before it runs: TurnBytes and BulkBytes, measured with the largest rows
// and answers the limits allow.
const (
	callTurns = 4
	bulkTurns = 1
	callWait  = 2 * time.Second
	bulkWait  = 5 * time.Second
	TurnBytes = 36 << 20
	BulkBytes = 24 << 20
)

var (
	callPool = make(chan struct{}, callTurns)
	bulkPool = make(chan struct{}, bulkTurns)
)

// Harden takes a turn to run a bot's SQL on this machine, applies the
// per-connection settings for running it, and returns the function that
// puts the connection back as it was and gives the turn back. bulk is true
// for the calls allowed the long time limit. The connection may be shared
// with the service's own statements afterwards (a checkout runs a group of
// jobs on one connection), so everything set here is undone.
//
// The limits on what one statement may build (the longest value, the size
// of its program) are not here: they would also hold the service's own
// statements that run while the connection is hardened, such as writing a
// change's row history, whose values may be larger than any one of the
// bot's. sqlguard applies them around each of the bot's statements, with
// LimitStatement.
//
// Temporary storage is memory, so a sort, a recursive query or a
// temporary table is held by the heap limit instead of filling the
// machine's disk.
//
// Defensive mode is not here: the driver only sets it when a connection is
// opened, so OpenWork and OpenRead ask for it in the DSN.
//
// Not enforceable per connection: the plan's file size (max_page_count
// needs the plan, which this package does not know).
func Harden(ctx context.Context, conn *sql.Conn, bulk bool) (restore func(), err error) {
	release, err := takeTurn(ctx, bulk)
	if err != nil {
		return nil, err
	}
	type limit struct{ id, val, prev int }
	limits := []limit{
		{id: sqlite3.SQLITE_LIMIT_SQL_LENGTH, val: sqlLengthBytes},
		{id: sqlite3.SQLITE_LIMIT_ATTACHED, val: 0},
	}
	undo := []func(){release}
	restore = func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	for i := range limits {
		l := &limits[i]
		prev, err := driver.Limit(conn, l.id, l.val)
		if err != nil {
			restore()
			return nil, obs.E(obs.Internal, "set connection limit", err)
		}
		l.prev = prev
		undo = append(undo, func() { _, _ = driver.Limit(conn, l.id, l.prev) })
	}
	for _, p := range []struct{ name, val string }{
		{"trusted_schema", "OFF"},
		{"cache_size", "-" + strconv.Itoa(botCacheKiB)},
		{"temp_store", "MEMORY"},
	} {
		var prev string
		if err := conn.QueryRowContext(ctx, "PRAGMA "+p.name).Scan(&prev); err != nil {
			restore()
			return nil, obs.E(obs.Internal, "read connection setting", err)
		}
		if _, err := conn.ExecContext(ctx, "PRAGMA "+p.name+" = "+p.val); err != nil {
			restore()
			return nil, obs.E(obs.Internal, "apply connection setting", err)
		}
		name := p.name
		undo = append(undo, func() {
			// SQLite refuses to change temp_store inside a transaction once
			// the temporary database is open; it then stays memory, which
			// is only safer.
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA "+name+" = "+prev)
		})
	}
	return restore, nil
}

// takeTurn waits for a turn in the call's pool, at most the pool's wait
// and never past the call's own deadline.
func takeTurn(ctx context.Context, bulk bool) (release func(), err error) {
	pool, wait, turns, size := callPool, callWait, callTurns, int64(TurnBytes)
	if bulk {
		pool, wait, turns, size = bulkPool, bulkWait, bulkTurns, BulkBytes
	}
	began := time.Now()
	select {
	case pool <- struct{}{}:
	default:
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case pool <- struct{}{}:
		case <-t.C:
			return nil, obs.E(obs.RateLimited, "no turn free to run SQL on this machine", busySaid{bulk: bulk, turns: turns})
		case <-ctx.Done():
			return nil, obs.E(obs.RateLimited, "no turn free to run SQL on this machine", busySaid{bulk: bulk, turns: turns})
		}
	}
	give, err := membudget.Machine.Take(ctx, size, max(wait-time.Since(began), 0), "SQL turn")
	if err != nil {
		<-pool
		return nil, err
	}
	return func() {
		give()
		<-pool
	}, nil
}

type busySaid struct {
	bulk  bool
	turns int
}

func (b busySaid) Error() string { return "sql turns taken" }
func (b busySaid) Say() string {
	if b.bulk {
		return "Another export, load, SQL file, undo or recovery is running on this machine, and only " +
			strconv.Itoa(b.turns) + " runs at a time. Nothing was done; send the same call again in a few seconds."
	}
	return "This machine is already running " + strconv.Itoa(b.turns) +
		" SQL calls, the most it runs at once. Nothing was done; send the same call again in a few seconds."
}

// The limits on one statement of a bot's, set by LimitStatement around
// each one. Each is chosen, not left to chance; VERATHEON_APP.md section 6,
// "The limits", says why for each.
var statementLimits = []struct{ id, val int }{
	// The longest string or blob a statement may build or read, and the
	// longest row it may store. SQLite's default is 1 GB.
	{sqlite3.SQLITE_LIMIT_LENGTH, limits.ValueBytes},
	// The most instructions in one statement's program, so what a
	// statement compiles to is bounded however it is built. A 1 MB
	// statement inserting the most rows a statement can hold compiles to
	// well under a million. (SQLite itself refuses views and CTEs nested
	// deep enough to multiply a short statement.)
	{sqlite3.SQLITE_LIMIT_VDBE_OP, 2_000_000},
	// The rest are SQLite's defaults, set here so that a change to the
	// driver's defaults cannot change them unseen. Expression depth: a
	// generated OR of many terms is legitimately deep. Compound selects:
	// a VALUES list does not count against it. Columns: a table read
	// under a lower limit than it was made with could not be read at all.
	// Variables: the service binds a value per column for a load.
	{sqlite3.SQLITE_LIMIT_EXPR_DEPTH, 1000},
	{sqlite3.SQLITE_LIMIT_COMPOUND_SELECT, 500},
	{sqlite3.SQLITE_LIMIT_COLUMN, 2000},
	{sqlite3.SQLITE_LIMIT_VARIABLE_NUMBER, 32766},
	{sqlite3.SQLITE_LIMIT_FUNCTION_ARG, 127},
	{sqlite3.SQLITE_LIMIT_LIKE_PATTERN_LENGTH, 50000},
	{sqlite3.SQLITE_LIMIT_TRIGGER_DEPTH, 1000},
	// No helper threads for a sort: it would use memory and CPU outside
	// the statement's turn.
	{sqlite3.SQLITE_LIMIT_WORKER_THREADS, 0},
}

// LimitStatement applies the limits on what one bot statement may build,
// holds it to the bot's share of SQLite's memory (BotHeapBytes), and
// returns the function that puts the previous values back. Call it
// right before the statement is prepared and restore once its last row is
// read; the service's own statements in between run without them.
func LimitStatement(conn *sql.Conn) (restore func(), err error) {
	prev := make([]int, 0, len(statementLimits))
	unmark, err := markBot(conn)
	if err != nil {
		return nil, obs.E(obs.Internal, "mark a bot's statement", err)
	}
	restore = func() {
		for i := len(prev) - 1; i >= 0; i-- {
			_, _ = driver.Limit(conn, statementLimits[i].id, prev[i])
		}
		unmark()
	}
	for _, l := range statementLimits {
		p, err := driver.Limit(conn, l.id, l.val)
		if err != nil {
			restore()
			return nil, obs.E(obs.Internal, "set statement limit", err)
		}
		prev = append(prev, p)
	}
	return restore, nil
}
