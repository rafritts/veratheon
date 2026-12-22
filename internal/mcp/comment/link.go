package comment

import (
	"context"
	"regexp"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/roster"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

// threadInWhy finds a comment id written in a why: "c41: fixed the figure".
var threadInWhy = regexp.MustCompile(`(?i)(?:^|[^\w#/])c([0-9]{1,12})\b`)

// DoneFor is the call that closes the thread a change's why names, when
// there is one: an open thread the caller may read. It is the light link
// between a change and the comment that asked for it; nothing is tracked.
// A door adds it to the next: line of an accepted change.
func DoneFor(ctx context.Context, tx *workspace.Tx, why string) (*answer.Call, error) {
	m := threadInWhy.FindStringSubmatch(why)
	if m == nil {
		return nil, nil
	}
	id, err := ParseRef(m[1])
	if err != nil {
		return nil, nil
	}
	tid, err := store.ThreadOfComment(ctx, tx.Conn, id)
	if obs.CodeOf(err) == obs.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := store.ThreadByID(ctx, tx.Conn, tid)
	if err != nil {
		return nil, err
	}
	if t.State != store.ThreadOpen {
		return nil, nil
	}
	people, err := roster.Load(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !readable(tx, FromThread(t, people)) {
		return nil, nil
	}
	c := answer.C("comment", "done", "id", Ref(tid), "note", "…")
	return &c, nil
}

// WithDone puts the done call into a change's next: line where it is seen:
// within the first answer.MaxNext calls, replacing the last when full.
func WithDone(next []answer.Call, done answer.Call) []answer.Call {
	for _, c := range next {
		if c.Verb == done.Verb && c.Op == done.Op {
			return next
		}
	}
	if len(next) >= answer.MaxNext {
		next = append([]answer.Call(nil), next[:answer.MaxNext-1]...)
	}
	return append(next, done)
}
