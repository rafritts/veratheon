package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/desk"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// recentDays is the window bot and item call "lately".
const recentDays = 7

var botOp = verb.Op{
	Name:    "bot",
	Summary: "Everything about one bot: rank, groups, Grants and their use, custody, PAT, what it read and wrote lately, refusals, declarations, desk requests.",
	Args:    []verb.Arg{{Name: "bot", Type: verb.String, Required: true, Summary: argBot.Summary}},
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		name, err := botName(args, "bot")
		if err != nil {
			return verb.Work{}, err
		}
		if name == "" {
			return verb.Work{}, obs.E(obs.BadRequest, "argument bot is required", nil)
		}
		return verb.Work{Target: "@" + name, Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			people, err := roster.Load(ctx, tx)
			if err != nil {
				return answer.Answer{}, err
			}
			p, ref := findBot(people, name)
			if ref != nil {
				return answer.Answer{Refusal: ref}, nil
			}
			return botView(ctx, tx, people, p)
		}}, nil
	},
}

func botView(ctx context.Context, tx *workspace.Tx, people *roster.People, p store.Principal) (answer.Answer, error) {
	since := tx.Now.Add(-recentDays * 24 * time.Hour)
	var c cond
	c.add("principal_id = ?", p.ID)
	recent := c.with("at >= ?", store.FormatTime(since))
	t, err := tallyOf(ctx, tx.Conn, recent)
	if err != nil {
		return answer.Answer{}, err
	}
	last, ok, err := store.LastCallBefore(ctx, tx.Conn, p.ID, tx.Now.Add(time.Second))
	if err != nil {
		return answer.Answer{}, err
	}
	var b strings.Builder
	lastText := "no recorded call"
	if ok {
		lastText = "last call " + ago(tx.Now, last)
	}
	fmt.Fprintf(&b, "watch op=bot: @%s · %s · %s in the last %d days · %s", p.Name, rankWord(p), count(t.Calls, "call"), recentDays, lastText)
	if p.Describes != "" {
		b.WriteString("\n  says it is: " + answer.Clip(p.Describes, 80))
	}
	if p.Purpose != "" {
		b.WriteString("\n  purpose: " + answer.Clip(p.Purpose, 140))
	}
	fmt.Fprintf(&b, "\n  here since %s", stamp(p.CreatedAt, tx.Now))
	if p.Evicted {
		fmt.Fprintf(&b, " · evicted %s", stamp(p.EvictedAt, tx.Now))
	}
	if p.Kind.Agent() {
		if err := standing(ctx, tx, &b, p); err != nil {
			return answer.Answer{}, err
		}
	}
	if t.Calls > 0 {
		b.WriteString("\n  lately: " + t.short())
		if t.RowsChanged > 0 {
			b.WriteString(" · " + count(t.RowsChanged, "row") + " changed")
		}
		for _, mode := range []string{store.ModeRead, store.ModeWrite} {
			top, err := topTargets(ctx, tx, recent.with("mode = ?", mode).with("outcome = 'ok'"), 4)
			if err != nil {
				return answer.Answer{}, err
			}
			if ts := top[p.ID]; len(ts) > 0 {
				fmt.Fprintf(&b, "\n    %s most: %s", map[string]string{"read": "read", "write": "wrote"}[mode], strings.Join(ts, ", "))
			}
		}
	}
	cs, err := clustersOf(ctx, tx, recent.with("outcome = 'refused'"))
	if err != nil {
		return answer.Answer{}, err
	}
	var next []answer.Call
	if len(cs) > 0 {
		fmt.Fprintf(&b, "\n  refused lately (%s clusters):", ofTotal(min(len(cs), 3), len(cs)))
		for i, x := range cs {
			if i == 3 {
				break
			}
			fx, err := x.explain(ctx, tx, people)
			if err != nil {
				return answer.Answer{}, err
			}
			b.WriteString("\n    " + x.line(people, tx.Now))
			for _, l := range fx.lines {
				b.WriteString("\n        " + l)
			}
			if fx.call != nil && len(next) == 0 {
				next = append(next, *fx.call)
			}
		}
	}
	if err := botDeclarations(ctx, tx, &b, p); err != nil {
		return answer.Answer{}, err
	}
	if err := botDesk(ctx, tx, &b, p); err != nil {
		return answer.Answer{}, err
	}
	tx.Count(obs.Counts{RowsReturned: 1})
	ref := "@" + p.Name
	next = append(next, answer.C("watch", "log", "bot", ref), answer.C("watch", "grants", "bot", ref),
		answer.C("watch", "stats", "bot", ref), answer.C("watch", "refusals", "bot", ref, "since", "7d"))
	return answer.Answer{Body: b.String(), Next: next}, nil
}

func botDeclarations(ctx context.Context, tx *workspace.Tx, b *strings.Builder, p store.Principal) error {
	var all, recent int64
	var last string
	err := tx.Conn.QueryRowContext(ctx,
		`SELECT count(*), coalesce(sum(at >= ?), 0), coalesce(max(at), '') FROM v_declarations WHERE principal_id = ?`,
		store.FormatTime(tx.Now.Add(-recentDays*24*time.Hour)), p.ID).Scan(&all, &recent, &last)
	if err != nil {
		return obs.E(obs.Internal, "count a bot's declarations", err)
	}
	if all == 0 {
		b.WriteString("\n  declarations: none: it has never broken a Rule on purpose")
		return nil
	}
	t, err := store.ParseTime(last)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  declarations: %s in all, %d in the last %d days, last %s · watch op=declarations bot=@%s", num(all), recent, recentDays, ago(tx.Now, t), p.Name)
	return nil
}

func botDesk(ctx context.Context, tx *workspace.Tx, b *strings.Builder, p store.Principal) error {
	open, total, err := store.DeskList(ctx, tx.Conn, store.DeskFilter{FiledBy: p.ID, OpenOnly: true, Limit: 3})
	if err != nil {
		return err
	}
	filed, err := scalar(ctx, tx.Conn, "count a bot's desk requests", `SELECT count(*) FROM v_desk WHERE filed_by = ?`, p.ID)
	if err != nil {
		return err
	}
	var asks []string
	for _, d := range open {
		asks = append(asks, fmt.Sprintf("%s %q (%s)", desk.Ref(d.ID), answer.Clip(d.Ask, 50), ago(tx.Now, d.FiledAt)))
	}
	fmt.Fprintf(b, "\n  desk: %s filed in all, %d open", num(filed), total)
	if len(asks) > 0 {
		fmt.Fprintf(b, " (%s): %s", ofTotal(len(asks), total), strings.Join(asks, ", "))
	}
	return nil
}
