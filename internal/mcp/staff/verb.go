// Package staff is the Chief of Staff's verb: appoint the librarian with a
// one-time code, and evict the librarian or any bot. Nothing in the normal
// running of a workspace needs it. See ARCHITECTURE.md section 2 and
// VERATHEON_APP.md section 4, "One-time codes".
package staff

import (
	"github.com/rafritts/veratheon-tyrant/internal/mcp/library"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// rank is the only rank that calls staff.
const rank = "chief_of_staff"

// New returns the staff verb. It makes codes the way library does.
func New(cfg library.Config) verb.Verb {
	s := &staff{cfg: cfg}
	return verb.Verb{
		Name:    "staff",
		Summary: "Chief of Staff only: appoint and evict the librarian; evict any bot.",
		Ops:     []verb.Op{s.appointOp(), evictOp},
	}
}

type staff struct{ cfg library.Config }
