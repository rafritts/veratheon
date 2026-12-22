package queue_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb/verbtest"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// adders=[@sweepers] was made of Grants of read, so every
// other bot lost sight of the queue: the closer could not see where its
// leads came from, nor send a thin one back. Who adds is a Rule on the
// queue; everyone still sees it and its items.
func TestAddersLimitAddingAndHideNothing(t *testing.T) {
	s := newScene(t)
	made := s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}, "adders": []any{"@sweepers"},
		"description": "One lead from sales_leads. Done means a verdict."}).Render()
	has(t, made, "group everyone read on queues/vetting/", "only @sweepers add, with the takers and managers; everyone still sees the queue and its items",
		"queue op=change queue=vetting adders=[]")
	s.must(s.keeper, "create", verb.Args{"name": "outreach", "takers": []any{"@writer"}})

	// Everyone sees the queue and its items.
	s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": "Hooli", "key": "hooli"})
	read := s.must(s.writer, "read", verb.Args{"queue": "vetting"}).Render()
	has(t, read, "i1", "adders: only @sweepers (Rule ", "with the takers and managers")
	s.must(s.writer, "read", verb.Args{"id": 1})

	// Adding needs to be named by the Rule, or to take or manage.
	ref := s.do(s.writer, "add", verb.Args{"queue": "vetting", "payload": "Initech"})
	verbtest.Want(t, ref, obs.NotAnAdder)
	has(t, ref.Render(), "says only @sweepers add to queue vetting; its takers (@vetters) and managers add too. Nothing was added.",
		"@keeper, its custodian, adds you with queue op=change queue=vetting adders=[…]")
	s.must(s.vetter, "add", verb.Args{"queue": "vetting", "payload": "Umbrella"})
	s.must(s.keeper, "add", verb.Args{"queue": "vetting", "payload": "Globex"})
	if text := s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": "Acme"}).Render(); !strings.Contains(text, "names you among @sweepers") {
		t.Errorf("the add does not say the Rule let it:\n%s", text)
	}

	// declare= does not get round it: it is not a Rule on stored data.
	verbtest.Want(t, s.do(s.writer, "add", verb.Args{"queue": "vetting", "payload": "Initech", "declare": "I must"}), obs.NotAnAdder)

	// A taker passes an item back where it came from, whatever the Rule.
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "request_id": "v1"})
	s.must(s.vetter, "finish", verb.Args{"id": 1, "result": "good lead", "pass": "outreach"})
	took := s.must(s.writer, "take", verb.Args{"queue": "outreach", "request_id": "w1"}).Render()
	has(t, took, "to send back where it came from, add pass=<queue>: vetting")
	back := s.must(s.writer, "finish", verb.Args{"id": 5, "result": "thin: no phone", "pass": "vetting"}).Render()
	has(t, back, "passing i5 back to vetting, where it came from, returns work",
		// The closer read i17 taken → done and nothing said
		// it went back; outreach counted it among its drafts.
		"queue finish  i5  (sent back) · 1 item sent back to vetting",
		// "taken → done" first still read as finished.
		"i5 taken → sent back where it came from, result \"thin: no phone\" · i6 waiting in vetting for its next taker")
	hasNot(t, back, "→ done")
	has(t, s.must(s.writer, "read", verb.Args{"queue": "outreach"}).Render(), "1 done (1 sent back to vetting)")
	has(t, s.must(s.writer, "list", verb.Args{}).Render(), "1 done (1 passed on to outreach)", "1 done (1 sent back to vetting)")
	has(t, s.must(s.writer, "read", verb.Args{"id": 6}).Render(), "i5 outreach · sent back by you → i6 in vetting", "i1 vetting · passed by vetter → i5 in outreach", "sent back from i5 in queue outreach, finished by you; its result")

	// The Rule is shown where Rules are shown, and lifted with adders=[].
	listed := s.Do(s.A, s.keeper, s.lib, "rule", verb.Args{"action": "list"}).Render()
	has(t, listed, "Only @sweepers add to this queue")
	lifted := s.must(s.keeper, "change", verb.Args{"queue": "vetting", "adders": []any{}}).Render()
	has(t, lifted, "removed: everyone who sees queue vetting adds to it")
	s.must(s.writer, "add", verb.Args{"queue": "vetting", "payload": "Initech"})
}

// The library had no way to say who adds without hiding the
// queue; library op=rule points at queue op=change, which keeps the Rule
// and the queue together.
func TestTheAddersRuleIsMadeWithTheQueueVerb(t *testing.T) {
	s := newScene(t)
	s.line()
	ref := s.Do(s.A, s.keeper, s.lib, "rule", verb.Args{"action": "add", "on": "queues/research/", "kind": "adders"})
	verbtest.Want(t, ref, obs.BadRequest)
	has(t, ref.Render(), "queue op=change queue=<name> adders=")
	open := s.must(s.keeper, "change", verb.Args{"queue": "research", "adders": []any{"@sweepers"}}).Render()
	has(t, open, "every bot may take from research (everyone write), and a taker adds, so the Rule limits nobody")
	// Removing it through library op=rule is refused the same way, with
	// the queue op=change that lifts it.
	id := regexp.MustCompile(`Rule (\d+) made on queues/research/`).FindStringSubmatch(open)
	if id == nil {
		t.Fatalf("no Rule number in:\n%s", open)
	}
	rm := s.Do(s.A, s.keeper, s.lib, "rule", verb.Args{"action": "remove", "id": id[1]})
	verbtest.Want(t, rm, obs.BadRequest)
	has(t, rm.Render(), "queue research's adders Rule", "fix:     queue op=change queue=research adders=[]")
	has(t, s.must(s.writer, "read", verb.Args{"queue": "research"}).Render(), "adders: only @sweepers")
}

// One finish that sent several items back said the same sentence about the
// adders Rule once per item; it names them together.
func TestItemsSentBackTogetherShareOneSentence(t *testing.T) {
	s := newScene(t)
	s.must(s.keeper, "create", verb.Args{"name": "vetting", "takers": []any{"@vetters"}, "adders": []any{"@sweepers"},
		"description": "One lead from sales_leads. Done means a verdict."})
	s.must(s.keeper, "create", verb.Args{"name": "outreach", "takers": []any{"@writer"}})
	s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": "Hooli", "key": "hooli"})
	s.must(s.sales, "add", verb.Args{"queue": "vetting", "payload": "Initech", "key": "initech"})
	s.must(s.vetter, "take", verb.Args{"queue": "vetting", "n": 2, "request_id": "v1"})
	s.must(s.vetter, "finish", verb.Args{"items": []any{
		map[string]any{"id": 1, "result": "good lead", "pass": "outreach"},
		map[string]any{"id": 2, "result": "good lead", "pass": "outreach"},
	}})
	s.must(s.writer, "take", verb.Args{"queue": "outreach", "n": 2, "request_id": "w1"})
	back := s.must(s.writer, "finish", verb.Args{"items": []any{
		map[string]any{"id": 3, "result": "thin: no phone", "pass": "vetting"},
		map[string]any{"id": 4, "result": "thin: no email", "pass": "vetting"},
	}}).Render()
	has(t, back, "passing i3, i4 back to vetting, where they came from, returns work")
	if n := strings.Count(back, "returns work"); n != 1 {
		t.Errorf("the sentence is said %d times, want once:\n%s", n, back)
	}
}
