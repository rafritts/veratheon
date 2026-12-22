package itempath

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
)

// look at=queues/vetting was once refused with "queue op=list
// shows them"; the bot had named the queue, so name the call that shows it.
func TestAQueuePathIsAnsweredWithItsReadCall(t *testing.T) {
	err := reserved("at", "queues/vetting")
	if err == nil || !strings.Contains(err.Error(), "queue op=read queue=vetting shows it") {
		t.Errorf("got %v", err)
	}
	if err := reserved("at", "queues/"); err == nil || !strings.Contains(err.Error(), "queue op=list shows them") {
		t.Errorf("got %v", err)
	}
}

// The fix: line under these refusals was once look's stock example, which
// had nothing to do with the path sent; each carries the call its sentence
// names.
func TestAReservedPathRedirectsToItsCall(t *testing.T) {
	for p, want := range map[string]string{
		"queues/vetting": "queue op=read queue=vetting", "queues/": "queue op=list",
		"issues/14": "issue op=read id=14", "issues/": "issue op=list", "issues/x": "issue op=list",
	} {
		c, ok := answer.Redirected(reserved("at", p))
		if !ok || c.String() != want {
			t.Errorf("%s: fix %v, want %s", p, c, want)
		}
	}
}

func TestPathsAreNormalisedAndChecked(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"general/a", "general/a", true},
		{"  /general/a ", "general/a", true},
		{"general/café-notes_v2.md", "general/café-notes_v2.md", true},
		{"general/../secret", "", false},
		{"general//a", "", false},
		{"general/./a", "", false},
		{"general/a b", "", false},
		{"general/a?", "", false},
		{"", "", false},
		{"/", "", false},
		{strings.Repeat("a", 129), "", false},
		{strings.Repeat("a/", 300) + "a", "", false},
	}
	for _, c := range cases {
		got, err := Clean("path", c.in)
		if (err == nil) != c.ok || got != c.want && c.ok {
			t.Errorf("%q: got %q, %v", c.in, got, err)
		}
	}
	if f, err := CleanFolder("folder", "/general/sub"); err != nil || f != "general/sub/" {
		t.Errorf("folder: %q %v", f, err)
	}
	if f, err := CleanFolder("folder", "/"); err != nil || f != "" {
		t.Errorf("root: %q %v", f, err)
	}
}

func TestMendSlugsAPath(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"general/Outreach: Kestrel Couriers", "general/outreach-kestrel-couriers", true},
		{"sales/Lead #14 - Acme", "sales/lead-14-acme", true},
		{"general/plan", "", false},
		{"general/:::", "", false},
	} {
		got, ok := Mend(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("Mend(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
