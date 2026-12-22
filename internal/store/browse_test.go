package store

import (
	"context"
	"testing"
	"time"
)

func TestBrowsingReads(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(InsertPrincipal(ctx, conn, Principal{ID: "b", Name: "bee", Kind: KindBot, Rank: RankWorking, CreatedAt: now}))
	must(InsertPrincipal(ctx, conn, Principal{ID: "a", Name: "ant", Kind: KindBot, Rank: RankWorking, CreatedAt: now}))
	must(InsertGroup(ctx, conn, "sales", "selling", now))
	must(AddMember(ctx, conn, "sales", "b", now))
	must(SetCustodian(ctx, conn, "folder", "sales/", "b", now))
	must(SetCustodian(ctx, conn, "table", "leads", "b", now))

	n, err := InsertNote(ctx, conn, "general/a", "A", "one\ntwo\n", "a", now)
	must(err)
	_, err = InsertNote(ctx, conn, "general_x/b", "", "", "a", now)
	must(err)
	_, err = InsertNote(ctx, conn, "general/sub/c", "", "x", "b", now)
	must(err)
	n.Body = "one\ntwo\nthree"
	n.Author = "b"
	_, err = UpdateNote(ctx, conn, n, 1, now.Add(time.Minute))
	must(err)

	under, err := NoteInfosUnder(ctx, conn, "general/")
	must(err)
	if len(under) != 2 || under[0].Path != "general/a" || under[1].Path != "general/sub/c" {
		t.Fatalf("a folder prefix is literal, _ included: %+v", under)
	}
	if a := under[0]; a.Version != 2 || a.Lines != 3 || a.Bytes != 13 || a.Author != "b" || a.Title != "A" {
		t.Fatalf("%+v", a)
	}
	all, err := NoteInfosUnder(ctx, conn, "")
	must(err)
	if len(all) != 3 {
		t.Fatalf("all notes: %d", len(all))
	}
	info, err := NoteInfoByPath(ctx, conn, "general_x/b")
	must(err)
	if info.Lines != 0 || info.Bytes != 0 {
		t.Fatalf("an empty note has no lines: %+v", info)
	}

	v1, err := NoteVersion(ctx, conn, n.ID, 1)
	must(err)
	if v1.Body != "one\ntwo\n" || v1.Author != "a" || !v1.CreatedAt.Equal(now) {
		t.Fatalf("%+v", v1)
	}
	if _, err := NoteVersion(ctx, conn, n.ID, 9); err == nil {
		t.Fatal("no version 9")
	}
	vs, err := NoteVersions(ctx, conn, n.ID, 0, 10)
	must(err)
	if len(vs) != 2 || vs[0].Lines != 2 || vs[1].Lines != 3 || vs[1].Author != "b" {
		t.Fatalf("%+v", vs)
	}
	if vs, _ := NoteVersions(ctx, conn, n.ID, 1, 10); len(vs) != 1 || vs[0].Version != 2 {
		t.Fatalf("after 1: %+v", vs)
	}

	gs, err := Groups(ctx, conn)
	must(err)
	if len(gs) != 2 || gs[0].Name != "everyone" || !gs[0].Builtin || gs[1].Name != "sales" {
		t.Fatalf("%+v", gs)
	}
	members, err := GroupMembers(ctx, conn, "sales")
	must(err)
	if len(members) != 1 || members[0] != "b" {
		t.Fatalf("%v", members)
	}
	held, err := CustodyHeldBy(ctx, conn, "b")
	must(err)
	if len(held) != 2 || held[0].Kind != "folder" || held[1].Target != "leads" {
		t.Fatalf("%+v", held)
	}

	_, err = conn.ExecContext(ctx, `CREATE TABLE leads (id INTEGER PRIMARY KEY)`)
	must(err)
	for name, want := range map[string]bool{"leads": true, "v_notes": false, "sqlite_schema": false, "nope": false} {
		if got, err := TableExists(ctx, conn, name); err != nil || got != want {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}

	if _, ok, _ := LastCallBefore(ctx, conn, "a", now); ok {
		t.Fatal("no calls yet")
	}
	must(InsertLog(ctx, conn, LogEntry{ID: "l1", At: now, PrincipalID: "a", Verb: "note", Mode: ModeWrite, Outcome: "ok", Code: "ok"}))
	must(InsertLog(ctx, conn, LogEntry{ID: "l2", At: now.Add(time.Hour), PrincipalID: "a", Verb: "look", Mode: ModeRead, Outcome: "ok", Code: "ok"}))
	at, ok, err := LastCallBefore(ctx, conn, "a", now.Add(time.Minute))
	if err != nil || !ok || !at.Equal(now) {
		t.Fatalf("%v %v %v", at, ok, err)
	}
}
