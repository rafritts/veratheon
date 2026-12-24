// Package comment is the comment verb: conversations between the human and
// the agent (Tyrant), anchored on anything (lines of a note, a doc, a
// version, a folder, an area, a table, a row, a principal) or on nothing,
// for the board. A comment is a human_comment or an agent_comment; there
// are no other kinds.
//
// A comment arrives populated: reading a thread shows the passage it is on,
// fetched fresh and marked with its version, and each @ and # reference
// with its data and the call that fetches it. Veratheon sends nothing to
// anyone: a thread waits until someone looks, and the briefing says how
// many are waiting.
//
// The human API reads and writes threads through the same functions, so the
// website and Tyrant always see the same thread.
package comment

import (
	"strconv"

	"github.com/rafritts/veratheon/internal/mcp/verb"
	"github.com/rafritts/veratheon/internal/store"
	"github.com/rafritts/veratheon/internal/workspace"
)

// Verb is the comment tool.
var Verb = verb.Verb{
	Name:    "comment",
	Summary: "Threads between the human and the agent; op=list for=me is what waits for you.",
	Ops:     []verb.Op{listOp, readOp, addOp, replyOp, assignOp, doneOp, reopenOp},
}

// KindOf is the kind of comment a caller writes: the agent writes an
// agent_comment, the human a human_comment.
func KindOf(c workspace.Caller) string {
	if c.Kind == store.KindAgent {
		return store.AgentComment
	}
	return store.HumanComment
}

func itoa(n int) string { return strconv.Itoa(n) }
