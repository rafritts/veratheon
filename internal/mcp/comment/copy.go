package comment

import (
	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
)

// The messages a human pastes to a bot from the website's copy buttons.
// Each carries a call that works as written, so the bot needs nothing else.

// CopyThread is the message for one thread.
func CopyThread(id int64, anchorLabel string) string {
	on := ""
	if anchorLabel != "" && anchorLabel != "the board" {
		on = " on " + anchorLabel
	}
	return "I left a comment on Veratheon" + on + ". Read it with `" + answer.C("comment", "read", "id", Ref(id)).String() +
		"`, do what it asks, then close it with `" + answer.C("comment", "done", "id", Ref(id), "note", "…").String() + "` saying what you did."
}

// CopyAnchor is the message for everything open on a thing, or on the
// whole board when on is "".
func CopyAnchor(on, anchorLabel string) string {
	if on == "" {
		return "I left comments on Veratheon. See what waits for you with `" + answer.C("comment", "list", "for", "me").String() +
			"`, and the whole board with `" + answer.C("comment", "list").String() + "`."
	}
	return "I left comments on Veratheon on " + anchorLabel + ". See them with `" + answer.C("comment", "list", "on", on).String() +
		"` and read each with comment op=read."
}

// FlagBody is the text of a flag for review: a human_comment the human
// leaves with one click and no words of their own.
const FlagBody = "Flagged for review by the human: look at this, and fix it or say what is wrong with it."
