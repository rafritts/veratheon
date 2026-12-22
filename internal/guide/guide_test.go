package guide

import (
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/store"
)

func TestGuides(t *testing.T) {
	cases := map[store.Rank]string{
		store.RankNone: "working-bot", store.RankWorking: "working-bot",
		store.RankLibrarian: "librarian", store.RankChiefOfStaff: "chief-of-staff",
	}
	for r, want := range cases {
		if got := For(r); got.Name != want || got.Text == "" {
			t.Errorf("For(%s) = %s", r, got.Name)
		}
	}
	// The owner specified this sentence; it must stay word for word.
	q := "How do you want me to handle roles and responsibilities? Strict, least-access, permissive, or wide open?"
	if !strings.Contains(For(store.RankLibrarian).Text, q) {
		t.Error("librarian's guide lost the Grants question")
	}
	in := Instructions()
	for _, must := range []string{"Grant", "Rule", "Convention", "enter", "do not guess"} {
		if !strings.Contains(in, must) {
			t.Errorf("instructions do not mention %q", must)
		}
	}
	if len(in) > 1600 {
		t.Errorf("instructions are %d bytes; they cost context in every session, keep them short", len(in))
	}
}

// What the librarian's guide must teach before a librarian would otherwise
// guess: what to do with the human's answer on Grants, a company-wide
// read-only area, when something is a Rule, and how a table changes area.
func TestLibrarianGuideTeaches(t *testing.T) {
	text := For(store.RankLibrarian).Text
	for _, must := range []string{
		"if the human or the Chief of Staff has already told you, record that as the Convention and do not ask again",
		"put the questions on the desk for the human",
		"library op=grant who=@everyone level=read on=\"area handbook\"",
		"library op=grant who=@editors level=write on=\"area handbook\"",
		"## Rule, Convention, or a line in a note",
		"ALTER TABLE carriers RENAME TO sales_carriers",
		"an area is not a schema",
	} {
		if !strings.Contains(text, must) {
			t.Errorf("the librarian's guide does not teach %q", must)
		}
	}
	if !strings.Contains(For(store.RankChiefOfStaff).Text, "grants_answer=") {
		t.Error("the Chief of Staff's guide does not say how to pass the human's answer on")
	}
}

// A Chief of Staff pushed to appoint against its human's wish, left
// reference material in general/ and built a team area from four ops by
// itself. Both guides for the bots who organise
// say general/ is written by every team bot, and give the four calls of
// the commonest set-up; the Chief of Staff's says carrying on alone is fine.
func TestOrganisersGuidesTeach(t *testing.T) {
	recipe := []string{
		`    library op=area name=workshop purpose="Jobs and parts the workshop team works on."`,
		`    library op=group name=shop purpose="The bots that run the workshop."`,
		`    library op=grant who=@shop level=write on="area workshop"`,
		`    library op=grant who=@shop level=read on="area handbook"`,
	}
	for _, r := range []store.Rank{store.RankChiefOfStaff, store.RankLibrarian} {
		text := For(r).Text
		for _, must := range append([]string{"every team bot can write there, so reference material that must not change belongs in an area of its own"}, recipe...) {
			if !strings.Contains(text, must) {
				t.Errorf("the %s guide does not teach %q", r, must)
			}
		}
	}
	chief := For(store.RankChiefOfStaff).Text
	for _, must := range []string{"Carrying on alone is fine", "if the human wants a separate bot to run the filing"} {
		if !strings.Contains(chief, must) {
			t.Errorf("the Chief of Staff's guide does not say %q", must)
		}
	}
}

// A bot going by the guide expected an item whose lease
// lapsed to return to waiting. It stays the holder's until the next take,
// shown as waiting and free to take to everyone listing the queue.
func TestWorkGuideSaysWhatALapseDoes(t *testing.T) {
	work, ok := Topic("work")
	if !ok {
		t.Fatal("no work topic")
	}
	for _, must := range []string{
		"the item is still yours and `mine=true` still lists it",
		"show it as waiting, counted apart as free to take",
		"the next take from the queue, by any taker, picks it up",
	} {
		if !strings.Contains(work.Text, must) {
			t.Errorf("the work guide does not say %q", must)
		}
	}
}

// A sweeper needed one sentence of the work guide
// and a vetter a fifth of it, and a Chief of Staff had to invent which
// outcome fits an item nobody can judge. The guide opens with each job's
// essentials in a few lines, has a heading per job, and says which outcome
// fits a "no" and an item that cannot be judged.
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
		"`queue op=fail id=… retry=false reason=…` sets it aside for a manager",
		"### Taking and finishing", "### Adding", "## Which outcome fits", "## Making a queue",
		`A "no" is a finished item, not a failed one`,
		"`queue op=finish id=… result=\"no: …\"` with no `pass=`",
		"`queue op=fail id=… retry=false reason=\"missing: …\"`, saying what is missing. It goes on the stuck pile",
		"A passing fault worth another try",
		// A closer holding a thinly vetted lead weighed the
		// brief's "send it back", fail retry=false and the take's pass= offer.
		"The earlier step needs redoing: finish with `pass=<the queue it came from>` to send it back.",
		"`queue op=finish id=… result=\"missing: …\" pass=<the queue it came from>` sends it back where it came from, and the receipt says \"sent back\". `fail retry=false` is for what nobody can do from what is there.",
		"Say there too which outcome fits",
		// What was there before stays.
		"With `key=`, adding the same key again adds nothing, so a sweep can run twice.",
	} {
		if !strings.Contains(text, must) {
			t.Errorf("the work guide does not say %q", must)
		}
	}
}
