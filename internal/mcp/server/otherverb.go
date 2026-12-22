package server

import (
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// otherVerbArg is the refusal for an unknown argument that is the name of
// another tool. Two bots read "find q=… ; look at=…" off one
// briefing line and sent find look=sales/; told find takes q, they sent
// it again. The fix is the other tool's own call, with the value the bot
// gave as its target. ok is false when no unknown argument names a tool.
func otherVerbArg(v verb.Verb, op verb.Op, raw map[string]any, unknown []string, others map[string]verb.Verb) (answer.Answer, error, bool) {
	for _, u := range unknown {
		other, found := others[u]
		if !found || other.Name == v.Name {
			continue
		}
		fix := answer.Call{Verb: other.Name, Op: helpOp}
		if def, ok := other.Find(other.DefaultOp); ok && other.DefaultOp != "" && len(def.Args) > 0 {
			fix = answer.Call{Verb: other.Name, Args: []answer.Arg{{Name: def.Args[0].Name, Value: fixValue(raw[u])}}}
		}
		why := fmt.Sprintf("%s op=%s does not take %q: %s is a tool of its own, called on its own. Nothing was done.",
			v.Name, op.Name, u, other.Name)
		a, err := refuse(obs.E(obs.BadRequest, "argument names another tool", nil), why, &fix)
		return a, err, true
	}
	return answer.Answer{}, nil, false
}
