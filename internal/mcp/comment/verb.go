// Package comment is the comment verb: conversations between the human and
// the bots, anchored on anything (lines of a note, a version, a folder, an
// area, a table, a row, a bot, a group) or on nothing, for the board. A
// comment is a human_comment or a bot_comment; there are no other kinds.
//
// A comment arrives populated: reading a thread shows the passage it is on,
// fetched fresh and marked with its version, and each @ and # reference
// with its data and the call that fetches it. Veratheon sends nothing to
// anyone: a thread waits until a bot looks, and the briefing says how many
// are waiting. See VERATHEON_APP.md section 5, "Comments".
//
// The human API reads and writes threads through the same functions, so the
// website and a bot always see the same thread.
package comment

import (
	"strconv"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// Verb is the comment tool.
var Verb = verb.Verb{
	Name:    "comment",
	Summary: "Threads with the human and other bots; op=list for=me is what waits for you.",
	Ops:     []verb.Op{listOp, readOp, addOp, replyOp, assignOp, doneOp, reopenOp},
}

// KindOf is the kind of comment a caller writes: every bot and guest a
// bot_comment, the human a human_comment. Veratheon's own principals
// (veratheon-support, veratheon-service) write no comments at all: every
// op that writes one is NotForSupport, and the service makes none.
func KindOf(c workspace.Caller) string {
	if c.Kind.Agent() {
		return store.BotComment
	}
	return store.HumanComment
}

func itoa(n int) string { return strconv.Itoa(n) }
