// Package sqlguard decides what SQL may do on a workspace file.
//
// SQLite calls an authorizer while it prepares a statement, once for each
// thing the statement would do. Guard is that authorizer. It blocks
// Veratheon's own tables and unsafe SQL features, and it records what the
// statement touched so the caller can be told, the audit trail can be
// written and a marked copy can be kept before a drop.
//
// Three properties matter more than any single rule:
//
//   - Fail closed. An action this file does not name is denied.
//   - Veratheon's own tables (v_…) cannot be reached by SQL at all, whatever
//     a statement names its parts. They are reached only through verbs.
//   - Names decide nothing. SQLite reports the view, trigger or WITH
//     expression an action belongs to, and the statement's author chooses
//     that name, so every action is judged by the table it touches.
//   - The guard is in force only between Begin and End. Outside that window
//     the service is running its own statements on the connection and
//     everything is allowed. User SQL must never run outside it.
package sqlguard

import (
	"context"
	"database/sql"
	"strings"
	"sync"

	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/sqlquote"

	wsqlite "github.com/rafritts/veratheon/internal/sqlite"

	"modernc.org/sqlite"
)

// Denial is why a statement was refused. Only the first is kept: it is the
// one the caller has to fix.
type Denial struct {
	Code   obs.Code // SQLNotAllowed or Internal
	Target string   // the table, view, function or pragma it concerns
	Reason string   // for SQLNotAllowed: a short phrase in plain terms
}

// Guard is the SQL authorizer on one connection.
type Guard struct {
	conn   *sql.Conn
	mu     sync.Mutex
	active bool
	seen   Effects
	denial *Denial
	// real is every table and view in the workspace when the statement
	// began, lower-cased. nil means it could not be read, and then nothing
	// is taken to be a statement's own name.
	real map[string]bool
	// indexTable is the table each index belongs to, lower-cased index name.
	indexTable map[string]string
	// closed refuses any read of the real catalogue for this statement.
	closed bool
	// unlimit puts back the connection's limits as they were before the
	// statement's own (sqlite.LimitStatement); unlimited is set when they
	// could not be applied, and then the statement is refused whole.
	unlimit   func()
	unlimited bool
}

// Install puts a guard on the connection. The guard allows everything until
// Begin is called. Call Remove when done with user SQL.
func Install(conn *sql.Conn) (*Guard, error) {
	g := &Guard{conn: conn}
	err := conn.Raw(func(driverConn any) error {
		r, ok := driverConn.(sqlite.AuthorizerRegisterer)
		if !ok {
			return obs.E(obs.Internal, "driver has no authorizer", nil)
		}
		return r.RegisterAuthorizer(g.authorize)
	})
	if err != nil {
		return nil, obs.E(obs.Internal, "install authorizer", err)
	}
	return g, nil
}

// Remove takes the authorizer off the connection.
func Remove(conn *sql.Conn) error {
	err := conn.Raw(func(driverConn any) error {
		if r, ok := driverConn.(sqlite.AuthorizerRegisterer); ok {
			return r.RegisterAuthorizer(nil)
		}
		return nil
	})
	if err != nil {
		return obs.E(obs.Internal, "remove authorizer", err)
	}
	return nil
}

// Begin puts the guard in force, with the limits on what one statement
// may build, and clears what it recorded. Call it immediately before
// preparing a bot's statement, once per statement: what one statement was
// allowed to do must not carry over to the next.
func (g *Guard) Begin() {
	real, indexTable := g.catalogue()
	unlimit, err := wsqlite.LimitStatement(g.conn)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.unlimit != nil {
		g.unlimit()
	}
	g.unlimit, g.unlimited = unlimit, err != nil
	g.active = true
	g.seen = Effects{}
	g.denial = nil
	g.real = real
	g.indexTable = indexTable
	g.closed = false
}

// CloseCatalogue refuses reads of SQLite's catalogue until End. Call it
// after Begin for a statement that only reads: its caller has put the
// catalogue the bot may see in place of the name, so a read reaching the
// real one spells it some way that was not replaced.
func (g *Guard) CloseCatalogue() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
}

