package watch

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// canOp answers whether a bot could make a call, and what decides it,
// without running anything. Any bot may ask about itself; the librarian
// and above about anyone.
func canOp(others []verb.Verb) verb.Op {
	return verb.Op{
		Name:    "can",
		Summary: `Would this bot be allowed, and through what; if not, exactly what is missing and the call that fixes it. call="note op=write path=ops/x", or call="write ops/x". Runs nothing.`,
		Example: []string{"call", "note op=write path=finance/q3", "bot", "@sales-bot"},
		Args: []verb.Arg{
			{Name: "call", Type: verb.String, Summary: `"note op=write path=x", or "write ops/x".`},
			argBot,
		},
		Build: func(args verb.Args) (verb.Work, error) {
			q, err := readQuestion(args, others)
			if err != nil {
				return verb.Work{}, err
			}
			return verb.Work{Target: "@" + q.bot, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
				return can(ctx, tx, q)
			}}, nil
		},
	}
}

// question is what op=can was asked, settled before the file is opened.
type question struct {
	bot    string // "" for the caller
	call   string // as sent, for the answer
	rank   string // the op's rank, when the op is gated by rank
	level  grants.Level
	target grants.Target
	open   string // a plain answer when no Grant decides it ("anyone may file at the desk")
}

func can(ctx context.Context, tx *workspace.Tx, q question) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	self, ok := byID(people, tx.Caller.ID)
	if !ok {
		self = store.Principal{ID: tx.Caller.ID, Name: tx.Caller.Name, Kind: tx.Caller.Kind, Rank: tx.Caller.Rank}
	}
	p := self
	if q.bot != "" && !strings.EqualFold(q.bot, self.Name) {
		if rankOrder(self) > rankOrder(store.Principal{Rank: store.RankLibrarian}) {
			return answer.Answer{Refusal: &answer.Refusal{Code: obs.RankRequired,
				Missing: "rank librarian or above, to ask watch op=can about another bot",
				Why:     "A bot may ask watch op=can about itself only; the librarian and above may ask about any bot."}}, nil
		}
		var ref *answer.Refusal
		if p, ref = findBot(people, q.bot); ref != nil {
			return answer.Answer{Refusal: ref}, nil
		}
	}
	asker := rankOrder(self) <= rankOrder(store.Principal{Rank: store.RankLibrarian})
	subject := "@" + p.Name
	more := []answer.Call{answer.C("enter", "briefing")}
	if asker {
		more = []answer.Call{answer.C("watch", "bot", "bot", subject)}
	}
	if p.Evicted {
		return answer.Answer{Body: fmt.Sprintf("watch op=can: no · %s is evicted, so every call it makes is refused · asked: %s\n  nothing was run", subject, q.call), Next: more}, nil
	}
	switch {
	case q.open != "":
		return answer.Answer{Body: fmt.Sprintf("watch op=can: yes · %s may %s\n  decided by: %s\n  nothing was run", subject, q.call, q.open), Next: more}, nil
	case q.rank != "":
		a := canByRank(p, subject, q)
		a.Next = more
		return a, nil
	}
	who, err := whoOf(ctx, tx.Conn, p)
	if err != nil {
		return answer.Answer{}, err
	}
	d, err := grants.Decide(ctx, tx.Conn, who, q.level, q.target)
	if err != nil {
		return answer.Answer{}, err
	}
	pl := place{target: q.target, arg: q.target.Name}
	where, err := whereOfPlace(ctx, tx, people, pl)
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	var next []answer.Call
	switch {
	case d.Allowed && d.Override:
		fmt.Fprintf(&b, "watch op=can: yes, by rank · %s may %s\n  decided by: rank (%s): no Grant, custody or home folder gives %s, so the call would be logged as an override",
			subject, q.call, rankWord(p), q.level)
	case d.Allowed:
		fmt.Fprintf(&b, "watch op=can: yes · %s may %s\n  decided by: %s, through %s", subject, q.call, d.Held, via(d.Via))
	default:
		fmt.Fprintf(&b, "watch op=can: no · %s may not %s\n  missing:   %s\n  holds:     %s", subject, q.call, d.Missing, holds(d))
	}
	if where != "" {
		b.WriteString("\n  where:     " + where)
	}
	if q.level >= grants.Write && q.target.Kind == grants.KindItem {
		if err := rulesOnWrite(ctx, tx, &b, q.target.Name); err != nil {
			return answer.Answer{}, err
		}
	}
	if !d.Allowed {
		if asker {
			fx, err := grantFix(ctx, tx, people, p.ID, d.Missing)
			if err != nil {
				return answer.Answer{}, err
			}
			for _, l := range fx.lines {
				b.WriteString("\n  " + l)
			}
			if fx.call != nil {
				next = append(next, *fx.call)
			}
		} else {
			ask := answer.AskForGrant(d.Missing)
			b.WriteString("\n  fix:       " + ask.String())
			next = append(next, ask)
		}
	}
	b.WriteString("\n  nothing was run")
	if asker {
		next = append(next, answer.C("watch", "grants", "at", q.target.Name), answer.C("watch", "bot", "bot", subject))
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}

func holds(d grants.Decision) string {
	if d.Held == grants.None {
		return "nothing here"
	}
	return d.Held.String() + ", through " + via(d.Via)
}

// canByRank answers for an op gated by rank: a Grant cannot give rank.
func canByRank(p store.Principal, subject string, q question) answer.Answer {
	need := store.Principal{Rank: store.Rank(q.rank)}
	if q.rank == "human" {
		need.Rank = store.RankHuman
	}
	if rankOrder(p) <= rankOrder(need) {
		return answer.Answer{Body: fmt.Sprintf("watch op=can: yes · %s may %s\n  decided by: rank: %s is %s, and the op needs %s or above\n  nothing was run",
			subject, q.call, p.Name, rankWord(p), q.rank)}
	}
	return answer.Answer{Body: fmt.Sprintf("watch op=can: no · %s may not %s\n  missing:   rank %s or above\n  holds:     %s\n  a Grant cannot raise a rank: ask the librarian to do it instead\n  nothing was run",
		subject, q.call, q.rank, rankWord(p))}
}

// rulesOnWrite lists the Rules a write at path must meet.
func rulesOnWrite(ctx context.Context, tx *workspace.Tx, b *strings.Builder, path string) error {
	var applying []string
	pl := place{target: grants.Item(path)}
	inForce, areas, err := rulesIn(ctx, tx)
	if err != nil {
		return err
	}
	for _, r := range inForce {
		if appliesTo(r, pl, areas) {
			applying = append(applying, fmt.Sprintf("Rule %d (%s): %s", r.ID, r.Kind, quoteClip(r.Statement, 70)))
		}
	}
	fmt.Fprintf(b, "\n  Rules a write there must meet (%d): %s", len(applying), orNone(strings.Join(applying, "; ")))
	if len(applying) > 0 {
		b.WriteString(" · a write that breaks one is refused unless it declares a reason")
	}
	return nil
}
