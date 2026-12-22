package library

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/grants"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// grantArgs are the arguments grant and revoke share.
var grantArgList = []verb.Arg{
	{Name: "who", Type: verb.String, Required: true, Summary: "A group or one bot: @sales."},
	{Name: "level", Type: verb.String, Required: true, Summary: "read, write or manage."},
	{Name: "on", Type: verb.String, Required: true, Summary: "A folder ending in / (finance/), table <name> (table sales_leads) or area <name> (area sales)."},
}

type grantArgs struct {
	who   string
	level grants.Level
	on    grants.On
}

func readGrantArgs(args verb.Args) (grantArgs, error) {
	var g grantArgs
	s, err := args.Need("who")
	if err != nil {
		return g, err
	}
	if g.who, err = whoArg(s); err != nil {
		return g, err
	}
	l, err := args.Need("level")
	if err != nil {
		return g, err
	}
	var ok bool
	if g.level, ok = grants.ParseLevel(l); !ok {
		return g, obs.E(obs.BadRequest, "argument level must be read, write or manage", nil)
	}
	on, err := args.Need("on")
	if err != nil {
		return g, err
	}
	g.on, err = grants.ParseOn("on", on)
	return g, err
}

// settle finds the subject and settles what the Grant is on, or says why
// not.
func (g grantArgs) settle(ctx context.Context, tx *workspace.Tx) (who, grants.On, *answer.Refusal, error) {
	w, ref, err := findWho(ctx, tx, g.who, true)
	if err != nil || ref != nil {
		return who{}, grants.On{}, ref, err
	}
	on, err := grants.Resolve(ctx, tx.Conn, g.on)
	if obs.CodeOf(err) == obs.NotFound {
		fix := answer.C("library", "view")
		return who{}, grants.On{}, &answer.Refusal{Code: obs.NotFound,
			Why: "There is no " + describeOn(g.on) + `. A Grant is made on a folder ending in "/", "table <name>" or "area <name>".`, Fix: &fix}, nil
	}
	return w, on, nil, err
}

func describeOn(o grants.On) string {
	switch o.Kind {
	case "table":
		return "table named " + o.Name
	case "area":
		return "area named " + o.Name
	}
	return "area or table named " + o.Name
}

func grantCall(op string, w who, level grants.Level, on grants.On) answer.Call {
	return answer.C("library", op, "who", w.Ref(), "level", level.String(), "on", on.String())
}
