package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var addOp = verb.Op{
	Name:          "add",
	NotForSupport: true,
	Summary:       "Add items to a queue: payload= for one, items=[…] or from_sql= for up to 100, all or none unless partial=true. Needs read on the queue, and to be named by its adders Rule if it has one. A key already there adds nothing.",
	Args: []verb.Arg{
		{Name: "queue", Type: verb.String, Required: true, Summary: "The queue's name.", Example: "research"},
		{Name: "payload", Type: verb.String, Summary: "What the taker needs: text or JSON, at most 8 KB. Reference big things (#sales/leads/1103) instead of copying them. The payload is a copy from when it was added: carry the key to look up what may change, copy what will not.", Example: `{"lead": "#sales_leads/1103"}`},
		{Name: "title", Type: verb.String, Summary: "One line a person reads in lists; at most 200 bytes."},
		{Name: "key", Type: verb.String, Summary: "Your name for the item, such as lead-1103: adding the same key again adds nothing, even after it is done."},
		{Name: "not_before", Type: verb.String, Summary: "Not taken before this time (2026-12-01T09:00:00Z) or span (2h, 3d); at most 30 days."},
		{Name: "items", Type: verb.List, Summary: `Several items: [{"payload":…, "title":…, "key":…, "not_before":…}], up to 100.`},
		fromSQLArg,
		{Name: "partial", Type: verb.Boolean, Summary: "With items=, add the ones that pass and list the ones refused, instead of adding none."},
		{Name: "declare", Type: verb.String, Summary: "Break a Rule on the queue on purpose, saying why; recorded for the librarian."},
	},
	Mutates: true,
	Example: []string{"queue", "research", "payload", `{"lead": "#sales_leads/1103"}`, "title", "Qualify Northwind", "key", "lead-1103"},
	Build: func(args verb.Args) (verb.Work, error) {
		name, err := queueArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		var ins []newItem
		list, err := objects(args, "items")
		if err != nil {
			return verb.Work{}, err
		}
		sel, err := args.String("from_sql")
		if err != nil {
			return verb.Work{}, err
		}
		sel = strings.TrimSpace(sel)
		switch {
		case sel != "" && (len(list) > 0 || args.Has("payload") || args.Has("title") || args.Has("key") || args.Has("not_before")):
			return verb.Work{}, obs.E(obs.BadRequest, "argument from_sql is sent instead of items, payload, title, key and not_before, not with them", nil)
		case sel != "":
		case len(list) > 0 && (args.Has("payload") || args.Has("title") || args.Has("key")):
			return verb.Work{}, obs.E(obs.BadRequest, "argument items is sent instead of payload, title and key, not with them", nil)
		case len(list) > limits.ItemsPerAdd:
			return verb.Work{}, obs.Ef(obs.TooLarge, nil, "argument items holds more than %d items; split it into several adds", limits.ItemsPerAdd)
		case len(list) > 0:
			for k, m := range list {
				in, err := readNew("items", k, m)
				if err != nil {
					return verb.Work{}, err
				}
				ins = append(ins, in)
			}
		default:
			in, err := readNew("", -1, args)
			if err != nil {
				return verb.Work{}, err
			}
			if in.Payload == "" && in.Title == "" {
				return verb.Work{}, obs.E(obs.BadRequest, "argument payload is required (or title, or items=[…]): say what the taker needs", nil)
			}
			ins = append(ins, in)
		}
		partial, err := args.Bool("partial")
		if err != nil {
			return verb.Work{}, err
		}
		declare, err := args.String("declare")
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: store.FolderQueue + name + "/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			ins := ins
			if sel != "" {
				var ref *answer.Refusal
				if ins, ref, err = fromSQL(ctx, tx, sel); err != nil || ref != nil {
					return answer.Answer{Refusal: ref}, err
				}
				if len(ins) == 0 {
					tx.Unchanged()
					return answer.Answer{Body: fmt.Sprintf("queue add %s: the select returned no rows. Nothing was added.", name),
						Next: []answer.Call{answer.C("queue", "read", "queue", name)}}, nil
				}
			}
			a, err := Add(ctx, tx, name, ins, partial, strings.TrimSpace(declare), args)
			return touched(a, err, Touched{Queue: name})
		}}, nil
	},
}

