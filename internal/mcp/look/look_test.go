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

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/note"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// maxLookBytes is the most text any look answer may be: a view is about a
// screen.
const maxLookBytes = 4 << 10

// marker is in a note's body and title; resolve must never show it.
const marker = "MARKER-7f3a-never-in-a-resolve"

type scene struct {
	*verbtest.World
	tyrant, human workspace.Credential
}

// newScene builds a small workspace: a finance area alongside the seeded
// areas, and notes written by tyrant and human.
func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{
		World:  w,
		tyrant: w.Tyrant(),
		human:  w.Human(),
	}
	w.Setup(func(ctx context.Context, conn *sql.Conn, now time.Time) error {
		return store.InsertArea(ctx, conn, store.Area{
			Name:        "finance",
			Purpose:     "Money in and out: statements, reports, the ledger.",
			Folder:      "finance/",
			TablePrefix: "fin_",
			CreatedAt:   now,
		})
	})
	s.write(s.human, "finance/q3", "Q3", "# Q3\n## Revenue\nup\n## Costs\ndown\n")
	s.write(s.human, "finance/secret", marker, "# "+marker+"\n"+marker+"\n")
	for i := 1; i <= 4; i++ {
		s.Clock.Advance(time.Hour)
		s.write(s.tyrant, fmt.Sprintf("general/log-2026-11-2%d", i), "", "log")
	}
	s.write(s.tyrant, "general/sub/a", "", "a")
	s.write(s.human, "general/sub/b", "", "b")
	s.write(s.tyrant, "general/draft", "Draft", "draft")
	s.Clock.Advance(time.Minute)
	s.write(s.human, "general/plan", "The plan", "# Plan\nAsk @tyrant.\n## Steps\none\ntwo\nthree\n## Risks\nnone\n")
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
	a := s.look(s.tyrant, "show", verb.Args{})
	text := a.Render()
	golden(t, "workspace", text)
	has(t, text,
		"you are tyrant, the workspace agent",
		"finance/ area finance · 2 notes · Money in and out: statements, reports, the ledger.",
		"general/ area general · 8 notes ·",
		"since your last recorded call (3 minutes ago): 1 note changed by others: general/plan",
		"next:   look at=finance/ · look at=general/")
	hasNot(t, text, marker)
	h := s.look(s.human, "show", verb.Args{}).Render()
	has(t, h, "you are human, the human")
}

func TestLookAtAFolder(t *testing.T) {
	s := newScene(t)
	a := s.look(s.tyrant, "show", verb.Args{"at": "general/"})
	text := a.Render()
	golden(t, "folder", text)
	has(t, text,
		"look: general/\n  area general: General workspace notes, docs, and tables.",
		"general/plan ",
		"general/sub/ ",
		"2 notes · latest b",
		"the latest of 4 notes named log-<date>",
		"covered: 4 of 4 lines here, standing for 8 of the 8 things")
	// The area by name is the same view.
	if byName := s.look(s.tyrant, "show", verb.Args{"at": "general"}).Render(); byName != text {
		t.Fatalf("an area by name shows its folder:\n%s", byName)
	}
}

// Everything a view shows can be passed straight back as at=.
func TestEverythingShownIsAddressable(t *testing.T) {
	s := newScene(t)
	text := s.look(s.tyrant, "show", verb.Args{"at": "general/"}).Body
	names := regexp.MustCompile(`(?m)^  (general/\S+)`).FindAllStringSubmatch(text, -1)
	if len(names) != 4 {
		t.Fatalf("want 4 entries, got %v in:\n%s", names, text)
	}
	for _, m := range names {
		if a := s.look(s.tyrant, "show", verb.Args{"at": m[1]}); a.Refused() {
			t.Errorf("look at=%s: %s", m[1], a.Render())
		}
	}
	for _, c := range s.look(s.tyrant, "show", verb.Args{}).Next {
		if c.Verb == "look" {
			if a := s.look(s.tyrant, "show", verb.Args{"at": c.Args[0].Value}); a.Refused() {
				t.Errorf("%s: %s", c, a.Render())
			}
		}
	}
}

func TestABigFolderIsCappedAndSaysSo(t *testing.T) {
	s := newScene(t)
	for i := range 32 {
		s.write(s.tyrant, fmt.Sprintf("general/topic-%c%c", 'a'+i/26, 'a'+i%26), "", "x")
	}
	text := s.look(s.tyrant, "show", verb.Args{"at": "general/"}).Render()
	has(t, text, "covered: 30 of 36 lines here, standing for 34 of the 40 things under this folder", " · 6 more: look at=general/ from=30")
	rest := s.look(s.tyrant, "show", verb.Args{"at": "general/", "from": 30}).Render()
	has(t, rest, "covered: 6 of 36 lines here, standing for 6 of the 40 things")
	hasNot(t, rest, "more: look at=general/ from=")
}

// A folder of 6 like-named notes, shown as one line, said
// "covered: 1 of 1 things here". The line count and the things it stands
// for are both given.
func TestAGroupedFolderSaysWhatItsCountCounts(t *testing.T) {
	s := newScene(t)
	for i := range 6 {
		s.write(s.tyrant, fmt.Sprintf("general/outreach/lead-%d", i+1), "", "x")
	}
	text := s.look(s.tyrant, "show", verb.Args{"at": "general/outreach/"}).Render()
	has(t, text, "covered: 1 of 1 lines here, standing for 6 of the 6 things under this folder")
	hasNot(t, text, "1 of 1 things")
}

