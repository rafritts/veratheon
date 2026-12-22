package agents

import "testing"

func TestMatchAgents(t *testing.T) {
	if a := Match("node /usr/local/lib/@anthropic-ai/claude-code/cli.js"); a == nil || a.ID != "claude" {
		t.Fatalf("claude mismatch: %+v", a)
	}
	if a := Match("codex --full-auto"); a == nil || a.ID != "codex" {
		t.Fatalf("codex mismatch: %+v", a)
	}
	if a := Match("grok wrap vim"); a != nil {
		t.Fatalf("grok wrap should not match: %+v", a)
	}
	if a := Match("/home/u/.grok/downloads/grok-1.2.3-darwin-arm64"); a == nil || a.ID != "grok" {
		t.Fatalf("grok binary mismatch: %+v", a)
	}
}
