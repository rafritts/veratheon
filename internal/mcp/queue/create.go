package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var createOp = verb.Op{
	Name:          "create",
	NotForSupport: true,
	Summary:       "Make a queue. You become custodian of queues/<name>/. With no takers= every bot may take; takers=[@group] lets only them take, and everyone sees it and adds; adders= as well limits adding with a Rule, and everyone still sees it. Needs manage on queues/.",
	Args: []verb.Arg{
		{Name: "name", Type: verb.String, Required: true, Summary: "Lower case letters, digits and -, at most 40 bytes.", Example: "research", Mend: verb.MendName('-', limits.QueueNameBytes)},
		{Name: "description", Type: verb.String, Summary: "What an item is, where items come from and what is left out, and what done means; every taker is shown it. At most 2000 bytes.", Example: "One lead from sales_leads with 5+ staff (smaller ones are left out). Done means a verdict in the result."},
		{Name: "takers", Type: verb.List, Summary: "Bots or groups that may take: given write on queues/<name>/. Everyone is given read: all see the queue and its items."},
		{Name: "adders", Type: verb.List, Summary: "Bots or groups that may add: a Rule on queues/<name>/ lets only them, the takers and the managers add. Everyone still sees the queue. Needs takers=."},
		{Name: "lease", Type: verb.String, Summary: "How long a take or extend holds an item when it asks for nothing else, such as 45m; default 30m. Also the most one may ask for, unless lease_max is set."},
		{Name: "lease_max", Type: verb.String, Summary: "The most one take or extend may ask for, such as 4h; at least the lease, at most 24h. Holds managers too."},
		{Name: "attempts", Type: verb.Integer, Summary: "Tries before an item goes on the stuck pile; default 3, at most 20."},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		c, err := readCreate(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "queues/", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			a, err := Create(ctx, tx, c)
			return touched(a, err, Touched{Queue: c.Name})
		}}, nil
	},
}

// Creating is what a new queue is made with.
type Creating struct {
	Name, Description string
	Takers, Adders    []string // names, without @
	LeaseMinutes      int
	LeaseMaxMinutes   int // 0: none set
	Attempts          int
}

func readCreate(args verb.Args) (Creating, error) {
	s, err := args.Need("name")
	if err != nil {
		return Creating{}, err
	}
	c := Creating{LeaseMinutes: limits.LeaseMinutesDefault, Attempts: limits.AttemptsDefault}
	if c.Name, err = CheckName("name", s); err != nil {
		return Creating{}, err
	}
	d, err := args.String("description")
	if err != nil {
		return Creating{}, err
	}
	if c.Description, err = text("description", strings.TrimSpace(d), limits.QueueDescBytes, false); err != nil {
		return Creating{}, err
	}
	if c.Takers, err = whoList(args, "takers"); err != nil {
		return Creating{}, err
	}
	if c.Adders, err = whoList(args, "adders"); err != nil {
		return Creating{}, err
	}
	if len(c.Adders) > 0 && len(c.Takers) == 0 {
		// With no takers every bot is given write, which adds as well, so
		// naming adders alone would limit nothing.
		return Creating{}, obs.E(obs.BadRequest, "argument adders needs takers: with no takers every bot may take, and a bot that may take may add", nil)
	}
	if lease, err := leaseArg(args, "lease"); err != nil {
		return Creating{}, err
	} else if lease > 0 {
		c.LeaseMinutes = int(lease.Minutes())
	}
	if max, err := leaseArg(args, "lease_max"); err != nil {
		return Creating{}, err
	} else if max > 0 {
		c.LeaseMaxMinutes = int(max.Minutes())
	}
	if err := leaseWithinMax(c.LeaseMinutes, c.LeaseMaxMinutes); err != nil {
		return Creating{}, err
	}
	if args.Has("attempts") {
		if c.Attempts, err = attemptsArg(args); err != nil {
			return Creating{}, err
		}
	}
	return c, nil
}

func attemptsArg(args verb.Args) (int, error) {
	n, err := args.Int("attempts", 0)
	if err != nil {
		return 0, err
	}
	if n < 1 || n > limits.AttemptsMax {
		return 0, obs.Ef(obs.BadRequest, nil, "argument attempts must be 1 to %d", limits.AttemptsMax)
	}
	return n, nil
}

func whoList(args verb.Args, name string) ([]string, error) {
	list, err := args.List(name)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, v := range list {
		s, _ := v.(string)
		s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "@"))
		if s == "" || strings.ContainsAny(s, " \t\n/#@") {
			return nil, obs.Ef(obs.BadRequest, nil, "argument %s must name bots or groups, such as [\"@vetters\"]", name)
		}
		out = append(out, s)
	}
	return out, nil
}

// holder is who a seeded Grant is made to: a group, or a bot by id.
type holder struct {
	group, botID, botName string
}

func (h holder) String() string {
	if h.group != "" {
		return "group " + h.group
	}
	return "bot " + h.botName
}

