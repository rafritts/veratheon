package grants

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/sqlite"
	"github.com/rafritts/veratheon-tyrant/internal/store"
)

var now = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

// workspace builds a seeded file with a small organisation:
//
//	area finance  folder finance/  prefix fin_
//	group cs-reps (cs-bot)  read folder playbooks/, write table tickets
//	resume-bot  write folder resumes/ by name; custodian of finance/reports/
//	guest coder
func workspace(t *testing.T) *sql.Conn {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.OpenWork(filepath.Join(t.TempDir(), "w.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(); db.Close() })
	if _, err := store.Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []store.Principal{
		{ID: "cs", Name: "cs-bot", Kind: store.KindBot, Rank: store.RankWorking},
		{ID: "rb", Name: "resume-bot", Kind: store.KindBot, Rank: store.RankWorking},
		{ID: "lib", Name: "librarian", Kind: store.KindBot, Rank: store.RankLibrarian},
		{ID: "cos", Name: "chief", Kind: store.KindBot, Rank: store.RankChiefOfStaff},
		{ID: "g", Name: "coder", Kind: store.KindGuest, Rank: store.RankNone},
		{ID: "h", Name: "human", Kind: store.KindHuman, Rank: store.RankHuman},
	} {
		p.CreatedAt = now
		must(store.InsertPrincipal(ctx, conn, p))
	}
	must(store.InsertArea(ctx, conn, store.Area{Name: "finance", Purpose: "money", Folder: "finance/", TablePrefix: "fin_", CreatedAt: now}))
	must(store.InsertGroup(ctx, conn, "cs-reps", "support", now))
	must(store.AddMember(ctx, conn, "cs-reps", "cs", now))
	for _, g := range []store.Grant{
		{Group: "cs-reps", Level: "read", OnKind: "folder", Target: "playbooks/"},
		{Group: "cs-reps", Level: "write", OnKind: "table", Target: "tickets"},
		{PrincipalID: "rb", Level: "write", OnKind: "folder", Target: "resumes/"},
		{PrincipalID: "rb", Level: "read", OnKind: "area", Target: "finance"},
	} {
		g.MadeAt = now
		must(store.InsertGrant(ctx, conn, g))
	}
	must(store.SetCustodian(ctx, conn, "folder", "finance/reports/", "rb", now))
	must(store.SetCustodian(ctx, conn, "table", "tickets", "cs", now))
	return conn
}

func who(t *testing.T, conn *sql.Conn, id string) Who {
	t.Helper()
	p, err := store.PrincipalByID(context.Background(), conn, id)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := store.GroupsOf(context.Background(), conn, p)
	if err != nil {
		t.Fatal(err)
	}
	return Who{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: p.Rank, Groups: groups}
}

func TestDecide(t *testing.T) {
	conn := workspace(t)
	cases := []struct {
		name     string
		who      string
		level    Level
		target   Target
		allowed  bool
		override bool
		missing  string
	}{
		{"everyone writes in general", "cs", Write, Item("general/notes/a"), true, false, ""},
		{"everyone may not manage general", "cs", Manage, Item("general/a"), false, false, "manage on general/"},
		{"everyone may create tables under general's prefix", "cs", Write, Table("general_leads"), true, false, ""},
		{"a group's folder Grant covers below it", "cs", Read, Item("playbooks/returns/refunds"), true, false, ""},
		{"read does not give write", "cs", Write, Item("playbooks/a"), false, false, "write on playbooks/"},
		{"a table Grant", "cs", Write, Table("tickets"), true, false, ""},
		{"the custodian manages its table", "cs", Manage, Table("tickets"), true, false, ""},
		{"a table Grant is only that table", "cs", Read, Table("tickets_archive"), false, false, "read on table tickets_archive"},
		{"a Grant by name", "rb", Write, Folder("resumes"), true, false, ""},
		{"not someone else's Grant by name", "cs", Read, Item("resumes/a"), false, false, "read on resumes/"},
		{"an area Grant covers its folder", "rb", Read, Item("finance/q3"), true, false, ""},
		{"an area Grant covers its tables", "rb", Read, Table("fin_statements"), true, false, ""},
		{"an area Grant covers the area", "rb", Read, Area("finance"), true, false, ""},
		{"area read is not area write", "rb", Write, Area("finance"), false, false, "write on area finance"},
		{"custody of a folder gives manage below it", "rb", Manage, Item("finance/reports/q3"), true, false, ""},
		{"custody does not reach the folder above", "rb", Manage, Item("finance/q3"), false, false, "manage on finance/"},
		{"a bot writes its home folder", "cs", Write, Item("home/cs-bot/draft"), true, false, ""},
		{"a bot manages its home folder", "cs", Manage, Item("home/cs-bot/draft"), true, false, ""},
		{"a guest manages its folder", "g", Manage, Item("guests/coder/x"), true, false, ""},
		{"not another bot's home folder", "cs", Read, Item("home/resume-bot/draft"), false, false, "read on home/resume-bot/"},
		{"a guest writes its folder", "g", Write, Item("guests/coder/x"), true, false, ""},
		{"a guest writes its tables", "g", Write, Table("guest_coder_runs"), true, false, ""},
		{"a guest is not in everyone", "g", Write, Item("general/a"), false, false, "write on general/"},
		{"a guest reads Conventions", "g", Read, Item("library/how-grants-are-made"), true, false, ""},
		{"a working bot does not write Conventions", "cs", Write, Item("library/x"), false, false, "write on library/"},
		{"the librarian writes Conventions without override", "lib", Write, Item("library/x"), true, false, ""},
		{"the librarian goes anywhere, as an override", "lib", Manage, Table("tickets"), true, true, ""},
		{"the librarian inside a Grant is no override", "lib", Write, Item("general/a"), true, false, ""},
		{"the Chief of Staff overrides", "cos", Write, Item("resumes/a"), true, true, ""},
		{"the human overrides", "h", Manage, Area("finance"), true, true, ""},
		{"nothing at all", "cs", Read, Table("secret"), false, false, "read on table secret"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := Decide(context.Background(), conn, who(t, conn, c.who), c.level, c.target)
			if err != nil {
				t.Fatal(err)
			}
			if d.Allowed != c.allowed || d.Override != c.override || d.Missing != c.missing {
				t.Fatalf("got allowed=%v override=%v missing=%q via=%q", d.Allowed, d.Override, d.Missing, d.Via)
			}
		})
	}
}

func TestLevels(t *testing.T) {
	for _, s := range []string{"read", "write", "manage"} {
		l, ok := ParseLevel(s)
		if !ok || l.String() != s {
			t.Errorf("%s: %v %v", s, l, ok)
		}
	}
	if !(Read < Write && Write < Manage) {
		t.Fatal("each level includes the one before")
	}
	if _, ok := ParseLevel("admin"); ok {
		t.Fatal("unknown level")
	}
}
