// Package desk is the desk verb: requests to the librarian that can be
// granted or refused in one call, such as a Grant. Any bot files; a bot
// lists its own; the librarian and above list every open request and
// resolve them, and a request that names its Grant is granted by making it
// in the same call. The human sees and resolves them on the website
// through the same code. See VERATHEON_APP.md section 5, "The desk".
package desk

import "github.com/rafritts/veratheon-tyrant/internal/mcp/verb"

// Verb is the desk tool.
var Verb = verb.Verb{
	Name:    "desk",
	Summary: "Ask the librarian for something, such as a Grant.",
	Ops:     []verb.Op{fileOp, listOp, resolveOp},
}

// MaxList is the most requests one list shows.
const MaxList = 10
