package store

import (
	"context"
	"testing"
	"time"
)

func TestTableRegistryFollowsTheTable(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	if err := InsertPrincipal(ctx, conn, Principal{ID: "b", Name: "bot", Kind: KindBot, Rank: RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := RegisterTable(ctx, conn, TableRecord{Name: "general_a", Area: "general", CreatedBy: "b", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := InsertGrant(ctx, conn, Grant{Group: GroupEveryone, Level: "read", OnKind: "table", Target: "general_a", MadeAt: now}); err != nil {
		t.Fatal(err)
	}
	if c, ok, _ := CustodyOfTable(ctx, conn, "general_a"); !ok || c.Custodian != "b" {
		t.Fatal("the creator is not the custodian")
	}
	holders, err := GrantHoldersOfTable(ctx, conn, "general_a")
	if err != nil || len(holders) != 1 || holders[0] != "group everyone" {
		t.Fatalf("holders %v %v", holders, err)
	}
	if err := RenameTable(ctx, conn, "general_a", "general_b", "general"); err != nil {
		t.Fatal(err)
	}
	if count(t, conn, `SELECT count(*) FROM v_tables WHERE name = 'general_b'`)+
		count(t, conn, `SELECT count(*) FROM v_custody WHERE target = 'general_b' AND custodian = 'b'`)+
		count(t, conn, `SELECT count(*) FROM v_grants WHERE on_kind = 'table' AND target = 'general_b'`) != 3 {
		t.Fatal("a rename did not carry the record, custody and Grant")
	}
	if err := SetTableDescription(ctx, conn, "general_b", "general", "leads", now); err != nil {
		t.Fatal(err)
	}
	if r, ok, _ := TableRecordByName(ctx, conn, "general_b"); !ok || r.Description != "leads" || r.CreatedBy != "b" {
		t.Fatalf("record %+v", r)
	}
	if err := ForgetTable(ctx, conn, "general_b"); err != nil {
		t.Fatal(err)
	}
	if count(t, conn, `SELECT count(*) FROM v_tables`)+count(t, conn, `SELECT count(*) FROM v_custody WHERE kind = 'table'`)+
		count(t, conn, `SELECT count(*) FROM v_grants WHERE on_kind = 'table'`) != 0 {
		t.Fatal("a dropped table left its records")
	}
}

func TestRowActivityAndConfirmations(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	rows := []RowChange{
		{Table: "t", Op: "insert", Key: `{"id":1}`, New: `{"id":1}`, PrincipalID: "a", RequestID: "r1", Stmt: 1, At: now},
		{Table: "t", Op: "update", Key: `{"id":1}`, Old: `{"id":1}`, New: `{"id":1}`, PrincipalID: "b", RequestID: "r2", Stmt: 1, At: now.Add(time.Minute)},
		{Table: "t", Op: "delete", Key: `{"id":2}`, Old: `{"id":2}`, PrincipalID: "b", RequestID: "r2", Stmt: 1, At: now.Add(time.Minute)},
	}
	if err := InsertRowChanges(ctx, conn, rows); err != nil {
		t.Fatal(err)
	}
	a, err := RowActivitySince(ctx, conn, "t", time.Time{})
	if err != nil || a.Calls != 2 || a.Rows != 3 || a.LastBy != "b" || a.LastRows != 2 || a.LastCallID != "r2" {
		t.Fatalf("activity %+v %v", a, err)
	}
	if a, _ := RowActivitySince(ctx, conn, "t", now); a.Rows != 2 {
		t.Fatalf("since: %+v", a)
	}
	if got, _ := RowChangesOfCall(ctx, conn, "b", "r2"); len(got) != 2 || got[1].Op != "delete" || got[1].New != "" {
		t.Fatalf("call rows %+v", got)
	}
	if c, _ := RecentChangers(ctx, conn, "t", "a", now); len(c) != 1 || c[0].PrincipalID != "b" || c[0].Rows != 2 {
		t.Fatalf("recent %+v", c)
	}
	used, err := SpendConfirmation(ctx, conn, "h", "a", now, 20*time.Minute)
	if err != nil || used {
		t.Fatalf("first spend: %v %v", used, err)
	}
	if used, _ := SpendConfirmation(ctx, conn, "h", "a", now, 20*time.Minute); !used {
		t.Fatal("a code spent twice")
	}
	if used, _ := SpendConfirmation(ctx, conn, "h2", "a", now.Add(time.Hour), 20*time.Minute); used {
		t.Fatal("a new code reported used")
	}
	if n := count(t, conn, `SELECT count(*) FROM v_confirmations`); n != 1 {
		t.Fatalf("lapsed confirmations kept: %d", n)
	}
}