func (h holder) Ref() string {
	if h.group != "" {
		return "@" + h.group
	}
	return "@" + h.botName
}

// seeded is one Grant a create made.
type seeded struct {
	who   holder
	level string
}

// Create makes a queue, makes the caller custodian of its folder, and
// seeds the Grants that say who takes and who sees it: with no takers,
// everyone write; with takers, each of them write and everyone read. Named
// adders make the adders Rule, which limits adding and hides nothing.
func Create(ctx context.Context, tx *workspace.Tx, c Creating) (answer.Answer, error) {
	standing, ref, err := manageRoot(ctx, tx)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	old, err := store.QueueByName(ctx, tx.Conn, c.Name)
	switch {
	case err == nil:
		fix := answer.C("queue", "read", "queue", c.Name)
		why := fmt.Sprintf("There is already a queue %s. Nothing was changed.", c.Name)
		if !old.RemovedAt.IsZero() {
			why = fmt.Sprintf("Queue %s was removed %s, and a removed queue's name is not used again, so its old items keep one meaning. Nothing was changed.", c.Name, clockOn(tx.Now, old.RemovedAt))
			fix = answer.C("queue", "create", "name", c.Name+"-2")
		}
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Why: why, Fix: &fix}}, nil
	case obs.CodeOf(err) != obs.NotFound:
		return answer.Answer{}, err
	}
	n, err := store.QueueCount(ctx, tx.Conn)
	if err != nil {
		return answer.Answer{}, err
	}
	if n >= limits.QueuesPerWorkspace {
		return answer.Answer{}, obs.Ef(obs.TooLarge, nil, "a workspace holds at most %d queues", limits.QueuesPerWorkspace)
	}
	takers, ref, err := resolveAll(ctx, tx, c.Takers)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	adders, ref, err := resolveAll(ctx, tx, c.Adders)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	q := store.Queue{Name: c.Name, Description: c.Description, LeaseMinutes: c.LeaseMinutes, LeaseMaxMinutes: c.LeaseMaxMinutes, Attempts: c.Attempts, CreatedBy: tx.Caller.ID, CreatedAt: tx.Now}
	if q.Description != "" {
		q.DescribedAt = tx.Now
	}
	if err := store.InsertQueue(ctx, tx.Conn, q); err != nil {
		return answer.Answer{}, err
	}
	on := q.Folder()
	if err := record(ctx, tx, store.StructQueue, on, "", settings(q)); err != nil {
		return answer.Answer{}, err
	}
	if err := store.SetCustodian(ctx, tx.Conn, "folder", on, tx.Caller.ID, tx.Now); err != nil {
		return answer.Answer{}, err
	}
	if err := record(ctx, tx, store.StructCustody, on, "", "@"+tx.Caller.Name); err != nil {
		return answer.Answer{}, err
	}
	var seeds []seeded
	everyone := holder{group: store.GroupEveryone}
	if len(takers) == 0 {
		seeds = append(seeds, seeded{everyone, "write"})
	} else {
		for _, w := range takers {
			seeds = append(seeds, seeded{w, "write"})
		}
		seeds = append(seeds, seeded{everyone, "read"})
	}
	var lines []string
	var undos []answer.Call
	for _, sd := range seeds {
		if err := seed(ctx, tx, sd, on); err != nil {
			return answer.Answer{}, err
		}
		lines = append(lines, fmt.Sprintf("%s %s on %s", sd.who, sd.level, on))
		undos = append(undos, answer.C("library", "revoke", "who", sd.who.Ref(), "level", sd.level, "on", on))
	}
	addersChanged, addersRule, err := setAdders(ctx, tx, q, adders)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	checks.Add("standing", standing)
	checks.Add("lease", leaseCheck(q, 0))
	checks.Add("attempts", fmt.Sprintf("%d before the stuck pile", q.Attempts))
	checks.Add("Rules", "a Rule on "+on+" or area queues applies to every item added")
	var body strings.Builder
	body.WriteString("Grants made, each undone with the call under it:\n")
	for k, l := range lines {
		fmt.Fprintf(&body, "  %s\n    %s\n", l, undos[k].String())
	}
	if addersRule != nil {
		fmt.Fprintf(&body, "Rule made, undone with the call under it:\n  Rule %d on %s: only %s add, with the takers and managers; everyone still sees the queue and its items\n    %s\n",
			addersRule.ID, on, rules.AddersNamed(addersRule.Params.Who), answer.C("queue", "change", "queue", q.Name, "adders", "[]").String())
	}
	if q.Description == "" {
		body.WriteString("No description: say in one what an item is, where items come from and what is left out, and what done means (queue op=change description=…); every taker is shown it.\n")
	}
	group, exact, err := groupFor(ctx, tx, takers)
	if err != nil {
		return answer.Answer{}, err
	}
	var switchCalls []answer.Call
	if group != "" {
		text, calls := groupNote(group, exact, takers, on)
		body.WriteString(text)
		switchCalls = calls
	}
	st := &answer.Status{Did: "queue create  " + q.Name, Where: "queue " + q.Name + " · custodian " + tx.Caller.Name,
		Changed: fmt.Sprintf("queue %s made · you are custodian of %s · %s%s", q.Name, on, note2(len(lines)), ruleMade(addersChanged)), Checked: checks,
		NoUndo: fmt.Sprintf("a queue is removed with queue op=change queue=%s remove=true while nothing in it is open", q.Name)}
	next := append(switchCalls,
		answer.C("queue", "add", "queue", q.Name, "payload", "…", "key", "…"),
		answer.C("queue", "take", "queue", q.Name, "request_id", "<new>"),
	)
	// adders= has just made the queue's Rule: suggesting another made a
	// bot think the first had not been kept.
	if addersRule == nil {
		next = append(next, answer.C("library", "rule", "action", "add", "on", on, "kind", "…"))
	}
	return finish(tx, answer.Answer{Body: strings.TrimRight(body.String(), "\n"), Status: st, Next: next}), nil
}

