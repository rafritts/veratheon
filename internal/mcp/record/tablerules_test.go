package record

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/store"
)

// rule attaches a Rule to a table.
func (e *env) rule(table string, k rules.Kind, p rules.Params) int64 {
	e.t.Helper()
	np, err := rules.Normalize(k, p)
	if err != nil {
		e.t.Fatal(err)
	}
	var id int64
	e.setupFn(func(ctx context.Context, conn *sql.Conn) error {
		r, err := rules.Insert(ctx, conn, rules.Rule{On: rules.On{Kind: rules.OnTable, Name: table}, Kind: k, Params: np,
			Statement: rules.DefaultStatement(k, np), MadeBy: store.HumanID, MadeAt: start})
		id = r.ID
		return err
	})
	return id
}

func f(v float64) *float64 { return &v }

func TestEveryTableRuleKindHoldsBreaksAndCanBeDeclared(t *testing.T) {
	cases := []struct {
		name  string
		kind  rules.Kind
		p     rules.Params
		good  string
		bad   string
		wrong string
	}{
		{"required", rules.Required, rules.Params{Columns: []string{"email"}},
			`INSERT INTO fin_t (id, email, stage, amount) VALUES (10, 'a@x.io', 'open', 5)`,
			`INSERT INTO fin_t (id, email) VALUES (10, '  '), (11, NULL)`, "2 rows would break it: id=10 (email empty), id=11 (email empty)."},
		{"one_of", rules.OneOf, rules.Params{Column: "stage", Values: []string{"open", "won"}},
			`UPDATE fin_t SET stage = 'won' WHERE id = 1`,
			`UPDATE fin_t SET stage = 'maybe' WHERE id = 1`, `1 row would break it: id=1 (stage is "maybe").`},
		{"matches", rules.Matches, rules.Params{Column: "email", Pattern: "*@*.*"},
			`UPDATE fin_t SET email = 'b@y.org' WHERE id = 1`,
			`UPDATE fin_t SET email = 'nobody' WHERE id = 1`, `id=1 (email is "nobody")`},
		{"range", rules.Range, rules.Params{Column: "amount", Min: f(0), Max: f(100)},
			`UPDATE fin_t SET amount = 100 WHERE id = 1`,
			`UPDATE fin_t SET amount = 101 WHERE id = 1; UPDATE fin_t SET amount = 'lots' WHERE id = 2`,
			`id=1 (amount is 101), id=2 (amount is "lots", not a number)`},
		{"unique", rules.Unique, rules.Params{Columns: []string{"email"}},
			`INSERT INTO fin_t (id, email) VALUES (10, 'new@x.io')`,
			`INSERT INTO fin_t (id, email) VALUES (10, 'a@x.io')`, "id=10 (another row has the same email)"},
		{"no_delete", rules.NoDelete, rules.Params{},
			`INSERT OR REPLACE INTO fin_t (id, email, stage, amount) VALUES (1, 'a@x.io', 'won', 1)`,
			`DELETE FROM fin_t WHERE id = 2`, "1 row would be removed: id=2."},
		{"max_rows", rules.MaxRows, rules.Params{Rows: 3},
			`INSERT INTO fin_t (id) VALUES (10)`,
			`INSERT INTO fin_t (id) VALUES (10), (11)`, "fin_t would hold 4 rows; the Rule allows at most 3."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.ok(e.sql(e.tyrant, `CREATE TABLE fin_t (id INTEGER PRIMARY KEY, email TEXT, stage TEXT, amount REAL);
				INSERT INTO fin_t VALUES (1, 'a@x.io', 'open', 1), (2, 'b@x.io', 'open', 2)`, "request_id", "c"))
			id := e.rule("fin_t", c.kind, c.p)
			before := e.dump()
			bad := e.sql(e.tyrant, c.bad, "request_id", "b")
			want(t, bad, obs.RuleBroken)
			has(t, bad, fmt.Sprintf("This would break Rule %d on table fin_t", id), c.wrong, "to satisfy:", `declare="<why this must break the Rule>"`)
			if e.dump() != before {
				t.Fatal("a refused write changed rows")
			}
			if c.name == "required" {
				golden(t, "rule_refusal", bad)
			}
			ok := e.ok(e.sql(e.tyrant, c.good, "request_id", "g"))
			has(t, ok, "Rules: 1 checked, ok on fin_t")
			e.ok(e.do(e.a, e.tyrant, "undo", verb.Args{"change": changeOf(t, ok), "request_id": "u"}))
			d := e.ok(e.sql(e.tyrant, c.bad, "request_id", "d", "declare", "the import is cleaned up next"))
			has(t, d, fmt.Sprintf("Rule %d on table fin_t broken on purpose; your reason is recorded", id), "declared (reason recorded)")
			if n := e.one(`SELECT count(*) FROM v_declarations WHERE rule_id = ? AND item_kind = 'table' AND item = 'fin_t' AND verb = 'record'`, id); n != 1 {
				t.Fatalf("%d declarations", n)
			}
		})
	}
}

