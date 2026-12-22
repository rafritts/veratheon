package grants

import (
	"context"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

// SQLAccess must decide every table exactly as Decide does: it is the same
// rule, answered from memory.
func TestSQLAccessAgreesWithDecide(t *testing.T) {
	conn := workspace(t)
	ctx := context.Background()
	if err := store.SetCustodian(ctx, conn, "folder", "finance/", "cs", now); err != nil {
		t.Fatal(err)
	}
	tables := []string{"tickets", "tickets_archive", "fin_statements", "general_leads", "guest_coder_runs", "guest_other_x", "secret"}
	for _, id := range []string{"cs", "rb", "lib", "cos", "g", "h"} {
		w := who(t, conn, id)
		a, err := ResolveSQL(ctx, conn, w)
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range tables {
			for _, level := range []Level{Read, Write, Manage} {
				d, err := Decide(ctx, conn, w, level, Table(table))
				if err != nil {
					t.Fatal(err)
				}
				got := map[Level]bool{Read: a.CanRead(table), Write: a.CanWrite(table), Manage: a.CanManage(table)}[level]
				if got != d.Allowed {
					t.Errorf("%s %s %s: SQLAccess %v, Decide %v", id, level, table, got, d.Allowed)
				}
				held, _ := a.Held(table)
				if held != d.Held {
					t.Errorf("%s %s: held %v, Decide %v", id, table, held, d.Held)
				}
			}
		}
	}
}

func TestSQLAccessCreate(t *testing.T) {
	conn := workspace(t)
	ctx := context.Background()
	if err := store.SetCustodian(ctx, conn, "folder", "finance/", "cs", now); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		who, table string
		ok         bool
	}{
		{"cs", "general_x", true},     // everyone has write on general
		{"cs", "fin_x", true},         // custodian of the finance folder
		{"rb", "fin_x", false},        // read on the area is not write
		{"rb", "ops_x", false},        // no area covers the name
		{"g", "guest_coder_x", true},  // a guest's own prefix
		{"g", "guest_other_x", false}, // not another guest's
		{"g", "general_x", false},     // a guest is not in everyone
		{"lib", "fin_x", true},        // rank, under an area's prefix
		{"lib", "anything", false},    // rank, but no area would hold it
		{"lib", "guest_coder_x", true},
	}
	for _, c := range cases {
		a, err := ResolveSQL(ctx, conn, who(t, conn, c.who))
		if err != nil {
			t.Fatal(err)
		}
		if got := a.CanCreate(c.table); got != c.ok {
			t.Errorf("%s creates %s: %v, want %v", c.who, c.table, got, c.ok)
		}
	}
	a, _ := ResolveSQL(ctx, conn, who(t, conn, "cs"))
	if p := a.CreatablePrefixes(); len(p) != 2 || p[0] != "fin_" || p[1] != "general_" {
		t.Fatalf("prefixes %v", p)
	}
	lib, _ := ResolveSQL(ctx, conn, who(t, conn, "lib"))
	if p := lib.CreatablePrefixes(); len(p) < 2 || p[len(p)-1] != "general_" {
		t.Fatalf("rank's prefixes %v: every area's, general_ last", p)
	}
	if ar, ok := a.AreaOf("fin_x"); !ok || ar.Name != "finance" {
		t.Fatalf("area of fin_x: %v %v", ar, ok)
	}
}

// A visitor of a public workspace reads every table and changes none.
func TestSQLAccessVisitor(t *testing.T) {
	conn := workspace(t)
	a, err := ResolveSQL(context.Background(), conn, Who{ID: "visitor", Name: "visitor", Kind: store.KindVisitor, Rank: store.RankNone})
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"tickets", "fin_statements", "guest_coder_runs", "secret"} {
		if !a.CanRead(table) || a.CanWrite(table) || a.CanManage(table) || a.CanCreate(table) {
			t.Errorf("%s: read %v write %v manage %v create %v", table, a.CanRead(table), a.CanWrite(table), a.CanManage(table), a.CanCreate(table))
		}
	}
	if a.CanMakeViews() || a.ByRank() {
		t.Error("a visitor makes views or holds rank")
	}
}
