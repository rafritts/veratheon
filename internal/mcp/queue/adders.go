package queue

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Who sees a queue and who adds to it are two things. Read on
// queues/<name>/ lets a bot see the queue and its items; adding needs read
// and, when the queue has an adders Rule, being named by it. A queue's
// takers and managers always add. Limiting the adders with Grants of read
// once hid the queue from everyone else, so a closer could not
// see where its leads came from or send one back.

// AddersRule is the adders Rule in force on queue name, or nil.
func AddersRule(ctx context.Context, tx *workspace.Tx, name string) (*rules.Rule, error) {
	all, err := rules.InForce(ctx, tx.Conn)
	if err != nil {
		return nil, err
	}
	on := rules.On{Kind: rules.OnFolder, Name: store.FolderQueue + name + "/"}
	for _, r := range all {
		if r.Kind == rules.Adders && r.On == on {
			return &r, nil
		}
	}
	return nil, nil
}

// names says whether an adders Rule names the caller, by name or by one
// of its groups.
func names(r *rules.Rule, c workspace.Caller) bool {
	for _, w := range r.Params.Who {
		if strings.EqualFold(w, c.Name) || slices.ContainsFunc(c.Groups, func(g string) bool { return strings.EqualFold(g, w) }) {
			return true
		}
	}
	return false
}

// mayAdd checks the caller may add to the queue, read already checked.
// back names the item being passed back to the queue it came from: that
// returns work, so the adders Rule does not stop it. The answer is the
// checked: line's words on what let the caller add.
func (s *session) mayAdd(ctx context.Context, back string) (string, *answer.Refusal, error) {
	tx := s.tx
	r, err := AddersRule(ctx, tx, s.q.Name)
	if err != nil {
		return "", nil, err
	}
	readLine := "read on " + s.q.Folder() + " lets you add"
	if r == nil {
		return readLine + "; no Rule limits who adds", nil, nil
	}
	t := folder(s.q.Name)
	d, err := tx.Decide(grants.Write, t)
	if err != nil {
		return "", nil, err
	}
	switch {
	case d.Allowed:
		if d.Override {
			if err := tx.Allow(grants.Write, t); err != nil {
				return "", nil, err
			}
		}
		return fmt.Sprintf("Rule %d limits adding to %s; you take from %s, and a taker adds", r.ID, rules.AddersNamed(r.Params.Who), s.q.Name), nil, nil
	case tx.Caller.Rank == store.RankLibrarian || tx.Caller.Rank == store.RankHuman:
		return fmt.Sprintf("Rule %d limits adding to %s; you manage every queue, and a manager adds", r.ID, rules.AddersNamed(r.Params.Who)), nil, nil
	case back != "":
		return fmt.Sprintf("Rule %d limits adding new work to %s; passing %s back to %s, where it came from, returns work", r.ID, rules.AddersNamed(r.Params.Who), back, s.q.Name), nil, nil
	case names(r, tx.Caller):
		return fmt.Sprintf("%s; Rule %d names you among %s", readLine, r.ID, rules.AddersNamed(r.Params.Who)), nil, nil
	}
	return "", s.notAnAdder(ctx, r), nil
}

// nothingAdded ends a refused add; queue op=end, refused alike, says
// otherwise.
const nothingAdded = "Nothing was added."

