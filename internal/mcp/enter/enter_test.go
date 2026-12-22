package enter

import (
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

func TestFolderName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Coding Agent", "coding-agent"},
		{"my veratheon bot", "my-veratheon-bot"},
		{"  finance_bot!! ", "finance-bot"},
		{"Ünïcode Bot 2", "n-code-bot-2"},
		{"a--b", "a-b"},
		{"x" + string(make([]byte, 0)) + "0123456789012345678901234567890123456789-tail", "x0123456789012345678901234567890123456789"[:40]},
	}
	for _, c := range cases {
		if got, err := folderName(c.in); err != nil || got != c.want {
			t.Errorf("folderName(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := folderName("!!!"); obs.CodeOf(err) != obs.BadRequest {
		t.Errorf("a name with no letters: %v", err)
	}
	// Names beginning veratheon are Veratheon's own; a bot is refused, not
	// given veratheon-support-2.
	for _, in := range []string{"veratheon-support", "veratheon-service", "Veratheon Coding Agent", "VERATHEON", "--veratheon2"} {
		if _, err := folderName(in); obs.CodeOf(err) != obs.BadRequest {
			t.Errorf("folderName(%q) = %v, want refused", in, err)
		}
	}
}
