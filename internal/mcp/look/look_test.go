package look

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// maxLookBytes is the most text any look answer may be: a view is about a
// screen.
const maxLookBytes = 4 << 10

// marker is in a note's body and title; resolve must never show it.
const marker = "MARKER-7f3a-never-in-a-resolve"

type scene struct {
	*verbtest.World
	sales, finance, guest workspace.Credential
}

// newScene builds a small organisation: a finance area kept by finance-bot,
// a readers group (sales-bot) with read on finance/, and notes in general,
// finance and both bots' home folders.
func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{
		World:   w,
		sales:   w.Redeem("sales-bot", store.KindBot, store.RankWorking),
		finance: w.Redeem("finance-bot", store.KindBot, store.RankWorking),
		guest:   w.Redeem("coder", store.KindGuest, store.RankNone),
	}
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		for _, err := range []error{
			store.InsertArea(ctx, conn, store.Area{Name: "finance", Purpose: "Money in and out: statements, reports, the ledger.", Folder: "finance/", CreatedAt: now}),
			store.SetCustodian(ctx, conn, "folder", "finance/", "p_finance-bot", now),
			store.InsertGroup(ctx, conn, "readers", "Bots that read the books.", now),
			store.AddMember(ctx, conn, "readers", "p_sales-bot", now),
			store.InsertGrant(ctx, conn, store.Grant{Group: "readers", Level: "read", OnKind: "folder", Target: "finance/", MadeAt: now}),
			store.InsertGrant(ctx, conn, store.Grant{PrincipalID: "p_finance-bot", Level: "write", OnKind: "area", Target: "finance", MadeAt: now}),
		} {
			if err != nil {
				return err
			}
		}
		return nil
	})
	s.write(s.finance, "finance/q3", "Q3", "# Q3\n## Revenue\nup\n## Costs\ndown\n")
	s.write(s.finance, "home/finance-bot/secret", marker, "# "+marker+"\n"+marker+"\n")
	for i := 1; i <= 4; i++ {
		s.Clock.Advance(time.Hour)
		s.write(s.sales, fmt.Sprintf("general/log-2026-11-2%d", i), "", "log")
	}
	s.write(s.sales, "general/sub/a", "", "a")
	s.write(s.finance, "general/sub/b", "", "b")
	s.write(s.sales, "home/sales-bot/draft", "Draft", "draft")
	s.Clock.Advance(time.Minute)
	s.write(s.finance, "general/plan", "The plan", "# Plan\nAsk @sales-bot.\n## Steps\none\ntwo\nthree\n## Risks\nnone\n")
	s.Clock.Advance(2 * time.Minute)
	return s
}

func (s *scene) write(cred workspace.Credential, path, title, body string) {
	s.T.Helper()
	a := s.Do(s.A, cred, note.Verb, "write", verb.Args{"path": path, "title": title, "body": body})
	verbtest.Want(s.T, a, obs.OK)
}

func (s *scene) look(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	a := s.Do(s.A, cred, Verb, op, args)
	if n := len(a.Render()); n > maxLookBytes {
		s.T.Errorf("look op=%s answered %d bytes, over the %d budget:\n%s", op, n, maxLookBytes, a.Render())
	}
	if again := s.Do(s.B, cred, Verb, op, args); again.Render() != a.Render() {
		s.T.Errorf("the same state must give the same text, on either machine:\n%s\n---\n%s", a.Render(), again.Render())
	}
	return a
}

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

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

func hasNot(t *testing.T, text string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(text, n) {
			t.Errorf("must not contain %q:\n%s", n, text)
		}
	}
}

func TestLookAtTheWorkspace(t *testing.T) {
	s := newScene(t)
	a := s.look(s.sales, "show", verb.Args{})
	text := a.Render()
	golden(t, "workspace", text)
	has(t, text,
		"you are sales-bot, a working bot · groups: everyone, readers",
		"your home folder: home/sales-bot/ · 1 note ·",
		"finance/ area finance · 1 note · custodian finance-bot · you hold read",
		"home/    area home · 1 note (+1 you hold no Grant to read)",
		"since your last recorded call (3 minutes ago): 1 note changed by others: general/plan",
		"next:   look at=home/sales-bot/")
	hasNot(t, text, marker)
	g := s.look(s.guest, "show", verb.Args{}).Render()
	has(t, g, "you are coder, a guest · in no group", "your home folder: guests/coder/", "general/ area general · 0 notes (+7 you hold no Grant to read)")
}

