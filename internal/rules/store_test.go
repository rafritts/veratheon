package rules

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func open(t *testing.T) *sql.Conn {
	t.Helper()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(); db.Close() })
	if _, err := store.Prepare(context.Background(), conn, false); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestRulesAndDeclarationsAreStored(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if err := store.InsertPrincipal(ctx, conn, store.Principal{ID: "lib", Name: "librarian-bot", Kind: store.KindBot, Rank: store.RankLibrarian, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	r := rule(0, reports, Headings, Params{Headings: []string{"Sources"}})
	r.MadeBy, r.MadeAt = "lib", now
	saved, err := Insert(ctx, conn, r)
	if err != nil || saved.ID == 0 {
		t.Fatalf("%+v %v", saved, err)
	}
	if _, err := Insert(ctx, conn, Rule{On: On{OnFolder, "no-slash"}, Kind: Title, Statement: "x", MadeAt: now}); err == nil {
		t.Fatal("a folder Rule names a folder")
	}
	list, err := InForce(ctx, conn)
	if err != nil || len(list) != 1 || list[0].Params.Headings[0] != "Sources" || list[0].MadeBy != "lib" || !list[0].MadeAt.Equal(now) {
		t.Fatalf("%+v %v", list, err)
	}

	id, err := Declare(ctx, conn, Declaration{RuleID: saved.ID, PrincipalID: "lib", At: now, Reason: "draft", ItemKind: "note", ItemID: 7, Item: "finance/reports/a", Version: 2, Verb: "note", Op: "write", Wrong: "w"})
	if err != nil || id == 0 {
		t.Fatal(err)
	}
	if _, err := Declare(ctx, conn, Declaration{RuleID: saved.ID, PrincipalID: "lib", At: now, ItemKind: "note", Item: "x", Verb: "note", Op: "write"}); err == nil {
		t.Fatal("a declaration has a reason")
	}
	ds, err := Declarations(ctx, conn, 10)
	if err != nil || len(ds) != 1 || ds[0].Reason != "draft" || ds[0].Version != 2 {
		t.Fatalf("%+v %v", ds, err)
	}

	if err := Remove(ctx, conn, saved.ID, "lib", now); err != nil {
		t.Fatal(err)
	}
	if err := Remove(ctx, conn, saved.ID, "lib", now); obs.CodeOf(err) != obs.NotFound {
		t.Fatalf("removed twice: %v", err)
	}
	if list, _ := InForce(ctx, conn); len(list) != 0 {
		t.Fatal("a removed Rule is not in force")
	}
	if got, err := ByID(ctx, conn, saved.ID); err != nil || got.InForce() || got.RemovedBy != "lib" {
		t.Fatalf("a removed Rule can still be read: %+v %v", got, err)
	}
	if _, err := ByID(ctx, conn, 99); obs.CodeOf(err) != obs.NotFound {
		t.Fatal(err)
	}
	areas, err := Areas(ctx, conn)
	if err != nil || len(areas) != 5 {
		t.Fatalf("seeded areas: %+v %v", areas, err)
	}
}
