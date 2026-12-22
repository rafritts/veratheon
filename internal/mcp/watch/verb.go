// Package watch is the oversight verb: everything the librarian and the
// Chief of Staff need to see about the workspace's bots, its data and the
// workspace as a whole, without piecing an answer together and without
// spending tokens. Every op is read-only, leads with a headline in
// figures, caps every list with "N of M" and the call for more, and ends
// with next: calls that descend (watch op=bot, op=item, op=log with the
// filter filled in) or act (library … dry_run=true, desk op=list).
//
// Every figure is counted in SQL from v_log and v_log_daily (and the
// tables that hold the thing counted), never estimated; where something is
// not recorded, the answer says so by name rather than showing zero. Times
// are UTC with relative ages. The same file gives the same text.
//
// Only the librarian and above call watch, except op=can, which any bot
// may ask about itself. See VERATHEON_APP.md section 5, "What watch shows",
// "Working on the whole workspace" and "Previewing administration".
package watch

import (
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// rank is the lowest rank that calls watch, op=can aside.
const rank = "librarian"

// MaxList is the most entries one list in an answer shows; the rest are
// counted and the call that shows them is given.
const MaxList = 10

// New returns the watch verb. others are the verbs op=can can judge a call
// to: every verb the service exposes except enter and watch itself.
func New(others []verb.Verb) verb.Verb {
	return verb.Verb{
		Name:    "watch",
		Summary: "Oversee bots, data and trail; read-only. Librarian and above; op=can, anyone.",
		Ops: []verb.Op{canOp(others), overviewOp, digestOp, treeOp, structureOp, logOp, refusalsOp,
			statsOp, nowOp, botOp, itemOp, grantsOp, declarationsOp, staleOp, healthOp},
	}
}