// A note is shown whole up to about 3 KB, whose text costs less than the
// read that would follow; a longer one by its outline and the call that
// reads it.
func TestLookAtANoteShowsItsOutlineOrAShortNoteWhole(t *testing.T) {
	s := newScene(t)
	text := s.look(s.tyrant, "show", verb.Args{"at": "general/plan"}).Render()
	golden(t, "note", text)
	has(t, text, "look: general/plan  (note)", "version 1 · 8 lines", `title: "The plan"`,
		"text, whole:\n    # Plan", "    ## Steps", "references in it: @tyrant (agent)",
		"recent: human changed this note 2 minutes ago (version 1)", "next:   note op=read path=general/plan")
	// A pipeline note of ~2.6 KB is shown whole, within a screen.
	pipeline := "# Lead pipeline\n\nAsk @tyrant about #general/plan.\n" + strings.Repeat("## Step\nAdd each lead to queue vetting with key=biz-<id>.\n", 42)
	s.write(s.tyrant, "general/pipeline", "Pipeline", pipeline)
	text = s.look(s.tyrant, "show", verb.Args{"at": "#general/pipeline"}).Render()
	has(t, text, "text, whole:\n    # Lead pipeline", "key=biz-<id>.\n  references in it:")
	long := "# Runbook\n\n## Deploy\n" + strings.Repeat("Step after step after step.\n", 120) + "## Roll back\nUndo it.\n"
	s.write(s.tyrant, "general/runbook", "Runbook", long)
	text = s.look(s.tyrant, "show", verb.Args{"at": "general/runbook"}).Render()
	has(t, text, "outline (the text: note op=read path=general/runbook):\n", "## Deploy", "## Roll back")
	hasNot(t, text, "text, whole", "Step after step")
	lines := s.look(s.tyrant, "show", verb.Args{"at": "#general/plan L4-5"}).Render()
	has(t, lines, "lines 4–5:\n    | one\n    | two")
}

func TestLookAtPrincipals(t *testing.T) {
	s := newScene(t)
	agent := s.look(s.tyrant, "show", verb.Args{"at": "@tyrant"}).Render()
	has(t, agent, "look: @tyrant  (agent)")
	human := s.look(s.tyrant, "show", verb.Args{"at": "@human"}).Render()
	has(t, human, "look: @human  (the human)")
	nf := s.look(s.tyrant, "show", verb.Args{"at": "@tyrnt"})
	verbtest.Want(t, nf, obs.NotFound)
	has(t, nf.Render(), "closest: @tyrant")
}

func TestLookAtNothing(t *testing.T) {
	s := newScene(t)
	a := s.look(s.tyrant, "show", verb.Args{"at": "general/pln"})
	verbtest.Want(t, a, obs.NotFound)
	has(t, a.Render(), "There is nothing at general/pln.", "closest: general/plan", "fix:     look at=general/plan")
	verbtest.Want(t, s.look(s.tyrant, "show", verb.Args{"at": "general/../x"}), obs.BadRequest)
}

func TestResolveSaysWhatAReferenceIsAndNeverFetchesIt(t *testing.T) {
	s := newScene(t)
	a := s.look(s.tyrant, "resolve", verb.Args{"ref": "#general/plan L4-5 @tyrant @human #finance/q3 v1 #general/pln"})
	text := a.Render()
	golden(t, "resolve", text)
	has(t, text,
		"resolve: #general/plan L4-5\n  is:    lines 4–5 of note general/plan (version 1, 8 lines)\n  call:  note op=read path=general/plan lines=4-5",
		"is:    agent tyrant\n  call:  look at=@tyrant",
		"is:    the human\n  call:  look at=@human",
		"is:    version 1 of note finance/q3 (current is 1)\n  call:  note op=read path=finance/q3 version=1",
		"is:    nothing by that name\n  nearest: #general/plan")
	hasNot(t, text, "two", "Ask @tyrant")

	// Resolve never returns the note's content.
	own := s.look(s.human, "resolve", verb.Args{"ref": "#finance/secret"}).Render()
	has(t, own, "call:  note op=read path=finance/secret")
	hasNot(t, own, marker)

	none := s.look(s.tyrant, "resolve", verb.Args{"ref": "@nobody-at-all"})
	verbtest.Want(t, none, obs.NotFound)
	verbtest.Want(t, s.look(s.tyrant, "resolve", verb.Args{"ref": "plain words"}), obs.BadRequest)
}

// Conventions show as library/, where they live, and not as notes outside
// every area.
func TestLookShowsConventionsAsTheLibrary(t *testing.T) {
	s := newScene(t)
	s.write(s.tyrant, "library/how-we-file", "How we file", "File under the area.")
	text := s.look(s.tyrant, "show", verb.Args{}).Render()
	has(t, text, "library/ the workspace's Conventions: 1 note · look at=library/")
	hasNot(t, text, "outside every area: 1 note")
	has(t, s.look(s.tyrant, "show", verb.Args{"at": "library/"}).Render(), "how-we-file")
}
