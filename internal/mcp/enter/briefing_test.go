package enter

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafritts/veratheon/internal/mcp/issue"
	"github.com/rafritts/veratheon/internal/mcp/queue"
	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/workspace"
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

type briefWorld struct {
	*verbtest.World
	tyrant, human workspace.Credential
}

func newBriefWorld(t *testing.T) *briefWorld {
	w := verbtest.New(t)
	return &briefWorld{World: w, tyrant: w.Tyrant(), human: w.Human()}
}

func (b *briefWorld) briefing(cred workspace.Credential) string {
	b.T.Helper()
	a := b.Do(b.A, cred, New(nil), "briefing", verb.Args{})
	verbtest.Want(b.T, a, obs.OK)
	return a.Render()
}

func TestBriefingShowsQueuePlateAndReference(t *testing.T) {
	b := newBriefWorld(t)
	q := func(op string, args verb.Args) {
		b.T.Helper()
		verbtest.Want(b.T, b.Do(b.A, b.human, queue.Verb, op, args), obs.OK)
	}
	q("create", verb.Args{"name": "vetting", "lease": "5m", "description": "One lead. Done means a verdict in result."})
	q("add", verb.Args{"queue": "vetting", "items": []any{map[string]any{"key": "1", "payload": "Hooli"}}})

	got := b.briefing(b.tyrant)
	golden(t, "briefing_tyrant", got)
	for _, want := range []string{
		"You are tyrant (workspace agent, full access).",
		"  n= is yours: what you can finish in a 5m lease\n",
		"fill in: queue op=take queue=vetting n=… request_id=<new>",
		"op=list; op=comment; #issues/14",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("briefing lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "issue op=list for=me;") {
		t.Errorf("the reference still offers only for=me:\n%s", got)
	}
	humanGot := b.briefing(b.human)
	if !strings.Contains(humanGot, "You are human (workspace owner, full access).") {
		t.Errorf("human briefing lacks identity line:\n%s", humanGot)
	}
}

func TestBriefingWithNoQueueOmitsTakeHint(t *testing.T) {
	b := newBriefWorld(t)
	got := b.briefing(b.tyrant)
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

func TestBriefingCountsActiveIssues(t *testing.T) {
	b := newBriefWorld(t)
	empty := b.briefing(b.tyrant)
	for _, not := range []string{"Your plate", "on your plate"} {
		if strings.Contains(empty, not) {
			t.Errorf("a briefing with nothing on the plate says %q:\n%s", not, empty)
		}
	}
	for _, title := range []string{"Rotate the shared keys", "Archive the old invoices"} {
		verbtest.Want(t, b.Do(b.A, b.tyrant, issue.Verb, "open", verb.Args{"title": title, "body": "Soon.", "assign": "@human"}), obs.OK)
	}
	got := b.briefing(b.tyrant)
	if want := "Issues: 2 active issues · issue op=list\n"; !strings.Contains(got, want) || strings.Contains(got, "Your plate (issues)") {
		t.Errorf("the briefing lacks %q:\n%s", want, got)
	}
}
