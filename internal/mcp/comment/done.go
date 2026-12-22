package comment

import (
	"context"
	"fmt"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var doneOp = verb.Op{
	Name: "done",
	// Comments are the human and their bots talking; support is
	// neither, and its words there would read as one of them.
	NotForSupport: true,
	Summary:       "Close a thread. note= is posted in it as your reply, for the human to see.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "c41."},
		{Name: "note", Type: verb.String, Required: true, Summary: "What you did; at most 8 KB."},
	},
	Mutates: true,
	Build: func(args verb.Args) (verb.Work, error) {
		id, err := idArg(args)
		if err != nil {
			return verb.Work{}, err
		}
		text, err := args.String("note")
		if err != nil {
			return verb.Work{}, err
		}
		if text, err = noteArg(text, true); err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Ref(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return Done(ctx, tx, id, text)
		}}, nil
	},
}

// noteArg reads the note that closes or reopens a thread.
func noteArg(text string, required bool) (string, error) {
	t, err := bodyArg(text, false)
	if err != nil {
		return "", obs.Ef(obs.BadRequest, nil, "argument note is over %d bytes", MaxBody)
	}
	if t == "" && required {
		return "", obs.E(obs.BadRequest, "argument note is required: say what was done, so the human can see it", nil)
	}
	return t, nil
}

// Done closes a thread with a closing note, as the caller. The human API
// passes an empty note when the human closes one without words.
func Done(ctx context.Context, tx *workspace.Tx, id int64, text string) (answer.Answer, error) {
	return setState(ctx, tx, id, text, store.ThreadDone)
}

// setState closes or reopens a thread, recording who did it and their
// words as a comment in the thread.
func setState(ctx context.Context, tx *workspace.Tx, id int64, text, state string) (answer.Answer, error) {
	s, ref, err := open(ctx, tx, id)
	if err != nil || ref != nil {
		return answer.Answer{Refusal: ref}, err
	}
	other := map[string]answer.Call{
		store.ThreadDone: answer.C("comment", "reopen", "id", s.ref(), "note", "…"),
		store.ThreadOpen: answer.C("comment", "done", "id", s.ref(), "note", "…"),
	}
	if err := store.SetThreadState(ctx, tx.Conn, s.th.row.ID, state, tx.Now); obs.CodeOf(err) == obs.Conflict {
		fix := other[state]
		return answer.Answer{Refusal: &answer.Refusal{Code: obs.Conflict, Fix: &fix,
			Why: fmt.Sprintf("Thread %s is already %s.", s.ref(), state)}}, nil
	} else if err != nil {
		return answer.Answer{}, err
	}
	event, verbWord := store.CommentDone, "done"
	if state == store.ThreadOpen {
		event, verbWord = store.CommentReopen, "reopen"
	}
	cid, finding, err := s.post(ctx, text, event)
	if err != nil {
		return answer.Answer{}, err
	}
	var checks answer.Checks
	if text == "" {
		checks.Add("note", "none given")
	} else {
		checks.Add("references", finding)
	}
	changed := fmt.Sprintf("thread %s is %s", s.ref(), state)
	switch {
	case text != "" && tx.Caller.Kind.Agent():
		changed += fmt.Sprintf(" · your note is posted in the thread as %s, for the human to see: %q", Ref(cid), answer.Clip(firstLine(text), 80))
	case text != "":
		changed += fmt.Sprintf(" · %s: %q", Ref(cid), answer.Clip(firstLine(text), 80))
	}
	if opener := s.th.comments[0]; opener.Kind == store.HumanComment && state == store.ThreadDone {
		changed += " · the human sees it done on the board"
	}
	st, err := s.status(ctx, fmt.Sprintf("comment %s  %s  (%s)", verbWord, s.ref(), state), changed, checks)
	if err != nil {
		return answer.Answer{}, err
	}
	undo := other[state]
	st.Undo = &undo
	a := answer.Answer{Status: st, Next: []answer.Call{answer.C("comment", "list", "for", "me")}}
	return finish(tx, a), nil
}
