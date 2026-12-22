package watch

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/desk"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// fix is what watch can say about a refusal cluster: plain lines, and the
// one call that would fix it, if there is one.
type fix struct {
	lines []string
	call  *answer.Call
}

// ruleMissing reads the missing text of a refused write that broke a
// Rule, as note writes it: "Rule 3 on folder finance/ (sources)".
var ruleMissing = regexp.MustCompile(`^Rule (\d+) on (folder|area|table) (\S+)`)

func (c cluster) explain(ctx context.Context, tx *workspace.Tx, people *roster.People) (fix, error) {
	switch obs.Code(c.code) {
	case obs.NoReadGrant, obs.NoWriteGrant, obs.NoManageGrant:
		return grantFix(ctx, tx, people, c.who, c.missing)
	case obs.RankRequired:
		return fix{lines: []string{"a Grant cannot raise a rank: this caller asked for an op of a higher rank"}}, nil
	case obs.RuleBroken:
		return ruleFix(ctx, tx, c.missing)
	case obs.BadCredential, obs.NoCredential:
		return fix{lines: []string{"the PAT sent is not one this workspace knows, or none was sent"}}, nil
	case obs.Evicted:
		return fix{lines: []string{"the caller is evicted, or its PAT lapsed: library op=code for=@name gives a bot a new PAT"}}, nil
	}
	return fix{}, nil
}

// grantFix says whether the bot holds the Grant now, whether it asked for
// it at the desk, and the call that makes it: resolving its desk request
// when there is one, else a previewed library op=grant.
func grantFix(ctx context.Context, tx *workspace.Tx, people *roster.People, id, missing string) (fix, error) {
	want, err := grants.ParseWant("missing", missing)
	if err != nil || id == "" {
		return fix{}, nil
	}
	p, ok := byID(people, id)
	if !ok || p.Evicted {
		return fix{lines: []string{"the bot is evicted: nothing to fix"}}, nil
	}
	who, err := whoOf(ctx, tx.Conn, p)
	if err != nil {
		return fix{}, err
	}
	on, err := grants.Resolve(ctx, tx.Conn, want.On)
	if err != nil {
		if obs.CodeOf(err) == obs.NotFound {
			return fix{lines: []string{"what it asked for no longer exists"}}, nil
		}
		return fix{}, err
	}
	d, err := grants.Decide(ctx, tx.Conn, who, want.Level, on.Target())
	if err != nil {
		return fix{}, err
	}
	if d.Allowed && !d.Override {
		return fix{lines: []string{"fixed since: it now holds " + d.Held.String() + ", through " + via(d.Via)}}, nil
	}
	var f fix
	if d.Held > grants.None {
		f.lines = append(f.lines, "holds now: "+d.Held.String()+", through "+via(d.Via))
	}
	if req, found, err := openAsk(ctx, tx, id, want.Level.String(), on.String()); err != nil {
		return fix{}, err
	} else if found {
		call := answer.C("desk", "resolve", "id", desk.Ref(req), "decision", "granted", "note", "…")
		f.lines = append(f.lines, "asked at the desk as "+desk.Ref(req)+", still open", "fix: "+call.String())
		f.call = &call
		return f, nil
	}
	call := answer.C("library", "grant", "who", "@"+p.Name, "level", want.Level.String(), "on", on.String(), "dry_run", "true")
	f.lines = append(f.lines, "fix: "+call.String())
	f.call = &call
	return f, nil
}

// openAsk finds the bot's open desk request for exactly this Grant.
func openAsk(ctx context.Context, tx *workspace.Tx, id, level, on string) (int64, bool, error) {
	var n int64
	err := tx.Conn.QueryRowContext(ctx,
		`SELECT id FROM v_desk WHERE filed_by = ? AND state = 'open' AND want_level = ? AND want_on = ? ORDER BY id LIMIT 1`,
		id, level, on).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, obs.E(obs.Internal, "look for a desk request", err)
	}
	return n, true, nil
}

// ruleFix names the Rule, and offers its listing where it is attached.
func ruleFix(ctx context.Context, tx *workspace.Tx, missing string) (fix, error) {
	m := ruleMissing.FindStringSubmatch(missing)
	if m == nil {
		return fix{lines: []string{"more than one Rule; watch op=declarations shows which are declared around"}}, nil
	}
	id, _ := strconv.ParseInt(m[1], 10, 64)
	r, err := rules.ByID(ctx, tx.Conn, id)
	if err != nil {
		if obs.CodeOf(err) == obs.NotFound {
			return fix{}, nil
		}
		return fix{}, err
	}
	state := "in force"
	if !r.InForce() {
		state = "removed since"
	}
	call := answer.C("library", "rule", "action", "list", "on", ruleOnArg(r.On))
	return fix{lines: []string{"the Rule (" + state + "): " + strconv.Quote(answer.Clip(r.Statement, 90)),
		"see: " + call.String()}, call: &call}, nil
}

// ruleOnArg is a Rule's place as library op=rule takes it.
func ruleOnArg(o rules.On) string {
	switch o.Kind {
	case rules.OnArea:
		return "area:" + o.Name
	case rules.OnTable:
		return "table:" + o.Name
	}
	return o.Name
}

func byID(people *roster.People, id string) (store.Principal, bool) {
	for _, p := range people.All() {
		if p.ID == id {
			return p, true
		}
	}
	return store.Principal{}, false
}

// whoOf is a principal as a Grant decision needs it, with its real rank.
func whoOf(ctx context.Context, conn *sql.Conn, p store.Principal) (grants.Who, error) {
	groups, err := store.GroupsOf(ctx, conn, p)
	if err != nil {
		return grants.Who{}, err
	}
	return grants.Who{ID: p.ID, Name: p.Name, Kind: p.Kind, Rank: p.Rank, Groups: groups}, nil
}

// via is where a level comes from, said about a bot rather than to it.
func via(s string) string {
	if s == "a Grant to you by name" {
		return "a Grant to it by name"
	}
	return s
}
