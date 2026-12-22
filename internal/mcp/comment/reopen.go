package comment

import (
	"context"

	"github.com/rafritts/veratheon-tyrant/internal/mcp/answer"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/store"
	"github.com/rafritts/veratheon-tyrant/internal/workspace"
)

var reopenOp = verb.Op{
	Name: "reopen",
	// Comments are the human and their bots talking; support is
	// neither, and its words there would read as one of them.
	NotForSupport: true,
	Summary:       "Open a done thread again, saying why.",
	Args: []verb.Arg{
		{Name: "id", Type: verb.String, Required: true, Summary: "c41."},
		{Name: "note", Type: verb.String, Summary: "Why."},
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
		if text, err = noteArg(text, false); err != nil {
			return verb.Work{}, err
		}
		return verb.Work{Target: Ref(id), Run: func(ctx context.Context, tx *workspace.Tx) (answer.Answer, error) {
			return Reopen(ctx, tx, id, text)
		}}, nil
	},
}

// Reopen opens a done thread again, as the caller.
func Reopen(ctx context.Context, tx *workspace.Tx, id int64, text string) (answer.Answer, error) {
	return setState(ctx, tx, id, text, store.ThreadOpen)
}
