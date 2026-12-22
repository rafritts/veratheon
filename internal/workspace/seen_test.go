package workspace

import (
	"testing"
	"time"
)

// The memory of what callers were shown is bounded: the least recently
// active caller is forgotten first, and a briefing empties a caller's own.
func TestSessionsAreBoundedAndBegunByABriefing(t *testing.T) {
	s := newSessions(2)
	at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	a, b, c := callerKey{"w", "a"}, callerKey{"w", "b"}, callerKey{"w", "c"}
	mark := func(k callerKey) { s.apply(k, seenMarks{shown: map[string]Shown{"take:q": {Hash: "h", At: at}}}) }
	mark(a)
	mark(b)
	if _, ok, _ := s.lookup(a, "take:q"); !ok { // a is now the most recent
		t.Fatal("a forgotten too soon")
	}
	mark(c)
	if _, ok, _ := s.lookup(b, "take:q"); ok {
		t.Fatal("b, the least recent, was kept past the limit")
	}
	s.apply(a, seenMarks{begin: true})
	if _, ok, begun := s.lookup(a, "take:q"); ok || !begun {
		t.Fatalf("after a briefing: shown %v begun %v; want false, true", ok, begun)
	}
	if _, ok, _ := s.lookup(callerKey{"other", "a"}, "take:q"); ok {
		t.Fatal("memory crossed workspaces")
	}
}

// A dry run, and a caller with no principal, note nothing.
func TestMarksSkipDryRuns(t *testing.T) {
	s := newSessions(10)
	tx := &Tx{Caller: Caller{ID: "p"}, WorkspaceID: "w", seen: s, DryRun: true}
	tx.MarkShown("take:q", "h")
	tx.BeginSession()
	tx.keepMarks()
	if _, ok, begun := s.lookup(callerKey{"w", "p"}, "take:q"); ok || begun {
		t.Fatal("a dry run was remembered")
	}
}
