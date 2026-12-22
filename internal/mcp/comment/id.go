package comment

import (
	"context"
	"strconv"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/grantcheck"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// A comment is shown as c<number>, so it cannot be mistaken for a desk
// request, a version or a count. A thread is named by its first comment;
// any comment's id names its thread.

// Ref is how a comment or thread is shown and named in calls.
func Ref(id int64) string { return "c" + strconv.FormatInt(id, 10) }

// ParseRef reads c41 or 41.
func ParseRef(s string) (int64, error) {
	s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "c")
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, obs.E(obs.BadRequest, "argument id must be a comment such as c41", nil)
	}
	return n, nil
}

func idArg(args verb.Args) (int64, error) {
	if v, ok := args["id"].(float64); ok {
		return ParseRef(strconv.FormatInt(int64(v), 10))
	}
	s, err := args.Need("id")
	if err != nil {
		return 0, err
	}
	return ParseRef(s)
}

// thread is one thread as an op sees it: its row, its comments and its
// anchor, already checked readable by the caller.
type thread struct {
	row      store.Thread
	comments []store.Comment
	anchor   Anchor
}

// loadThread finds the thread a comment id names. It refuses an id that is
// nothing, and a thread on something the caller may not read: a comment
// never shows what is on an anchor the reader cannot read.
func loadThread(ctx context.Context, tx *workspace.Tx, people *roster.People, id int64) (thread, *answer.Refusal, error) {
	tid, err := store.ThreadOfComment(ctx, tx.Conn, id)
	if obs.CodeOf(err) == obs.NotFound {
		fix := answer.C("comment", "list")
		return thread{}, &answer.Refusal{Code: obs.NotFound, Why: "There is no comment " + Ref(id) + ".", Fix: &fix}, nil
	}
	if err != nil {
		return thread{}, nil, err
	}
	row, err := store.ThreadByID(ctx, tx.Conn, tid)
	if err != nil {
		return thread{}, nil, err
	}
	a := FromThread(row, people)
	if t, ok := a.Target(); ok {
		if ref, err := grantcheck.Allow(ctx, tx, people, readLevel, t); err != nil || ref != nil {
			if ref != nil {
				ref.Why = "Thread " + Ref(tid) + " is on something you do not have the Grant to read, so it is not shown."
			}
			return thread{}, ref, err
		}
	}
	cs, err := store.ThreadComments(ctx, tx.Conn, tid)
	if err != nil {
		return thread{}, nil, err
	}
	return thread{row: row, comments: cs, anchor: a}, nil, nil
}
