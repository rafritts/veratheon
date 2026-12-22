package enter

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/issue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/queue"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func golden(t *testing.T, name, got string) {
	t.Helper()
	got = verbtest.Scrub(got) + "\n"
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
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

// briefWorld is a workspace with a Chief of Staff, a librarian who is the
// one member of @ops, and working bots named for the count asked.
type briefWorld struct {
	*verbtest.World
	chief, keeper, vetter workspace.Credential
}

func newBriefWorld(t *testing.T, working int) *briefWorld {
	w := verbtest.New(t)
	b := &briefWorld{World: w,
		chief:  w.Redeem("chief", store.KindBot, store.RankChiefOfStaff),
		keeper: w.Redeem("keeper", store.KindBot, store.RankLibrarian),
		vetter: w.Redeem("vetter", store.KindBot, store.RankWorking),
	}
	for k := 2; k <= working; k++ {
		w.Redeem(fmt.Sprintf("bot-%d", k), store.KindBot, store.RankWorking)
	}
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		if err := store.InsertGroup(ctx, conn, "ops", "", now); err != nil {
			return err
		}
		return store.AddMember(ctx, conn, "ops", "p_keeper", now)
	})
	return b
}

func (b *briefWorld) briefing(cred workspace.Credential) string {
	b.T.Helper()
	a := b.Do(b.A, cred, New(nil, nil), "briefing", verb.Args{})
	verbtest.Want(b.T, a, obs.OK)
	return a.Render()
}

// What bots ran into in their briefing, each of which cost them a call: the
// suggested take's n= read as advice of no kind, the issue line offered
// only the caller's own issues, "4 working bots" named nobody, and a
// working bot could not see that @ops was @keeper.
func TestBriefingSaysWhatBotsAskedFor(t *testing.T) {
	b := newBriefWorld(t, 4)
	q := func(op string, args verb.Args) {
		b.T.Helper()
		verbtest.Want(b.T, b.Do(b.A, b.keeper, queue.Verb, op, args), obs.OK)
	}
	q("create", verb.Args{"name": "vetting", "lease": "5m", "description": "One lead. Done means a verdict in result."})
	q("add", verb.Args{"queue": "vetting", "items": []any{map[string]any{"key": "1", "payload": "Hooli"}}})

	working := b.briefing(b.vetter)
	golden(t, "briefing_working", working)
	for _, want := range []string{
		"  n= is yours: what you can finish in a 5m lease\n",
		// The suggestion's n is left to fill in, not 3, which a bot read
		// as advice.
		"fill in: queue op=take queue=vetting n=… request_id=<new>",
		"op=list; op=comment; #issues/14",
		"Who else is here: Chief of Staff @chief, librarian @keeper, 3 working bots (@bot-2, @bot-3, @bot-4).",
		"Groups: @ops (1: keeper).\n",
	} {
		if !strings.Contains(working, want) {
			t.Errorf("the working bot's briefing lacks %q:\n%s", want, working)
		}
	}
	if strings.Contains(working, "issue op=list for=me;") {
		t.Errorf("the reference still offers only for=me:\n%s", working)
	}
	chief := b.briefing(b.chief)
	for _, want := range []string{
		"4 working bots (@bot-2, @bot-3, @bot-4, @vetter).",
		"Groups, for Grants and queue takers: @ops (1: keeper).",
	} {
		if !strings.Contains(chief, want) {
			t.Errorf("the Chief of Staff's briefing lacks %q:\n%s", want, chief)
		}
	}
}

// Past briefWorking the working bots are counted, with the call that
// names them. With no queue there is no take, and nothing on n=.
func TestBriefingCountsManyWorkingBots(t *testing.T) {
	b := newBriefWorld(t, briefWorking+1)
	got := b.briefing(b.chief)
	want := fmt.Sprintf("%d working bots (look at=@everyone lists them).", briefWorking+1)
	if !strings.Contains(got, want) || strings.Contains(got, "@bot-2") {
		t.Errorf("want %q and no names in:\n%s", want, got)
	}
	if strings.Contains(got, "n= is yours") {
		t.Errorf("a briefing with no take suggested says what n= is:\n%s", got)
	}
}

func TestLeaseWords(t *testing.T) {
	for in, want := range map[int]string{5: "5m", 60: "1h", 90: "90m", 120: "2h"} {
		if got := leaseWords(in); got != want {
			t.Errorf("leaseWords(%d) = %q, want %q", in, got, want)
		}
	}
}

// One working bot is named as the librarian is.
func TestBriefingNamesALoneWorkingBot(t *testing.T) {
	b := newBriefWorld(t, 1)
	if got := b.briefing(b.chief); !strings.Contains(got, "Who else is here: librarian @keeper, working bot @vetter.") {
		t.Errorf("the lone working bot is not named:\n%s", got)
	}
}

// Two bots each wrote an issue already reported, and asked
// for a count; one read of a plate its briefing did not show. A working
// bot with nothing on its plate has no plate block and is not told to
// take from one; once issues are active, it sees how many, though none is
// its own.
func TestBriefingCountsActiveIssues(t *testing.T) {
	b := newBriefWorld(t, 1)
	empty := b.briefing(b.vetter)
	for _, not := range []string{"Your plate", "on your plate"} {
		if strings.Contains(empty, not) {
			t.Errorf("a briefing with nothing on the plate says %q:\n%s", not, empty)
		}
	}
	bot2 := b.Redeem("bot-2", store.KindBot, store.RankWorking)
	for _, title := range []string{"Rotate the shared keys", "Archive the old invoices"} {
		verbtest.Want(t, b.Do(b.A, bot2, issue.Verb, "open", verb.Args{"title": title, "body": "Soon.", "assign": "@keeper"}), obs.OK)
	}
	got := b.briefing(b.vetter)
	if want := "Issues: 2 active issues · issue op=list\n"; !strings.Contains(got, want) || strings.Contains(got, "Your plate (issues)") {
		t.Errorf("the briefing lacks %q:\n%s", want, got)
	}
	if strings.Contains(got, "on your plate") {
		t.Errorf("a plate with nothing to take is called work to take:\n%s", got)
	}
}
