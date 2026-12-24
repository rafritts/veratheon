package watch

import (
	"context"
	"regexp"
	"strconv"

	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/obs"
	"github.com/rafritts/veratheon/internal/rules"
	"github.com/rafritts/veratheon/internal/workspace"
)

// fix is what watch can say about a refusal cluster: plain lines, and the
// one call that inspects or resolves it, if there is one.
type fix struct {
	lines []string
	call  *answer.Call
}

// ruleMissing reads the missing text of a refused write that broke a
// Rule, as note writes it: "Rule 3 on folder finance/ (sources)".
var ruleMissing = regexp.MustCompile(`^Rule (\d+) on (folder|area|table) (\S+)`)

func (c cluster) explain(ctx context.Context, tx *workspace.Tx) (fix, error) {
	switch obs.Code(c.code) {
	case obs.RuleBroken:
		return ruleFix(ctx, tx, c.missing)
	case obs.BadCredential, obs.NoCredential:
		return fix{lines: []string{"the credential sent was missing or not recognised"}}, nil
	case obs.NoWriteGrant:
		return fix{lines: []string{"terminal write switch is off"}}, nil
	case obs.WorkspaceArchived:
		return fix{lines: []string{"the workspace is archived: library op=workspace archive=false brings it back"}}, nil
	case obs.WorkspaceDeleting:
		return fix{lines: []string{"the workspace is marked for deletion: library op=workspace delete=false cancels it"}}, nil
	case obs.RateLimited:
		return fix{lines: []string{"the rate limit was reached: retry after a pause"}}, nil
	case obs.SizeCap:
		return fix{lines: []string{"the workspace size cap was reached"}}, nil
	}
	return fix{}, nil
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
