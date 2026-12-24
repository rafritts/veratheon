// Package watch is the oversight verb: everything Tyrant and the human need
// to see about the workspace's data, activity, Rules and trail, without
// piecing an answer together and without spending tokens. Every op is
// read-only, leads with a headline in figures, caps every list with "N of M"
// and the call for more, and ends with next: calls that descend (watch
// op=item, op=log with the filter filled in) or inspect (library op=view,
// library op=rule).
//
// Every figure is counted in SQL from v_log and v_log_daily (and the tables
// that hold the thing counted), never estimated; where something is not
// recorded, the answer says so by name rather than showing zero. Times are
// UTC with relative ages. The same file gives the same text.
package watch

import (
	"github.com/rafritts/veratheon/internal/mcp/verb"
)

// MaxList is the most entries one list in an answer shows; the rest are
// counted and the call that shows them is given.
const MaxList = 10

// recentDays is the window item and health call "lately".
const recentDays = 7

// New returns the watch verb.
func New() verb.Verb {
	return verb.Verb{
		Name:    "watch",
		Summary: "Oversee workspace data, activity, Rules and trail; read-only.",
		Ops: []verb.Op{overviewOp, digestOp, treeOp, structureOp, logOp, refusalsOp,
			declarationsOp, statsOp, nowOp, itemOp, staleOp, healthOp},
	}
}