// Add puts items in a queue as the caller. Keys already there add nothing
// and are not failures; an add that only met such keys changes nothing and
// uploads nothing. args is the call as sent, for the declare= retry.
func Add(ctx context.Context, tx *workspace.Tx, name string, ins []newItem, partial bool, declare string, args map[string]any) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, name, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	may, ref, err := s.mayAdd(ctx, "")
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	if _, err := settle(ctx, tx, s.q); err != nil {
		return answer.Answer{}, err
	}
	gate := grantcheck.NewGate(tx)
	var added []placed
	var dups, refused []string
	var stop *verdict
	var checks verdict
	for k, in := range ins {
		if _, err := tx.Conn.ExecContext(ctx, `SAVEPOINT item`); err != nil {
			return answer.Answer{}, obs.E(obs.Internal, "begin item savepoint", err)
		}
		p, err := put(ctx, tx, gate, s.q, in, nil, declare, "add")
		bad := ""
		switch {
		case err != nil && !partial:
			return answer.Answer{}, err
		case err != nil:
			bad = answer.Refuse(err).Why
			if bad == "" {
				bad = string(obs.CodeOf(err))
			}
		case p.dup != nil:
			dups = append(dups, dupLine(tx, s.people, *p.dup))
		case p.check.stops():
			if !partial {
				stop = &p.check
			} else {
				bad = "breaks " + strings.Join(brokenNames(p.check), ", ")
			}
		default:
			added = append(added, p)
			checks = p.check
		}
		if bad != "" {
			refused = append(refused, fmt.Sprintf("item %d: %s", k+1, bad))
			if _, err := tx.Conn.ExecContext(ctx, `ROLLBACK TO item`); err != nil {
				return answer.Answer{}, obs.E(obs.Internal, "roll back item", err)
			}
		}
		if _, err := tx.Conn.ExecContext(ctx, `RELEASE item`); err != nil {
			return answer.Answer{}, obs.E(obs.Internal, "release item savepoint", err)
		}
		if stop != nil {
			again := answer.Call{Verb: "queue", Op: "add"}
			for _, a := range []string{"queue", "payload", "title", "key", "not_before"} {
				if v, ok := args[a].(string); ok {
					again.Args = append(again.Args, answer.Arg{Name: a, Value: v})
				}
			}
			if len(ins) > 1 {
				again.Args = append(again.Args, answer.Arg{Name: "items", Value: "[…]"})
			}
			ans, err := stop.refusal(s.people, s.q.Name, "added", again)
			if err != nil {
				return answer.Answer{}, err
			}
			if len(ins) > 1 {
				ans.Refusal.Why = fmt.Sprintf("Item %d would break a Rule on queue %s. Nothing was added: send partial=true to add the rest.", k+1, s.q.Name)
			}
			return ans, nil
		}
	}
	if len(added) == 0 && len(refused) == 0 {
		tx.Unchanged()
		body := fmt.Sprintf("queue add %s: every key was already there; nothing was added, and nothing was written.\n  %s", s.q.Name, strings.Join(dups, "\n  "))
		return answer.Answer{Body: body, Next: []answer.Call{answer.C("queue", "list")}}, nil
	}
	return s.addReceipt(ctx, added, dups, refused, checks, may)
}

func brokenNames(v verdict) []string {
	var out []string
	for _, r := range rules.BrokenOnes(v.results) {
		out = append(out, fmt.Sprintf("Rule %d", r.Rule.ID))
	}
	return out
}

func (s *session) addReceipt(ctx context.Context, added []placed, dups, refused []string, last verdict, may string) (answer.Answer, error) {
	tx, q := s.tx, s.q
	w, err := s.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	var ids []string
	for _, p := range added {
		ids = append(ids, Short(p.id))
	}
	did := fmt.Sprintf("queue add %s  %s", q.Name, strings.Join(ids, ", "))
	if len(ids) > 5 {
		did = fmt.Sprintf("queue add %s  %s … %s  (%d items)", q.Name, ids[0], ids[len(ids)-1], len(ids))
	}
	c, err := countsOf(ctx, tx, q.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	changed := fmt.Sprintf("%s added · %s now waiting in %s", answer.Count(len(added), "item"), fmt.Sprint(c.Waiting+c.Later), q.Name)
	if !q.PausedAt.IsZero() {
		changed += " · the queue is paused, so nothing is taken until it is resumed"
	}
	var checks answer.Checks
	checks.Add("may add", may)
	checks.Add("Rules", last.rulesFinding(tx.DryRun))
	if r := addRefs(added); r != "" {
		checks.Add("references", r)
	}
	checks.Add("keys already there", fmt.Sprint(len(dups)))
	var body []string
	if len(dups) > 0 {
		body = append(body, "already there, not added again:\n  "+strings.Join(dups, "\n  "))
	}
	if len(refused) > 0 {
		body = append(body, fmt.Sprintf("refused, not added (%d):\n  %s", len(refused), strings.Join(refused, "\n  ")))
		checks.Add("partial", fmt.Sprintf("%d of %d added", len(added), len(added)+len(refused)))
	}
	st := &answer.Status{Did: did, Where: w, Changed: changed, Checked: checks}
	if len(added) > 0 {
		undo := answer.C("queue", "drop", "id", ID(added[0].id), "why", "…")
		if len(added) > 1 {
			// Every item added, not the first: a mistaken add of many is
			// taken back in one call.
			ids := make([]string, len(added))
			for k, a := range added {
				ids[k] = ID(a.id)
			}
			undo = answer.C("queue", "drop", "items", "["+strings.Join(ids, ", ")+"]", "why", "…")
		}
		st.Undo = &undo
		if !s.manages() {
			st.UndoNote = "you may drop an item you added while nobody has taken it"
		}
	}
	next := []answer.Call{answer.C("queue", "list"), answer.C("queue", "end", "queue", q.Name)}
	if s.takes() {
		next = append(next, answer.C("queue", "take", "queue", q.Name, "request_id", "<new>"))
	}
	return finish(tx, answer.Answer{Body: strings.Join(body, "\n"), Status: st, Next: next}), nil
}

// finish marks a dry run's answer.
func finish(tx *workspace.Tx, a answer.Answer) answer.Answer {
	if tx.DryRun && a.Status != nil {
		a.Status.Did += "  · dry run: not applied"
		a.Body = strings.TrimSpace("dry run: nothing was changed. Below is exactly what this call would do without dry_run=true.\n" + a.Body)
	}
	return a
}
