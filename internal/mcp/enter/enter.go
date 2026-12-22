// Package enter is the verb every bot calls first: request a PAT with a
// one-time code, read the briefing, read the guide for its rank. See
// ARCHITECTURE.md section 5 and VERATHEON_APP.md sections 4 and 10.
package enter

import (
	"time"

	"github.com/rafritts/veratheon-tyrant/internal/identity"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// GuestPATLasts is how long a guest's PAT works (section 4, Principals).
const GuestPATLasts = 7 * 24 * time.Hour

// New returns the enter verb. offer names the other verbs in the registry,
// whose op=help a new bot is pointed at; only verbs that exist are offered.
func New(signer *identity.PATSigner, offer []string) verb.Verb {
	e := &enter{signer: signer, offer: offer}
	return verb.Verb{
		Name:    "enter",
		Summary: "Start here: op=request turns a one-time code into your PAT; op=briefing says who you are and what to do.",
		Ops:     []verb.Op{e.requestOp(), e.briefingOp(), e.guideOp()},
	}
}

type enter struct {
	signer *identity.PATSigner
	offer  []string
}

// helpCalls are the op=help calls of the other verbs, for next: lines.
func (e *enter) helpCalls() []answer.Call {
	out := make([]answer.Call, 0, len(e.offer))
	for _, v := range e.offer {
		out = append(out, answer.C(v, "help"))
	}
	return out
}
