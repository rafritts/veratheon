package record

import (
	"regexp"
	"strings"
	"testing"
)

// The pattern ops.events holds statement_shape to (veratheon-supabase,
// ops_schema migration).
var opsShape = regexp.MustCompile(`^([A-Z_]+|[tcv][0-9]+|\$?[0-9]+|[][ ,.;()*=<>!?+/|:%~^&@#{}-]|…)*$`)

func TestStatementShapeForEvents(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`select name, total from orders o join customers c on o.cid = c.id where c.name = 'Ann Smith' and total > 42.5`,
			`SELECT c1, c2 FROM t1 c3 JOIN t2 c4 ON c3.c5 = c4.c6 WHERE c4.c1 = ? AND c2 > ?`},
		{`INSERT INTO "secret table" (a, b) VALUES ('x', $p)`, `INSERT INTO t1 (c1, c2) VALUES (?, ?)`},
		{`select count(*) from invoices; delete from invoices where id = 7`, `SELECT COUNT (*) FROM t1; DELETE FROM t1 WHERE c1 = ?`},
		{`update people set note = 'ok' -- a comment with Ann
		  where id = x'ff'`, `UPDATE t1 SET c1 = ? WHERE c2 = ?`},
	} {
		got := StatementShape(c.in)
		if got != c.want {
			t.Errorf("shape of %q\n got %q\nwant %q", c.in, got, c.want)
		}
		if !opsShape.MatchString(got) {
			t.Errorf("shape %q does not fit ops.events", got)
		}
	}
}

func TestStatementShapeCarriesNothingWritten(t *testing.T) {
	marker := "zq9marker"
	sql := `create table ` + marker + `_t (` + marker + ` text); insert into ` + marker + `_t values ('` + marker +
		`', "` + marker + `", 99` + `); select ` + marker + `(` + marker + `) from [` + marker + `] /* ` + marker + ` */`
	got := StatementShape(sql + strings.Repeat(" union select 1", 400))
	if strings.Contains(strings.ToLower(got), marker) || !opsShape.MatchString(got) || len(got) > 2000 {
		t.Fatalf("shape leaks or does not fit: %q", got)
	}
}
