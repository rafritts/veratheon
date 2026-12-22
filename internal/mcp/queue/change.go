package queue

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var changeOp = verb.Op{
	Name:          "change",
	NotForSupport: true,
	Summary:       "Change a queue: pause or resume it, its description, lease, attempts or adders, or remove it once nothing in it is open. Who takes and who sees it are Grants on queues/<name>/ (write takes, read sees): library op=grant and op=revoke change them. Needs manage on the queue.",
	Args: []verb.Arg{
		{Name: "queue", Type: verb.String, Required: true, Summary: "The queue's name.", Example: "research"},
		{Name: "paused", Type: verb.Boolean, Summary: "true stops takes (adds still work); false resumes."},
		{Name: "note", Type: verb.String, Summary: "Why it is paused; takers are shown it."},
		{Name: "description", Type: verb.String, Summary: "What an item is and what done means."},
		{Name: "lease", Type: verb.String, Summary: "How long a take or extend holds an item when it asks for nothing else, such as 45m. Leases already given keep their end."},
		{Name: "lease_max", Type: verb.String, Summary: "The most one take or extend may ask for, such as 4h, at least the lease; none: the lease is the most. Holds managers too."},
		{Name: "attempts", Type: verb.Integer, Summary: "Tries before the stuck pile, 1 to 20."},
		{Name: "adders", Type: verb.List, Summary: "Who may add, besides the takers and managers: [\"@sweepers\"] makes or replaces the queue's adders Rule; [] lifts it, so everyone who sees the queue adds."},
		{Name: "remove", Type: verb.Boolean, Summary: "true removes the queue; refused while any item is waiting, taken or stuck."},
	},
	Mutates: true,
	Example: []string{"queue", "research", "paused", "true", "note", "source site is down"},
	Build: func(args verb.Args) (verb.Work, error) {
		name, err := queueArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		c, err := readChange(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			a, err := Change(ctx, tx, name, c)
			return touched(a, err, Touched{Queue: name, Removed: c.Remove})
		}}, nil
	},
}

// Changing is what a change sets; nil leaves a setting as it is.
type Changing struct {
	Paused       *bool
	Note         string
	Description  *string
	LeaseMinutes *int
	LeaseMax     *int // minutes; 0 clears it
	Attempts     *int
	Adders       *[]string // names without @; empty lifts the adders Rule
	Remove       bool
}

func readChange(args verb.Args) (Changing, error) {
	var c Changing
	if args.Has("paused") {
		b, err := args.Bool("paused")
		if err != nil {
			return c, err
		}
		c.Paused = &b
	}
	n, err := args.String("note")
	if err != nil {
		return c, err
	}
	if c.Note, err = text("note", strings.TrimSpace(n), limits.ItemNoteBytes, false); err != nil {
		return c, err
	}
	if args.Has("description") {
		d, err := args.String("description")
		if err != nil {
			return c, err
		}
		d, err = text("description", strings.TrimSpace(d), limits.QueueDescBytes, false)
		if err != nil {
			return c, err
		}
		c.Description = &d
	}
	if lease, err := leaseArg(args, "lease"); err != nil {
		return c, err
	} else if lease > 0 {
		m := int(lease / time.Minute)
		c.LeaseMinutes = &m
	}
	if s, _ := args["lease_max"].(string); strings.EqualFold(strings.TrimSpace(s), "none") {
		zero := 0
		c.LeaseMax = &zero
	} else if max, err := leaseArg(args, "lease_max"); err != nil {
		return c, obs.E(obs.BadRequest, "argument lease_max must be a time such as 4h, from 1m to 24h, or none", nil)
	} else if max > 0 {
		m := int(max / time.Minute)
		c.LeaseMax = &m
	}
	if args.Has("attempts") {
		a, err := attemptsArg(args)
		if err != nil {
			return c, err
		}
		c.Attempts = &a
	}
	if args.Has("adders") {
		a, err := whoList(args, "adders")
		if err != nil {
			return c, err
		}
		if a == nil {
			a = []string{}
		}
		c.Adders = &a
	}
	if c.Remove, err = args.Bool("remove"); err != nil {
		return c, err
	}
	if c.Remove && (c.Paused != nil || c.Description != nil || c.LeaseMinutes != nil || c.LeaseMax != nil || c.Attempts != nil || c.Adders != nil) {
		return c, obs.E(obs.BadRequest, "argument remove is sent alone", nil)
	}
	if !c.Remove && c.Paused == nil && c.Description == nil && c.LeaseMinutes == nil && c.LeaseMax == nil && c.Attempts == nil && c.Adders == nil {
		return c, obs.E(obs.BadRequest, "send at least one of paused, description, lease, lease_max, attempts, adders or remove", nil)
	}
	return c, nil
}

