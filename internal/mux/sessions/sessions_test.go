package sessions

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mux/agents"
)

func TestCleanTitleAndKeys(t *testing.T) {
	ag := &agents.Agent{ID: "claude", Label: "Claude Code", Bins: []string{"claude"}}
	if got := CleanTitle("⠋ Fix auth flow", "macmini", ag); got == nil || *got != "Fix auth flow" {
		t.Fatalf("unexpected cleaned title: %v", got)
	}
	if got := CleanTitle("Claude Code", "macmini", ag); got != nil {
		t.Fatalf("agent name should be suppressed, got %q", *got)
	}
	if got := CleanTitle("~/workspace", "macmini", ag); got != nil {
		t.Fatalf("path should be suppressed, got %q", *got)
	}
	if got := CleanTitle("user@macmini", "macmini", ag); got != nil {
		t.Fatalf("hostname should be suppressed, got %q", *got)
	}
	k := NewSessionKey()
	if !KeyRe.MatchString(k) {
		t.Fatalf("invalid session key: %q", k)
	}
}
