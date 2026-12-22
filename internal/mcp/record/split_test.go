package record

import (
	"strings"
	"testing"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteComplete is SQLite's own sqlite3_complete.
func sqliteComplete(t *testing.T, s string) bool {
	tls := libc.NewTLS()
	defer tls.Close()
	cs, err := libc.CString(s)
	if err != nil {
		t.Fatal(err)
	}
	defer libc.Xfree(tls, cs)
	return sqlite3.Xsqlite3_complete(tls, cs) != 0
}

// ourComplete is the same question answered by split's state machine.
func ourComplete(s string) bool {
	state := uint8(0)
	for _, tk := range tokenize(s) {
		state = completeTrans[state][class(tk)]
	}
	return state == 1
}

var splitInputs = []string{
	`SELECT 1; SELECT 2;`,
	`SELECT 'a;b'; SELECT "c;d"; SELECT [e;f]; SELECT ` + "`g;h`" + `;`,
	`SELECT 'it''s; fine'; SELECT 2;`,
	"SELECT 1 -- a comment; with a semicolon\n; SELECT 2;",
	`SELECT 1 /* block; comment */; SELECT 2;`,
	`CREATE TRIGGER t AFTER INSERT ON x BEGIN SELECT 1; SELECT 2; END; SELECT 3;`,
	`CREATE TEMP TRIGGER t AFTER INSERT ON x BEGIN UPDATE y SET a = 'end;'; END; SELECT 3;`,
	`EXPLAIN CREATE TRIGGER t BEFORE DELETE ON x BEGIN DELETE FROM y; END;`,
	`CREATE TABLE trigger_log (end TEXT); SELECT end FROM trigger_log;`,
	`;;; SELECT 1;;`,
	`SELECT x'00;ff'; SELECT 1.5e3;`,
	`SELECT "unterminated; SELECT 2;`,
}

func TestSplitAgreesWithSQLite(t *testing.T) {
	for _, in := range splitInputs {
		for i := range in {
			if in[i] != ';' {
				continue
			}
			prefix := in[:i+1]
			if got, want := ourComplete(prefix), sqliteComplete(t, prefix); got != want {
				t.Errorf("%q: complete=%v, SQLite says %v", prefix, got, want)
			}
		}
	}
}

func TestSplit(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`SELECT 1`, []string{`SELECT 1`}},
		{`SELECT 1; SELECT 'a;b' ;`, []string{`SELECT 1`, `SELECT 'a;b'`}},
		{`;; SELECT 1;; ;`, []string{`SELECT 1`}},
		{"SELECT 1; -- just a comment", []string{`SELECT 1`}},
		{`CREATE TRIGGER t AFTER INSERT ON x BEGIN SELECT 1; END; SELECT 2`,
			[]string{`CREATE TRIGGER t AFTER INSERT ON x BEGIN SELECT 1; END`, `SELECT 2`}},
	}
	for _, c := range cases {
		var got []string
		for _, s := range split(c.in) {
			got = append(got, s.text)
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStatementShape(t *testing.T) {
	cases := []struct {
		sql       string
		main      string
		unbounded bool
	}{
		{`DELETE FROM t`, "DELETE", true},
		{`DELETE FROM t WHERE id = 1`, "DELETE", false},
		{`UPDATE t SET a = (SELECT b FROM u WHERE u.id = 1)`, "UPDATE", true},
		{`WITH x AS (SELECT 1 WHERE 1) DELETE FROM t`, "DELETE", true},
		{`WITH replace AS (SELECT 1), "b"(c) AS NOT MATERIALIZED (SELECT 2) UPDATE t SET a = 1 WHERE a IN (SELECT * FROM b)`, "UPDATE", false},
		{`INSERT INTO t SELECT * FROM (WITH q AS (SELECT 1) SELECT * FROM q)`, "INSERT", false},
		{`SELECT * FROM t`, "SELECT", false},
	}
	for _, c := range cases {
		st := newStatement(c.sql)
		m, _ := st.main()
		if m != c.main || st.unbounded() != c.unbounded {
			t.Errorf("%q: main %s unbounded %v", c.sql, m, st.unbounded())
		}
	}
}
