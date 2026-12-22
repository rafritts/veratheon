package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/comment"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// readResult reads a result's references, keeps them for backlinks, and
// returns the checked: line's words on them.
func readResult(ctx context.Context, tx *workspace.Tx, gate *grantcheck.Gate, id int64, result string) (string, error) {
	t, err := comment.ReadText(ctx, tx, gate, result, limits.CommentRefs)
	if err != nil {
		return "", err
	}
	return t.Finding, keepRefs(ctx, tx, id, t.Found)
}

// receipt is the status block of a finish.
func (f *finisher) receipt(ctx context.Context, done []finished, refused []string) (answer.Answer, error) {
	tx := f.tx
	var fresh []finished
	for _, d := range done {
		if !d.repeat {
			fresh = append(fresh, d)
		}
	}
	first := fresh[0]
	from := first.it.Queue
	var ids, changes, targets, backTo []string
	seenTarget := map[string]bool{}
	passes, backs := 0, 0
	var checks answer.Checks
	allBack := true
	for _, d := range fresh {
		ids = append(ids, Short(d.it.ID))
		// "taken → done" before "sent back" read as finished
		// work, so an item sent back says so first.
		c := fmt.Sprintf("%s %s → done", Short(d.it.ID), d.was)
		if sentBack(d) {
			c = fmt.Sprintf("%s %s → sent back where it came from", Short(d.it.ID), d.was)
		} else {
			allBack = false
		}
		if len(fresh) == 1 {
			c += ", result " + quote(d.it.Result, 80)
		}
		for _, p := range d.passed {
			if !seenTarget[p.queue] {
				seenTarget[p.queue] = true
				if p.back {
					backTo = append(backTo, p.queue)
				} else {
					targets = append(targets, p.queue)
				}
			}
			if p.dup != nil {
				c += fmt.Sprintf(" · pass to %s added nothing: %s", p.queue, dupLine(tx, f.people, *p.dup))
				continue
			}
			if p.back {
				backs++
			} else {
				passes++
			}
			c += fmt.Sprintf(" · %s waiting in %s", Short(p.id), p.queue)
			// Bots asked how an item sent back comes back: it is
			// an ordinary waiting item there.
			if p.back {
				c += " for its next taker"
			}
		}
		changes = append(changes, c)
	}
	state := "done"
	if allBack {
		state = "sent back"
	}
	did := fmt.Sprintf("queue finish  %s  (%s)", strings.Join(ids, ", "), state)
	if passes > 0 {
		did += fmt.Sprintf(" · %s passed on to %s", answer.Count(passes, "item"), strings.Join(targets, ", "))
	}
	if backs > 0 {
		did += fmt.Sprintf(" · %s sent back to %s", answer.Count(backs, "item"), strings.Join(backTo, ", "))
	}
	// A bot spent a call checking the next taker would see its result, as
	// payload= is the new item's own, so the receipt says so.
	if passes+backs == 1 {
		did += " · the next taker is shown this result"
	} else if passes+backs > 1 {
		did += " · the next takers are shown the results"
	}
	targets = append(targets, backTo...)
	passes += backs
	s := f.sessions[from+"/write"]
	w, err := s.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	if len(targets) > 0 {
		w = strings.Replace(w, "queue "+from, "queue "+from+" → "+strings.Join(targets, ", "), 1)
	}
	checks.Add("standing", first.standing)
	if len(targets) > 0 {
		checks.Add("pass", passMay(fresh))
		checks.Add("Rules on the next queue", passRules(fresh))
	}
	if r := refsAcross(fresh); r != "" {
		checks.Add("references", r)
	}
	if len(done) > len(fresh) {
		checks.Add("already finished by you", fmt.Sprint(len(done)-len(fresh)))
	}
	var body string
	if len(refused) > 0 {
		body = fmt.Sprintf("not finished (%d), still as they were:\n  %s", len(refused), strings.Join(refused, "\n  "))
		checks.Add("partial", fmt.Sprintf("%d of %d finished", len(fresh), len(fresh)+len(refused)))
	}
	noUndo := fmt.Sprintf("a finished item is not reopened: queue op=requeue id=%s why=… (manage on queues/%s/) puts it back", ID(first.it.ID), from)
	if passes > 0 {
		noUndo += ", and queue op=drop takes back a pass"
	}
	if !s.manages() {
		noUndo = "final for you: only " + s.managers(ctx) + " can requeue it"
		if passes > 0 {
			noUndo += " or drop a pass"
		}
	}
	st := &answer.Status{Did: did, Where: w, Changed: strings.Join(changes, " · "), Checked: checks, NoUndo: noUndo}
	next := []answer.Call{answer.C("queue", "take", "queue", from, "request_id", "<new>")}
	return finish(tx, answer.Answer{Body: body, Status: st, Next: next}), nil
}