// Change changes a queue's settings, or removes it.
func Change(ctx context.Context, tx *workspace.Tx, name string, c Changing) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, name, grants.Read)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	standing, ref, err := s.mayManage(ctx, "Changing queue "+s.q.Name)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	if c.Remove {
		return s.remove(ctx, standing)
	}
	q, before := s.q, settings(s.q)
	var changes []string
	if c.Paused != nil && *c.Paused != !q.PausedAt.IsZero() {
		if *c.Paused {
			q.PausedAt, q.PausedBy, q.PausedNote = tx.Now, tx.Caller.ID, c.Note
			changes = append(changes, "paused: takes are refused, adds still work")
		} else {
			q.PausedAt, q.PausedBy, q.PausedNote = time.Time{}, "", ""
			changes = append(changes, "resumed: takes hand out items again")
		}
	} else if c.Paused != nil && *c.Paused && c.Note != "" && c.Note != q.PausedNote {
		q.PausedNote = c.Note
		changes = append(changes, "pause note changed")
	}
	if c.Description != nil && *c.Description != q.Description {
		q.Description, q.DescribedAt = *c.Description, tx.Now
		changes = append(changes, "description changed: each bot's next take shows it whole")
	}
	if c.LeaseMinutes != nil && *c.LeaseMinutes != q.LeaseMinutes {
		changes = append(changes, fmt.Sprintf("lease %s → %s (leases given keep their end)", left(q.Lease()), left(time.Duration(*c.LeaseMinutes)*time.Minute)))
		q.LeaseMinutes = *c.LeaseMinutes
	}
	if c.LeaseMax != nil && *c.LeaseMax != q.LeaseMaxMinutes {
		was := q.LeaseCap()
		q.LeaseMaxMinutes = *c.LeaseMax
		changes = append(changes, fmt.Sprintf("most one take or extend may ask for %s → %s (%s)", left(was), left(q.LeaseCap()), capName(q)))
	}
	if err := leaseWithinMax(q.LeaseMinutes, q.LeaseMaxMinutes); err != nil {
		fix := answer.C("queue", "change", "queue", q.Name, "lease", spanArg(q.Lease()), "lease_max", spanArg(q.Lease()))
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.BadRequest, Fix: &fix,
			Why: fmt.Sprintf("queue %s's lease (%s) would be over its lease_max (%s): send both, or lease_max=none to let the lease be the most. Nothing was changed.",
				q.Name, left(q.Lease()), left(time.Duration(q.LeaseMaxMinutes)*time.Minute))}}, nil
	}
	if c.Attempts != nil && *c.Attempts != q.Attempts {
		changes = append(changes, fmt.Sprintf("attempts %d → %d", q.Attempts, *c.Attempts))
		q.Attempts = *c.Attempts
	}
	if c.Adders != nil {
		who, ref, err := resolveAll(ctx, tx, *c.Adders)
		if err != nil || ref != nil {
			return answer.Answer{Refusal: ref}, err
		}
		ch, _, err := setAdders(ctx, tx, q, who)
		if err != nil {
			return answer.Answer{}, err
		}
		if ch != "" {
			if len(who) > 0 {
				if open, err := s.everyoneTakes(ctx); err != nil {
					return answer.Answer{}, err
				} else if open {
					ch += "; but every bot may take from " + q.Name + " (everyone write), and a taker adds, so the Rule limits nobody until that Grant is revoked"
				}
			}
			changes = append(changes, ch)
		}
	}
	if len(changes) == 0 {
		tx.Unchanged()
		return answer.Answer{Body: fmt.Sprintf("Queue %s is already so; nothing was changed, and nothing was written.", q.Name),
			Next: []answer.Call{answer.C("queue", "read", "queue", q.Name)}}, nil
	}
	if err := store.SaveQueue(ctx, tx.Conn, q); err != nil {
		return answer.Answer{}, err
	}
	if after := settings(q); after != before {
		if err := record(ctx, tx, store.StructQueue, q.Folder(), before, after); err != nil {
			return answer.Answer{}, err
		}
	}
	w, err := s.where(ctx)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("standing", standing)
	st := &answer.Status{Did: "queue change  " + q.Name, Where: w, Changed: strings.Join(changes, " · "), Checked: checks}
	if c.Paused != nil {
		undo := answer.C("queue", "change", "queue", q.Name, "paused", fmt.Sprint(!*c.Paused))
		st.Undo = &undo
	} else {
		st.NoUndo = "change it back with another queue op=change"
	}
	return finish(tx, answer.Answer{Status: st, Next: []answer.Call{answer.C("queue", "read", "queue", q.Name)}}), nil
}

