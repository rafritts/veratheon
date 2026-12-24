package record

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/rafritts/veratheon/internal/sqlguard"
	"github.com/rafritts/veratheon/internal/sqlite"
)

// What record found wrong with internal/sqlguard while building on it,
// kept as regression tests of the guard as record uses it.

func guardConn(t *testing.T) *sql.Conn {
	t.Helper()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	for _, s := range []string{
		`CREATE TABLE fin_a (id INTEGER PRIMARY KEY, v TEXT)`,
		`CREATE TABLE v_principals (id TEXT PRIMARY KEY, name TEXT)`,
		`INSERT INTO v_principals VALUES ('tyrant', 'tyrant')`,
	} {
		if _, err := conn.ExecContext(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

func runGuarded(t *testing.T, conn *sql.Conn, q string) (*sqlguard.Denial, error) {
	t.Helper()
	g, err := sqlguard.Install(conn)
	if err != nil {
		t.Fatal(err)
	}
	g.Begin()
	rows, err := conn.QueryContext(context.Background(), q)
	if err == nil {
		for rows.Next() {
		}
		err = rows.Err()
		rows.Close()
	}
	_, d := g.End()
	return d, err
}

// 1. Security. SQLite reports reads inside a WITH expression on behalf of
// its name. That name must decide nothing: a WITH named v_… or named like
// a user table reaches nothing behind it, and the refusal names the real
// table.
func TestWithNamesDecideNothing(t *testing.T) {
	conn := guardConn(t)
	for q, table := range map[string]string{
		`WITH v_x AS (SELECT name FROM v_principals) SELECT * FROM v_x`:  "v_principals",
		`WITH fin_a AS (SELECT * FROM v_principals) SELECT * FROM fin_a`: "v_principals",
	} {
		d, err := runGuarded(t, conn, q)
		if d == nil || err == nil || d.Target != table {
			t.Errorf("%s: denial %+v, err %v; want a refusal on %s", q, d, err, table)
		}
	}
}

// 2. A WITH over workspace tables runs, however SQLite plans it.
func TestAWithOverReadableTablesRuns(t *testing.T) {
	conn := guardConn(t)
	for _, q := range []string{
		`WITH x AS (SELECT * FROM fin_a WHERE id > 0) SELECT v FROM x`,
		`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < 3) SELECT count(*) FROM n`,
		`SELECT count(*) FROM (WITH x AS (SELECT * FROM fin_a) SELECT * FROM x)`,
	} {
		if d, err := runGuarded(t, conn, q); d != nil || err != nil {
			t.Errorf("refused %s: %+v %v", q, d, err)
		}
	}
}

// 3. A table with a UNIQUE constraint or a key SQLite indexes separately
// can be created: the sqlite_autoindex_… SQLite makes for it is allowed.
func TestAUniqueConstraintCanBeCreated(t *testing.T) {
	conn := guardConn(t)
	for _, q := range []string{
		`CREATE TABLE fin_u (id INTEGER PRIMARY KEY, email TEXT UNIQUE)`,
		`CREATE TABLE fin_k (region TEXT, year INT, PRIMARY KEY (region, year))`,
		`CREATE TABLE fin_t (code TEXT PRIMARY KEY)`,
	} {
		if d, err := runGuarded(t, conn, q); d != nil || err != nil {
			t.Errorf("refused %s: %+v %v", q, d, err)
		}
	}
}

// 4. A table and a column can be renamed. The authorizer does not report
// the new name: record checks it after the statement (see checkRenames).
func TestRenameIsAllowed(t *testing.T) {
	conn := guardConn(t)
	for _, q := range []string{
		`ALTER TABLE fin_a RENAME COLUMN v TO w`,
		`ALTER TABLE fin_a RENAME TO fin_b`,
	} {
		if d, err := runGuarded(t, conn, q); d != nil || err != nil {
			t.Errorf("refused %s: %+v %v", q, d, err)
		}
	}
}

// 5. A column can be dropped.
func TestDropColumnIsAllowed(t *testing.T) {
	conn := guardConn(t)
	if d, err := runGuarded(t, conn, `ALTER TABLE fin_a DROP COLUMN v`); d != nil || err != nil {
		t.Errorf("refused: %+v %v", d, err)
	}
}