func TestTableRulesApplyToLoadsUndoAndFiles(t *testing.T) {
	e := newEnv(t)
	b := e.withFiles()
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_t (id INTEGER PRIMARY KEY, email TEXT)`, "request_id", "c"))
	e.rule("fin_t", rules.Required, rules.Params{Columns: []string{"email"}})
	addr := e.ok(e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_t", "size": 20}))
	file := e.upload(b, addr, []byte("id,email\n1,a@x\n2,\n"))
	r := e.do(e.a, e.tyrant, "load", verb.Args{"table": "fin_t", "file": file, "request_id": "l"})
	want(t, r, obs.RuleBroken)
	has(t, r, "id=2 (email empty)", "record op=load table=fin_t file="+file)
	sqlAddr := e.ok(e.do(e.a, e.tyrant, "sql", verb.Args{"size": 40}))
	sqlFile := e.upload(b, sqlAddr, []byte("INSERT INTO fin_t VALUES (5, NULL);"))
	want(t, e.do(e.a, e.tyrant, "sql", verb.Args{"file": sqlFile, "request_id": "f"}), obs.RuleBroken)
	if n := e.one(`SELECT count(*) FROM fin_t`); n != 0 {
		t.Fatalf("%d rows", n)
	}
}

// Describe names the Rules on a table, and setting a description does not
// say a table cannot have Rules: describe once said "Rules cannot be
// attached to tables yet" of a table that had them.
func TestDescribeNamesTheTablesRules(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_t (id INTEGER PRIMARY KEY, stage TEXT)`, "request_id", "c"))
	id := e.rule("fin_t", rules.OneOf, rules.Params{Column: "stage", Values: []string{"open", "won"}})
	a := e.ok(e.do(e.a, e.tyrant, "describe", verb.Args{"table": "fin_t"}))
	has(t, a, fmt.Sprintf(`Rules: Rule %d (stage one of "open", "won"), checked on every change to its rows`, id))
	a = e.ok(e.do(e.a, e.tyrant, "describe", verb.Args{"table": "fin_t", "description": "deals"}))
	has(t, a, "Rules: none checked: a description changes no rows")
}

func TestTableRulesEnforcedWhenColumnCaseDiffers(t *testing.T) {
	e := newEnv(t)
	e.ok(e.sql(e.tyrant, `CREATE TABLE fin_t (ID INTEGER PRIMARY KEY, Email TEXT, Stage TEXT, Amount REAL);
		INSERT INTO fin_t VALUES (1, 'a@x.io', 'open', 5)`, "request_id", "c"))
	e.rule("fin_t", rules.OneOf, rules.Params{Column: "stage", Values: []string{"open", "won"}})
	e.rule("fin_t", rules.Unique, rules.Params{Columns: []string{"email"}})
	e.rule("fin_t", rules.Range, rules.Params{Column: "amount", Min: f(0), Max: f(10)})

	want(t, e.sql(e.tyrant, `UPDATE fin_t SET Stage = 'maybe' WHERE ID = 1`, "request_id", "b1"), obs.RuleBroken)
	want(t, e.sql(e.tyrant, `INSERT INTO fin_t VALUES (2, 'a@x.io', 'open', 5)`, "request_id", "b2"), obs.RuleBroken)
	want(t, e.sql(e.tyrant, `UPDATE fin_t SET Amount = 'NaN' WHERE ID = 1`, "request_id", "b3"), obs.RuleBroken)
	e.ok(e.sql(e.tyrant, `INSERT INTO fin_t VALUES (2, 'b@x.io', 'won', 8)`, "request_id", "ok"))
}
