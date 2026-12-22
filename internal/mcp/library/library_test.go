package library

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/storage/memstore"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// maxAnswer is the most text any library answer may be.
const maxAnswer = 4 << 10

type scene struct {
	*verbtest.World
	v                          verb.Verb
	codes                      *recorder
	lib, chief, ops, sales, gu workspace.Credential
}

// recorder stands in for Supabase's record of one-time codes; failNext
// makes the next RecordCode fail.
type recorder struct {
	hashes   map[string]string // code hash → workspace
	failNext bool
}

func (r *recorder) RecordCode(_ context.Context, hash, workspaceID string) (time.Time, error) {
	if r.failNext {
		r.failNext = false
		return time.Time{}, obs.E(obs.AccountsUnreachable, "supabase down in the test", nil)
	}
	if _, ok := r.hashes[hash]; ok {
		return time.Time{}, obs.E(obs.Conflict, "hash already recorded", nil)
	}
	r.hashes[hash] = workspaceID
	return time.Time{}, nil
}

func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	rec := &recorder{hashes: map[string]string{}}
	return &scene{
		World: w, codes: rec, v: New(Config{Codes: rec, MCPURL: "https://mcp.veratheon.test/mcp"}),
		chief: w.Redeem("chief", store.KindBot, store.RankChiefOfStaff),
		lib:   w.Redeem("keeper", store.KindBot, store.RankLibrarian),
		ops:   w.Redeem("ops-bot", store.KindBot, store.RankWorking),
		sales: w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		gu:    w.Redeem("coder", store.KindGuest, store.RankNone),
	}
}

func (s *scene) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.Do(s.A, cred, s.v, op, args)
	if n := len(a.Render()); n > maxAnswer {
		s.T.Errorf("library op=%s answered %d bytes, over %d", op, n, maxAnswer)
	}
	return a
}

func (s *scene) ok(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.do(cred, op, args)
	verbtest.Want(s.T, a, obs.OK)
	return a
}

func (s *scene) holds(name string, level grants.Level, t grants.Target) bool {
	s.T.Helper()
	return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (bool, error) {
		p, err := store.PrincipalByName(ctx, conn, name)
		if err != nil {
			return false, err
		}
		groups, err := store.GroupsOf(ctx, conn, p)
		if err != nil {
			return false, err
		}
		d, err := grants.Decide(ctx, conn, grants.Who{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: p.Rank, Groups: groups}, level, t)
		return d.Allowed && !d.Override, err
	})
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	got = verbtest.Scrub(got) + "\n"
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != got {
		t.Fatalf("%s drifted; run with -update if intended.\n--- got\n%s--- want\n%s", path, got, want)
	}
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

// The librarian builds an area, a group and a Grant; each change says who
// gains what and gives an undo that works; a dry run changes nothing.
func TestAreaGroupGrantAndUndo(t *testing.T) {
	s := newScene(t)
	a := s.ok(s.lib, "area", verb.Args{"name": "finance", "purpose": "Money in and out: statements and reports."})
	has(t, a.Render(), "folder finance/: free", "undo:       library op=area name=finance archive=true")
	s.ok(s.lib, "group", verb.Args{"name": "fin", "purpose": "Bots that keep the books."})
	join := s.ok(s.lib, "join", verb.Args{"who": "@ops-bot", "group": "fin"})
	has(t, join.Render(), "undo:       library op=leave who=@ops-bot group=fin")

	dry := s.ok(s.lib, "grant", verb.Args{"who": "@fin", "level": "write", "on": "area finance", "dry_run": true})
	golden(t, "grant_dry_run", dry.Render())
	if s.holds("ops-bot", grants.Write, grants.Folder("finance/")) {
		t.Fatal("a dry run made the Grant")
	}
	g := s.ok(s.lib, "grant", verb.Args{"who": "@fin", "level": "write", "on": "area finance"})
	golden(t, "grant", g.Render())
	if !s.holds("ops-bot", grants.Write, grants.Item("finance/q3")) || !s.holds("ops-bot", grants.Write, grants.Table("finance_ledger")) {
		t.Fatal("the area Grant does not reach its folder and prefix")
	}
	if s.holds("sales-bot", grants.Read, grants.Folder("finance/")) {
		t.Fatal("the Grant reached a bot outside the group")
	}
	// The undo it printed works.
	s.ok(s.lib, "revoke", verb.Args{"who": "@fin", "level": "write", "on": "area finance"})
	if s.holds("ops-bot", grants.Write, grants.Folder("finance/")) {
		t.Fatal("revoke left the Grant")
	}
	s.ok(s.lib, "leave", verb.Args{"who": "@ops-bot", "group": "fin"})
	s.ok(s.lib, "area", verb.Args{"name": "finance", "archive": true})
	s.ok(s.lib, "area", verb.Args{"name": "finance", "archive": false})
}

