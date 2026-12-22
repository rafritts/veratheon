package desk

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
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

type scene struct {
	*verbtest.World
	lib, bot, other workspace.Credential
}

func newScene(t *testing.T) *scene {
	w := verbtest.New(t)
	s := &scene{World: w,
		lib:   w.Redeem("keeper", store.KindBot, store.RankLibrarian),
		bot:   w.Redeem("ops-bot", store.KindBot, store.RankWorking),
		other: w.Redeem("sales-bot", store.KindBot, store.RankWorking),
	}
	return s
}

func (s *scene) do(cred workspace.Credential, op string, args verb.Args) answer.Answer {
	s.T.Helper()
	return s.Do(s.A, cred, Verb, op, args)
}

// A refusal's desk call files the exact Grant; the librarian grants it in
// one call; the bot's retry then works.
func TestRefusalToGrantInThreeCalls(t *testing.T) {
	s := newScene(t)
	s.Do(s.A, s.lib, note.Verb, "write", verb.Args{"path": "ops/runbook", "body": "x"})
	refused := s.Do(s.A, s.bot, note.Verb, "read", verb.Args{"path": "ops/runbook"})
	verbtest.Want(t, refused, obs.NoReadGrant)
	fix := refused.Refusal.Fix
	if fix == nil || fix.Verb != "desk" || fix.Op != "file" {
		t.Fatalf("no desk fix:\n%s", refused.Render())
	}
	args := verb.Args{}
	for k, v := range fix.Arguments() {
		if k != "op" && k != "why" {
			args[k] = v
		}
	}
	filed := s.do(s.bot, "file", args)
	verbtest.Want(t, filed, obs.OK)
	golden(t, "file", filed.Render())
	verbtest.Want(t, s.do(s.bot, "file", args), obs.Conflict) // the same ask twice

	mine := s.do(s.bot, "list", nil)
	has(t, mine.Render(), "desk: your requests (1 of 1)", "d1   open")
	if strings.Contains(s.do(s.other, "list", nil).Render(), "d1") {
		t.Fatal("a bot sees another bot's requests")
	}
	all := s.do(s.lib, "list", nil)
	has(t, all.Render(), "desk: open requests, oldest first (1 of 1)", "desk op=resolve id=d1 decision=granted")

	res := s.do(s.lib, "resolve", verb.Args{"id": "d1", "decision": "granted", "note": "for the runbook"})
	verbtest.Want(t, res, obs.OK)
	golden(t, "resolve_granted", res.Render())
	verbtest.Want(t, s.Do(s.A, s.bot, note.Verb, "read", verb.Args{"path": "ops/runbook"}), obs.OK)
	verbtest.Want(t, s.do(s.lib, "resolve", verb.Args{"id": "d1", "decision": "declined"}), obs.Conflict)
	has(t, s.do(s.bot, "list", nil).Render(), "granted", "note: for the runbook")
}

func TestFileWithoutAWant(t *testing.T) {
	s := newScene(t)
	a := s.do(s.bot, "file", verb.Args{"ask": "Please make an area for incident reports."})
	verbtest.Want(t, a, obs.OK)
	has(t, a.Render(), "want: none named", "why: none given")
	r := s.do(s.lib, "resolve", verb.Args{"id": "1", "decision": "done", "note": "made incidents/"})
	verbtest.Want(t, r, obs.OK)
	has(t, r.Render(), "Grant: none made")
	verbtest.Want(t, s.do(s.lib, "resolve", verb.Args{"id": "d9", "decision": "done"}), obs.NotFound)
	verbtest.Want(t, s.do(s.bot, "file", verb.Args{"ask": "x", "want": "write on general/"}), obs.Conflict) // already held
}

// A request to make a workflow note a Convention once said only
// that nobody is woken; the bots that started next never saw the note.
// The receipt says who must act, that no briefing shows the note until
// then, and where process can go now; a rank that writes library/ is told
// it need not wait.
func TestAConventionRequestSaysWhatWaitsOnIt(t *testing.T) {
	s := newScene(t)
	cos := s.Redeem("atlas", store.KindBot, store.RankChiefOfStaff)
	s.Do(s.A, s.bot, note.Verb, "write", verb.Args{"path": "general/field-sales-workflow", "body": "How leads move."})
	ask := "Please make #general/field-sales-workflow a library Convention so every bot sees it in their briefing."
	text := s.do(s.bot, "file", verb.Args{"ask": ask}).Render()
	has(t, text, "Until keeper acts, #general/field-sales-workflow is in nobody's briefing", "in the queue's description now",
		"queue op=change queue=… description=…")
	if strings.Contains(text, "note op=move") {
		t.Errorf("a working bot is offered a move into library/:\n%s", text)
	}
	text = s.do(cos, "file", verb.Args{"ask": ask}).Render()
	has(t, text, "Your rank writes library/ too, so you need not wait: note op=move path=general/field-sales-workflow to=library/field-sales-workflow based_on=1",
		"next:       note op=move")
	moved := s.Do(s.A, cos, note.Verb, "move", verb.Args{"path": "general/field-sales-workflow", "to": "library/field-sales-workflow", "based_on": 1})
	verbtest.Want(t, moved, obs.OK)
	plain := s.do(s.bot, "file", verb.Args{"ask": "I need read on #general/field-sales-workflow's folder"}).Render()
	if strings.Contains(plain, "nobody's briefing") {
		t.Errorf("a request not about Conventions is told of briefings:\n%s", plain)
	}
}
