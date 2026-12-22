// Package note is the note verb: Markdown working material, every version
// kept. See VERATHEON_APP.md section 5, "Editing a note", "Knowing whether
// something changed", "Concurrent writers" and "History of data".
//
// Every change answers with the status block; every read with where it is,
// who changed it recently and the calls that make sense next. Nothing long
// is poured into a bot's context: a long note is read as its outline and a
// first part, with next: offering the rest.
package note

import (
	"github.com/rafritts/veratheon-tyrant/internal/blobs"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
)

// Verb is the note tool on a door that carries no files: op=load answers
// that files cannot be sent through it.
var Verb = New(nil)

// New is the note tool. files is where op=load reads its uploads.
func New(files blobs.Store) verb.Verb {
	return verb.Verb{
		Name:    "note",
		Summary: "Notes: Markdown working material, every version kept.",
		// A Convention over the limit reached briefings by title only, and
		// its writer was never told there is a limit.
		Forms: "A note under library/ is a Convention, in every bot's briefing: shown whole up to 600 bytes, past that by its title.",
		Ops:   []verb.Op{writeOp, editOp, readOp, statusOp, listOp, moveOp, removeOp, historyOp, diffOp, restoreOp, undoOp, loadOp(files)},
	}
}
