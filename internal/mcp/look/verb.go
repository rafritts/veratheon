// Package look is how the agent perceives the workspace: one way of looking
// that works at every level, coarse first, finer on request. It never pours
// a listing or a body into context; it shows a view that fits in
// working memory and the calls that go deeper.
//
// Every view is faithful (computed from current state), stable (the same
// state gives the same text) and addressable (everything shown can be
// passed straight back as at=).
package look

import "github.com/rafritts/veratheon/internal/mcp/verb"

// Verb is the look tool.
var Verb = verb.Verb{
	Name:      "look",
	Summary:   "See anything: look at=a path, folder, area, table, or #ref; resolve a reference; name what you found.",
	DefaultOp: "show",
	Ops:       []verb.Op{showOp, resolveOp, nameOp, unnameOp},
}

// MaxItems is the most things the workspace view lists of each kind.
// FolderItems is the most one page of a folder lists: scanning a folder of
// fifty runbooks should not take six pages. More are grouped or paged, and
// what is left out is said, never cut off silently.
const (
	MaxItems    = 9
	FolderItems = 30
)
