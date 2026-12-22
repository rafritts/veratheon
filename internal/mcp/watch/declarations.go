package watch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var declarationsOp = verb.Op{
	Name:    "declarations",
	Summary: "Rules broken on purpose: which Rules most, by whom, why, and how many of the writes there declared around each. A Rule always declared around is a bad Rule.",
	Args:    []verb.Arg{argBot, argTarget, argSince, argUntil},
	Rank:    rank,
	Build: func(args verb.Args) (verb.Work, error) {
		spec, err := readFilter(args)
		if err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: "watch", Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return declarations(ctx, tx, spec)
		}}, nil
	},
}

// ruleTally is one Rule's declarations in the window.
type ruleTally struct {
	rule rules.Rule
	n    int64
	bots int64
	last time.Time
}

func declarations(ctx context.Context, tx *workspace.Tx, spec filterSpec) (answer.Answer, error) {
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return answer.Answer{}, err
	}
	f, ref, err := spec.resolve(ctx, tx, people, "")
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	var c cond
	if f.bot != nil {
		c.add("principal_id = ?", f.bot.ID)
	}
	if t := f.spec.target; strings.HasSuffix(t, "/") {
		c.prefix("item", t)
	} else if t != "" {
		c.add("item = ?", t)
	}
	if !f.from.IsZero() {
		c.add("at >= ?", store.FormatTime(f.from))
	}
	if !f.to.IsZero() {
		c.add("at < ?", store.FormatTime(f.to))
	}
	var total, bots, ruleCount int64
	if err := tx.Conn.QueryRowContext(ctx, `SELECT count(*), count(DISTINCT principal_id), count(DISTINCT rule_id) FROM v_declarations`+c.where(), c.args...).
		Scan(&total, &bots, &ruleCount); err != nil {
		return answer.Answer{}, obs.E(obs.Internal, "count declarations", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "watch op=declarations: %s by %s against %s · %s", count(total, "declaration"), count(bots, "caller"), count(ruleCount, "Rule"), f.window(tx.Now))
	if n := f.narrowed(); n != "" {
		b.WriteString("\n  filtered to: " + n)
	}
	if total == 0 {
		b.WriteString("\n  no Rule was broken on purpose: every write met the Rules where it landed, or was refused")
		return answer.Answer{Body: b.String(), Next: []answer.Call{answer.C("watch", "refusals"), answer.C("watch", "structure")}}, nil
	}
	byRule, err := tallyRules(ctx, tx, c)
	if err != nil {
		return answer.Answer{}, err
	}
	var next []answer.Call
	fmt.Fprintf(&b, "\n  by Rule (%s), most declared around first:", ofTotal(min(len(byRule), 5), len(byRule)))
	for i, r := range byRule {
		if i == 5 {
			break
		}
		writes, err := writesUnder(ctx, tx, r.rule.On, f)
		if err != nil {
			return answer.Answer{}, err
		}
		fmt.Fprintf(&b, "\n    Rule %d on %s (%s): %s", r.rule.ID, r.rule.On, r.rule.Kind, quoteClip(r.rule.Statement, 70))
		if !r.rule.InForce() {
			b.WriteString(" · removed")
		}
		fmt.Fprintf(&b, "\n        declared around %s by %s, last %s · %s of %s there",
			count(r.n, "time"), count(r.bots, "bot"), ago(tx.Now, r.last), num(min(r.n, writes)), count(writes, "allowed write"))
		if writes >= 3 && r.n*2 >= writes {
			b.WriteString("\n        most writes there declare around it: the Rule may be wrong for this place")
		}
		if len(next) < 2 {
			next = append(next, answer.C("library", "rule", "action", "list", "on", ruleOnArg(r.rule.On)))
		}
	}
	recent, err := recentDeclarations(ctx, tx, people, c)
	if err != nil {
		return answer.Answer{}, err
	}
	fmt.Fprintf(&b, "\n  newest (%s):", ofTotal(len(recent.lines), int(total)))
	for _, l := range recent.lines {
		b.WriteString("\n    " + l)
	}
	tx.Count(obs.Counts{RowsReturned: int64(len(recent.lines))})
	if recent.item != "" {
		next = append(next, answer.C("watch", "item", "at", recent.item))
	}
	if recent.bot != "" && f.bot == nil {
		next = append(next, answer.C("watch", "bot", "bot", "@"+recent.bot))
	}
	return answer.Answer{Body: b.String(), Next: next}, nil
}

