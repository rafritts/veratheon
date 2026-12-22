package store

import (
	"context"
	"testing"
	"time"
)

func TestRoster(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)

	if _, found, err := HolderOfRank(ctx, conn, RankChiefOfStaff); err != nil || found {
		t.Fatalf("empty file has a Chief of Staff: %v %v", found, err)
	}
	cos := Principal{ID: "p_cos", Name: "chief", Kind: KindBot, Rank: RankChiefOfStaff, CreatedAt: now}
	guest := Principal{ID: "p_g", Name: "coder", Kind: KindGuest, Rank: RankNone, CreatedAt: now.Add(time.Second)}
	for _, p := range []Principal{cos, guest} {
		if err := InsertPrincipal(ctx, conn, p); err != nil {
			t.Fatal(err)
		}
	}
	if p, found, err := HolderOfRank(ctx, conn, RankChiefOfStaff); err != nil || !found || p.ID != "p_cos" {
		t.Fatalf("holder = %+v %v %v", p, found, err)
	}
	all, err := Principals(ctx, conn)
	if err != nil || len(all) != 2 || all[0].ID != "p_cos" {
		t.Fatalf("principals = %+v %v", all, err)
	}

	if _, found, _ := ActiveCredential(ctx, conn, "p_g"); found {
		t.Fatal("credential before one was issued")
	}
	_ = InsertCredential(ctx, conn, Credential{Hash: "old", PrincipalID: "p_g", CreatedAt: now})
	_ = ReplaceCredentials(ctx, conn, "p_g")
	_ = InsertCredential(ctx, conn, Credential{Hash: "new", PrincipalID: "p_g", CreatedAt: now.Add(time.Minute), LapsesAt: now.Add(time.Hour)})
	c, found, err := ActiveCredential(ctx, conn, "p_g")
	if err != nil || !found || c.Hash != "new" || c.LapsesAt.IsZero() {
		t.Fatalf("active = %+v %v %v", c, found, err)
	}

	if ok, _ := HasGroup(ctx, conn, GroupEveryone); !ok {
		t.Fatal("everyone missing")
	}
	if ok, _ := HasGroup(ctx, conn, "nobody"); ok {
		t.Fatal("phantom group")
	}

	for _, p := range []string{"library/a_b", "library/naming", "libraryx/no", "general/x"} {
		if _, err := InsertNote(ctx, conn, p, "T "+p, "body", "p_cos", now); err != nil {
			t.Fatal(err)
		}
	}
	notes, total, err := NotesUnder(ctx, conn, "library/", 1)
	if err != nil || total != 2 || len(notes) != 1 || notes[0].Path != "library/a_b" {
		t.Fatalf("notes = %+v total %d %v", notes, total, err)
	}
	if _, total, _ := NotesUnder(ctx, conn, "librar_/", 10); total != 0 {
		t.Fatalf("LIKE wildcard not escaped: %d", total)
	}
}
