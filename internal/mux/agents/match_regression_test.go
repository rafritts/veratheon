package agents

import "testing"

func TestMatchIgnoresEditorsAndUnwrapsInterpreters(t *testing.T) {
	if a := Match("vim /Users/me/.npm/_npx/@anthropic-ai/claude-code/cli.js"); a != nil {
		t.Fatalf("vim should not match agent, got %+v", a)
	}
	if a := Match("rg @openai/codex internal/"); a != nil {
		t.Fatalf("rg should not match agent, got %+v", a)
	}
	if a := Match("git commit -m 'fix @google/gemini-cli detection'"); a != nil {
		t.Fatalf("git commit should not match agent, got %+v", a)
	}
	if a := Match("node --max-old-space-size 4096 /usr/local/lib/node_modules/@anthropic-ai/claude-code/cli.js"); a == nil || a.ID != "claude" {
		t.Fatalf("expected claude after value-taking node flag, got %+v", a)
	}
	if a := Match("env NODE_ENV=production npx -y @openai/codex"); a == nil || a.ID != "codex" {
		t.Fatalf("expected codex after env+npx unwrap, got %+v", a)
	}
	if a := Match("python3 -m aider --model sonnet"); a == nil || a.ID != "aider" {
		t.Fatalf("expected aider via python -m aider, got %+v", a)
	}
}