func TestRefusals(t *testing.T) {
	s := newScene(t)
	cases := []struct {
		name string
		op   string
		args verb.Args
		code obs.Code
		want string
	}{
		{"no Grant on library/", "grant", verb.Args{"who": "@ops-bot", "level": "write", "on": "library/"}, obs.BadRequest, ""},
		{"an unknown bot or group", "grant", verb.Args{"who": "@opsbot", "level": "read", "on": "general/"}, obs.NotFound, "closest: @ops-bot"},
		{"an unknown area", "grant", verb.Args{"who": "@ops-bot", "level": "read", "on": "area nowhere"}, obs.NotFound, "fix:     library op=view"},
		{"everyone stays", "group", verb.Args{"name": "everyone", "remove": true}, obs.BadRequest, "built in"},
		{"revoke names a Grant that exists", "revoke", verb.Args{"who": "@ops-bot", "level": "read", "on": "general/"}, obs.NotFound, "fix:     library op=view who=@ops-bot"},
		{"an area around a reserved folder", "area", verb.Args{"name": "home-stuff", "purpose": "x", "folder": "home/x/"}, obs.BadRequest, ""},
		{"the librarian is evicted from above", "evict", verb.Args{"who": "@keeper"}, obs.RankRequired, ""},
		{"nobody evicts themselves", "evict", verb.Args{"who": "@keeper"}, obs.RankRequired, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := s.do(s.lib, c.op, c.args)
			verbtest.Want(t, a, c.code)
			if c.want != "" {
				has(t, a.Render(), c.want)
			}
		})
	}
	// The Chief of Staff is pointed at staff op=evict for the librarian.
	a := s.do(s.chief, "evict", verb.Args{"who": "@keeper"})
	verbtest.Want(t, a, obs.RankRequired)
	has(t, a.Render(), "fix:     staff op=evict who=@keeper")
}