// notAnAdder refuses an add the adders Rule does not allow, naming the
// Rule, who may add, and who changes it.
func (s *session) notAnAdder(ctx context.Context, r *rules.Rule) *answer.Refusal {
	who := rules.AddersNamed(r.Params.Who)
	var takers []string
	if g, err := LoadGrants(ctx, s.tx); err == nil {
		if as, err := g.Of(ctx, s.tx, s.q); err == nil {
			for _, a := range as {
				if a.Takes() && !a.Custody() {
					w := "@" + a.Group
					if a.Group == "" {
						w = "@" + s.people.Name(a.PrincipalID)
					}
					takers = append(takers, w)
				}
			}
		}
	}
	also := "its takers and managers add too"
	if len(takers) > 0 {
		also = "its takers (" + strings.Join(takers, ", ") + ") and managers add too"
	}
	why := fmt.Sprintf("Rule %d on %s says only %s add to queue %s; %s. %s", r.ID, s.q.Folder(), who, s.q.Name, also, nothingAdded)
	ask := fmt.Sprintf("whoever manages queue %s adds you with queue op=change queue=%s adders=[…]", s.q.Name, s.q.Name)
	var fix *answer.Call
	if c, ok, err := store.CustodyOfPath(ctx, s.tx.Conn, s.q.Folder()); err == nil && ok && c.Custodian != "" && c.Custodian != s.tx.Caller.ID {
		name := s.people.Name(c.Custodian)
		call := answer.C("comment", "add", "on", "@"+name, "body", "Please let me add to queue "+s.q.Name+": …")
		fix = &call
		ask = fmt.Sprintf("@%s, its custodian, adds you with queue op=change queue=%s adders=[…]", name, s.q.Name)
	}
	return &answer.Refusal{Code: obs.NotAnAdder, Why: why + " " + strings.ToUpper(ask[:1]) + ask[1:] + ".",
		Missing: fmt.Sprintf("being named by Rule %d (%s)", r.ID, r.Requires()), Fix: fix, Custodian: s.custodian(ctx)}
}

// setAdders makes the queue's adders Rule name exactly who, replacing the
// one in force; an empty who removes it, so everyone who sees the queue
// adds. It says what changed, "" for nothing.
func setAdders(ctx context.Context, tx *workspace.Tx, q store.Queue, who []holder) (string, *rules.Rule, error) {
	old, err := AddersRule(ctx, tx, q.Name)
	if err != nil {
		return "", nil, err
	}
	var want []string
	for _, h := range who {
		n := h.group
		if n == "" {
			n = h.botName
		}
		if !slices.Contains(want, n) {
			want = append(want, n)
		}
	}
	if old != nil && slices.Equal(old.Params.Who, want) {
		return "", old, nil
	}
	if old == nil && len(want) == 0 {
		return "", nil, nil
	}
	if old != nil {
		if err := rules.Remove(ctx, tx.Conn, old.ID, tx.Caller.ID, tx.Now); err != nil {
			return "", nil, err
		}
	}
	if len(want) == 0 {
		return fmt.Sprintf("Rule %d removed: everyone who sees queue %s adds to it", old.ID, q.Name), nil, nil
	}
	p, err := rules.Normalize(rules.Adders, rules.Params{Who: want})
	if err != nil {
		return "", nil, err
	}
	r, err := rules.Insert(ctx, tx.Conn, rules.Rule{On: rules.On{Kind: rules.OnFolder, Name: q.Folder()}, Kind: rules.Adders, Params: p,
		Statement: rules.DefaultStatement(rules.Adders, p), MadeBy: tx.Caller.ID, MadeAt: tx.Now})
	if err != nil {
		return "", nil, err
	}
	changed := fmt.Sprintf("Rule %d made on %s: only %s add, with the takers and managers; everyone who sees the queue still sees its items", r.ID, q.Folder(), rules.AddersNamed(want))
	if old != nil {
		changed = fmt.Sprintf("Rule %d replaced by Rule %d: only %s add, with the takers and managers", old.ID, r.ID, rules.AddersNamed(want))
	}
	return changed, &r, nil
}

// addersLine is who adds, as queue op=read says it. passedOn says work
// was passed on from the queue, which a later taker may send back here
// whatever the Rule: a bot read "only @sweeper" and did not expect work
// to come back.
func addersLine(r *rules.Rule, q store.Queue, passedOn bool) string {
	if r == nil {
		return fmt.Sprintf("adders: everyone who sees it · queue op=change queue=%s adders=[…] limits who adds", q.Name)
	}
	back := ""
	if passedOn {
		back = "; work it passed on may also be sent back here"
	}
	return fmt.Sprintf("adders: only %s (Rule %d), with the takers and managers%s · queue op=change queue=%s adders=[…] changes it, adders=[] lifts it", rules.AddersNamed(r.Params.Who), r.ID, back, q.Name)
}