func ruleMade(changed string) string {
	if changed == "" {
		return ""
	}
	return " · 1 Rule made"
}

func note2(n int) string {
	if n == 1 {
		return "1 Grant made"
	}
	return fmt.Sprintf("%d Grants made", n)
}

// manageRoot checks manage on queues/: the librarian and the human hold
// it by rank, the Chief of Staff as an override.
func manageRoot(ctx context.Context, tx *workspace.Tx) (string, *answer.Refusal, error) {
	d, err := tx.Decide(grants.Manage, root)
	if err != nil {
		return "", nil, err
	}
	switch {
	case d.Allowed && !d.Override:
		return "manage on queues/, through " + d.Via, nil, tx.Allow(grants.Manage, root)
	case tx.Caller.Rank == store.RankLibrarian:
		tx.Via("librarian")
		return "the librarian makes queues", nil, nil
	case tx.Caller.Rank == store.RankHuman:
		tx.Via("human")
		return "the human makes queues", nil, nil
	case tx.Caller.Rank == store.RankChiefOfStaff:
		return "the Chief of Staff makes queues, as an override", nil, tx.Allow(grants.Manage, root)
	}
	fix := answer.AskForGrant(d.Missing)
	return "", &answer.Refusal{Code: obs.NoManageGrant, Why: "Making a queue needs manage on queues/, which the librarian holds. Nothing was changed.",
		Missing: d.Missing, Fix: &fix, Ask: "ask the librarian to make it, or to Grant you manage on queues/"}, nil
}

// resolveAll finds each named group or bot.
func resolveAll(ctx context.Context, tx *workspace.Tx, names []string) ([]holder, *answer.Refusal, error) {
	var out []holder
	for _, n := range names {
		g, err := store.GroupByName(ctx, tx.Conn, n)
		if err == nil {
			out = append(out, holder{group: g.Name})
			continue
		}
		if obs.CodeOf(err) != obs.NotFound {
			return nil, nil, err
		}
		p, err := store.PrincipalByName(ctx, tx.Conn, n)
		if err == nil && p.Kind.Agent() && !p.Evicted {
			out = append(out, holder{botID: p.ID, botName: p.Name})
			continue
		}
		if err != nil && obs.CodeOf(err) != obs.NotFound {
			return nil, nil, err
		}
		fix := answer.C("library", "view")
		return nil, &answer.Refusal{Code: obs.NotFound, Why: "There is no bot or group named @" + n + " in this workspace. Nothing was changed.", Fix: &fix}, nil
	}
	return out, nil, nil
}

// seed makes one Grant on the queue's folder and records it.
func seed(ctx context.Context, tx *workspace.Tx, sd seeded, on string) error {
	g := store.Grant{Group: sd.who.group, PrincipalID: sd.who.botID, Level: sd.level, OnKind: "folder", Target: on, MadeBy: tx.Caller.ID, MadeAt: tx.Now}
	if err := store.InsertGrant(ctx, tx.Conn, g); err != nil {
		return err
	}
	return record(ctx, tx, store.StructGrant, sd.who.String()+" on "+on, "", sd.level)
}

func record(ctx context.Context, tx *workspace.Tx, kind, target, before, after string) error {
	return store.RecordStructureChange(ctx, tx.Conn, store.StructureChange{At: tx.Now, PrincipalID: tx.Caller.ID,
		Kind: kind, Target: target, Before: before, After: after, RequestID: tx.RequestID, Why: tx.Why})
}

// settings is a queue's settings as a structure change keeps them.
func settings(q store.Queue) string {
	s := fmt.Sprintf("lease %dm · attempts %d", q.LeaseMinutes, q.Attempts)
	if q.LeaseMaxMinutes > 0 {
		s = fmt.Sprintf("lease %dm · lease_max %dm · attempts %d", q.LeaseMinutes, q.LeaseMaxMinutes, q.Attempts)
	}
	if !q.PausedAt.IsZero() {
		s += " · paused"
	}
	if !q.EndedAt.IsZero() {
		s += " · that is all for now"
	}
	return s
}