// Eviction removes the bot from its groups, removes its Grants by name and
// hands its custody to the librarian; its PAT stops; what it filed stays.
func TestEvict(t *testing.T) {
	s := newScene(t)
	s.ok(s.lib, "area", verb.Args{"name": "ops", "purpose": "Running things."})
	s.ok(s.lib, "group", verb.Args{"name": "crew", "purpose": "Operators."})
	s.ok(s.lib, "join", verb.Args{"who": "@ops-bot", "group": "crew"})
	s.ok(s.lib, "grant", verb.Args{"who": "@ops-bot", "level": "write", "on": "ops/"})
	s.ok(s.lib, "custody", verb.Args{"on": "ops/", "to": "@ops-bot"})
	s.Do(s.A, s.ops, note.Verb, "write", verb.Args{"path": "ops/runbook", "body": "x"})

	puts := s.Store.Count(memstore.OpPut)
	dry := s.ok(s.lib, "evict", verb.Args{"who": "@ops-bot", "dry_run": true})
	has(t, dry.Render(), "left 1 group (crew)", "1 Grant by name removed (write on ops/)")
	if s.Store.Count(memstore.OpPut) != puts {
		t.Fatal("a dry run of an eviction uploaded the file")
	}
	verbtest.Want(t, s.Do(s.A, s.ops, note.Verb, "read", verb.Args{"path": "ops/runbook"}), obs.OK)

	a := s.ok(s.lib, "evict", verb.Args{"who": "@ops-bot"})
	has(t, a.Render(), "custody of 1 thing (ops/) handed to you (the librarian)")
	verbtest.Want(t, s.Do(s.A, s.ops, note.Verb, "read", verb.Args{"path": "ops/runbook"}), obs.Evicted)
	type left struct{ groups, grants, custody int }
	got := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (left, error) {
		var l left
		for q, dst := range map[string]*int{
			`SELECT count(*) FROM v_group_members WHERE principal_id = 'p_ops-bot'`: &l.groups,
			`SELECT count(*) FROM v_grants WHERE principal_id = 'p_ops-bot'`:        &l.grants,
			`SELECT count(*) FROM v_custody WHERE custodian = 'p_ops-bot'`:          &l.custody,
		} {
			if err := conn.QueryRowContext(ctx, q).Scan(dst); err != nil {
				return l, err
			}
		}
		return l, nil
	})
	if got != (left{}) {
		t.Fatalf("eviction left %+v", got)
	}
	verbtest.Want(t, s.Do(s.A, s.lib, note.Verb, "read", verb.Args{"path": "ops/runbook"}), obs.OK)
}

func TestCodeRecordsWhatItMakes(t *testing.T) {
	s := newScene(t)
	s.ok(s.lib, "group", verb.Args{"name": "crew", "purpose": "Operators."})
	s.ok(s.lib, "join", verb.Args{"who": "@ops-bot", "group": "crew"})
	a := s.ok(s.lib, "code", verb.Args{"like": "@ops-bot", "grants": []any{"read on general/"}, "purpose": "Runs the night shift."})
	has(t, a.Render(), "Pass this message to the agent unchanged", `"op": "request"`, "groups crew", "Grants read on general/")
	codes := verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
		return store.LiveCodes(ctx, conn, store.RankWorking, s.Clock.Now())
	})
	if codes != 1 {
		t.Fatalf("%d codes recorded", codes)
	}
	verbtest.Want(t, s.do(s.lib, "code", verb.Args{"groups": []any{"nobody"}}), obs.NotFound)
	verbtest.Want(t, s.do(s.lib, "code", verb.Args{"for": "@ops-bot", "purpose": "x"}), obs.BadRequest)
}

// A code is recorded in Supabase before the answer that shows it is
// stored. When recording fails the bot is refused, and a retry with the
// same request id makes a code that works, never a replay of one Supabase
// does not know.
func TestCodeShownIsRecordedOrRefused(t *testing.T) {
	s := newScene(t)
	s.codes.failNext = true
	verbtest.Want(t, s.do(s.lib, "code", verb.Args{"request_id": "r-1"}), obs.AccountsUnreachable)
	if len(s.codes.hashes) != 0 {
		t.Fatalf("%d codes in Supabase after a failed recording", len(s.codes.hashes))
	}
	live := func() int {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
			return store.LiveCodes(ctx, conn, store.RankWorking, s.Clock.Now())
		})
	}
	if n := live(); n != 0 {
		t.Fatalf("the file kept %d codes from a refused call", n)
	}
	for range 2 { // the retry, then a replay of it
		a := s.ok(s.lib, "code", verb.Args{"request_id": "r-1"})
		var shown string
		if m := codeIn.FindStringSubmatch(a.Render()); m != nil {
			shown = m[1]
		}
		hash, err := identity.HashCode(shown)
		if err != nil {
			t.Fatalf("no code in the answer (%v):\n%s", err, a.Render())
		}
		if s.codes.hashes[hash] != verbtest.WorkspaceID {
			t.Fatalf("the code shown, %s, is not recorded in Supabase", shown)
		}
	}
	if n := live(); n != 1 || len(s.codes.hashes) != 1 {
		t.Fatalf("file has %d codes, Supabase %d; want 1 and 1", n, len(s.codes.hashes))
	}
	s.ok(s.lib, "code", verb.Args{"dry_run": true})
	if len(s.codes.hashes) != 1 {
		t.Fatal("a dry run recorded its code")
	}
}

