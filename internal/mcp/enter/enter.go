// Package enter is the workspace entry verb: briefing and guide.
package enter

import (
	"github.com/rafritts/veratheon/internal/mcp/answer"
	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// New returns the enter verb. offer names the other verbs in the registry,
// whose op=help is pointed at in next: calls.
func New(offer []string) verb.Verb {
	e := &enter{offer: offer}
	return verb.Verb{
		Name:    "enter",
		Summary: "Orient yourself in this workspace: op=briefing shows standing, issues, queues, Conventions, and areas; op=guide reads the guide.",
		Ops:     []verb.Op{e.briefingOp(), e.guideOp()},
	}
}

type enter struct {
	offer []string
}

func (e *enter) helpCalls() []answer.Call {
	out := make([]answer.Call, 0, len(e.offer))
	for _, v := range e.offer {
		out = append(out, answer.C(v, "help"))
	}
	return out
}
