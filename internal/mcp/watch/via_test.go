package watch_test

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/note"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A use counts for the Grant that allowed it, not for every Grant that
// covers it; the human's own calls are marked as the human's, never as
// overrides, and outcome=human finds them.
func TestGrantUseIsExactAndTheHumanIsNotAnOverride(t *testing.T) {
	s := newScene(t)
	at := s.w(s.keeper, "grants", verb.Args{"at": "ops/runbook"})
	has(t, at, "group crew read on area ops · made 1 hour ago by keeper · reaches 1 bot · used by 1: 3 reads, 0 writes",
		"bot runner write on ops/ · made 5 minutes ago by keeper · reaches 1 bot · used by 1: 0 reads, 1 write")

	human := workspace.Credential{HumanID: "00000000-0000-4000-8000-0000000000aa"}
	s.must(human, note.Verb, "write", verb.Args{"path": "home/runner/from-the-human", "body": "x"})
	overrides := s.w(s.keeper, "log", verb.Args{"outcome": "override"})
	if strings.Contains(overrides, "from-the-human") {
		t.Fatalf("the human's write is listed as an override:\n%s", overrides)
	}
	has(t, s.w(s.keeper, "log", verb.Args{"outcome": "human"}), "home/runner/from-the-human")
}

// watch op=structure shows each change to the structure with its value
// before and after, removals and evictions included.
func TestStructureKeepsTheValueBefore(t *testing.T) {
	s := newScene(t)
	s.must(s.keeper, s.lib, "revoke", verb.Args{"who": "@runner", "level": "write", "on": "ops/"})
	s.must(s.keeper, s.lib, "custody", verb.Args{"on": "ops/", "to": "@runner"})
	s.must(s.keeper, s.lib, "leave", verb.Args{"who": "@runner", "group": "crew"})
	got := s.w(s.keeper, "structure", verb.Args{"since": "24h"})
	has(t, got, "grant bot runner on ops/: write → (removed) · keeper, just now",
		"custody folder ops/: keeper → runner · keeper, just now",
		"membership @runner in group crew: member → (removed) · keeper, just now")
	if strings.Contains(got, "not recorded") {
		t.Fatalf("structure says the value before is not recorded:\n%s", got)
	}
}