func TestLookAtAFolder(t *testing.T) {
	s := newScene(t)
	a := s.look(s.sales, "show", verb.Args{"at": "general/"})
	text := a.Render()
	golden(t, "folder", text)
	has(t, text,
		"look: general/\n  area general: Shared work",
		"general/plan ",
		"general/sub/ ",
		"2 notes · latest b",
		"the latest of 4 notes named log-<date>",
		"covered: 3 of 3 lines here, standing for 7 of the 7 things")
	// The area by name is the same view.
	if byName := s.look(s.sales, "show", verb.Args{"at": "general"}).Render(); byName != text {
		t.Fatalf("an area by name shows its folder:\n%s", byName)
	}
	home := s.look(s.sales, "show", verb.Args{"at": "home/"}).Render()
	has(t, home, "home/sales-bot/", "not shown: 1 note under here you hold no Grant to read")
	hasNot(t, home, "finance-bot/", marker)
}

// Everything a view shows can be passed straight back as at=.
func TestEverythingShownIsAddressable(t *testing.T) {
	s := newScene(t)
	text := s.look(s.sales, "show", verb.Args{"at": "general/"}).Body
	names := regexp.MustCompile(`(?m)^  (general/\S+)`).FindAllStringSubmatch(text, -1)
	if len(names) != 3 {
		t.Fatalf("want 3 entries, got %v in:\n%s", names, text)
	}
	for _, m := range names {
		if a := s.look(s.sales, "show", verb.Args{"at": m[1]}); a.Refused() {
			t.Errorf("look at=%s: %s", m[1], a.Render())
		}
	}
	for _, c := range s.look(s.sales, "show", verb.Args{}).Next {
		if c.Verb == "look" {
			if a := s.look(s.sales, "show", verb.Args{"at": c.Args[0].Value}); a.Refused() {
				t.Errorf("%s: %s", c, a.Render())
			}
		}
	}
}

func TestABigFolderIsCappedAndSaysSo(t *testing.T) {
	s := newScene(t)
	for i := range 32 {
		s.write(s.sales, fmt.Sprintf("general/topic-%c%c", 'a'+i/26, 'a'+i%26), "", "x")
	}
	text := s.look(s.sales, "show", verb.Args{"at": "general/"}).Render()
	has(t, text, "covered: 30 of 35 lines here, standing for 34 of the 39 things under this folder", " · 5 more: look at=general/ from=30")
	rest := s.look(s.sales, "show", verb.Args{"at": "general/", "from": 30}).Render()
	has(t, rest, "covered: 5 of 35 lines here, standing for 5 of the 39 things")
	hasNot(t, rest, "more: look at=general/ from=")
}

// A folder of 6 like-named notes, shown as one line, said
// "covered: 1 of 1 things here". The line count and the things it stands
// for are both given.
func TestAGroupedFolderSaysWhatItsCountCounts(t *testing.T) {
	s := newScene(t)
	for i := range 6 {
		s.write(s.sales, fmt.Sprintf("general/outreach/lead-%d", i+1), "", "x")
	}
	text := s.look(s.sales, "show", verb.Args{"at": "general/outreach/"}).Render()
	has(t, text, "covered: 1 of 1 lines here, standing for 6 of the 6 things under this folder")
	hasNot(t, text, "1 of 1 things")
}

// A note is shown whole up to about 3 KB, whose text costs less than the
// read that would follow, as bots shown a short note's outline read it
// next anyway; a longer one by its outline and the call that reads it.
func TestLookAtANoteShowsItsOutlineOrAShortNoteWhole(t *testing.T) {
	s := newScene(t)
	text := s.look(s.sales, "show", verb.Args{"at": "general/plan"}).Render()
	golden(t, "note", text)
	has(t, text, "look: general/plan  (note)", "version 1 · 8 lines", `title: "The plan"`,
		"text, whole:\n    # Plan", "    ## Steps", "references in it: @sales-bot (working bot)",
		"recent: finance-bot changed this note 2 minutes ago (version 1)", "next:   note op=read path=general/plan")
	// A team's pipeline note of 2.6 KB, which four bots read whole after
	// look gave them its outline: shown whole, within a screen.
	pipeline := "# Lead pipeline\n\nAsk @sales-bot about #general/plan.\n" + strings.Repeat("## Step\nAdd each lead to queue vetting with key=biz-<id>.\n", 42)
	s.write(s.sales, "general/pipeline", "Pipeline", pipeline)
	text = s.look(s.sales, "show", verb.Args{"at": "#general/pipeline"}).Render()
	has(t, text, "text, whole:\n    # Lead pipeline", "key=biz-<id>.\n  references in it:")
	long := "# Runbook\n\n## Deploy\n" + strings.Repeat("Step after step after step.\n", 120) + "## Roll back\nUndo it.\n"
	s.write(s.sales, "general/runbook", "Runbook", long)
	text = s.look(s.sales, "show", verb.Args{"at": "general/runbook"}).Render()
	has(t, text, "outline (the text: note op=read path=general/runbook):\n", "## Deploy", "## Roll back")
	hasNot(t, text, "text, whole", "Step after step")
	lines := s.look(s.sales, "show", verb.Args{"at": "#general/plan L4-5"}).Render()
	has(t, lines, "lines 4–5:\n    | one\n    | two")
	refused := s.look(s.sales, "show", verb.Args{"at": "home/finance-bot/secret"})
	verbtest.Want(t, refused, obs.NoReadGrant)
	hasNot(t, refused.Render(), marker)
}

