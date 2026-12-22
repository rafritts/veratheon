package store

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// The rebuild of v_principals keeps every principal and every row that
// refers to one, inside a transaction with foreign keys on, as a checkout
// runs it.
func TestStaffMigrationKeepsPrincipalsAndWhatRefersToThem(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	at := -1
	for i, m := range all {
		if m.name == "0090_staff_principals.sql" {
			at = i
		}
	}
	if at < 1 {
		t.Fatal("no staff migration")
	}
	before := all[:at]
	for _, m := range before {
		if _, err := conn.ExecContext(ctx, m.sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := MetaSet(ctx, conn, MetaSchemaVersion, strconv.Itoa(before[len(before)-1].version)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := conn.ExecContext(ctx, `BEGIN`); err != nil {
		t.Fatal(err)
	}
	if err := InsertPrincipal(ctx, conn, Principal{ID: "b1", Name: "sales-bot", Kind: KindBot, Rank: RankWorking, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO v_credentials (hash, principal_id, created_at) VALUES ('h1', 'b1', ?)`, FormatTime(now)); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		t.Fatalf("commit after the rebuild: %v", err)
	}
	if n := count(t, conn, `SELECT count(*) FROM v_principals WHERE id = 'b1'`); n != 1 {
		t.Fatalf("principal lost")
	}
	if n := count(t, conn, `SELECT count(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("%d rows refer to no principal", n)
	}
	if n := count(t, conn, `SELECT count(*) FROM v_search_entries WHERE kind = 'bot' AND key = 'b1'`); n != 1 {
		t.Fatalf("the bot's search entry: %d", n)
	}
}

func TestStaffAreRecordedOnceUnderReservedNames(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := Prepare(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, k := range []Kind{KindSupport, KindService, KindSupport} {
		p, err := EnsureStaff(ctx, conn, k, now)
		if err != nil {
			t.Fatalf("ensure %s: %v", k, err)
		}
		if p.Rank != RankHuman || p.Kind != k || p.Kind.Agent() {
			t.Fatalf("staff %+v", p)
		}
	}
	if n := count(t, conn, `SELECT count(*) FROM v_principals`); n != 2 {
		t.Fatalf("%d principals, want 2", n)
	}
	if n := count(t, conn, `SELECT count(*) FROM v_search_entries WHERE kind = 'bot'`); n != 0 {
		t.Fatalf("staff are not search results")
	}
	for _, base := range []string{"veratheon-support", "Veratheon-Service"} {
		name, err := FreeName(ctx, conn, base)
		if err != nil || Reserved(name) {
			t.Fatalf("FreeName(%q) = %q, %v", base, name, err)
		}
	}
	if err := Evict(ctx, conn, SupportName, now); err == nil {
		t.Fatal("support was evicted")
	}
	if _, err := EnsureStaff(ctx, conn, KindHuman, now); err == nil {
		t.Fatal("a human was recorded as staff")
	}
}
