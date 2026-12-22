// Package look is how a bot perceives the workspace: one way of looking
// that works at every level, coarse first, finer on request. It never pours
// a listing or a body into a bot's context; it shows a view that fits in
// working memory and the calls that go deeper. See VERATHEON_APP.md
// section 5, "look" and "Resolving references".
//
// Every view is faithful (computed, and only what the caller may read,
// with what it may not read counted rather than hidden), stable (the same
// state gives the same text) and addressable (everything shown can be
// passed straight back as at=).
package look

import "github.com/rafritts/veratheon-tyrant/internal/mcp/verb"

// Verb is the look tool.
var Verb = verb.Verb{
	Name:      "look",
	Summary:   "See anything: look at=a path, folder, area, table, @bot or #ref; resolve a reference; name what you found.",
	DefaultOp: "show",
	Ops:       []verb.Op{showOp, resolveOp, nameOp, unnameOp},
}

// MaxItems is the most things the workspace view lists of each kind.
// FolderItems is the most one page of a folder, or of a roster, lists: a
// bot scanning a folder of fifty runbooks should not page six times.
// More are grouped or paged, and what is left out is said, never cut off
// silently.
const (
	MaxItems    = 9
	FolderItems = 30
)