// remove removes a queue with nothing open in it. Its done and dropped
// items stay until pruned, and its name is not used again.
func (s *session) remove(ctx context.Context, standing string) (answer.Answer, error) {
	tx, q := s.tx, s.q
	if err := settleAll(ctx, tx, q); err != nil {
		return answer.Answer{}, err
	}
	c, err := countsOf(ctx, tx, q.Name)
	if err != nil {
		return answer.Answer{}, err
	}
	if c.Open() > 0 {
		fix := answer.C("queue", "read", "queue", q.Name)
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix,
			Why: fmt.Sprintf("Queue %s still has %d waiting, %d taken and %d stuck. A queue is removed only when nothing in it is open: finish, drop or wait for them first. Nothing was changed.",
				q.Name, c.Waiting+c.Later, c.Taken, c.Stuck)}}, nil
	}
	q.RemovedAt = tx.Now
	if err := store.SaveQueue(ctx, tx.Conn, q); err != nil {
		return answer.Answer{}, err
	}
	if err := record(ctx, tx, store.StructQueue, q.Folder(), settings(s.q), ""); err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("standing", standing)
	checks.Add("open items", "none")
	checks.Add("Grants on "+q.Folder(), "kept; revoke them with library op=revoke")
	st := &answer.Status{Did: "queue change  " + q.Name + "  (removed)", Where: "queue " + q.Name,
		Changed: fmt.Sprintf("queue %s removed · its %d finished items stay until items_kept prunes them", q.Name, c.Done+c.Dropped), Checked: checks,
		NoUndo: "a removed queue is not brought back, and its name is not used again"}
	return finish(tx, answer.Answer{Status: st, Next: []answer.Call{answer.C("queue", "list")}}), nil
}

// settleAll settles every lapsed lease in a queue, in rounds.
func settleAll(ctx context.Context, tx *workspace.Tx, q store.Queue) error {
	for {
		n, err := settle(ctx, tx, q)
		if err != nil || n < limits.PrunePerWrite {
			return err
		}
	}
}

// everyoneTakes says whether a Grant lets every bot take from the queue.
func (s *session) everyoneTakes(ctx context.Context) (bool, error) {
	g, err := LoadGrants(ctx, s.tx)
	if err != nil {
		return false, err
	}
	as, err := g.Of(ctx, s.tx, s.q)
	if err != nil {
		return false, err
	}
	for _, a := range as {
		if a.Group == store.GroupEveryone && a.Takes() {
			return true, nil
		}
	}
	return false, nil
}