func TestLookAtBotsAndGroups(t *testing.T) {
	s := newScene(t)
	bot := s.look(s.sales, "show", verb.Args{"at": "@finance-bot"}).Render()
	has(t, bot, "look: @finance-bot  (working bot)", "groups: everyone", "home folder: home/finance-bot/ · 0 notes you can read (+1 you hold no Grant to read)",
		"custodian of: finance/")
	grp := s.look(s.sales, "show", verb.Args{"at": "@readers"}).Render()
	has(t, grp, "look: @readers  (group)", "members (1): sales-bot", "Grants: read on finance/")
	all := s.look(s.sales, "show", verb.Args{"at": "@everyone"}).Render()
	has(t, all, "members (2): finance-bot, sales-bot", "Grants: write on area general")
	nf := s.look(s.sales, "show", verb.Args{"at": "@finance-bto"})
	verbtest.Want(t, nf, obs.NotFound)
	has(t, nf.Render(), "closest: @finance-bot")
}

func TestLookAtNothing(t *testing.T) {
	s := newScene(t)
	a := s.look(s.sales, "show", verb.Args{"at": "general/pln"})
	verbtest.Want(t, a, obs.NotFound)
	has(t, a.Render(), "There is nothing at general/pln.", "closest: general/plan", "fix:     look at=general/plan")
	secret := s.look(s.sales, "show", verb.Args{"at": "home/finance-bot/secrt"})
	hasNot(t, secret.Render(), "secret,", "home/finance-bot/secret")
	verbtest.Want(t, s.look(s.sales, "show", verb.Args{"at": "general/../x"}), obs.BadRequest)
}

func TestResolveSaysWhatAReferenceIsAndNeverFetchesIt(t *testing.T) {
	s := newScene(t)
	a := s.look(s.sales, "resolve", verb.Args{"ref": "#general/plan L4-5 @sales-bot #finance/q3 v1 #home/finance-bot/secret #general/pln"})
	text := a.Render()
	golden(t, "resolve", text)
	has(t, text,
		"resolve: #general/plan L4-5\n  is:    lines 4–5 of note general/plan (version 1, 8 lines)\n  call:  note op=read path=general/plan lines=4-5\n  you:   write, through group everyone",
		"is:    working bot sales-bot\n  call:  look at=@sales-bot",
		"is:    version 1 of note finance/q3 (current is 1)\n  call:  note op=read path=finance/q3 version=1\n  you:   read, through group readers",
		"is:    note home/finance-bot/secret (version 1, 2 lines)\n  call:  none you can make: no Grant gives you read on it (missing read on home/finance-bot/)",
		"is:    nothing by that name\n  nearest: #general/plan")
	hasNot(t, text, "two", "Ask @sales-bot")

	// Not even a reader of the note gets its content from resolve.
	own := s.look(s.finance, "resolve", verb.Args{"ref": "#home/finance-bot/secret"}).Render()
	has(t, own, "call:  note op=read path=home/finance-bot/secret", "you:   manage, through your home folder")
	hasNot(t, own, marker)
	hasNot(t, s.look(s.finance, "show", verb.Args{"at": "@finance-bot"}).Render(), marker)

	none := s.look(s.sales, "resolve", verb.Args{"ref": "@nobody-at-all"})
	verbtest.Want(t, none, obs.NotFound)
	verbtest.Want(t, s.look(s.sales, "resolve", verb.Args{"ref": "plain words"}), obs.BadRequest)
}

// A rank that reaches beyond its Grants is told what it can do and by
// what, not only the Grant it holds, or it must guess what its rank adds.
func TestLookSaysWhatRankAddsToGrants(t *testing.T) {
	s := newScene(t)
	cos := s.Redeem("helper", store.KindBot, store.RankChiefOfStaff)
	text := s.look(cos, "show", verb.Args{}).Render()
	has(t, text,
		"custodian finance-bot · you hold no Grant; read, write and manage by your rank (each use recorded as an override)",
		"; manage by your rank (each use recorded as an override)")
	hasNot(t, text, "· you hold read ·")
}

// Conventions show as library/, where they live, and not as notes outside
// every area, which misled a bot moving a team in.
func TestLookShowsConventionsAsTheLibrary(t *testing.T) {
	s := newScene(t)
	cos := s.Redeem("helper", store.KindBot, store.RankChiefOfStaff)
	s.write(cos, "library/how-we-file", "How we file", "File under the area.")
	text := s.look(s.sales, "show", verb.Args{}).Render()
	has(t, text, "library/ the workspace's Conventions: 1 note, read by every bot · look at=library/")
	hasNot(t, text, "outside every area: 1 note")
	has(t, s.look(s.sales, "show", verb.Args{"at": "library/"}).Render(), "how-we-file")
}