var codeIn = regexp.MustCompile(`One-time code: (\S+)`)

func TestView(t *testing.T) {
	s := newScene(t)
	s.ok(s.lib, "area", verb.Args{"name": "finance", "purpose": "Money."})
	s.ok(s.lib, "group", verb.Args{"name": "fin", "purpose": "Books."})
	s.ok(s.lib, "join", verb.Args{"who": "@ops-bot", "group": "fin"})
	s.ok(s.lib, "grant", verb.Args{"who": "@fin", "level": "write", "on": "area finance"})
	s.ok(s.lib, "custody", verb.Args{"on": "finance/", "to": "@ops-bot"})
	golden(t, "view", s.ok(s.lib, "view", nil).Render())
	golden(t, "view_on", s.ok(s.lib, "view", verb.Args{"on": "finance/"}).Render())
	has(t, s.ok(s.lib, "describe", verb.Args{"who": "@ops-bot"}).Render(), "write on area finance, through group fin", "custodian of: finance/")
}

// A Grant to a group with no members says it waits for them, not that
// nobody gains anything, which read like a failure.
func TestGrantToAnEmptyGroup(t *testing.T) {
	s := newScene(t)
	s.ok(s.lib, "area", verb.Args{"name": "finance", "purpose": "Money."})
	s.ok(s.lib, "group", verb.Args{"name": "auditors", "purpose": "Bots that audit."})
	text := s.ok(s.lib, "grant", verb.Args{"who": "@auditors", "level": "read", "on": "area finance"}).Render()
	has(t, text, "the Grant is made and waits for members: group auditors is empty, so it will apply to whoever joins",
		"reaches: no bot yet: group auditors has no members; whoever joins it gains this Grant")
	if strings.Contains(text, "nobody gains anything") {
		t.Errorf("an empty group reads as a failure:\n%s", text)
	}
}

// Custody given to who already holds it is reported as no change and
// leaves no change of structure behind, not "librarian → librarian".
func TestCustodyToTheSameCustodian(t *testing.T) {
	s := newScene(t)
	structure := func() int {
		return verbtest.Read(s.World, func(ctx context.Context, conn *sql.Conn) (int, error) {
			var n int
			err := conn.QueryRowContext(ctx, `SELECT count(*) FROM v_structure_changes`).Scan(&n)
			return n, err
		})
	}
	s.ok(s.lib, "custody", verb.Args{"on": "general/", "to": "@ops-bot"})
	before := structure()
	text := s.ok(s.lib, "custody", verb.Args{"on": "general/", "to": "@ops-bot"}).Render()
	has(t, text, "changed:    nothing: @ops-bot already answers for general/", "nothing to undo")
	text = s.ok(s.lib, "custody", verb.Args{"on": "general/", "to": "none"}).Render()
	has(t, text, "custodian of general/: @ops-bot → nobody named: you (the librarian)")
	text = s.ok(s.lib, "custody", verb.Args{"on": "general/", "to": "none"}).Render()
	has(t, text, "nothing: general/ already names no custodian (answering for it: you (the librarian))")
	if got := structure(); got != before+1 {
		t.Errorf("structure changes: %d, want %d: a no-op was logged as a change", got, before+1)
	}
}

// The harness runs ops through the door's rank gate, so an op-level test
// sees what a bot sees: a working bot calling a librarian op is refused
// for its rank before the op runs.
func TestHarnessAppliesTheRankGate(t *testing.T) {
	s := newScene(t)
	for op, args := range map[string]verb.Args{
		"area":  {"name": "x", "purpose": "X."},
		"grant": {"who": "@ops-bot", "level": "read", "on": "general/"},
		"view":  {},
		"code":  {"purpose": "X."},
	} {
		verbtest.Want(t, s.do(s.sales, op, args), obs.RankRequired)
	}
}