// catalogue reads the names of the workspace's tables and views, and which
// table each index belongs to. It runs before the guard is in force, as one
// of the service's own statements. If it fails, both results are nil.
func (g *Guard) catalogue() (real map[string]bool, indexTable map[string]string) {
	rows, err := g.conn.QueryContext(context.Background(), `SELECT type, lower(name), tbl_name FROM sqlite_master WHERE type IN ('table', 'view', 'index')`)
	if err != nil {
		return nil, nil
	}
	defer rows.Close()
	real, indexTable = map[string]bool{}, map[string]string{}
	for rows.Next() {
		var kind, name, table string
		if rows.Scan(&kind, &name, &table) != nil {
			return nil, nil
		}
		if kind == "index" {
			indexTable[name] = table
		} else {
			real[name] = true
		}
	}
	if rows.Err() != nil {
		return nil, nil
	}
	return real, indexTable
}

// CheckView reports whether the named view only reads tables reachable with
// SQL. SQLite does not look inside a view when it is created, only when it
// is used, so a view over a table nobody may reach (one of Veratheon's own)
// would otherwise be stored. Call it straight after a statement that created
// a view, and refuse the statement if it returns a denial.
func (g *Guard) CheckView(ctx context.Context, view string) *Denial {
	g.Begin()
	stmt, err := g.conn.PrepareContext(ctx, "SELECT * FROM "+sqlquote.Ident(view)+" LIMIT 0")
	if err == nil {
		// Preparing is lazy in database/sql: running it is what makes
		// SQLite compile the view's body under the guard.
		var rows *sql.Rows
		if rows, err = stmt.QueryContext(ctx); err == nil {
			rows.Close()
		}
		stmt.Close()
	}
	_, denial := g.End()
	if denial == nil && err != nil {
		// The view cannot be compiled: it is stored but broken. That is refused too.
		return &Denial{Code: obs.SQLNotAllowed, Target: view, Reason: "this view cannot be read as written"}
	}
	return denial
}

// End takes the guard out of force and returns what the statement touched
// and, if it was refused, why. Call it after the statement has finished
// running, not merely after it was prepared: SQLite may prepare it again.
func (g *Guard) End() (Effects, *Denial) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = false
	if g.unlimit != nil {
		g.unlimit()
		g.unlimit = nil
	}
	return g.seen, g.denial
}

func (g *Guard) deny(code obs.Code, target, reason string) sqlite.AuthorizerReturnCode {
	if g.denial == nil {
		g.denial = &Denial{Code: code, Target: target, Reason: reason}
	}
	return sqlite.AuthorizerDeny
}

func (g *Guard) notAllowed(target, reason string) sqlite.AuthorizerReturnCode {
	return g.deny(obs.SQLNotAllowed, target, reason)
}

// reserved reports whether a name belongs to Veratheon or to SQLite and so
// can never be created, changed or dropped by SQL.
func reserved(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, "v_") || strings.HasPrefix(n, "sqlite_") || strings.HasPrefix(n, "pragma_")
}

// builtIn reports whether a name is one of SQLite's own built-in tables:
// virtual tables that exist without being created and so are in no
// catalogue. They describe the file itself (page counts for every table,
// Veratheon's included) or the engine, and none is for a bot. A test checks
// this list against the modules the driver actually has.
func builtIn(name string) bool {
	switch strings.ToLower(name) {
	case "dbstat", "sqlite_dbpage", "sqlite_stmt", "bytecode", "tables_used",
		"fts5vocab", "fts3tokenize", "completion", "sqlite_memstat":
		return true
	}
	return false
}

// schemaTable reports whether the name is SQLite's catalogue of the main
// database. SQLite itself refuses to let SQL change it; reading it is
// judged by readCatalogue.
func schemaTable(name string) bool {
	n := strings.ToLower(name)
	return n == "sqlite_master" || n == "sqlite_schema"
}
