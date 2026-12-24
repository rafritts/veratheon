package guide

import (
	"strings"
	"testing"
)

func TestGuides(t *testing.T) {
	main := Main()
	if main.Name != "tyrant" || main.Text == "" {
		t.Fatalf("Main() = %+v", main)
	}
	if !strings.Contains(main.Text, "Tyrant") {
		t.Error("main guide should introduce Tyrant")
	}
	in := Instructions()
	for _, must := range []string{"Rule", "Convention", "enter", "do not guess"} {
		if !strings.Contains(in, must) {
			t.Errorf("instructions do not mention %q", must)
		}
	}
	if len(in) > 1600 {
		t.Errorf("instructions are %d bytes; keep them short", len(in))
	}
}

func TestWorkGuideSaysWhatALapseDoes(t *testing.T) {
	work, ok := Topic("work")
	if !ok {
		t.Fatal("no work topic")
	}
	for _, must := range []string{
		"the item is still yours and `mine=true` still lists it",
		"show it as waiting, counted apart as free to take",
		"the next take from the queue picks it up",
	} {
		if !strings.Contains(work.Text, must) {
			t.Errorf("the work guide does not say %q", must)
		}
	}
}

func TestWorkGuideOpensByJobAndSaysWhichOutcomeFits(t *testing.T) {
	work, _ := Topic("work")
	text := work.Text
	start := strings.Index(text, "In short, by job")
	body := strings.Index(text, "A queue is a named line of work")
	if start < 0 || body < start || strings.Count(text[start:body], "\n") > 7 {
		t.Errorf("the work guide does not open with a short block by job:\n%s", text[:max(body, 0)])
	}
	for _, must := range []string{
		"adding the same key again adds nothing, so a sweep can run twice",
		"`queue op=take queue=… n=3 request_id=<new>`, then `queue op=finish id=… result=… pass=<next queue>`",
		"### Taking and finishing", "### Adding", "## Which outcome fits", "## Making a queue",
		`A "no" is a finished item, not a failed one`,
		"`queue op=finish id=… result=\"no: …\"` with no `pass=`",
		"`queue op=fail id=… retry=false reason=\"missing: …\"`, saying what is missing. It goes on the stuck pile",
		"A passing fault worth another try",
		"The earlier step needs redoing: finish with `pass=<the queue it came from>` to send it back.",
		"Say there too which outcome fits",
		"With `key=`, adding the same key again adds nothing, so a sweep can run twice.",
	} {
		if !strings.Contains(text, must) {
			t.Errorf("the work guide does not say %q", must)
		}
	}
}