// sentBack says the item went back to the queue it came from, adding an
// item there.
func sentBack(d finished) bool {
	for _, p := range d.passed {
		if p.back && p.dup == nil {
			return true
		}
	}
	return false
}

// passRules is what the Rules on the passes' queues said, over every item
// finished: the Rules ran once for each pass that added an item.
func passRules(done []finished) string {
	var parts []string
	seen := map[string]bool{}
	added := false
	for _, d := range done {
		for _, p := range d.passed {
			if p.id == 0 {
				continue
			}
			added = true
			if p.rules != "" && !seen[p.queue+"\x00"+p.rules] {
				seen[p.queue+"\x00"+p.rules] = true
				parts = append(parts, p.queue+": "+p.rules)
			}
		}
	}
	switch {
	case len(parts) > 0:
		return strings.Join(parts, "; ")
	case added:
		return "none on the queues passed to"
	}
	return "not run (nothing new was added)"
}

func prefixAll(pre string, xs []string, suf string) []string {
	out := make([]string, len(xs))
	for k, x := range xs {
		out[k] = pre + x + suf
	}
	return out
}

// passMay is the checked: line's words on what let the caller pass items
// on, once per distinct reason.
func passMay(fresh []finished) string {
	// One finish that sent four items back said the same sentence four
	// times, once per item, so items that share a sentence are named in it
	// together.
	const slot = "\x00"
	var keys []string
	items := map[string][]string{}
	for _, d := range fresh {
		short := Short(d.it.ID)
		for _, p := range d.passed {
			if p.may == "" {
				continue
			}
			key := strings.Replace(p.may, "passing "+short+" back", "passing "+slot+" back", 1)
			if _, ok := items[key]; !ok {
				keys = append(keys, key)
			}
			if key != p.may {
				items[key] = append(items[key], short)
			} else {
				items[key] = nil
			}
		}
	}
	out := make([]string, len(keys))
	for i, key := range keys {
		line := key
		if len(items[key]) > 1 {
			line = strings.Replace(line, "where it came from", "where they came from", 1)
		}
		out[i] = strings.Replace(line, slot, strings.Join(items[key], ", "), 1)
	}
	return strings.Join(out, "; ")
}

// refsAcross is the checked: line's words on the references in every
// result: each finding once, with the items it is about ("#issues/1
// found (i2)"), and nothing for results with none. When only the first
// item's references were reported, a bad reference in the third
// result went unseen.
func refsAcross(fresh []finished) string {
	var findings []string
	items := map[string][]string{}
	for _, d := range fresh {
		if d.finding == "" {
			continue
		}
		if items[d.finding] == nil {
			findings = append(findings, d.finding)
		}
		items[d.finding] = append(items[d.finding], Short(d.it.ID))
	}
	var out []string
	for _, f := range findings {
		out = append(out, f+" ("+strings.Join(items[f], ", ")+")")
	}
	return strings.Join(out, " · ")
}