func tallyRules(ctx context.Context, tx *workspace.Tx, c cond) ([]ruleTally, error) {
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT rule_id, count(*), count(DISTINCT principal_id), max(at) FROM v_declarations`+c.where()+` GROUP BY 1 ORDER BY 2 DESC, 4 DESC, 1`, c.args...)
	if err != nil {
		return nil, obs.E(obs.Internal, "count declarations by Rule", err)
	}
	type raw struct {
		id, n, bots int64
		last        string
	}
	var list []raw
	for rows.Next() {
		var r raw
		if err := rows.Scan(&r.id, &r.n, &r.bots, &r.last); err != nil {
			rows.Close()
			return nil, obs.E(obs.Internal, "read declarations by Rule", err)
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, obs.E(obs.Internal, "count declarations by Rule", err)
	}
	out := make([]ruleTally, 0, len(list))
	for _, r := range list {
		rule, err := rules.ByID(ctx, tx.Conn, r.id)
		if err != nil {
			return nil, err
		}
		last, err := store.ParseTime(r.last)
		if err != nil {
			return nil, err
		}
		out = append(out, ruleTally{rule: rule, n: r.n, bots: r.bots, last: last})
	}
	return out, nil
}

// writesUnder counts the allowed writes in the window on what a Rule is
// attached to.
func writesUnder(ctx context.Context, tx *workspace.Tx, on rules.On, f filter) (int64, error) {
	c := f.cond()
	c.add("mode = 'write'")
	c.add("outcome = 'ok'")
	if on.Kind == rules.OnTable {
		c.add("verb = 'record'")
	} else {
		c.add("verb IN ('note', 'doc')")
	}
	switch on.Kind {
	case rules.OnFolder:
		c.prefix("target", on.Name)
	case rules.OnTable:
		c.add("target = ?", on.Name)
	case rules.OnArea:
		a, err := store.AreaByName(ctx, tx.Conn, on.Name)
		if err != nil {
			return 0, nil
		}
		c.prefix("target", a.Folder)
	}
	return scalar(ctx, tx.Conn, "count writes under a Rule", `SELECT count(*) FROM v_log`+c.where(), c.args...)
}

type recentDecl struct {
	lines     []string
	item, bot string
}

func recentDeclarations(ctx context.Context, tx *workspace.Tx, people *roster.People, c cond) (recentDecl, error) {
	var out recentDecl
	rows, err := tx.Conn.QueryContext(ctx,
		`SELECT at, principal_id, rule_id, item, coalesce(version, 0), reason FROM v_declarations`+c.where()+` ORDER BY at DESC, id DESC LIMIT 5`, c.args...)
	if err != nil {
		return out, obs.E(obs.Internal, "list declarations", err)
	}
	defer rows.Close()
	for rows.Next() {
		var at, who, item, reason string
		var rule, version int64
		if err := rows.Scan(&at, &who, &rule, &item, &version, &reason); err != nil {
			return out, obs.E(obs.Internal, "read declaration", err)
		}
		t, err := store.ParseTime(at)
		if err != nil {
			return out, err
		}
		if out.item == "" {
			out.item, out.bot = item, people.Name(who)
		}
		v := ""
		if version > 0 {
			v = fmt.Sprintf(" v%d", version)
		}
		out.lines = append(out.lines, fmt.Sprintf("%s · %s · Rule %d · %s%s · why: %s", ago(tx.Now, t), people.Name(who), rule, item, v, quoteClip(reason, 80)))
	}
	return out, rows.Err()
}

// quoteClip quotes s cut to n runes.
func quoteClip(s string, n int) string { return `"` + answer.Clip(s, n) + `"` }
